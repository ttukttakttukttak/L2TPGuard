//go:build windows

package winui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFormatAndParseAutoStartCommand(t *testing.T) {
	exeWithSpaces := `C:\Program Files\L2TP Guard\L2TPGuard.exe`
	cmd := FormatAutoStartCommand(exeWithSpaces)
	wantCmd := `"C:\Program Files\L2TP Guard\L2TPGuard.exe" --autostart`
	if cmd != wantCmd {
		t.Fatalf("FormatAutoStartCommand = %q, want %q", cmd, wantCmd)
	}
	parsed := ParseAutoStartExePath(cmd)
	if parsed != filepath.Clean(exeWithSpaces) {
		t.Fatalf("ParseAutoStartExePath(quoted) = %q, want %q", parsed, exeWithSpaces)
	}

	unquoted := `D:\Tools\L2TPGuard.exe --autostart`
	if got := ParseAutoStartExePath(unquoted); got != `D:\Tools\L2TPGuard.exe` {
		t.Fatalf("ParseAutoStartExePath(unquoted) = %q", got)
	}

	if got := ParseAutoStartExePath(`"C:\NoFlag\L2TPGuard.exe"`); got != `C:\NoFlag\L2TPGuard.exe` {
		t.Fatalf("ParseAutoStartExePath(no flag) = %q", got)
	}

	if got := ParseAutoStartExePath("   "); got != "" {
		t.Fatalf("ParseAutoStartExePath(empty) = %q, want empty", got)
	}
}

func TestIsAutoStartLaunch(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{}, false},
		{[]string{"--debug"}, false},
		{[]string{"--autostart"}, true},
		{[]string{"--AUTOSTART"}, true},
		{[]string{"--foo", "--minimized"}, true},
	}
	for _, tc := range cases {
		if got := IsAutoStartLaunch(tc.args); got != tc.want {
			t.Fatalf("IsAutoStartLaunch(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestIsTempGoBuildPath(t *testing.T) {
	tmpExe := filepath.Join(os.TempDir(), "go-build12345", "b001", "exe", "l2tpguard.exe")
	if !isTempGoBuildPath(tmpExe) {
		t.Fatalf("expected temp go-build path to be detected: %s", tmpExe)
	}
	plainTmp := filepath.Join(os.TempDir(), "L2TPGuard.exe")
	if !isTempGoBuildPath(plainTmp) {
		t.Fatalf("expected temp dir path to be detected: %s", plainTmp)
	}
	realExe := `C:\Users\Alice\Apps\L2TPGuard.exe`
	if isTempGoBuildPath(realExe) {
		t.Fatalf("expected real path not to be flagged as temp: %s", realExe)
	}
}
