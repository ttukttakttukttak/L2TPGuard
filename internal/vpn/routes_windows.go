//go:build windows

package vpn

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"syscall"
	"unsafe"
)

var (
	iphlpapi                = syscall.NewLazyDLL("iphlpapi.dll")
	procGetIpForwardTable2  = iphlpapi.NewProc("GetIpForwardTable2")
	procFreeMibTable        = iphlpapi.NewProc("FreeMibTable")
)

const afInet = 2

// ActiveRoute describes a live IPv4 route currently installed in the Windows kernel routing table.
type ActiveRoute struct {
	Destination string `json:"destination"`
	NextHop     string `json:"nextHop"`
	Metric      uint32 `json:"metric"`
	IfIndex     uint32 `json:"ifIndex"`
	IsDefault   bool   `json:"isDefault"`
	IsHostRoute bool   `json:"isHostRoute"`
}

// Win32 MIB_IPFORWARD_ROW2 layout on Windows amd64 (exact alignment verified against netioapi.h):
//
//	0..8:   InterfaceLuid (NET_LUID, uint64)
//	8..12:  InterfaceIndex (NET_IFINDEX, uint32)
//	12..44: DestinationPrefix (IP_ADDRESS_PREFIX = SOCKADDR_INET(28) + PrefixLength(1) + pad(3) = 32 bytes)
//	44..72: NextHop (SOCKADDR_INET = 28 bytes)
//	72:     SitePrefixLength (uint8)
//	73..76: pad (3)
//	76..80: ValidLifetime (uint32)
//	80..84: PreferredLifetime (uint32)
//	84..88: Metric (uint32)
//	88..92: Protocol (uint32)
//	92:     Loopback (uint8)
//	93:     AutoconfigureAddress (uint8)
//	94:     Publish (uint8)
//	95:     Immortal (uint8)
//	96..100: Age (uint32)
//	100..104: Origin (uint32)
//
// Total sizeof(MIB_IPFORWARD_ROW2) = 104 bytes.
// MIB_IPFORWARD_TABLE2: NumEntries (uint32 at 0) + pad (4) + Table[0] (starts at offset 8).
type sockaddrInet struct {
	Family uint16
	Port   uint16
	Addr   [4]byte
	_      [20]byte // pad to 28 bytes (sizeof(SOCKADDR_INET))
}

type ipAddressPrefix struct {
	Prefix       sockaddrInet
	PrefixLength uint8
	_            [3]byte
}

type mibIPForwardRow2 struct {
	InterfaceLuid        uint64
	InterfaceIndex       uint32
	DestinationPrefix    ipAddressPrefix
	NextHop              sockaddrInet
	SitePrefixLength     uint8
	_                    [3]byte
	ValidLifetime        uint32
	PreferredLifetime    uint32
	Metric               uint32
	Protocol             uint32
	Loopback             uint8
	AutoconfigureAddress uint8
	Publish              uint8
	Immortal             uint8
	Age                  uint32
	Origin               uint32
}

type mibIPForwardTable2 struct {
	NumEntries uint32
	_          uint32
	Table      [1]mibIPForwardRow2
}

// GetKernelIPv4Routes reads the live Windows IPv4 routing table using iphlpapi.dll.
// If luid != 0 or clientIP != "", it filters routes belonging to that VPN interface.
func GetKernelIPv4Routes(luid uint64, clientIP string) ([]ActiveRoute, error) {
	var targetIfIdx uint32
	if clientIP != "" {
		targetIfIdx = findInterfaceIndexByIP(clientIP)
	}

	var tablePtr *mibIPForwardTable2
	r1, _, _ := procGetIpForwardTable2.Call(
		uintptr(afInet),
		uintptr(unsafe.Pointer(&tablePtr)),
	)
	if r1 != 0 {
		return nil, fmt.Errorf("GetIpForwardTable2 failed: %d", r1)
	}
	if tablePtr == nil {
		return nil, nil
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(tablePtr)))

	rows := unsafe.Slice(&tablePtr.Table[0], tablePtr.NumEntries)
	var routes []ActiveRoute
	seen := make(map[string]bool)

	for _, row := range rows {
		if luid != 0 || targetIfIdx != 0 {
			matched := (luid != 0 && row.InterfaceLuid == luid) ||
				(targetIfIdx != 0 && row.InterfaceIndex == targetIfIdx)
			if !matched {
				continue
			}
		}

		dstAddr := netip.AddrFrom4(row.DestinationPrefix.Prefix.Addr)
		// Skip multicast (224.0.0.0/4) and broadcast (255.255.255.255/32) noise when inspecting VPN routes
		if dstAddr.IsMulticast() || dstAddr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			continue
		}
		if luid != 0 || targetIfIdx != 0 {
			// Skip self host route if equal to assigned client IP (/32) and loopback
			if row.DestinationPrefix.PrefixLength == 32 && dstAddr.String() == clientIP {
				continue
			}
		}

		pfx := netip.PrefixFrom(dstAddr, int(row.DestinationPrefix.PrefixLength)).Masked()
		nhAddr := netip.AddrFrom4(row.NextHop.Addr)
		key := fmt.Sprintf("%s|%s|%d", pfx.String(), nhAddr.String(), row.InterfaceIndex)
		if seen[key] {
			continue
		}
		seen[key] = true

		routes = append(routes, ActiveRoute{
			Destination: pfx.String(),
			NextHop:     nhAddr.String(),
			Metric:      row.Metric,
			IfIndex:     row.InterfaceIndex,
			IsDefault:   pfx.Bits() == 0,
			IsHostRoute: pfx.Bits() == 32,
		})
	}

	sort.Slice(routes, func(i, j int) bool {
		if routes[i].IsDefault != routes[j].IsDefault {
			return routes[i].IsDefault
		}
		return routes[i].Destination < routes[j].Destination
	})
	return routes, nil
}

func findInterfaceIndexByIP(ipStr string) uint32 {
	target := net.ParseIP(ipStr)
	if target == nil {
		return 0
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return 0
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && ip.Equal(target) {
				return uint32(iface.Index)
			}
		}
	}
	return 0
}
