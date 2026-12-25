package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsStoreDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	st, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}
	got := st.Get()
	if got.LaunchAtStartup {
		t.Fatalf("expected LaunchAtStartup=false by default")
	}
	if !got.StartMinimized || !got.AutoConnectOnStartup {
		t.Fatalf("expected StartMinimized=true and AutoConnectOnStartup=true, got %+v", got)
	}

	updated, err := st.Update(func(s *AppSettings) {
		s.LaunchAtStartup = true
		s.StartMinimized = false
		s.AutoConnectProfileID = "p1"
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if !updated.LaunchAtStartup || updated.StartMinimized || updated.AutoConnectProfileID != "p1" {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}

	// Reload from disk
	st2, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	reloaded := st2.Get()
	if reloaded != updated {
		t.Fatalf("reloaded mismatch: got %+v, want %+v", reloaded, updated)
	}
}

func TestSettingsStorePartialJSONKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"launchAtStartup":true}`), 0o600); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	st, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}
	got := st.Get()
	if !got.LaunchAtStartup || !got.StartMinimized || !got.AutoConnectOnStartup {
		t.Fatalf("expected missing fields to keep defaults, got %+v", got)
	}
}

func TestSettingsStoreLastActiveAndClearReferences(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	st, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}

	if err := st.SetLastActiveProfileID("p2"); err != nil {
		t.Fatalf("SetLastActiveProfileID failed: %v", err)
	}
	// Setting the same value should be a no-op
	if err := st.SetLastActiveProfileID("p2"); err != nil {
		t.Fatalf("second SetLastActiveProfileID failed: %v", err)
	}
	if st.Get().LastActiveProfileID != "p2" {
		t.Fatalf("expected LastActiveProfileID=p2")
	}

	if _, err := st.Update(func(s *AppSettings) {
		s.AutoConnectProfileID = "p2"
	}); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	if err := st.ClearProfileReferences("other"); err != nil {
		t.Fatalf("ClearProfileReferences(other) failed: %v", err)
	}
	if st.Get().AutoConnectProfileID != "p2" || st.Get().LastActiveProfileID != "p2" {
		t.Fatalf("unrelated clear modified refs: %+v", st.Get())
	}

	if err := st.ClearProfileReferences("p2"); err != nil {
		t.Fatalf("ClearProfileReferences(p2) failed: %v", err)
	}
	got := st.Get()
	if got.AutoConnectProfileID != "" || got.LastActiveProfileID != "" {
		t.Fatalf("expected refs cleared, got %+v", got)
	}
}

func TestResolveStartupProfileID(t *testing.T) {
	dir := t.TempDir()
	st, err := NewSettingsStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}
	profiles := []Profile{
		{ID: "p1", Name: "Office"},
		{ID: "p2", Name: "Home"},
	}

	// Fallback to last active
	_ = st.SetLastActiveProfileID("p2")
	if got := st.ResolveStartupProfileID(profiles); got != "p2" {
		t.Fatalf("expected fallback p2, got %q", got)
	}

	// Fixed profile overrides last active
	_, _ = st.Update(func(s *AppSettings) {
		s.AutoConnectProfileID = "p1"
	})
	if got := st.ResolveStartupProfileID(profiles); got != "p1" {
		t.Fatalf("expected fixed p1, got %q", got)
	}

	// Missing fixed profile does not fall back unexpectedly
	_, _ = st.Update(func(s *AppSettings) {
		s.AutoConnectProfileID = "deleted-id"
	})
	if got := st.ResolveStartupProfileID(profiles); got != "" {
		t.Fatalf("expected empty for missing fixed profile, got %q", got)
	}

	// Disabled AutoConnectOnStartup returns empty
	_, _ = st.Update(func(s *AppSettings) {
		s.AutoConnectProfileID = "p1"
		s.AutoConnectOnStartup = false
	})
	if got := st.ResolveStartupProfileID(profiles); got != "" {
		t.Fatalf("expected empty when AutoConnectOnStartup=false, got %q", got)
	}
}
