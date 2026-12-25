//go:build windows

package winui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapi               = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")

	shcore                   = syscall.NewLazyDLL("shcore.dll")
	procSetProcessDpiAwareEx = shcore.NewProc("SetProcessDpiAwareness")

	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW = comdlg32.NewProc("GetSaveFileNameW")

	user32                          = syscall.NewLazyDLL("user32.dll")
	procSetProcessDpiAwarenessCtx   = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware          = user32.NewProc("SetProcessDPIAware")
	procGetDpiForSystem             = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow             = user32.NewProc("GetDpiForWindow")
	procSetWindowLongPtrW           = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW             = user32.NewProc("CallWindowProcW")
	procSetWindowPos                = user32.NewProc("SetWindowPos")
	procFindWindowW                 = user32.NewProc("FindWindowW")
	procRegisterClassExW            = user32.NewProc("RegisterClassExW")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procPostQuitMessage             = user32.NewProc("PostQuitMessage")
	procShowWindow                  = user32.NewProc("ShowWindow")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procIsWindowVisible             = user32.NewProc("IsWindowVisible")
	procIsIconic                    = user32.NewProc("IsIconic")
	procCreatePopupMenu             = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                 = user32.NewProc("AppendMenuW")
	procTrackPopupMenu              = user32.NewProc("TrackPopupMenu")
	procDestroyMenu                 = user32.NewProc("DestroyMenu")
	procGetCursorPos                = user32.NewProc("GetCursorPos")
	procCreateIconIndirect          = user32.NewProc("CreateIconIndirect")
	procDestroyIcon                 = user32.NewProc("DestroyIcon")
	procLoadImageW                  = user32.NewProc("LoadImageW")
	procSendMessageW                = user32.NewProc("SendMessageW")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procRegisterSuspendResume       = user32.NewProc("RegisterSuspendResumeNotification")
	procUnregisterSuspendResume     = user32.NewProc("UnregisterSuspendResumeNotification")

	gdi32                = syscall.NewLazyDLL("gdi32.dll")
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap     = gdi32.NewProc("CreateBitmap")
	procDeleteObject     = gdi32.NewProc("DeleteObject")

	shell32              = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")

	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	dwmwaUseImmersiveDarkMode = 20

	trayWindowClassName = "L2TPGuardTrayWindowClass"
	singleInstanceMutex = "Local\\L2TPGuard_SingleInstance_Mutex"

	wmClose        = 0x0010
	wmDestroy      = 0x0002
	wmSetIcon      = 0x0080
	wmCommand          = 0x0111
	wmLButtonUp        = 0x0202
	wmLButtonDbl       = 0x0203
	wmRButtonUp        = 0x0205
	wmPowerBroadcast   = 0x0218
	wmDpiChanged       = 0x02E0
	wmUser             = 0x0400

	pbtApmSuspend         = 0x0004
	pbtApmResumeSuspend   = 0x0007
	pbtApmResumeAutomatic = 0x0012
	deviceNotifyWndHandle = 0x00000000
	wmTrayCallback = wmUser + 101
	wmTrayUpdate   = wmUser + 102
	wmTrayShowMain = wmUser + 103
	wmTrayBalloon  = wmUser + 104

	iconSmall = 0
	iconBig   = 1
	imageIcon = 1
	lrShared  = 0x00008000

	swHide    = 0
	swShow    = 5
	swRestore = 9

	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	smCxScreen = 0
	smCyScreen = 1

	nimAdd     = 0x00000000
	nimModify  = 0x00000001
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010
	niifInfo   = 0x00000001

	mfString       = 0x00000000
	mfSeparator    = 0x00000800
	mfGrayed       = 0x00000001
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	menuIDShow       = 1001
	menuIDHide       = 1002
	menuIDDisconnect = 1003
	menuIDQuit       = 1004
)

// EnablePerMonitorDPIV2 must be called at the very start of main() before any window
// or WebView2 is created so 4K/HiDPI displays render natively without blurry bitmap scaling.
func EnablePerMonitorDPIV2() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	dpiContextPerMonitorV2 := ^uintptr(3)
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		r1, _, _ := procSetProcessDpiAwarenessCtx.Call(dpiContextPerMonitorV2)
		if r1 != 0 {
			return
		}
	}
	// Fallback: Windows 8.1+ PROCESS_PER_MONITOR_DPI_AWARE (2)
	if procSetProcessDpiAwareEx.Find() == nil {
		r1, _, _ := procSetProcessDpiAwareEx.Call(2)
		if r1 == 0 {
			return
		}
	}
	// Fallback: legacy Vista+ DPI awareness
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

// GetSystemDPI returns the primary monitor DPI (96 = 100%, 144 = 150%, 192 = 200%).
func GetSystemDPI() uint {
	if procGetDpiForSystem.Find() == nil {
		r1, _, _ := procGetDpiForSystem.Call()
		if r1 >= 96 && r1 <= 576 {
			return uint(r1)
		}
	}
	return 96
}

// GetWindowDPI returns the current DPI for a given window handle.
func GetWindowDPI(hwnd uintptr) uint {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		r1, _, _ := procGetDpiForWindow.Call(hwnd)
		if r1 >= 96 && r1 <= 576 {
			return uint(r1)
		}
	}
	return GetSystemDPI()
}

// ScaleForDPI scales a logical 96-DPI pixel size to physical pixels for the given DPI,
// clamped to fit comfortably inside the current screen.
func ScaleForDPI(logicalW, logicalH uint) (uint, uint) {
	dpi := GetSystemDPI()
	w := (logicalW * dpi) / 96
	h := (logicalH * dpi) / 96

	screenW, _, _ := procGetSystemMetrics.Call(smCxScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if screenW > 200 && w > uint(screenW)-80 {
		w = uint(screenW) - 80
	}
	if screenH > 200 && h > uint(screenH)-100 {
		h = uint(screenH) - 100
	}
	return w, h
}

// AcquireSingleInstance ensures only one instance of L2TPGuard runs per user session.
// If another instance is already running, it signals that instance to show its main window
// and returns (0, false).
func AcquireSingleInstance() (windows.Handle, bool) {
	namePtr, err := syscall.UTF16PtrFromString(singleInstanceMutex)
	if err != nil {
		return 0, true
	}
	h, err := windows.CreateMutex(nil, false, namePtr)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		// Wake up existing running instance via its tray window
		clsPtr, _ := syscall.UTF16PtrFromString(trayWindowClassName)
		existingHwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(clsPtr)), 0)
		if existingHwnd != 0 {
			_, _, _ = procPostMessageW.Call(existingHwnd, wmTrayShowMain, 0, 0)
		}
		return 0, false
	}
	return h, true
}

// EnableDarkTitleBar enables Windows 10/11 immersive dark mode on the native window titlebar.
func EnableDarkTitleBar(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	val := int32(1)
	_, _, _ = procDwmSetWindowAttr.Call(
		hwnd,
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&val)),
		unsafe.Sizeof(val),
	)
}

// SetWindowIcon applies the embedded resource icon (ID 1) at crisp DPI-aware sizes,
// falling back to the programmatic shield icon when running without embedded resources (e.g. go run).
func SetWindowIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	dpi := GetWindowDPI(hwnd)
	bigSize := int((32 * dpi) / 96)
	smallSize := int((16 * dpi) / 96)
	if bigSize < 32 {
		bigSize = 32
	}
	if smallSize < 16 {
		smallSize = 16
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	var bigIcon, smallIcon uintptr
	if hInst != 0 {
		bigIcon, _, _ = procLoadImageW.Call(hInst, 1, imageIcon, uintptr(bigSize), uintptr(bigSize), lrShared)
		smallIcon, _, _ = procLoadImageW.Call(hInst, 1, imageIcon, uintptr(smallSize), uintptr(smallSize), lrShared)
	}
	if bigIcon == 0 {
		bigIcon = createShieldIcon(bigSize, false)
	}
	if smallIcon == 0 {
		smallIcon = createShieldIcon(smallSize, false)
	}
	if bigIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, bigIcon)
	}
	if smallIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, smallIcon)
	}
}

// ShowAndFocusWindow restores and focuses a Win32 window.
func ShowAndFocusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

// HideWindow hides a Win32 window into the system tray.
func HideWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swHide)
}

// IsWindowVisible returns whether the Win32 window is currently visible.
func IsWindowVisible(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r1, _, _ := procIsWindowVisible.Call(hwnd)
	return r1 != 0
}

// --- Main Window Subclassing (Hide to Tray on Close + Per-Monitor DPI Resize) ---

type winRect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

var (
	mainWndMu        sync.Mutex
	mainOrigWndProc  uintptr
	mainOnHideToTray func()
	allowMainClose   atomic.Bool
)

// InstallMainWindowHook subclasses the WebView2 main window so clicking the X (Close) button
// minimizes the window to the system tray instead of exiting, and handles WM_DPICHANGED cleanly.
func InstallMainWindowHook(hwnd uintptr, onHideToTray func()) {
	if hwnd == 0 {
		return
	}
	mainWndMu.Lock()
	mainOnHideToTray = onHideToTray
	mainWndMu.Unlock()

	// GWLP_WNDPROC = -4
	gwlpWndProc := ^uintptr(3)
	cb := syscall.NewCallback(mainWindowSubclassProc)
	orig, _, _ := procSetWindowLongPtrW.Call(hwnd, gwlpWndProc, cb)

	mainWndMu.Lock()
	mainOrigWndProc = orig
	mainWndMu.Unlock()
}

// AllowWindowClose marks the application as intentionally exiting so WM_CLOSE proceeds normally.
func AllowWindowClose() {
	allowMainClose.Store(true)
}

func mainWindowSubclassProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case wmClose:
		if !allowMainClose.Load() {
			HideWindow(hwnd)
			mainWndMu.Lock()
			cb := mainOnHideToTray
			mainWndMu.Unlock()
			if cb != nil {
				go cb()
			}
			return 0
		}
	case wmDpiChanged:
		if lParam != 0 {
			rc := (*winRect)(unsafe.Pointer(lParam))
			_, _, _ = procSetWindowPos.Call(
				hwnd,
				0,
				uintptr(rc.left),
				uintptr(rc.top),
				uintptr(rc.right-rc.left),
				uintptr(rc.bottom-rc.top),
				swpNoZOrder|swpNoActivate,
			)
			return 0
		}
	}

	mainWndMu.Lock()
	orig := mainOrigWndProc
	mainWndMu.Unlock()
	if orig != 0 {
		r1, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wParam, lParam)
		return r1
	}
	r1, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r1
}

// --- Native File Open / Save Dialogs ---

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

const (
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnOverwritePrompt = 0x00000002
	ofnNoChangeDir     = 0x00000008
)

// OpenConfFileDialog opens a native Windows Open File dialog for .conf files.
func OpenConfFileDialog(hwnd uintptr) (string, error) {
	buf := make([]uint16, 4096)
	filter := utf16DoubleNull("L2TPGuard 설정 파일 (*.conf)", "*.conf", "모든 파일 (*.*)", "*.*")
	title, _ := syscall.UTF16PtrFromString("터널 설정 파일 가져오기")
	defExt, _ := syscall.UTF16PtrFromString("conf")

	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:   hwnd,
		lpstrFilter: &filter[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  title,
		lpstrDefExt: defExt,
		flags:       ofnPathMustExist | ofnFileMustExist | ofnNoChangeDir,
	}

	r1, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r1 == 0 {
		return "", nil // User cancelled
	}
	return syscall.UTF16ToString(buf), nil
}

// SaveConfFileDialog opens a native Windows Save File dialog for .conf files.
func SaveConfFileDialog(hwnd uintptr, defaultName string) (string, error) {
	buf := make([]uint16, 4096)
	clean := sanitizeFilename(defaultName)
	if !strings.HasSuffix(strings.ToLower(clean), ".conf") {
		clean += ".conf"
	}
	encoded := utf16.Encode([]rune(clean))
	copy(buf, encoded)

	filter := utf16DoubleNull("L2TPGuard 설정 파일 (*.conf)", "*.conf", "모든 파일 (*.*)", "*.*")
	title, _ := syscall.UTF16PtrFromString("터널 설정 내보내기")
	defExt, _ := syscall.UTF16PtrFromString("conf")

	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:   hwnd,
		lpstrFilter: &filter[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  title,
		lpstrDefExt: defExt,
		flags:       ofnOverwritePrompt | ofnNoChangeDir,
	}

	r1, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r1 == 0 {
		return "", nil // User cancelled
	}
	return filepath.Clean(syscall.UTF16ToString(buf)), nil
}

func utf16DoubleNull(pairs ...string) []uint16 {
	var out []uint16
	for _, s := range pairs {
		out = append(out, utf16.Encode([]rune(s))...)
		out = append(out, 0)
	}
	out = append(out, 0)
	return out
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_",
		"?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
	)
	out := strings.TrimSpace(replacer.Replace(name))
	if out == "" {
		return "tunnel"
	}
	return out
}

// --- Native Windows System Tray Icon ---

// TrayCallbacks wires tray menu and system power events back to the application.
type TrayCallbacks struct {
	OnShowWindow    func()
	OnHideWindow    func()
	OnToggleWindow  func()
	OnDisconnect    func()
	OnQuit          func()
	OnSystemSuspend func()
	OnSystemResume  func()
	IsWindowShown   func() bool
}

// Tray manages a native Windows notification area (system tray) icon.
type Tray struct {
	mu           sync.Mutex
	hwnd         uintptr
	iconIdle     uintptr
	iconActive   uintptr
	connected    bool
	statusText   string
	balloonTitle string
	balloonMsg   string
	callbacks    TrayCallbacks
	readyCh      chan struct{}
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

type winPoint struct {
	x int32
	y int32
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

var (
	globalTrayMu sync.RWMutex
	globalTray   *Tray
)

// StartTray starts the system tray icon on its own message-loop OS thread.
func StartTray(cb TrayCallbacks) *Tray {
	t := &Tray{
		statusText: "L2TPGuard — 비활성화",
		callbacks:  cb,
		readyCh:    make(chan struct{}),
	}
	globalTrayMu.Lock()
	globalTray = t
	globalTrayMu.Unlock()

	go t.runLoop()
	<-t.readyCh
	return t
}

// UpdateStatus updates the tray icon color and tooltip text.
func (t *Tray) UpdateStatus(connected bool, tooltip string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.connected = connected
	t.statusText = tooltip
	hwnd := t.hwnd
	t.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmTrayUpdate, 0, 0)
	}
}

// ShowNotification displays a Windows tray notification balloon.
func (t *Tray) ShowNotification(title, message string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.balloonTitle = title
	t.balloonMsg = message
	hwnd := t.hwnd
	t.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmTrayBalloon, 0, 0)
	}
}

// Close removes the tray icon and exits its message loop.
func (t *Tray) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}
}

func (t *Tray) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(trayWindowClassName)

	wndProc := syscall.NewCallback(trayWndProc)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProc,
		hInstance:     hInst,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)

	iconSize := int((16 * GetSystemDPI()) / 96)
	if iconSize < 16 {
		iconSize = 16
	}
	t.iconIdle = createShieldIcon(iconSize, false)
	t.iconActive = createShieldIcon(iconSize, true)

	t.mu.Lock()
	t.hwnd = hwnd
	t.mu.Unlock()

	var powerNotifyHandle uintptr
	if hwnd != 0 {
		t.applyNotifyIcon(nimAdd, false)
		if procRegisterSuspendResume.Find() == nil {
			powerNotifyHandle, _, _ = procRegisterSuspendResume.Call(hwnd, deviceNotifyWndHandle)
		}
	}
	close(t.readyCh)

	if hwnd == 0 {
		return
	}

	var msg winMsg
	for {
		r1, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r1) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	if powerNotifyHandle != 0 && procUnregisterSuspendResume.Find() == nil {
		_, _, _ = procUnregisterSuspendResume.Call(powerNotifyHandle)
	}
	t.applyNotifyIcon(nimDelete, false)
	if t.iconIdle != 0 {
		_, _, _ = procDestroyIcon.Call(t.iconIdle)
	}
	if t.iconActive != 0 {
		_, _, _ = procDestroyIcon.Call(t.iconActive)
	}
}

func (t *Tray) applyNotifyIcon(action uint32, withBalloon bool) {
	t.mu.Lock()
	hwnd := t.hwnd
	connected := t.connected
	tip := t.statusText
	bTitle := t.balloonTitle
	bMsg := t.balloonMsg
	t.mu.Unlock()

	if hwnd == 0 {
		return
	}
	icon := t.iconIdle
	if connected && t.iconActive != 0 {
		icon = t.iconActive
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = icon
	copyUTF16(nid.szTip[:], tip)

	if withBalloon && bMsg != "" {
		nid.uFlags |= nifInfo
		nid.dwInfoFlags = niifInfo
		copyUTF16(nid.szInfoTitle[:], bTitle)
		copyUTF16(nid.szInfo[:], bMsg)
	}

	_, _, _ = procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
}

func copyUTF16(dst []uint16, s string) {
	encoded := utf16.Encode([]rune(s))
	if len(encoded) > len(dst)-1 {
		encoded = encoded[:len(dst)-1]
	}
	copy(dst, encoded)
}

func (t *Tray) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	t.mu.Lock()
	connected := t.connected
	statusText := t.statusText
	t.mu.Unlock()

	shown := true
	if t.callbacks.IsWindowShown != nil {
		shown = t.callbacks.IsWindowShown()
	}

	appendMenuText(hMenu, mfString|mfGrayed, 0, statusText)
	appendMenuText(hMenu, mfSeparator, 0, "")
	if shown {
		appendMenuText(hMenu, mfString, menuIDHide, "트레이로 숨기기")
	} else {
		appendMenuText(hMenu, mfString, menuIDShow, "L2TPGuard 창 열기")
	}
	if connected {
		appendMenuText(hMenu, mfString, menuIDDisconnect, "VPN 연결 해제")
	}
	appendMenuText(hMenu, mfSeparator, 0, "")
	appendMenuText(hMenu, mfString, menuIDQuit, "완전 종료")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)
	_, _, _ = procTrackPopupMenu.Call(hMenu, tpmRightButton|tpmBottomAlign, uintptr(pt.x), uintptr(pt.y), 0, t.hwnd, 0)
	_, _, _ = procPostMessageW.Call(t.hwnd, 0, 0, 0)
}

func appendMenuText(hMenu uintptr, flags uint32, id uintptr, text string) {
	var ptr *uint16
	if text != "" {
		ptr, _ = syscall.UTF16PtrFromString(text)
	}
	_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(ptr)))
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	globalTrayMu.RLock()
	t := globalTray
	globalTrayMu.RUnlock()

	switch msg {
	case wmPowerBroadcast:
		if t != nil {
			switch uint32(wParam) {
			case pbtApmSuspend:
				if t.callbacks.OnSystemSuspend != nil {
					go t.callbacks.OnSystemSuspend()
				}
			case pbtApmResumeAutomatic, pbtApmResumeSuspend:
				if t.callbacks.OnSystemResume != nil {
					go t.callbacks.OnSystemResume()
				}
			}
		}
		return 1 // TRUE
	case wmTrayCallback:
		if t != nil {
			switch uint32(lParam) {
			case wmLButtonDbl, wmLButtonUp:
				if t.callbacks.OnShowWindow != nil {
					go t.callbacks.OnShowWindow()
				}
			case wmRButtonUp:
				t.showContextMenu()
			}
		}
		return 0
	case wmTrayUpdate:
		if t != nil {
			t.applyNotifyIcon(nimModify, false)
		}
		return 0
	case wmTrayBalloon:
		if t != nil {
			t.applyNotifyIcon(nimModify, true)
		}
		return 0
	case wmTrayShowMain:
		if t != nil && t.callbacks.OnShowWindow != nil {
			go t.callbacks.OnShowWindow()
		}
		return 0
	case wmCommand:
		if t != nil {
			cmdID := uint32(wParam & 0xFFFF)
			switch cmdID {
			case menuIDShow:
				if t.callbacks.OnShowWindow != nil {
					go t.callbacks.OnShowWindow()
				}
			case menuIDHide:
				if t.callbacks.OnHideWindow != nil {
					go t.callbacks.OnHideWindow()
				}
			case menuIDDisconnect:
				if t.callbacks.OnDisconnect != nil {
					go t.callbacks.OnDisconnect()
				}
			case menuIDQuit:
				if t.callbacks.OnQuit != nil {
					go t.callbacks.OnQuit()
				}
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r1, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r1
}

// --- Programmatic Crisp ARGB Shield HICON Generator ---

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

// createShieldIcon renders a sharp shield icon directly in memory at the requested DPI size.
func createShieldIcon(size int, active bool) uintptr {
	hdr := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       int32(size),
		biHeight:      -int32(size), // top-down DIB
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0, // BI_RGB
	}

	var bits unsafe.Pointer
	hColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&hdr)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0, 0,
	)
	if hColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hColor)

	pixels := unsafe.Slice((*byte)(bits), size*size*4)

	var bgR, bgG, bgB byte = 59, 130, 246
	var acR, acG, acB byte = 147, 197, 253
	if active {
		bgR, bgG, bgB = 16, 185, 129
		acR, acG, acB = 167, 243, 208
	}

	const ss = 4 // 4x4 supersampling for crisp anti-aliased HiDPI tray icons
	inv := 1.0 / float64(size*ss)
	samples := float64(ss * ss)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < ss; sy++ {
				ny := (float64(y*ss+sy) + 0.5) * inv
				for sx := 0; sx < ss; sx++ {
					nx := (float64(x*ss+sx)+0.5)*inv*2.0 - 1.0
					ax := nx
					if ax < 0 {
						ax = -ax
					}

					var halfW float64
					inShield := false
					if ny >= 0.08 && ny <= 0.92 {
						if ny < 0.22 {
							halfW = 0.78 - (0.22-ny)*1.2
						} else if ny < 0.56 {
							halfW = 0.78
						} else {
							t := (ny - 0.56) / (0.92 - 0.56)
							halfW = 0.78 * (1.0 - t*t)
						}
						if ax <= halfW {
							inShield = true
						}
					}

					if !inShield {
						continue
					}

					r, g, b := float64(bgR), float64(bgG), float64(bgB)
					if ax < halfW-0.16 && ny > 0.24 && ny < 0.76 {
						r *= 0.35
						g *= 0.35
						b *= 0.45

						dx := nx
						dy := (ny - 0.50) * 2.0
						if dx*dx+dy*dy < 0.14 {
							r, g, b = float64(acR), float64(acG), float64(acB)
						}
					}

					rSum += r
					gSum += g
					bSum += b
					aSum += 1.0
				}
			}

			idx := (y*size + x) * 4
			if aSum <= 0 {
				pixels[idx+0] = 0
				pixels[idx+1] = 0
				pixels[idx+2] = 0
				pixels[idx+3] = 0
				continue
			}

			alpha := aSum / samples
			// Premultiplied BGRA for crisp Windows layered icon rendering
			pixels[idx+0] = byte((bSum / aSum) * alpha)
			pixels[idx+1] = byte((gSum / aSum) * alpha)
			pixels[idx+2] = byte((rSum / aSum) * alpha)
			pixels[idx+3] = byte(alpha * 255.0)
		}
	}

	maskBytes := make([]byte, ((size+31)/32)*4*size)
	hMask, _, _ := procCreateBitmap.Call(
		uintptr(size), uintptr(size), 1, 1,
		uintptr(unsafe.Pointer(&maskBytes[0])),
	)
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	ii := iconInfo{
		fIcon:    1,
		hbmMask:  hMask,
		hbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}

// FormatErrorMsg formats unexpected errors safely.
func FormatErrorMsg(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%v", err)
}
