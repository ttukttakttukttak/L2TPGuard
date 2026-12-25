package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDPAPIRoundTrip(t *testing.T) {
	secret := "MySuperSecretPSK!@#한글"
	enc, err := ProtectString(secret)
	if err != nil {
		t.Fatalf("ProtectString failed: %v", err)
	}
	if !strings.HasPrefix(enc, "dpapi:") {
		t.Fatalf("expected dpapi prefix, got %q", enc)
	}
	if strings.Contains(enc, secret) {
		t.Fatalf("ciphertext should not contain plaintext")
	}
	dec, err := UnprotectString(enc)
	if err != nil {
		t.Fatalf("UnprotectString failed: %v", err)
	}
	if dec != secret {
		t.Fatalf("got %q, want %q", dec, secret)
	}
}

func TestStorePersistenceAndConfRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "profiles.json"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	p := Profile{
		Name:              "회사 VPN",
		ServerAddress:     "vpn.example.com",
		Username:          "alice",
		Password:          "p@ssword",
		PreSharedKey:      "my-psk-123",
		AuthMethod:        "MSChapv2",
		EncryptionLevel:   "Optional",
		AllowedIPs:        []string{"192.168.0.1/16, 10.10.0.0/16"},
		DNS:               []string{"192.168.0.1"},
		DisableClassRoute: true,
		RouteMetric:       1,
	}

	saved, warnings, err := store.Upsert(p)
	if err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning for 192.168.0.1/16 normalization, got %v", warnings)
	}
	wantCIDRs := []string{"10.10.0.0/16", "192.168.0.0/16"}
	if !reflect.DeepEqual(saved.AllowedIPs, wantCIDRs) {
		t.Fatalf("got AllowedIPs %v, want %v", saved.AllowedIPs, wantCIDRs)
	}

	// Reload from disk and verify DPAPI decryption
	store2, err := NewStore(filepath.Join(dir, "profiles.json"))
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	loaded, ok := store2.Get(saved.ID)
	if !ok {
		t.Fatalf("profile not found after reload")
	}
	if loaded.Password != "p@ssword" || loaded.PreSharedKey != "my-psk-123" {
		t.Fatalf("secrets mismatch after DPAPI reload")
	}

	// Conf export & import
	confText := ExportConf(loaded, true)
	imported, _, err := ImportConf(confText, "fallback")
	if err != nil {
		t.Fatalf("ImportConf failed: %v", err)
	}
	if imported.Name != loaded.Name || imported.ServerAddress != loaded.ServerAddress ||
		imported.PreSharedKey != loaded.PreSharedKey || !reflect.DeepEqual(imported.AllowedIPs, loaded.AllowedIPs) {
		t.Fatalf("conf roundtrip mismatch: %+v vs %+v", imported, loaded)
	}
}

func TestLegacyProfileDefaultsAutoReconnectTrue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	legacyJSON := `{"version":1,"profiles":[{"id":"abc","name":"legacy","rasName":"L2TPGuard_abc","serverAddress":"1.2.3.4","username":"u","allowedIPs":["192.168.0.0/24"],"disableClassRoute":true,"routeMetric":1}]}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	p, ok := st.Get("abc")
	if !ok {
		t.Fatalf("legacy profile missing")
	}
	if !p.AutoReconnect {
		t.Fatalf("expected legacy profile to default AutoReconnect=true")
	}
}
