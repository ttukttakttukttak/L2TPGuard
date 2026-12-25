//go:build windows

package vpn

import (
	"fmt"
	"sync"
	"time"

	"l2tp-vpn/internal/config"
)

// TunnelState represents the high-level UI state of a VPN connection.
type TunnelState string

const (
	StateDisconnected  TunnelState = "disconnected"
	StateConnecting    TunnelState = "connecting"
	StateConnected     TunnelState = "connected"
	StateReconnecting  TunnelState = "reconnecting"
	StateDisconnecting TunnelState = "disconnecting"
)

// LogEntry represents a timestamped application/VPN log line.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"` // info | ok | warn | error
	Message string `json:"message"`
}

// LiveStatus represents the live snapshot of the VPN engine pushed to the UI.
type LiveStatus struct {
	State            TunnelState   `json:"state"`
	StateDetail      string        `json:"stateDetail"`
	ActiveID         string        `json:"activeId"`
	ActiveName       string        `json:"activeName"`
	ServerAddress    string        `json:"serverAddress"`
	ClientIP         string        `json:"clientIP"`
	ServerIP         string        `json:"serverIP"`
	IsFullTunnel     bool          `json:"isFullTunnel"`
	AutoReconnect    bool          `json:"autoReconnect"`
	ReconnectAttempt int           `json:"reconnectAttempt"`
	AllowedIPs       []string      `json:"allowedIPs"`
	DurationSec      uint64        `json:"durationSec"`
	BytesSent        uint64        `json:"bytesSent"`
	BytesReceived    uint64        `json:"bytesReceived"`
	TxBytesPerSec    uint64        `json:"txBytesPerSec"`
	RxBytesPerSec    uint64        `json:"rxBytesPerSec"`
	ActiveRoutes     []ActiveRoute `json:"activeRoutes"`
	LastError        string        `json:"lastError,omitempty"`
	LastErrorHint    string        `json:"lastErrorHint,omitempty"`
}

// Manager orchestrates L2TP profiles, Windows RAS dialing, sleep/wake auto-reconnect,
// live metrics, and kernel route inspection.
type Manager struct {
	store *config.Store

	mu               sync.Mutex
	state            TunnelState
	stateDetail      string
	activeID         string
	activeRasName    string
	activeHandle     uintptr
	activeLUID       uint64
	desiredID        string            // Non-empty while user wants this tunnel kept connected
	wasConnected     bool              // True once the current desired session successfully connected
	isStartupConnect bool              // True while waiting/dialing for post-reboot startup auto-connect
	suspended        bool              // True while Windows is entering sleep/standby
	lastResumeAt     time.Time         // Debounce duplicate PBT_APMRESUME* broadcasts
	reconnectAttempt int               // Consecutive reconnect attempts
	nextRetryAt      time.Time         // Next scheduled reconnect time
	syncedVersion    map[string]string // profileID -> UpdatedAt already synced to Windows RAS
	lastError        string
	lastErrorHint    string
	lastBytesSent    uint64
	lastBytesRecv    uint64
	lastSampleTime   time.Time
	txBps            uint64
	rxBps            uint64
	clientIP         string
	serverIP         string
	activeRoutes     []ActiveRoute
	lastRouteCheck   time.Time

	logs            []LogEntry
	onUpdate        func(LiveStatus)
	onLog           func(LogEntry)
	onPersistActive func(profileID string)

	stopCh chan struct{}
}

// NewManager creates a VPN Manager backed by the given profile store.
func NewManager(store *config.Store) *Manager {
	m := &Manager{
		store:         store,
		state:         StateDisconnected,
		stateDetail:   "비활성화",
		syncedVersion: make(map[string]string),
		logs:          make([]LogEntry, 0, 128),
		stopCh:        make(chan struct{}),
	}
	m.adoptExistingConnection()
	go m.pollLoop()
	return m
}

// SetCallbacks registers UI event listeners for live status and log pushes.
func (m *Manager) SetCallbacks(onUpdate func(LiveStatus), onLog func(LogEntry)) {
	m.mu.Lock()
	m.onUpdate = onUpdate
	m.onLog = onLog
	m.mu.Unlock()
}

// SetPersistActiveCallback registers a callback invoked with the connected profile ID
// when a tunnel connects (or "" on manual disconnect) so startup auto-connect can restore it.
// If a tunnel is already connected (e.g. adopted on launch), the callback is invoked immediately.
func (m *Manager) SetPersistActiveCallback(fn func(profileID string)) {
	m.mu.Lock()
	m.onPersistActive = fn
	var activeID string
	if m.state == StateConnected && m.activeID != "" {
		activeID = m.activeID
	}
	m.mu.Unlock()

	if fn != nil && activeID != "" {
		go fn(activeID)
	}
}

// InvalidateSync forces the next connect of profileID to re-sync Windows VPN settings/routes.
func (m *Manager) InvalidateSync(profileID string) {
	m.mu.Lock()
	delete(m.syncedVersion, profileID)
	m.mu.Unlock()
}

// Close stops background polling (leaves any active VPN tunnel up unless explicitly disconnected).
func (m *Manager) Close() {
	select {
	case <-m.stopCh:
	default:
		close(m.stopCh)
	}
}

// Logs returns a copy of buffered log entries.
func (m *Manager) Logs() []LogEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]LogEntry, len(m.logs))
	copy(out, m.logs)
	return out
}

// ClearLogs empties the in-memory log buffer.
func (m *Manager) ClearLogs() {
	m.mu.Lock()
	m.logs = m.logs[:0]
	m.mu.Unlock()
}

func (m *Manager) addLog(level, msg string) {
	entry := LogEntry{
		Time:    time.Now().Format("15:04:05"),
		Level:   level,
		Message: msg,
	}
	m.mu.Lock()
	if len(m.logs) >= 250 {
		m.logs = m.logs[len(m.logs)-200:]
	}
	m.logs = append(m.logs, entry)
	cb := m.onLog
	m.mu.Unlock()

	if cb != nil {
		cb(entry)
	}
}

func (m *Manager) emitUpdate() {
	snap := m.Status()
	m.mu.Lock()
	cb := m.onUpdate
	m.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

// adoptExistingConnection reconnects UI tracking if an L2TPGuard tunnel is already up in Windows.
func (m *Manager) adoptExistingConnection() {
	conns, err := RasEnumConnections()
	if err != nil {
		return
	}
	profiles := m.store.List()
	for _, c := range conns {
		for _, p := range profiles {
			if c.EntryName == p.RasName {
				m.mu.Lock()
				m.state = StateConnected
				m.stateDetail = "연결됨 (기존 세션 복원)"
				m.activeID = p.ID
				m.activeRasName = p.RasName
				m.activeHandle = c.Handle
				m.activeLUID = c.LUID
				m.desiredID = p.ID
				m.wasConnected = true
				m.syncedVersion[p.ID] = p.UpdatedAt
				m.mu.Unlock()
				m.addLog("ok", fmt.Sprintf("이미 연결된 터널 '%s' 상태를 복원했습니다.", p.Name))
				m.refreshConnectedTelemetryLocked(true)
				return
			}
		}
	}
}

// OnSystemSuspend is called when Windows enters Sleep / Modern Standby (PBT_APMSUSPEND).
func (m *Manager) OnSystemSuspend() {
	m.mu.Lock()
	m.suspended = true
	desired := m.desiredID
	wasConn := m.wasConnected
	m.mu.Unlock()

	if desired != "" && wasConn {
		if p, ok := m.store.Get(desired); ok && p.AutoReconnect {
			m.addLog("info", fmt.Sprintf("절전 모드 진입 감지 — 복귀 시 '%s' 터널을 자동으로 재연결합니다.", p.Name))
		}
	}
}

// OnSystemResume is called when Windows wakes from Sleep / Modern Standby (PBT_APMRESUME*).
func (m *Manager) OnSystemResume() {
	m.mu.Lock()
	now := time.Now()
	if now.Sub(m.lastResumeAt) < 2*time.Second {
		m.suspended = false
		m.mu.Unlock()
		return
	}
	m.lastResumeAt = now
	m.suspended = false
	desired := m.desiredID
	wasConn := m.wasConnected
	m.mu.Unlock()

	if desired == "" || !wasConn {
		return
	}
	p, ok := m.store.Get(desired)
	if !ok || !p.AutoReconnect {
		return
	}

	m.addLog("info", fmt.Sprintf("절전 모드 복귀 감지 — '%s' 연결 상태 확인 및 자동 복구를 시작합니다.", p.Name))

	// Give Windows network stack a brief moment to settle, then verify or immediately re-dial
	go func() {
		time.Sleep(1500 * time.Millisecond)

		m.mu.Lock()
		if m.desiredID != p.ID || m.suspended {
			m.mu.Unlock()
			return
		}

		// Check if the RAS session actually survived sleep
		if isRasEntryConnected(p.RasName) {
			m.mu.Unlock()
			m.refreshConnectedTelemetry(true)
			m.emitUpdate()
			return
		}

		// Session dropped during sleep -> schedule immediate reconnect once local network is up
		if m.state != StateConnecting && m.state != StateDisconnecting {
			m.state = StateReconnecting
			m.stateDetail = "절전 복귀 — 네트워크 확인 후 재연결 중..."
			m.activeID = p.ID
			m.activeRasName = p.RasName
			m.activeHandle = 0
			m.activeLUID = 0
			m.clientIP = ""
			m.serverIP = ""
			m.activeRoutes = nil
			m.reconnectAttempt = 0
			m.nextRetryAt = time.Now()
		}
		m.mu.Unlock()
		m.emitUpdate()
	}()
}

// Connect provisions the Windows L2TP profile + AllowedIPs split routes and dials asynchronously.
func (m *Manager) Connect(profileID string) error {
	p, ok := m.store.Get(profileID)
	if !ok {
		return fmt.Errorf("프로필을 찾을 수 없습니다")
	}

	m.mu.Lock()
	if m.state == StateConnecting || m.state == StateConnected || m.state == StateReconnecting || m.state == StateDisconnecting {
		activeName := m.activeRasName
		if ap, ok := m.store.Get(m.activeID); ok {
			activeName = ap.Name
		}
		m.mu.Unlock()
		return fmt.Errorf("이미 '%s' 터널이 활성/진행 중입니다. 먼저 연결을 해제해주세요", activeName)
	}
	m.desiredID = p.ID
	m.wasConnected = false
	m.reconnectAttempt = 0
	m.lastError = ""
	m.lastErrorHint = ""
	m.mu.Unlock()

	m.startDial(p, true, false)
	return nil
}

// ConnectOnStartup schedules an automatic tunnel connection after Windows startup,
// waiting until a local default gateway is available before dialing.
func (m *Manager) ConnectOnStartup(profileID string) error {
	p, ok := m.store.Get(profileID)
	if !ok {
		return fmt.Errorf("프로필을 찾을 수 없습니다")
	}

	m.mu.Lock()
	if m.state != StateDisconnected {
		m.mu.Unlock()
		return nil
	}
	m.desiredID = p.ID
	m.wasConnected = true
	m.isStartupConnect = true
	m.reconnectAttempt = 0
	m.state = StateReconnecting
	m.stateDetail = "Windows 시작 — 네트워크 준비 대기 중..."
	m.activeID = p.ID
	m.activeRasName = p.RasName
	m.lastError = ""
	m.lastErrorHint = ""
	m.nextRetryAt = time.Now().Add(2 * time.Second)
	m.mu.Unlock()

	m.addLog("info", fmt.Sprintf("Windows 자동 시작 — 네트워크가 준비되면 '%s' 터널에 자동 연결합니다.", p.Name))
	m.emitUpdate()
	return nil
}

func (m *Manager) startDial(p config.Profile, forceSync bool, isReconnect bool) {
	m.mu.Lock()
	// Abort if user disconnected/cancelled in the meantime
	if m.desiredID != p.ID {
		m.mu.Unlock()
		return
	}
	needSync := forceSync || m.syncedVersion[p.ID] != p.UpdatedAt

	m.state = StateConnecting
	if isReconnect {
		m.reconnectAttempt++
		m.stateDetail = fmt.Sprintf("자동 재연결 시도 중... (#%d)", m.reconnectAttempt)
	} else if needSync {
		m.stateDetail = "Windows L2TP 프로필 및 라우팅 동기화 중..."
	} else {
		m.stateDetail = "L2TP/IPsec 서버로 다이얼링 중..."
	}
	m.activeID = p.ID
	m.activeRasName = p.RasName
	m.activeHandle = 0
	m.activeLUID = 0
	m.clientIP = ""
	m.serverIP = ""
	m.activeRoutes = nil
	m.lastBytesSent = 0
	m.lastBytesRecv = 0
	m.txBps = 0
	m.rxBps = 0
	m.lastSampleTime = time.Time{}
	attemptNum := m.reconnectAttempt
	m.mu.Unlock()

	if isReconnect {
		m.addLog("info", fmt.Sprintf("'%s' 자동 재연결 시도 #%d 시작...", p.Name, attemptNum))
	} else {
		modeDesc := fmt.Sprintf("분할 터널 (%d개 대역: %v)", len(p.AllowedIPs), p.AllowedIPs)
		if p.IsFullTunnel() {
			modeDesc = "전체 터널 (0.0.0.0/0)"
		}
		m.addLog("info", fmt.Sprintf("'%s' (%s) 연결 준비 중 — %s", p.Name, p.ServerAddress, modeDesc))
	}
	m.emitUpdate()

	go func() {
		if needSync {
			if err := SyncWindowsVPNProfile(p); err != nil {
				m.failConnect(p, 0, err.Error(), "Windows VPN 프로필 생성 중 오류가 발생했습니다. PowerShell 또는 RasMan 서비스 상태를 확인해주세요.")
				return
			}
			m.mu.Lock()
			m.syncedVersion[p.ID] = p.UpdatedAt
			if m.state != StateConnecting || m.activeID != p.ID || m.desiredID != p.ID {
				m.mu.Unlock()
				return
			}
			m.stateDetail = "L2TP/IPsec 서버로 다이얼링 중..."
			m.mu.Unlock()
			m.addLog("info", fmt.Sprintf("Windows VPN 프로필 동기화 완료 (%s). 다이얼링 시작...", p.RasName))
			m.emitUpdate()
		}

		// Clean up any stale hanging RAS handle for this entry before dialing
		if conns, err := RasEnumConnections(); err == nil {
			for _, c := range conns {
				if c.EntryName == p.RasName {
					_ = RasHangUp(c.Handle)
				}
			}
		}

		m.mu.Lock()
		if m.state != StateConnecting || m.activeID != p.ID || m.desiredID != p.ID {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()

		handle, err := RasDialAsync(p.RasName, p.Username, p.Password, func(cbHandle uintptr, rascs uint32, dwError uint32) {
			m.handleDialEvent(p, cbHandle, rascs, dwError)
		})
		if err != nil {
			// If entry disappeared from Windows phonebook, force re-sync on next retry
			m.mu.Lock()
			delete(m.syncedVersion, p.ID)
			m.mu.Unlock()
			m.failConnect(p, 0, err.Error(), "")
			return
		}

		m.mu.Lock()
		if m.state == StateConnecting && m.activeID == p.ID && m.desiredID == p.ID {
			m.activeHandle = handle
		} else if m.state != StateConnected {
			go RasHangUp(handle)
		}
		m.mu.Unlock()
	}()
}

func (m *Manager) handleDialEvent(p config.Profile, handle uintptr, rascs uint32, dwError uint32) {
	if dwError != 0 {
		if handle != 0 {
			go RasHangUp(handle)
		}
		if dwError == 623 { // Entry not found -> force re-sync
			m.mu.Lock()
			delete(m.syncedVersion, p.ID)
			m.mu.Unlock()
		}
		info := ExplainRasError(dwError, RasGetErrorString(dwError))
		m.failConnect(p, dwError, info.Summary, info.Hint)
		return
	}

	label := RasStateLabel(rascs)

	if rascs == rasStateConnected {
		m.mu.Lock()
		if m.state != StateConnecting || m.activeID != p.ID || m.desiredID != p.ID {
			m.mu.Unlock()
			return
		}
		wasReconnect := m.reconnectAttempt > 0
		m.state = StateConnected
		m.stateDetail = "연결됨"
		m.wasConnected = true
		m.isStartupConnect = false
		m.reconnectAttempt = 0
		m.lastError = ""
		m.lastErrorHint = ""
		if handle != 0 {
			m.activeHandle = handle
		}
		persistCb := m.onPersistActive
		m.mu.Unlock()

		if persistCb != nil {
			go persistCb(p.ID)
		}

		go func() {
			time.Sleep(350 * time.Millisecond)
			m.refreshConnectedTelemetry(true)
			m.mu.Lock()
			ip := m.clientIP
			rc := len(m.activeRoutes)
			m.mu.Unlock()
			if wasReconnect {
				m.addLog("ok", fmt.Sprintf("'%s' 자동 재연결 완료! 할당 IP: %s (적용된 커널 라우트 %d개)", p.Name, ip, rc))
			} else {
				m.addLog("ok", fmt.Sprintf("'%s' 연결 완료! 할당 IP: %s (적용된 커널 라우트 %d개)", p.Name, ip, rc))
			}
			m.emitUpdate()
		}()
		m.emitUpdate()
		return
	}

	if rascs == rasStateDisconnected {
		m.mu.Lock()
		if m.activeID == p.ID && m.state != StateDisconnected && m.state != StateReconnecting {
			if m.shouldAutoReconnectLocked(p) {
				m.scheduleReconnectLocked(p, "연결이 중단되어 자동 재연결 대기 중...")
				m.mu.Unlock()
				m.emitUpdate()
				return
			}
			m.resetDisconnectedLocked("연결 해제됨", true)
		}
		m.mu.Unlock()
		m.emitUpdate()
		return
	}

	m.mu.Lock()
	if m.state == StateConnecting && m.activeID == p.ID {
		m.stateDetail = label
	}
	m.mu.Unlock()
	m.addLog("info", fmt.Sprintf("[%s] %s", p.Name, label))
	m.emitUpdate()
}

func (m *Manager) shouldAutoReconnectLocked(p config.Profile) bool {
	return (p.AutoReconnect || m.isStartupConnect) && m.desiredID == p.ID && m.wasConnected
}

func (m *Manager) scheduleReconnectLocked(p config.Profile, detail string) {
	delay := reconnectBackoff(m.reconnectAttempt)
	m.state = StateReconnecting
	m.stateDetail = detail
	m.activeID = p.ID
	m.activeRasName = p.RasName
	m.activeHandle = 0
	m.activeLUID = 0
	m.clientIP = ""
	m.serverIP = ""
	m.activeRoutes = nil
	m.lastBytesSent = 0
	m.lastBytesRecv = 0
	m.txBps = 0
	m.rxBps = 0
	m.lastSampleTime = time.Time{}
	m.nextRetryAt = time.Now().Add(delay)
}

func reconnectBackoff(attempt int) time.Duration {
	switch {
	case attempt <= 0:
		return 2 * time.Second
	case attempt == 1:
		return 3 * time.Second
	case attempt == 2:
		return 5 * time.Second
	case attempt == 3:
		return 10 * time.Second
	case attempt == 4:
		return 15 * time.Second
	default:
		return 30 * time.Second
	}
}

func (m *Manager) failConnect(p config.Profile, errCode uint32, summary, hint string) {
	m.mu.Lock()
	// If this session was previously connected and AutoReconnect is enabled,
	// keep retrying on transient failures (never hammer on 691 auth failure).
	if errCode != 691 && m.shouldAutoReconnectLocked(p) {
		delay := reconnectBackoff(m.reconnectAttempt)
		m.scheduleReconnectLocked(p, fmt.Sprintf("재연결 실패 — %d초 후 다시 시도...", int(delay.Seconds())))
		m.lastError = summary
		m.lastErrorHint = hint
		m.mu.Unlock()

		m.addLog("warn", fmt.Sprintf("'%s' 재연결 실패 (%s) — %d초 후 재시도합니다.", p.Name, summary, int(delay.Seconds())))
		m.emitUpdate()
		return
	}

	m.resetDisconnectedLocked("연결 실패", true)
	m.lastError = summary
	m.lastErrorHint = hint
	m.mu.Unlock()

	if hint != "" {
		m.addLog("error", fmt.Sprintf("%s | 힌트: %s", summary, hint))
	} else {
		m.addLog("error", summary)
	}
	m.emitUpdate()
}

// Disconnect terminates the currently active, connecting, or reconnecting L2TP session.
func (m *Manager) Disconnect() error {
	m.mu.Lock()
	if m.state == StateDisconnected {
		m.desiredID = ""
		m.wasConnected = false
		m.mu.Unlock()
		return nil
	}
	wasReconnecting := m.state == StateReconnecting
	handle := m.activeHandle
	rasName := m.activeRasName
	profileName := rasName
	if p, ok := m.store.Get(m.activeID); ok {
		profileName = p.Name
	}
	// Clear desiredID immediately so no auto-reconnect triggers
	m.desiredID = ""
	m.wasConnected = false
	m.isStartupConnect = false
	m.reconnectAttempt = 0
	m.state = StateDisconnecting
	m.stateDetail = "연결 해제 중..."
	persistCb := m.onPersistActive
	m.mu.Unlock()

	if persistCb != nil {
		go persistCb("")
	}

	if wasReconnecting {
		m.addLog("info", fmt.Sprintf("'%s' 자동 재연결을 중지했습니다.", profileName))
	} else {
		m.addLog("info", fmt.Sprintf("'%s' 연결 해제 요청...", profileName))
	}
	m.emitUpdate()

	setGlobalDialCallback(nil)

	if handle != 0 {
		_ = RasHangUp(handle)
	}
	if rasName != "" {
		if conns, err := RasEnumConnections(); err == nil {
			for _, c := range conns {
				if c.EntryName == rasName {
					_ = RasHangUp(c.Handle)
				}
			}
		}

		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if !isRasEntryConnected(rasName) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	}

	m.mu.Lock()
	m.resetDisconnectedLocked("연결 해제됨", true)
	m.mu.Unlock()

	if !wasReconnecting {
		m.addLog("ok", fmt.Sprintf("'%s' 연결이 해제되었으며 분할 라우팅이 정리되었습니다.", profileName))
	}
	m.emitUpdate()
	return nil
}

func (m *Manager) resetDisconnectedLocked(detail string, clearDesired bool) {
	m.state = StateDisconnected
	m.stateDetail = detail
	m.activeID = ""
	m.activeRasName = ""
	m.activeHandle = 0
	m.activeLUID = 0
	if clearDesired {
		m.desiredID = ""
		m.wasConnected = false
		m.isStartupConnect = false
		m.reconnectAttempt = 0
	}
	m.clientIP = ""
	m.serverIP = ""
	m.activeRoutes = nil
	m.lastBytesSent = 0
	m.lastBytesRecv = 0
	m.txBps = 0
	m.rxBps = 0
	m.lastSampleTime = time.Time{}
}

// Status builds a thread-safe snapshot of current VPN state, stats, and routes.
func (m *Manager) Status() LiveStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	s := LiveStatus{
		State:            m.state,
		StateDetail:      m.stateDetail,
		ActiveID:         m.activeID,
		ReconnectAttempt: m.reconnectAttempt,
		ClientIP:         m.clientIP,
		ServerIP:         m.serverIP,
		BytesSent:        m.lastBytesSent,
		BytesReceived:    m.lastBytesRecv,
		TxBytesPerSec:    m.txBps,
		RxBytesPerSec:    m.rxBps,
		LastError:        m.lastError,
		LastErrorHint:    m.lastErrorHint,
	}

	if m.activeID != "" {
		if p, ok := m.store.Get(m.activeID); ok {
			s.ActiveName = p.Name
			s.ServerAddress = p.ServerAddress
			s.IsFullTunnel = p.IsFullTunnel()
			s.AutoReconnect = p.AutoReconnect
			s.AllowedIPs = append([]string(nil), p.AllowedIPs...)
		}
	}

	if m.state == StateConnected && m.activeHandle != 0 {
		if st, err := RasGetConnectionStatistics(m.activeHandle); err == nil {
			s.DurationSec = uint64(st.DurationMs) / 1000
			s.BytesSent = uint64(st.BytesSent)
			s.BytesReceived = uint64(st.BytesReceived)
		}
	}

	if len(m.activeRoutes) > 0 {
		s.ActiveRoutes = append([]ActiveRoute(nil), m.activeRoutes...)
	} else {
		s.ActiveRoutes = []ActiveRoute{}
	}

	return s
}

func (m *Manager) pollLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.mu.Lock()
			st := m.state
			m.mu.Unlock()

			switch st {
			case StateConnected:
				m.refreshConnectedTelemetry(false)
				m.emitUpdate()
			case StateReconnecting:
				m.tickReconnect()
			}
		}
	}
}

func (m *Manager) tickReconnect() {
	m.mu.Lock()
	if m.state != StateReconnecting {
		m.mu.Unlock()
		return
	}
	if m.suspended {
		m.stateDetail = "절전 모드 — 복귀 시 자동 재연결 예정"
		m.mu.Unlock()
		return
	}
	desired := m.desiredID
	nextRetry := m.nextRetryAt
	m.mu.Unlock()

	if desired == "" {
		m.mu.Lock()
		m.resetDisconnectedLocked("연결 해제됨", true)
		m.mu.Unlock()
		m.emitUpdate()
		return
	}

	p, ok := m.store.Get(desired)
	if !ok || (!p.AutoReconnect && !m.isStartupConnect) {
		m.mu.Lock()
		m.resetDisconnectedLocked("연결 해제됨", true)
		m.mu.Unlock()
		m.emitUpdate()
		return
	}

	// Wait for local network default route to come back after wake from sleep
	if !hasLocalDefaultRoute() {
		m.mu.Lock()
		if m.state == StateReconnecting {
			m.stateDetail = "로컬 네트워크 복구 대기 중..."
		}
		m.mu.Unlock()
		m.emitUpdate()
		return
	}

	now := time.Now()
	if now.Before(nextRetry) {
		rem := int(nextRetry.Sub(now).Seconds()) + 1
		m.mu.Lock()
		if m.state == StateReconnecting {
			m.stateDetail = fmt.Sprintf("자동 재연결 대기 중... (%d초 후 시도)", rem)
		}
		m.mu.Unlock()
		m.emitUpdate()
		return
	}

	// Ready to re-dial!
	m.startDial(p, false, true)
}

func (m *Manager) refreshConnectedTelemetry(forceRoutes bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshConnectedTelemetryLocked(forceRoutes)
}

func (m *Manager) refreshConnectedTelemetryLocked(forceRoutes bool) {
	if m.state != StateConnected {
		return
	}

	// Verify the RAS connection is still alive in Windows
	conns, err := RasEnumConnections()
	if err == nil {
		var matched *ActiveRasConn
		for i := range conns {
			if conns[i].EntryName == m.activeRasName {
				matched = &conns[i]
				break
			}
		}
		if matched == nil {
			p, hasProfile := m.store.Get(m.activeID)
			name := m.activeRasName
			if hasProfile {
				name = p.Name
			}

			// If AutoReconnect is enabled for this profile, keep it alive like WireGuard!
			if hasProfile && m.shouldAutoReconnectLocked(p) {
				if m.suspended {
					m.scheduleReconnectLocked(p, "절전 모드 — 복귀 시 자동 재연결 예정")
					go m.addLog("info", fmt.Sprintf("절전으로 '%s' 연결이 일시 중단되었습니다. 복귀 시 자동 재연결합니다.", name))
				} else {
					m.scheduleReconnectLocked(p, "연결 끊김 감지 — 자동 재연결 준비 중...")
					go m.addLog("warn", fmt.Sprintf("'%s' 연결이 끊겼습니다. 자동으로 재연결을 시도합니다...", name))
				}
				return
			}

			m.resetDisconnectedLocked("연결 끊김", true)
			go m.addLog("warn", fmt.Sprintf("'%s' 터널 연결이 외부 요인에 의해 종료되었습니다.", name))
			return
		}
		m.activeHandle = matched.Handle
		m.activeLUID = matched.LUID
	}

	if m.activeHandle == 0 {
		return
	}

	// IP projection info
	if m.clientIP == "" || forceRoutes {
		if ipInfo, err := RasGetIPInfo(m.activeHandle); err == nil {
			m.clientIP = ipInfo.ClientIP
			m.serverIP = ipInfo.ServerIP
		}
	}

	// Live byte statistics and throughput calculation
	if stats, err := RasGetConnectionStatistics(m.activeHandle); err == nil {
		now := time.Now()
		curTx := uint64(stats.BytesSent)
		curRx := uint64(stats.BytesReceived)
		if !m.lastSampleTime.IsZero() {
			dt := now.Sub(m.lastSampleTime).Seconds()
			if dt > 0.2 {
				if curTx >= m.lastBytesSent {
					m.txBps = uint64(float64(curTx-m.lastBytesSent) / dt)
				}
				if curRx >= m.lastBytesRecv {
					m.rxBps = uint64(float64(curRx-m.lastBytesRecv) / dt)
				}
			}
		}
		m.lastBytesSent = curTx
		m.lastBytesRecv = curRx
		m.lastSampleTime = now
	}

	// Refresh active kernel routes periodically (every 3s or when forced)
	if forceRoutes || time.Since(m.lastRouteCheck) >= 3*time.Second {
		if m.activeLUID != 0 || m.clientIP != "" {
			if routes, err := GetKernelIPv4Routes(m.activeLUID, m.clientIP); err == nil {
				m.activeRoutes = routes
			}
		}
		m.lastRouteCheck = time.Now()
	}
}

func isRasEntryConnected(rasName string) bool {
	conns, err := RasEnumConnections()
	if err != nil {
		return false
	}
	for _, c := range conns {
		if c.EntryName == rasName {
			return true
		}
	}
	return false
}

// hasLocalDefaultRoute returns true if Windows has at least one active IPv4 default gateway (0.0.0.0/0),
// meaning the physical Ethernet/Wi-Fi adapter is awake and ready after sleep.
func hasLocalDefaultRoute() bool {
	routes, err := GetKernelIPv4Routes(0, "")
	if err != nil {
		return true // fail open if route query fails
	}
	for _, r := range routes {
		if r.IsDefault && r.NextHop != "0.0.0.0" {
			return true
		}
	}
	return false
}
