//go:build windows

package vpn

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"l2tp-vpn/internal/config"
)

// SyncWindowsVPNProfile creates or updates the native Windows per-user L2TP VPN profile,
// configures SplitTunneling & exact AllowedIPs routes via Add-VpnConnectionRoute,
// and patches rasphone.pbk for DisableClassBasedDefaultRoute & custom DNS.
func SyncWindowsVPNProfile(p config.Profile) error {
	fullTunnel := p.IsFullTunnel()
	splitFlag := "$true"
	if fullTunnel {
		splitFlag = "$false"
	}

	var script strings.Builder
	script.WriteString("$ErrorActionPreference = 'Stop'\n")
	script.WriteString("$ProgressPreference = 'SilentlyContinue'\n")
	script.WriteString(fmt.Sprintf("$name = %s\n", psQuote(p.RasName)))
	script.WriteString(fmt.Sprintf("$server = %s\n", psQuote(p.ServerAddress)))
	script.WriteString(fmt.Sprintf("$psk = %s\n", psQuote(p.PreSharedKey)))
	script.WriteString(fmt.Sprintf("$auth = %s\n", psQuote(p.AuthMethod)))
	script.WriteString(fmt.Sprintf("$enc = %s\n", psQuote(p.EncryptionLevel)))
	script.WriteString(fmt.Sprintf("$split = %s\n", splitFlag))

	// Recreate cleanly so stale routes/settings never linger
	script.WriteString(`
$existing = Get-VpnConnection -Name $name -ErrorAction SilentlyContinue
if ($existing) {
    Remove-VpnConnection -Name $name -Force -PassThru | Out-Null
}
$params = @{
    Name                 = $name
    ServerAddress        = $server
    TunnelType           = 'L2tp'
    AuthenticationMethod = $auth
    EncryptionLevel      = $enc
    SplitTunneling        = $split
    RememberCredential    = $false
    IdleDisconnectSeconds = 0
    Force                 = $true
}
if ($psk -ne '') {
    $params['L2tpPsk'] = $psk
}
Add-VpnConnection @params | Out-Null
`)

	// When split tunneling, attach every AllowedIPs CIDR to the Windows VPN profile.
	// RasMan (LocalSystem) automatically injects these routes on connect and removes them on disconnect!
	if !fullTunnel {
		metric := p.RouteMetric
		if metric <= 0 {
			metric = 1
		}
		for _, prefix := range p.AllowedIPs {
			script.WriteString(fmt.Sprintf(
				"Add-VpnConnectionRoute -ConnectionName $name -DestinationPrefix %s -RouteMetric %d -PassThru | Out-Null\n",
				psQuote(prefix), metric,
			))
		}
	}

	if out, err := runHiddenPowerShell(script.String()); err != nil {
		return fmt.Errorf("Windows VPN 프로필 동기화 실패: %w (%s)", err, strings.TrimSpace(out))
	}

	// Patch rasphone.pbk to enforce DisableClassBasedDefaultRoute & optional DNS
	if err := patchRasphonePbk(p); err != nil {
		return fmt.Errorf("rasphone.pbk 설정 적용 실패: %w", err)
	}
	return nil
}

// DeleteWindowsVPNProfile removes the Windows per-user VPN entry if present.
func DeleteWindowsVPNProfile(rasName string) error {
	if strings.TrimSpace(rasName) == "" {
		return nil
	}
	script := fmt.Sprintf(`
$existing = Get-VpnConnection -Name %s -ErrorAction SilentlyContinue
if ($existing) {
    Remove-VpnConnection -Name %s -Force -ErrorAction SilentlyContinue
}
`, psQuote(rasName), psQuote(rasName))
	_, err := runHiddenPowerShell(script)
	return err
}

func rasphonePbkPath() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		appData = dir
	}
	return filepath.Join(appData, "Microsoft", "Network", "Connections", "Pbk", "rasphone.pbk"), nil
}

// patchRasphonePbk updates specific INI keys inside the [p.RasName] section of rasphone.pbk.
func patchRasphonePbk(p config.Profile) error {
	pbkPath, err := rasphonePbkPath()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(pbkPath)
	if err != nil {
		return err
	}

	fullTunnel := p.IsFullTunnel()
	updates := map[string]string{
		"IpPrioritizeRemote":   boolTo01(fullTunnel),
		"Ipv6PrioritizeRemote": boolTo01(fullTunnel),
		"IdleDisconnectSeconds": "0",
		// DisableClassBasedDefaultRoute prevents Windows from auto-adding a classful route
		// (like 10.0.0.0/8) based on the assigned VPN IP when split tunneling!
		"DisableClassBasedDefaultRoute": boolTo01(!fullTunnel && p.DisableClassRoute),
	}

	if len(p.DNS) > 0 {
		updates["IpNameAssign"] = "2"
		updates["IpDnsAddress"] = p.DNS[0]
		if len(p.DNS) > 1 {
			updates["IpDns2Address"] = p.DNS[1]
		} else {
			updates["IpDns2Address"] = "0.0.0.0"
		}
	} else {
		updates["IpNameAssign"] = "1"
		updates["IpDnsAddress"] = "0.0.0.0"
		updates["IpDns2Address"] = "0.0.0.0"
	}

	updatedText, found := patchIniSection(string(raw), p.RasName, updates)
	if !found {
		return fmt.Errorf("rasphone.pbk에서 [%s] 섹션을 찾을 수 없습니다", p.RasName)
	}

	tmp := pbkPath + ".l2tpguard.tmp"
	if err := os.WriteFile(tmp, []byte(updatedText), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, pbkPath)
}

func patchIniSection(content, sectionName string, updates map[string]string) (string, bool) {
	// Preserve CRLF formatting used by Windows rasphone.pbk
	lineSep := "\r\n"
	if !strings.Contains(content, "\r\n") {
		lineSep = "\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	targetHeader := "[" + sectionName + "]"
	inTarget := false
	found := false
	applied := make(map[string]bool)
	out := make([]string, 0, len(lines)+len(updates))

	flushMissing := func() {
		// Keep trailing empty lines after newly inserted keys
		var trailing []string
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			trailing = append(trailing, out[len(out)-1])
			out = out[:len(out)-1]
		}
		for k, v := range updates {
			if !applied[k] {
				out = append(out, k+"="+v)
				applied[k] = true
			}
		}
		for i := len(trailing) - 1; i >= 0; i-- {
			out = append(out, trailing[i])
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if inTarget {
				flushMissing()
				inTarget = false
			}
			if strings.EqualFold(trimmed, targetHeader) {
				inTarget = true
				found = true
			}
			out = append(out, line)
			continue
		}

		if inTarget {
			if eq := strings.Index(line, "="); eq > 0 {
				key := strings.TrimSpace(line[:eq])
				for uk, uv := range updates {
					if strings.EqualFold(key, uk) {
						line = uk + "=" + uv
						applied[uk] = true
						break
					}
				}
			}
		}
		out = append(out, line)
	}

	if inTarget {
		flushMissing()
	}

	return strings.Join(out, lineSep), found
}

func boolTo01(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func runHiddenPowerShell(script string) (string, error) {
	encoded := encodePowerShellUTF16LE(script)
	cmd := exec.Command("powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	combined := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	if err != nil {
		return combined, err
	}
	return combined, nil
}

func encodePowerShellUTF16LE(s string) string {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
