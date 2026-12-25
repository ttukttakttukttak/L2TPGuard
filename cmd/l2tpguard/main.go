//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"l2tp-vpn/internal/cidr"
	"l2tp-vpn/internal/config"
	"l2tp-vpn/internal/ui"
	"l2tp-vpn/internal/vpn"
	"l2tp-vpn/internal/winui"
)

type initialState struct {
	Profiles    []config.Profile      `json:"profiles"`
	Status      vpn.LiveStatus        `json:"status"`
	Logs        []vpn.LogEntry        `json:"logs"`
	Diagnostics vpn.Diagnostics       `json:"diagnostics"`
	Settings    config.AppSettings    `json:"settings"`
	AutoStart   winui.AutoStartStatus `json:"autoStart"`
}

type appSettingsPayload struct {
	Settings  config.AppSettings    `json:"settings"`
	AutoStart winui.AutoStartStatus `json:"autoStart"`
}

type saveResult struct {
	Saved    config.Profile   `json:"saved"`
	Warnings []string         `json:"warnings"`
	Profiles []config.Profile `json:"profiles"`
}

type importResult struct {
	Imported *config.Profile  `json:"imported,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
	Profiles []config.Profile `json:"profiles"`
}

func main() {
	// Must be called BEFORE creating any Win32 window or WebView2 so 4K/HiDPI monitors render razor-sharp.
	winui.EnablePerMonitorDPIV2()

	// Ensure single instance: if already running in the tray, restore that window and exit.
	mutexHandle, ok := winui.AcquireSingleInstance()
	if !ok {
		return
	}
	if mutexHandle != 0 {
		defer windows.CloseHandle(mutexHandle)
	}

	cfgDir, err := config.DefaultConfigDir()
	if err != nil {
		showFatalError("설정 경로를 확인할 수 없습니다: " + err.Error())
		return
	}

	isAutoStart := winui.IsAutoStartLaunch(os.Args[1:])

	store, err := config.NewStore(filepath.Join(cfgDir, "profiles.json"))
	if err != nil {
		showFatalError("프로필 저장소 초기화 실패: " + err.Error())
		return
	}

	settingsStore, err := config.NewSettingsStore(filepath.Join(cfgDir, "settings.json"))
	if err != nil {
		showFatalError("앱 설정 저장소 초기화 실패: " + err.Error())
		return
	}

	autoStartStatus := winui.SyncAutoStartPathIfEnabled()
	if settingsStore.Get().LaunchAtStartup != autoStartStatus.Enabled {
		_, _ = settingsStore.Update(func(s *config.AppSettings) {
			s.LaunchAtStartup = autoStartStatus.Enabled
		})
	}

	mgr := vpn.NewManager(store)
	defer mgr.Close()

	wvDataDir := filepath.Join(cfgDir, "webview2")
	_ = os.MkdirAll(wvDataDir, 0o700)

	initW, initH := winui.ScaleForDPI(1100, 740)
	minW, minH := winui.ScaleForDPI(840, 560)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  wvDataDir,
		WindowOptions: webview2.WindowOptions{
			Title:  "L2TPGuard — Windows Split-Tunnel L2TP VPN",
			Width:  initW,
			Height: initH,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		showFatalError("WebView2 런타임을 초기화할 수 없습니다. Microsoft Edge WebView2 런타임이 설치되어 있는지 확인해주세요.")
		return
	}
	defer func() {
		winui.AllowWindowClose()
		w.Destroy()
	}()

	hwnd := uintptr(w.Window())
	winui.EnableDarkTitleBar(hwnd)
	winui.SetWindowIcon(hwnd)
	w.SetSize(int(minW), int(minH), webview2.HintMin)

	if isAutoStart && settingsStore.Get().StartMinimized {
		winui.HideWindow(hwnd)
	}

	// Start native Windows System Tray icon
	var tray *winui.Tray
	var hideNoticeOnce sync.Once

	tray = winui.StartTray(winui.TrayCallbacks{
		OnShowWindow: func() {
			w.Dispatch(func() {
				winui.ShowAndFocusWindow(hwnd)
			})
		},
		OnHideWindow: func() {
			w.Dispatch(func() {
				winui.HideWindow(hwnd)
			})
		},
		OnToggleWindow: func() {
			w.Dispatch(func() {
				if winui.IsWindowVisible(hwnd) {
					winui.HideWindow(hwnd)
				} else {
					winui.ShowAndFocusWindow(hwnd)
				}
			})
		},
		IsWindowShown: func() bool {
			return winui.IsWindowVisible(hwnd)
		},
		OnDisconnect: func() {
			_ = mgr.Disconnect()
		},
		OnSystemSuspend: func() {
			mgr.OnSystemSuspend()
		},
		OnSystemResume: func() {
			mgr.OnSystemResume()
		},
		OnQuit: func() {
			winui.AllowWindowClose()
			w.Dispatch(func() {
				w.Destroy()
				w.Terminate()
			})
		},
	})
	defer tray.Close()

	// Intercept X (WM_CLOSE) to hide into system tray instead of quitting, and handle WM_DPICHANGED
	winui.InstallMainWindowHook(hwnd, func() {
		hideNoticeOnce.Do(func() {
			tray.ShowNotification(
				"L2TPGuard 백그라운드 실행 중",
				"트레이에서 계속 실행 중입니다. 트레이 아이콘을 클릭하면 창을 다시 열 수 있습니다.",
			)
		})
	})

	// Wire live backend events -> WebView2 UI & System Tray
	pushStatus := func(st vpn.LiveStatus) {
		if st.State == vpn.StateConnected {
			mode := "분할 터널"
			if st.IsFullTunnel {
				mode = "전체 터널"
			}
			tray.UpdateStatus(true, fmt.Sprintf("L2TPGuard — %s 연결됨 (%s · %s)", st.ActiveName, st.ClientIP, mode))
		} else if st.State == vpn.StateConnecting {
			tray.UpdateStatus(false, fmt.Sprintf("L2TPGuard — %s 연결 중...", st.ActiveName))
		} else if st.State == vpn.StateReconnecting {
			tray.UpdateStatus(false, fmt.Sprintf("L2TPGuard — %s 자동 재연결 대기 중...", st.ActiveName))
		} else {
			tray.UpdateStatus(false, "L2TPGuard — 비활성화")
		}

		b, err := json.Marshal(st)
		if err != nil {
			return
		}
		js := fmt.Sprintf("if (window.__onStatusUpdate) window.__onStatusUpdate(%s);", string(b))
		w.Dispatch(func() {
			w.Eval(js)
		})
	}

	pushLog := func(entry vpn.LogEntry) {
		b, err := json.Marshal(entry)
		if err != nil {
			return
		}
		js := fmt.Sprintf("if (window.__onLogEntry) window.__onLogEntry(%s);", string(b))
		w.Dispatch(func() {
			w.Eval(js)
		})
	}

	mgr.SetCallbacks(pushStatus, pushLog)
	mgr.SetPersistActiveCallback(func(profileID string) {
		_ = settingsStore.SetLastActiveProfileID(profileID)
	})

	// Bind RPC endpoints exposed to UI
	mustBind(w, "apiGetInitialState", func() initialState {
		st := mgr.Status()
		if st.State == vpn.StateConnected {
			tray.UpdateStatus(true, fmt.Sprintf("L2TPGuard — %s 연결됨 (%s)", st.ActiveName, st.ClientIP))
		}
		return initialState{
			Profiles:    store.List(),
			Status:      st,
			Logs:        mgr.Logs(),
			Diagnostics: vpn.GetDiagnostics(),
			Settings:    settingsStore.Get(),
			AutoStart:   winui.GetAutoStartStatus(),
		}
	})

	mustBind(w, "apiGetAppSettings", func() appSettingsPayload {
		return appSettingsPayload{
			Settings:  settingsStore.Get(),
			AutoStart: winui.GetAutoStartStatus(),
		}
	})

	mustBind(w, "apiSaveAppSettings", func(req config.AppSettings) (appSettingsPayload, error) {
		status, err := winui.SetAutoStartEnabled(req.LaunchAtStartup)
		if err != nil {
			return appSettingsPayload{
				Settings:  settingsStore.Get(),
				AutoStart: status,
			}, err
		}
		updated, err := settingsStore.Update(func(s *config.AppSettings) {
			s.LaunchAtStartup = status.Enabled
			s.StartMinimized = req.StartMinimized
			s.AutoConnectOnStartup = req.AutoConnectOnStartup
			s.AutoConnectProfileID = req.AutoConnectProfileID
		})
		if err != nil {
			return appSettingsPayload{
				Settings:  settingsStore.Get(),
				AutoStart: status,
			}, err
		}
		return appSettingsPayload{
			Settings:  updated,
			AutoStart: status,
		}, nil
	})

	mustBind(w, "apiPreviewAllowedIPs", func(raw string) (*cidr.ParseResult, error) {
		return cidr.ParseAllowedIPs(raw)
	})

	mustBind(w, "apiSaveProfile", func(p config.Profile) (saveResult, error) {
		saved, warnings, err := store.Upsert(p)
		if err != nil {
			return saveResult{}, err
		}
		mgr.InvalidateSync(saved.ID)
		return saveResult{
			Saved:    saved,
			Warnings: warnings,
			Profiles: store.List(),
		}, nil
	})

	mustBind(w, "apiRenderConfPreview", func(p config.Profile) string {
		if len(p.AllowedIPs) > 0 {
			if parsed, err := cidr.ParseAllowedIPs(strings.Join(p.AllowedIPs, ",")); err == nil {
				p.AllowedIPs = parsed.Canonical
			}
		}
		if len(p.DNS) > 0 {
			if parsedDNS, err := cidr.ParseDNSList(strings.Join(p.DNS, ",")); err == nil {
				p.DNS = parsedDNS
			}
		}
		return config.ExportConf(p, true)
	})

	mustBind(w, "apiParseConfPreview", func(raw string) (config.Profile, error) {
		p, _, err := config.ImportConf(raw, "새 터널")
		return p, err
	})

	mustBind(w, "apiSaveProfileFromConf", func(existingID, raw string) (saveResult, error) {
		p, _, err := config.ImportConf(raw, "가져온 터널")
		if err != nil {
			return saveResult{}, err
		}
		if existingID != "" {
			p.ID = existingID
		}
		saved, warnings, err := store.Upsert(p)
		if err != nil {
			return saveResult{}, err
		}
		mgr.InvalidateSync(saved.ID)
		return saveResult{
			Saved:    saved,
			Warnings: warnings,
			Profiles: store.List(),
		}, nil
	})

	mustBind(w, "apiDeleteProfile", func(id string) ([]config.Profile, error) {
		removed, err := store.Delete(id)
		if err != nil {
			return nil, err
		}
		_ = settingsStore.ClearProfileReferences(id)
		go vpn.DeleteWindowsVPNProfile(removed.RasName)
		return store.List(), nil
	})

	mustBind(w, "apiConnect", func(id string) error {
		return mgr.Connect(id)
	})

	mustBind(w, "apiDisconnect", func() error {
		return mgr.Disconnect()
	})

	mustBind(w, "apiClearLogs", func() {
		mgr.ClearLogs()
	})

	mustBind(w, "apiGetDiagnostics", func() vpn.Diagnostics {
		return vpn.GetDiagnostics()
	})

	mustBind(w, "apiApplyNattFix", func() (vpn.Diagnostics, error) {
		if err := vpn.ApplyNATTFixElevated(); err != nil {
			return vpn.GetDiagnostics(), err
		}
		return vpn.GetDiagnostics(), nil
	})

	mustBind(w, "apiImportConfFile", func() (importResult, error) {
		filePath, err := winui.OpenConfFileDialog(hwnd)
		if err != nil {
			return importResult{}, err
		}
		if filePath == "" {
			return importResult{Profiles: store.List()}, nil
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			return importResult{}, fmt.Errorf("파일 읽기 실패: %w", err)
		}
		fallback := strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
		parsed, _, err := config.ImportConf(string(data), fallback)
		if err != nil {
			return importResult{}, err
		}
		saved, warnings, err := store.Upsert(parsed)
		if err != nil {
			return importResult{}, err
		}
		return importResult{
			Imported: &saved,
			Warnings: warnings,
			Profiles: store.List(),
		}, nil
	})

	mustBind(w, "apiExportConfFile", func(id string, includeSecrets bool) (string, error) {
		p, ok := store.Get(id)
		if !ok {
			return "", fmt.Errorf("프로필을 찾을 수 없습니다")
		}
		outPath, err := winui.SaveConfFileDialog(hwnd, p.Name)
		if err != nil {
			return "", err
		}
		if outPath == "" {
			return "", nil
		}
		content := config.ExportConf(p, includeSecrets)
		if err := os.WriteFile(outPath, []byte(content), 0o600); err != nil {
			return "", fmt.Errorf("파일 저장 실패: %w", err)
		}
		return outPath, nil
	})

	w.SetHtml(ui.IndexHTML)

	if isAutoStart {
		if targetID := settingsStore.ResolveStartupProfileID(store.List()); targetID != "" && mgr.Status().State == vpn.StateDisconnected {
			_ = mgr.ConnectOnStartup(targetID)
		}
	}

	w.Run()
}

func mustBind(w webview2.WebView, name string, fn interface{}) {
	if err := w.Bind(name, fn); err != nil {
		showFatalError(fmt.Sprintf("RPC 바인딩 실패 (%s): %v", name, err))
	}
}

func showFatalError(msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	msgBox := user32.NewProc("MessageBoxW")
	titlePtr, _ := syscall.UTF16PtrFromString("L2TPGuard 오류")
	textPtr, _ := syscall.UTF16PtrFromString(msg)
	_, _, _ = msgBox.Call(
		0,
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		0x00000010, // MB_ICONERROR
	)
}
