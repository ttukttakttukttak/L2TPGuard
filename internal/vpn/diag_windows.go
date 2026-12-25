//go:build windows

package vpn

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
)

// ServiceStatus describes a Windows system service needed by L2TP/IPsec.
type ServiceStatus struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	State       string `json:"state"`
	Running     bool   `json:"running"`
	Error       string `json:"error,omitempty"`
}

// Diagnostics holds Windows L2TP/IPsec environment readiness information.
type Diagnostics struct {
	IsAdmin         bool            `json:"isAdmin"`
	NattValue       int             `json:"nattValue"` // -1 = not set, 0 = disabled, 1 = server NAT, 2 = server & client NAT
	NattOK          bool            `json:"nattOk"`
	NattDescription string          `json:"nattDescription"`
	Services        []ServiceStatus `json:"services"`
}

const (
	policyAgentRegPath = `SYSTEM\CurrentControlSet\Services\PolicyAgent`
	nattRegValueName   = `AssumeUDPEncapsulationContextOnSendRule`
)

// GetDiagnostics inspects Windows L2TP/IPsec NAT-T registry and required system services.
func GetDiagnostics() Diagnostics {
	d := Diagnostics{
		IsAdmin:   isCurrentProcessElevated(),
		NattValue: -1,
	}

	// Read AssumeUDPEncapsulationContextOnSendRule
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, policyAgentRegPath, registry.QUERY_VALUE)
	if err == nil {
		val, _, err := k.GetIntegerValue(nattRegValueName)
		k.Close()
		if err == nil {
			d.NattValue = int(val)
		}
	}

	switch d.NattValue {
	case 2:
		d.NattOK = true
		d.NattDescription = "활성화됨 (값 = 2: 서버 및 클라이언트 모두 NAT 환경 지원)"
	case 1:
		d.NattOK = false
		d.NattDescription = "부분 활성화 (값 = 1: 서버 NAT만 지원, 공유기/사설망 PC는 값 = 2 권장)"
	case 0:
		d.NattOK = false
		d.NattDescription = "비활성화됨 (값 = 0: NAT 뒤 L2TP 서버 연결 시 오류 809/789 발생 가능)"
	default:
		d.NattOK = false
		d.NattDescription = "미설정 (기본값 = 0: NAT 환경 L2TP 연결을 위해 값 = 2 설정 권장)"
	}

	targets := []struct {
		name  string
		label string
	}{
		{"IKEEXT", "IKE 및 AuthIP IPsec 키 지정 모듈 (IKEEXT)"},
		{"PolicyAgent", "IPsec 정책 에이전트 (PolicyAgent)"},
		{"RasMan", "원격 액세스 연결 관리자 (RasMan)"},
	}

	// Open Service Control Manager with read-only SC_MANAGER_CONNECT so non-admin users can query status.
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		for _, t := range targets {
			d.Services = append(d.Services, ServiceStatus{
				Name:        t.name,
				DisplayName: t.label,
				State:       "확인 불가",
				Error:       err.Error(),
			})
		}
		return d
	}
	defer windows.CloseServiceHandle(scm)

	for _, t := range targets {
		st := ServiceStatus{
			Name:        t.name,
			DisplayName: t.label,
		}
		namePtr, err := syscall.UTF16PtrFromString(t.name)
		if err != nil {
			st.State = "조회 실패"
			st.Error = err.Error()
			d.Services = append(d.Services, st)
			continue
		}
		hSvc, err := windows.OpenService(scm, namePtr, windows.SERVICE_QUERY_STATUS)
		if err != nil {
			st.State = "조회 실패"
			st.Error = err.Error()
		} else {
			var status windows.SERVICE_STATUS
			err := windows.QueryServiceStatus(hSvc, &status)
			_ = windows.CloseServiceHandle(hSvc)
			if err != nil {
				st.State = "조회 실패"
				st.Error = err.Error()
			} else {
				curState := svc.State(status.CurrentState)
				st.Running = curState == svc.Running
				st.State = svcStateLabel(curState)
			}
		}
		d.Services = append(d.Services, st)
	}

	return d
}

// ApplyNATTFixElevated launches an elevated PowerShell command (triggering UAC) to set
// AssumeUDPEncapsulationContextOnSendRule = 2 and start/enable IKEEXT, PolicyAgent, RasMan.
func ApplyNATTFixElevated() error {
	psScript := `
$ErrorActionPreference = 'Stop'
$path = 'HKLM:\SYSTEM\CurrentControlSet\Services\PolicyAgent'
New-ItemProperty -Path $path -Name 'AssumeUDPEncapsulationContextOnSendRule' -Value 2 -PropertyType DWORD -Force | Out-Null
foreach ($svc in @('IKEEXT','PolicyAgent','RasMan')) {
    Set-Service -Name $svc -StartupType Automatic -ErrorAction SilentlyContinue
    Start-Service -Name $svc -ErrorAction SilentlyContinue
}
`
	encoded := encodePowerShellUTF16LE(psScript)
	args := fmt.Sprintf("-NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand %s", encoded)

	if err := shellExecuteElevated("powershell.exe", args); err != nil {
		return fmt.Errorf("관리자 권한 실행이 취소되었거나 실패했습니다: %w", err)
	}
	return nil
}

func shellExecuteElevated(exe, args string) error {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	procShellExecuteExW := shell32.NewProc("ShellExecuteExW")

	type shellExecuteInfoW struct {
		cbSize         uint32
		fMask          uint32
		hwnd           uintptr
		lpVerb         *uint16
		lpFile         *uint16
		lpParameters   *uint16
		lpDirectory    *uint16
		nShow          int32
		hInstApp       uintptr
		lpIDList       uintptr
		lpClass        *uint16
		hkeyClass      uintptr
		dwHotKey       uint32
		hIconOrMonitor uintptr
		hProcess       windows.Handle
	}

	verbPtr, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	argPtr, err := syscall.UTF16PtrFromString(args)
	if err != nil {
		return err
	}

	const seeMaskNoCloseProcess = 0x00000040
	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: argPtr,
		nShow:        0, // SW_HIDE
	}

	r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		return callErr
	}
	if sei.hProcess != 0 {
		defer windows.CloseHandle(sei.hProcess)
		_, _ = windows.WaitForSingleObject(sei.hProcess, 30_000)
		var exitCode uint32
		if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err == nil && exitCode != 0 {
			return fmt.Errorf("관리자 스크립트 종료 코드: %d", exitCode)
		}
	}
	return nil
}

func isCurrentProcessElevated() bool {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	return token.IsElevated()
}

func svcStateLabel(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "중지됨"
	case svc.StartPending:
		return "시작 중"
	case svc.StopPending:
		return "중지 중"
	case svc.Running:
		return "실행 중"
	case svc.ContinuePending:
		return "계속 중"
	case svc.PausePending:
		return "일시 중지 중"
	case svc.Paused:
		return "일시 중지됨"
	default:
		return fmt.Sprintf("알 수 없음 (%d)", state)
	}
}
