package cidr

import (
	"reflect"
	"testing"
)

func TestParseAllowedIPs_NormalizeHostBits(t *testing.T) {
	res, err := ParseAllowedIPs("192.168.0.1/16, 10.20.30.40/24\n172.16.5.9")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsFullTunnel {
		t.Fatalf("expected split tunnel, got full tunnel")
	}
	want := []string{"10.20.30.0/24", "172.16.5.9/32", "192.168.0.0/16"}
	if !reflect.DeepEqual(res.Canonical, want) {
		t.Fatalf("got %v, want %v", res.Canonical, want)
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("expected 2 normalization warnings, got %d: %v", len(res.Warnings), res.Warnings)
	}
}

func TestParseAllowedIPs_FullTunnel(t *testing.T) {
	res, err := ParseAllowedIPs("0.0.0.0/0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsFullTunnel {
		t.Fatalf("expected full tunnel")
	}
	if len(res.Canonical) != 1 || res.Canonical[0] != "0.0.0.0/0" {
		t.Fatalf("unexpected canonical: %v", res.Canonical)
	}
}

func TestParseAllowedIPs_Errors(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"not-an-ip",
		"192.168.0.1/33",
		"2001:db8::/32",
	}
	for _, tc := range cases {
		if _, err := ParseAllowedIPs(tc); err == nil {
			t.Errorf("expected error for %q, got nil", tc)
		}
	}
}

func TestParseDNSList(t *testing.T) {
	dns, err := ParseDNSList("192.168.0.1, 8.8.8.8, 192.168.0.1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"192.168.0.1", "8.8.8.8"}
	if !reflect.DeepEqual(dns, want) {
		t.Fatalf("got %v, want %v", dns, want)
	}
}
