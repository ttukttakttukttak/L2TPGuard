package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"l2tp-vpn/internal/cidr"
)

// Profile represents a single L2TP/IPsec tunnel configuration.
type Profile struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	RasName           string   `json:"rasName"`
	ServerAddress     string   `json:"serverAddress"`
	Username          string   `json:"username"`
	Password          string   `json:"password"`
	PreSharedKey      string   `json:"preSharedKey"`
	AuthMethod        string   `json:"authMethod"`        // MSChapv2 | Chap | Pap
	EncryptionLevel   string   `json:"encryptionLevel"`   // Optional | Required | Maximum | NoEncryption
	AllowedIPs        []string `json:"allowedIPs"`        // Normalized IPv4 CIDRs
	DNS               []string `json:"dns,omitempty"`     // Optional custom IPv4 DNS servers
	DisableClassRoute bool     `json:"disableClassRoute"` // Disable Windows class-based route injection
	AutoReconnect     bool     `json:"autoReconnect"`     // Auto-reconnect after sleep/wake or unexpected drop
	RouteMetric       int      `json:"routeMetric"`       // Route metric (default 1)
	Notes             string   `json:"notes,omitempty"`
	CreatedAt         string   `json:"createdAt"`
	UpdatedAt         string   `json:"updatedAt"`
}

// IsFullTunnel returns true if AllowedIPs contains 0.0.0.0/0.
func (p Profile) IsFullTunnel() bool {
	for _, c := range p.AllowedIPs {
		if strings.TrimSpace(c) == "0.0.0.0/0" {
			return true
		}
	}
	return false
}

// ValidateAndNormalize checks all fields and normalizes AllowedIPs/DNS/defaults.
func (p *Profile) ValidateAndNormalize() ([]string, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.ServerAddress = strings.TrimSpace(p.ServerAddress)
	p.Username = strings.TrimSpace(p.Username)

	if p.Name == "" {
		return nil, fmt.Errorf("터널 이름을 입력해주세요")
	}
	if p.ServerAddress == "" {
		return nil, fmt.Errorf("VPN 서버 주소(IP 또는 도메인)를 입력해주세요")
	}
	if p.Username == "" {
		return nil, fmt.Errorf("사용자 이름(Username)을 입력해주세요")
	}

	switch p.AuthMethod {
	case "MSChapv2", "Chap", "Pap":
	case "":
		p.AuthMethod = "MSChapv2"
	default:
		return nil, fmt.Errorf("지원하지 않는 인증 방식입니다: %s", p.AuthMethod)
	}

	switch p.EncryptionLevel {
	case "Optional", "Required", "Maximum", "NoEncryption":
	case "":
		p.EncryptionLevel = "Optional"
	default:
		return nil, fmt.Errorf("지원하지 않는 암호화 수준입니다: %s", p.EncryptionLevel)
	}

	if p.RouteMetric <= 0 || p.RouteMetric > 9999 {
		p.RouteMetric = 1
	}

	parsed, err := cidr.ParseAllowedIPs(strings.Join(p.AllowedIPs, ","))
	if err != nil {
		return nil, err
	}
	p.AllowedIPs = parsed.Canonical

	if len(p.DNS) > 0 {
		dnsList, err := cidr.ParseDNSList(strings.Join(p.DNS, ","))
		if err != nil {
			return nil, err
		}
		p.DNS = dnsList
	}

	if p.ID == "" {
		p.ID = newID()
	}
	if p.RasName == "" {
		short := p.ID
		if len(short) > 8 {
			short = short[:8]
		}
		p.RasName = "L2TPGuard_" + short
	}

	now := time.Now().Format(time.RFC3339)
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	p.UpdatedAt = now

	return parsed.Warnings, nil
}

type storedFile struct {
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

// Store manages encrypted tunnel profiles on disk.
type Store struct {
	mu       sync.RWMutex
	path     string
	profiles []Profile
}

// DefaultConfigDir returns %APPDATA%\L2TPGuard.
func DefaultConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "L2TPGuard"), nil
}

// NewStore loads or initializes a profile store at the given file path.
func NewStore(filePath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(filePath), 0o700); err != nil {
		return nil, fmt.Errorf("설정 폴더 생성 실패: %w", err)
	}
	s := &Store{path: filePath}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

type storedFileRaw struct {
	Version  int               `json:"version"`
	Profiles []json.RawMessage `json:"profiles"`
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		s.profiles = []Profile{}
		return nil
	}
	if err != nil {
		return fmt.Errorf("프로필 파일 읽기 실패: %w", err)
	}

	var sf storedFileRaw
	if err := json.Unmarshal(data, &sf); err != nil {
		return fmt.Errorf("프로필 JSON 파싱 실패: %w", err)
	}

	out := make([]Profile, 0, len(sf.Profiles))
	for _, raw := range sf.Profiles {
		// Default AutoReconnect to true for legacy profiles that predate this field
		p := Profile{AutoReconnect: true}
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("프로필 항목 파싱 실패: %w", err)
		}
		if pw, err := UnprotectString(p.Password); err == nil {
			p.Password = pw
		}
		if psk, err := UnprotectString(p.PreSharedKey); err == nil {
			p.PreSharedKey = psk
		}
		out = append(out, p)
	}
	s.profiles = out
	return nil
}

func (s *Store) saveLocked() error {
	encProfiles := make([]Profile, len(s.profiles))
	for i, p := range s.profiles {
		cp := p
		if p.Password != "" {
			enc, err := ProtectString(p.Password)
			if err != nil {
				return fmt.Errorf("비밀번호 암호화 실패: %w", err)
			}
			cp.Password = enc
		}
		if p.PreSharedKey != "" {
			enc, err := ProtectString(p.PreSharedKey)
			if err != nil {
				return fmt.Errorf("PSK 암호화 실패: %w", err)
			}
			cp.PreSharedKey = enc
		}
		encProfiles[i] = cp
	}

	payload, err := json.MarshalIndent(storedFile{
		Version:  1,
		Profiles: encProfiles,
	}, "", "  ")
	if err != nil {
		return err
	}

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// List returns a copy of all profiles.
func (s *Store) List() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Profile, len(s.profiles))
	copy(out, s.profiles)
	return out
}

// Get returns a profile by ID.
func (s *Store) Get(id string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// Upsert validates, saves, and returns the profile plus any CIDR normalization warnings.
func (s *Store) Upsert(p Profile) (Profile, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Preserve CreatedAt and RasName if updating existing profile
	idx := -1
	if p.ID != "" {
		for i, existing := range s.profiles {
			if existing.ID == p.ID {
				idx = i
				p.CreatedAt = existing.CreatedAt
				if p.RasName == "" {
					p.RasName = existing.RasName
				}
				break
			}
		}
	}

	warnings, err := p.ValidateAndNormalize()
	if err != nil {
		return Profile{}, nil, err
	}

	if idx >= 0 {
		s.profiles[idx] = p
	} else {
		s.profiles = append(s.profiles, p)
	}

	if err := s.saveLocked(); err != nil {
		return Profile{}, nil, err
	}
	return p, warnings, nil
}

// Delete removes a profile by ID and returns the removed profile.
func (s *Store) Delete(id string) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, p := range s.profiles {
		if p.ID == id {
			s.profiles = append(s.profiles[:i], s.profiles[i+1:]...)
			if err := s.saveLocked(); err != nil {
				return Profile{}, err
			}
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("프로필을 찾을 수 없습니다: %s", id)
}

// ExportConf renders a WireGuard-style .conf text representation of the profile.
func ExportConf(p Profile, includeSecrets bool) string {
	var b strings.Builder
	b.WriteString("# L2TPGuard Tunnel Configuration\n")
	b.WriteString("[Interface]\n")
	b.WriteString("Name = " + p.Name + "\n")
	b.WriteString("Username = " + p.Username + "\n")
	if includeSecrets && p.Password != "" {
		b.WriteString("Password = " + p.Password + "\n")
	}
	if len(p.DNS) > 0 {
		b.WriteString("DNS = " + strings.Join(p.DNS, ", ") + "\n")
	}
	b.WriteString("\n[Peer]\n")
	b.WriteString("Endpoint = " + p.ServerAddress + "\n")
	if includeSecrets && p.PreSharedKey != "" {
		b.WriteString("PreSharedKey = " + p.PreSharedKey + "\n")
	}
	b.WriteString("AuthMethod = " + p.AuthMethod + "\n")
	b.WriteString("EncryptionLevel = " + p.EncryptionLevel + "\n")
	b.WriteString("AllowedIPs = " + strings.Join(p.AllowedIPs, ", ") + "\n")
	b.WriteString(fmt.Sprintf("DisableClassBasedRoute = %t\n", p.DisableClassRoute))
	b.WriteString(fmt.Sprintf("AutoReconnect = %t\n", p.AutoReconnect))
	b.WriteString(fmt.Sprintf("RouteMetric = %d\n", p.RouteMetric))
	if p.Notes != "" {
		b.WriteString("Notes = " + strings.ReplaceAll(p.Notes, "\n", " ") + "\n")
	}
	return b.String()
}

// ImportConf parses a WireGuard-style .conf file into a Profile.
func ImportConf(content string, fallbackName string) (Profile, []string, error) {
	p := Profile{
		Name:              fallbackName,
		AuthMethod:        "MSChapv2",
		EncryptionLevel:   "Optional",
		DisableClassRoute: true,
		AutoReconnect:     true,
		RouteMetric:       1,
	}

	var allowedRaw []string
	var dnsRaw []string

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])

		switch key {
		case "name":
			p.Name = val
		case "username", "user":
			p.Username = val
		case "password", "pass":
			p.Password = val
		case "dns":
			dnsRaw = append(dnsRaw, val)
		case "endpoint", "server", "serveraddress", "host":
			p.ServerAddress = val
		case "presharedkey", "psk", "secret":
			p.PreSharedKey = val
		case "authmethod", "auth":
			switch strings.ToLower(val) {
			case "mschapv2", "ms-chap-v2", "mschap2":
				p.AuthMethod = "MSChapv2"
			case "chap":
				p.AuthMethod = "Chap"
			case "pap":
				p.AuthMethod = "Pap"
			default:
				p.AuthMethod = val
			}
		case "encryptionlevel", "encryption":
			p.EncryptionLevel = val
		case "allowedips", "allowedip", "routes":
			allowedRaw = append(allowedRaw, val)
		case "disableclassbasedroute", "disableclassroute":
			if b, err := strconv.ParseBool(val); err == nil {
				p.DisableClassRoute = b
			}
		case "autoreconnect", "reconnect":
			if b, err := strconv.ParseBool(val); err == nil {
				p.AutoReconnect = b
			}
		case "routemetric", "metric":
			if n, err := strconv.Atoi(val); err == nil {
				p.RouteMetric = n
			}
		case "notes", "note":
			p.Notes = val
		}
	}

	if len(allowedRaw) > 0 {
		p.AllowedIPs = []string{strings.Join(allowedRaw, ",")}
	}
	if len(dnsRaw) > 0 {
		p.DNS = []string{strings.Join(dnsRaw, ",")}
	}

	warnings, err := p.ValidateAndNormalize()
	if err != nil {
		return Profile{}, nil, err
	}
	return p, warnings, nil
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
