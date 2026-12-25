//go:build windows

package winui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runRegPath             = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupApprovedRegPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	autoStartValueName     = "L2TPGuard"
	autoStartFlag          = "--autostart"
)

// AutoStartStatus reports the current HKCU Windows startup registration state.
type AutoStartStatus struct {
	Enabled          bool   `json:"enabled"`
	ExePath          string `json:"exePath"`
	RegisteredCmd    string `json:"registeredCmd"`
	PathMatches      bool   `json:"pathMatches"`
	DisabledBySystem bool   `json:"disabledBySystem"`
}

// FormatAutoStartCommand formats the Windows Run registry command line for exePath.
func FormatAutoStartCommand(exePath string) string {
	return fmt.Sprintf(`"%s" %s`, filepath.Clean(exePath), autoStartFlag)
}

// ParseAutoStartExePath extracts the executable path from a Windows Run command line.
func ParseAutoStartExePath(cmd string) string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		rest := s[1:]
		if idx := strings.Index(rest, `"`); idx >= 0 {
			return filepath.Clean(rest[:idx])
		}
		return filepath.Clean(rest)
	}
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		return filepath.Clean(s[:idx])
	}
	return filepath.Clean(s)
}

// IsAutoStartLaunch returns true if process arguments indicate a Windows startup launch.
func IsAutoStartLaunch(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(strings.TrimSpace(a))
		if low == autoStartFlag || low == "--minimized" {
			return true
		}
	}
	return false
}

// isTempGoBuildPath returns true for ephemeral binaries produced by `go run` or temp builds.
func isTempGoBuildPath(exePath string) bool {
	clean := strings.ToLower(filepath.Clean(exePath))
	if strings.Contains(clean, "go-build") {
		return true
	}
	tempDir := os.TempDir()
	if tempDir != "" {
		cleanTemp := strings.ToLower(filepath.Clean(tempDir))
		if !strings.HasSuffix(cleanTemp, string(filepath.Separator)) {
			cleanTemp += string(filepath.Separator)
		}
		if strings.HasPrefix(clean, cleanTemp) {
			return true
		}
	}
	return false
}

// GetAutoStartStatus inspects HKCU Run and StartupApproved registry keys.
func GetAutoStartStatus() AutoStartStatus {
	exePath, err := os.Executable()
	if err == nil {
		exePath = filepath.Clean(exePath)
	}

	st := AutoStartStatus{
		ExePath: exePath,
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.QUERY_VALUE)
	if err == nil {
		cmd, _, err := k.GetStringValue(autoStartValueName)
		k.Close()
		if err == nil && strings.TrimSpace(cmd) != "" {
			st.Enabled = true
			st.RegisteredCmd = cmd
			parsed := ParseAutoStartExePath(cmd)
			if exePath != "" && parsed != "" {
				st.PathMatches = strings.EqualFold(parsed, exePath)
			}
		}
	}

	ak, err := registry.OpenKey(registry.CURRENT_USER, startupApprovedRegPath, registry.QUERY_VALUE)
	if err == nil {
		val, _, err := ak.GetBinaryValue(autoStartValueName)
		ak.Close()
		if err == nil && len(val) > 0 && val[0] != 0x02 && val[0] != 0x06 {
			st.DisabledBySystem = true
		}
	}

	return st
}

// SetAutoStartEnabled registers or removes L2TPGuard under HKCU\...\Run (no admin rights needed).
func SetAutoStartEnabled(enabled bool) (AutoStartStatus, error) {
	if enabled {
		exePath, err := os.Executable()
		if err != nil {
			return GetAutoStartStatus(), fmt.Errorf("실행 파일 경로를 확인할 수 없습니다: %w", err)
		}
		exePath = filepath.Clean(exePath)

		k, _, err := registry.CreateKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
		if err != nil {
			return GetAutoStartStatus(), fmt.Errorf("시작 프로그램 레지스트리 열기 실패: %w", err)
		}
		err = k.SetStringValue(autoStartValueName, FormatAutoStartCommand(exePath))
		k.Close()
		if err != nil {
			return GetAutoStartStatus(), fmt.Errorf("시작 프로그램 등록 실패: %w", err)
		}

		// Clear any prior Task Manager disabled override so startup actually runs.
		if ak, err := registry.OpenKey(registry.CURRENT_USER, startupApprovedRegPath, registry.SET_VALUE); err == nil {
			_ = ak.DeleteValue(autoStartValueName)
			ak.Close()
		}
	} else {
		k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
		if err == nil {
			delErr := k.DeleteValue(autoStartValueName)
			k.Close()
			if delErr != nil && delErr != registry.ErrNotExist {
				return GetAutoStartStatus(), fmt.Errorf("시작 프로그램 해제 실패: %w", delErr)
			}
		} else if err != registry.ErrNotExist {
			return GetAutoStartStatus(), fmt.Errorf("시작 프로그램 레지스트리 열기 실패: %w", err)
		}
	}

	return GetAutoStartStatus(), nil
}

// SyncAutoStartPathIfEnabled updates the registered Run path if the executable was moved,
// skipping ephemeral `go run` temporary build binaries.
func SyncAutoStartPathIfEnabled() AutoStartStatus {
	st := GetAutoStartStatus()
	if st.Enabled && !st.PathMatches && st.ExePath != "" && !isTempGoBuildPath(st.ExePath) {
		if updated, err := SetAutoStartEnabled(true); err == nil {
			return updated
		}
	}
	return st
}
