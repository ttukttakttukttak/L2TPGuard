package cidr

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// Entry represents a parsed and normalized IPv4 CIDR entry.
type Entry struct {
	Input      string `json:"input"`
	Canonical  string `json:"canonical"`
	Network    string `json:"network"`
	Mask       string `json:"mask"`
	PrefixLen  int    `json:"prefixLen"`
	HostCount  uint64 `json:"hostCount"`
	Normalized bool   `json:"normalized"`
	IsFull     bool   `json:"isFull"`
}

// ParseResult holds parsed AllowedIPs metadata.
type ParseResult struct {
	Entries      []Entry `json:"entries"`
	Canonical    []string `json:"canonical"`
	IsFullTunnel bool    `json:"isFullTunnel"`
	Warnings     []string `json:"warnings,omitempty"`
}

// ParseAllowedIPs parses WireGuard-style AllowedIPs (comma, semicolon, or newline separated).
// Examples:
//   - "192.168.0.1/16" -> normalized to "192.168.0.0/16"
//   - "10.0.0.0/8, 172.16.0.0/12"
//   - "203.0.113.10" -> "203.0.113.10/32"
//   - "0.0.0.0/0" -> Full tunnel
func ParseAllowedIPs(raw string) (*ParseResult, error) {
	tokens := splitTokens(raw)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("AllowedIPs가 비어 있습니다. 예: 192.168.0.0/16 또는 0.0.0.0/0")
	}

	seen := make(map[string]bool)
	result := &ParseResult{}

	for _, tok := range tokens {
		entry, err := parseOne(tok)
		if err != nil {
			return nil, err
		}
		if seen[entry.Canonical] {
			continue
		}
		seen[entry.Canonical] = true
		if entry.Normalized {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("'%s' → 네트워크 주소 '%s'(으)로 자동 정규화됨", entry.Input, entry.Canonical))
		}
		if entry.IsFull {
			result.IsFullTunnel = true
		}
		result.Entries = append(result.Entries, entry)
	}

	// Sort deterministically: smaller prefix first (broader), then network IP ascending.
	sort.Slice(result.Entries, func(i, j int) bool {
		pi := netip.MustParsePrefix(result.Entries[i].Canonical)
		pj := netip.MustParsePrefix(result.Entries[j].Canonical)
		ai := pi.Addr().As4()
		aj := pj.Addr().As4()
		vi := binary.BigEndian.Uint32(ai[:])
		vj := binary.BigEndian.Uint32(aj[:])
		if vi != vj {
			return vi < vj
		}
		return pi.Bits() < pj.Bits()
	})

	result.Canonical = make([]string, len(result.Entries))
	for i, e := range result.Entries {
		result.Canonical[i] = e.Canonical
	}

	return result, nil
}

func splitTokens(raw string) []string {
	replacer := strings.NewReplacer("\r\n", ",", "\n", ",", ";", ",")
	normalized := replacer.Replace(raw)
	parts := strings.Split(normalized, ",")
	var out []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseOne(tok string) (Entry, error) {
	input := strings.TrimSpace(tok)
	candidate := input
	if !strings.Contains(candidate, "/") {
		// Bare IPv4 address -> /32
		addr, err := netip.ParseAddr(candidate)
		if err != nil {
			return Entry{}, fmt.Errorf("잘못된 IP/CIDR 형식입니다: '%s'", input)
		}
		if !addr.Is4() {
			return Entry{}, fmt.Errorf("현재 IPv4 대역만 지원합니다: '%s'", input)
		}
		candidate = addr.String() + "/32"
	}

	pfx, err := netip.ParsePrefix(candidate)
	if err != nil {
		return Entry{}, fmt.Errorf("잘못된 CIDR 형식입니다: '%s' (예: 192.168.0.0/16)", input)
	}
	if !pfx.Addr().Is4() {
		return Entry{}, fmt.Errorf("현재 IPv4 대역만 지원합니다: '%s'", input)
	}

	masked := pfx.Masked()
	bits := masked.Bits()
	canonical := masked.String()

	var maskUint uint32
	if bits > 0 {
		maskUint = ^uint32(0) << (32 - bits)
	}
	var maskBytes [4]byte
	binary.BigEndian.PutUint32(maskBytes[:], maskUint)
	maskAddr := netip.AddrFrom4(maskBytes)

	hostCount := uint64(1) << uint(32-bits)

	return Entry{
		Input:      input,
		Canonical:  canonical,
		Network:    masked.Addr().String(),
		Mask:       maskAddr.String(),
		PrefixLen:  bits,
		HostCount:  hostCount,
		Normalized: strings.Contains(input, "/") && canonical != input,
		IsFull:     bits == 0,
	}, nil
}

// ParseDNSList parses optional comma/newline-separated IPv4 DNS server addresses.
func ParseDNSList(raw string) ([]string, error) {
	tokens := splitTokens(raw)
	var out []string
	seen := make(map[string]bool)
	for _, tok := range tokens {
		addr, err := netip.ParseAddr(tok)
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("잘못된 DNS IPv4 주소입니다: '%s'", tok)
		}
		s := addr.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}
