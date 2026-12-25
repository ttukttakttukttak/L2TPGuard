//go:build windows

package vpn

import (
	"os"
	"strings"
	"testing"
	"unsafe"

	"l2tp-vpn/internal/config"
)

func TestMibIPForwardRow2Size(t *testing.T) {
	if got := unsafe.Sizeof(mibIPForwardRow2{}); got != 104 {
		t.Fatalf("sizeof(mibIPForwardRow2) = %d, want 104", got)
	}
}

func TestRasEnumConnectionsAndErrorString(t *testing.T) {
	conns, err := RasEnumConnections()
	if err != nil {
		t.Fatalf("RasEnumConnections failed: %v", err)
	}
	t.Logf("Active RAS connections on host: %d", len(conns))

	msg := RasGetErrorString(691)
	if msg == "" {
		t.Fatalf("expected non-empty error string for code 691")
	}
	t.Logf("RAS 691 message: %s", msg)

	if lbl := RasStateLabel(24); lbl != "네트워크 설정 적용 중..." {
		t.Fatalf("unexpected state 24 label: %q", lbl)
	}
	if !hasLocalDefaultRoute() {
		t.Logf("note: no local default route detected")
	}
}

func TestGetKernelIPv4Routes(t *testing.T) {
	routes, err := GetKernelIPv4Routes(0, "")
	if err != nil {
		t.Fatalf("GetKernelIPv4Routes failed: %v", err)
	}
	if len(routes) == 0 {
		t.Fatalf("expected at least 1 IPv4 route on host")
	}
	t.Logf("Total host IPv4 routes: %d (sample: %+v)", len(routes), routes[0])
}

func TestGetDiagnostics(t *testing.T) {
	d := GetDiagnostics()
	if len(d.Services) != 3 {
		t.Fatalf("expected 3 L2TP services, got %d", len(d.Services))
	}
	t.Logf("Diagnostics: IsAdmin=%v NattValue=%d NattOK=%v Services=%+v",
		d.IsAdmin, d.NattValue, d.NattOK, d.Services)
}

func TestPatchIniSection(t *testing.T) {
	input := "[OtherVPN]\r\nIpPrioritizeRemote=1\r\n\r\n[L2TPGuard_1234]\r\nIpPrioritizeRemote=1\r\nIpDnsAddress=0.0.0.0\r\n\r\n[Another]\r\nIpPrioritizeRemote=1\r\n"
	out, found := patchIniSection(input, "L2TPGuard_1234", map[string]string{
		"IpPrioritizeRemote":            "0",
		"DisableClassBasedDefaultRoute": "1",
		"IpDnsAddress":                  "192.168.0.1",
	})
	if !found {
		t.Fatalf("expected section to be found")
	}
	if !strings.Contains(out, "[L2TPGuard_1234]\r\nIpPrioritizeRemote=0\r\nIpDnsAddress=192.168.0.1\r\nDisableClassBasedDefaultRoute=1") {
		t.Fatalf("unexpected patched output:\n%s", out)
	}
	if !strings.Contains(out, "[OtherVPN]\r\nIpPrioritizeRemote=1") {
		t.Fatalf("other section was corrupted:\n%s", out)
	}
}

func TestSyncAndDeleteWindowsVPNProfile(t *testing.T) {
	if os.Getenv("L2TPGUARD_INTEGRATION") != "1" {
		t.Skip("set L2TPGUARD_INTEGRATION=1 to run live Windows RAS profile provisioning test")
	}

	p := config.Profile{
		ID:                "selftest",
		Name:              "SelfTest Split",
		RasName:           "L2TPGuard_selftest99",
		ServerAddress:     "198.51.100.1",
		Username:          "testuser",
		Password:          "testpass",
		PreSharedKey:      "testpsk",
		AuthMethod:        "MSChapv2",
		EncryptionLevel:   "Optional",
		AllowedIPs:        []string{"192.168.0.0/16", "10.10.0.0/16"},
		DNS:               []string{"192.168.0.1"},
		DisableClassRoute: true,
		RouteMetric:       1,
	}
	defer func() {
		if err := DeleteWindowsVPNProfile(p.RasName); err != nil {
			t.Errorf("cleanup DeleteWindowsVPNProfile failed: %v", err)
		}
	}()

	if err := SyncWindowsVPNProfile(p); err != nil {
		t.Fatalf("SyncWindowsVPNProfile failed: %v", err)
	}

	// Verify Windows VPN connection & routes via Get-VpnConnection
	out, err := runHiddenPowerShell(`$v = Get-VpnConnection -Name 'L2TPGuard_selftest99'; "$($v.TunnelType)|$($v.SplitTunneling)|$(($v.Routes.DestinationPrefix | Sort-Object) -join ',')"`)
	if err != nil {
		t.Fatalf("Get-VpnConnection verification failed: %v (%s)", err, out)
	}
	t.Logf("Provisioned Windows VPN: %s", out)
	if !strings.Contains(out, "L2tp|True|10.10.0.0/16,192.168.0.0/16") {
		t.Fatalf("unexpected Windows VPN state: %q", out)
	}

	// Verify rasphone.pbk flags
	pbkPath, err := rasphonePbkPath()
	if err != nil {
		t.Fatalf("rasphonePbkPath failed: %v", err)
	}
	pbkBytes, err := os.ReadFile(pbkPath)
	if err != nil {
		t.Fatalf("read rasphone.pbk failed: %v", err)
	}
	pbkStr := string(pbkBytes)
	idx := strings.Index(pbkStr, "[L2TPGuard_selftest99]")
	if idx < 0 {
		t.Fatalf("section not found in rasphone.pbk")
	}
	section := pbkStr[idx:]
	if next := strings.Index(section[1:], "\n["); next > 0 {
		section = section[:next+1]
	}
	for _, mustHave := range []string{
		"IpPrioritizeRemote=0",
		"DisableClassBasedDefaultRoute=1",
		"IpNameAssign=2",
		"IpDnsAddress=192.168.0.1",
	} {
		if !strings.Contains(section, mustHave) {
			t.Fatalf("rasphone.pbk section missing %q:\n%s", mustHave, section)
		}
	}
}
