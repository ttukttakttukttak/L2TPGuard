package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// AppSettings stores user preferences for Windows startup and automatic VPN reconnection.
type AppSettings struct {
	LaunchAtStartup      bool   `json:"launchAtStartup"`
	StartMinimized       bool   `json:"startMinimized"`
	AutoConnectOnStartup bool   `json:"autoConnectOnStartup"`
	AutoConnectProfileID string `json:"autoConnectProfileId"` // "" = restore LastActiveProfileID
	LastActiveProfileID  string `json:"lastActiveProfileId"`  // set on connect, cleared on manual disconnect
}

// DefaultAppSettings returns sensible defaults for desktop startup behavior.
func DefaultAppSettings() AppSettings {
	return AppSettings{
		LaunchAtStartup:      false,
		StartMinimized:       true,
		AutoConnectOnStartup: true,
	}
}

// SettingsStore manages persisted application settings on disk.
type SettingsStore struct {
	mu       sync.RWMutex
	path     string
	settings AppSettings
}

// NewSettingsStore loads or initializes app settings at the given file path.
func NewSettingsStore(filePath string) (*SettingsStore, error) {
	if err := os.MkdirAll(filepath.Dir(filePath), 0o700); err != nil {
		return nil, fmt.Errorf("설정 폴더 생성 실패: %w", err)
	}
	s := &SettingsStore{
		path:     filePath,
		settings: DefaultAppSettings(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SettingsStore) load() error {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("앱 설정 파일 읽기 실패: %w", err)
	}
	cur := DefaultAppSettings()
	if err := json.Unmarshal(data, &cur); err != nil {
		return fmt.Errorf("앱 설정 JSON 파싱 실패: %w", err)
	}
	s.settings = cur
	return nil
}

func (s *SettingsStore) saveLocked() error {
	payload, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Get returns a copy of the current application settings.
func (s *SettingsStore) Get() AppSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// Update mutates settings under lock and persists them atomically.
func (s *SettingsStore) Update(fn func(*AppSettings)) (AppSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.settings
	fn(&s.settings)
	if err := s.saveLocked(); err != nil {
		s.settings = prev
		return s.settings, err
	}
	return s.settings, nil
}

// SetLastActiveProfileID updates the last connected tunnel ID if it changed.
func (s *SettingsStore) SetLastActiveProfileID(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings.LastActiveProfileID == id {
		return nil
	}
	prev := s.settings.LastActiveProfileID
	s.settings.LastActiveProfileID = id
	if err := s.saveLocked(); err != nil {
		s.settings.LastActiveProfileID = prev
		return err
	}
	return nil
}

// ClearProfileReferences removes references to a deleted profile ID and persists if changed.
func (s *SettingsStore) ClearProfileReferences(deletedID string) error {
	if deletedID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	prevAuto := s.settings.AutoConnectProfileID
	prevLast := s.settings.LastActiveProfileID
	if s.settings.AutoConnectProfileID == deletedID {
		s.settings.AutoConnectProfileID = ""
		changed = true
	}
	if s.settings.LastActiveProfileID == deletedID {
		s.settings.LastActiveProfileID = ""
		changed = true
	}
	if !changed {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		s.settings.AutoConnectProfileID = prevAuto
		s.settings.LastActiveProfileID = prevLast
		return err
	}
	return nil
}

// ResolveStartupProfileID determines which profile should auto-connect on Windows startup.
func (s *SettingsStore) ResolveStartupProfileID(profiles []Profile) string {
	s.mu.RLock()
	cfg := s.settings
	s.mu.RUnlock()

	if !cfg.AutoConnectOnStartup {
		return ""
	}
	candidate := cfg.AutoConnectProfileID
	if candidate == "" {
		candidate = cfg.LastActiveProfileID
	}
	if candidate == "" {
		return ""
	}
	for _, p := range profiles {
		if p.ID == candidate {
			return candidate
		}
	}
	return ""
}
