//go:build windows

package vpn

import (
	"encoding/binary"
	"fmt"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	rasapi32                       = syscall.NewLazyDLL("rasapi32.dll")
	procRasDialW                   = rasapi32.NewProc("RasDialW")
	procRasHangUpW                 = rasapi32.NewProc("RasHangUpW")
	procRasEnumConnectionsW        = rasapi32.NewProc("RasEnumConnectionsW")
	procRasGetConnectStatusW       = rasapi32.NewProc("RasGetConnectStatusW")
	procRasGetConnectionStatistics = rasapi32.NewProc("RasGetConnectionStatistics")
	procRasGetProjectionInfoW      = rasapi32.NewProc("RasGetProjectionInfoW")
	procRasGetErrorStringW         = rasapi32.NewProc("RasGetErrorStringW")
)

const (
	rasErrorBufferTooSmall = 603
	rasStateConnected      = 0x2000
	rasStateDisconnected   = 0x2001
	rasPPPIPProtocol       = 0x8021 // RASP_PppIp

	// Exact 4-byte packed (#include <pshpack4.h>) sizes on Windows x64 (Vista+/10/11).
	rasConnWSize       = 1388
	rasDialParamsWSize = 2112 // WINVER >= 0x0601 (includes dwIfIndex)
	rasConnStatusWSize = 604  // WINVER >= 0x0600 (includes localEndPoint/remoteEndPoint)
	rasStatsSize       = 60   // 15 * uint32
	rasPPPIPWSize      = 80   // WINVER >= 0x0500
)

// ActiveRasConn represents an active Windows RAS connection.
type ActiveRasConn struct {
	Handle     uintptr
	EntryName  string
	DeviceType string
	DeviceName string
	Phonebook  string
	LUID       uint64
}

// RasStats represents live RAS transfer and duration statistics.
type RasStats struct {
	BytesSent       uint32 `json:"bytesSent"`
	BytesReceived   uint32 `json:"bytesReceived"`
	Bps             uint32 `json:"bps"`
	DurationMs      uint32 `json:"durationMs"`
	FramesSent      uint32 `json:"framesSent"`
	FramesReceived  uint32 `json:"framesReceived"`
}

// RasIPInfo holds assigned PPP IPv4 projection addresses.
type RasIPInfo struct {
	ClientIP string `json:"clientIP"`
	ServerIP string `json:"serverIP"`
}

// RasConnStatus represents the state of an active RAS handle.
type RasConnStatus struct {
	State uint32
	Error uint32
}

// DialCallback is invoked asynchronously during RasDialW transitions.
type DialCallback func(handle uintptr, state uint32, errCode uint32)

var (
	dialCbMu        sync.RWMutex
	dialCbActive    DialCallback
	rasDialFuncOnce sync.Once
	rasDialFuncPtr  uintptr
)

func getRasDialCallbackPtr() uintptr {
	rasDialFuncOnce.Do(func() {
		rasDialFuncPtr = syscall.NewCallback(func(hrasconn uintptr, unMsg uint32, rascs uint32, dwError uint32, dwExtendedError uint32) uintptr {
			dialCbMu.RLock()
			cb := dialCbActive
			dialCbMu.RUnlock()
			if cb != nil {
				cb(hrasconn, rascs, dwError)
			}
			return 0
		})
	})
	return rasDialFuncPtr
}

func setGlobalDialCallback(cb DialCallback) {
	dialCbMu.Lock()
	dialCbActive = cb
	dialCbMu.Unlock()
}

// RasGetErrorString returns the OS-provided message for a RAS error code.
func RasGetErrorString(code uint32) string {
	buf := make([]uint16, 512)
	r1, _, _ := procRasGetErrorStringW.Call(
		uintptr(code),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if r1 != 0 {
		return fmt.Sprintf("RAS Error %d", code)
	}
	return windows.UTF16ToString(buf)
}

// RasEnumConnections lists all currently active RAS/VPN connections on Windows.
func RasEnumConnections() ([]ActiveRasConn, error) {
	count := uint32(8)
	for attempt := 0; attempt < 4; attempt++ {
		bufSize := count * rasConnWSize
		buf := make([]byte, bufSize)
		// Write dwSize into the first entry (Windows requires dwSize in lprasconn[0]).
		binary.LittleEndian.PutUint32(buf[0:4], rasConnWSize)

		lpcb := bufSize
		var lpcConnections uint32
		r1, _, _ := procRasEnumConnectionsW.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&lpcb)),
			uintptr(unsafe.Pointer(&lpcConnections)),
		)
		if r1 == rasErrorBufferTooSmall {
			needed := (lpcb + rasConnWSize - 1) / rasConnWSize
			if needed <= count {
				needed = count * 2
			}
			count = needed
			continue
		}
		if r1 != 0 {
			return nil, fmt.Errorf("RasEnumConnectionsW failed (%d): %s", r1, RasGetErrorString(uint32(r1)))
		}

		res := make([]ActiveRasConn, 0, lpcConnections)
		for i := uint32(0); i < lpcConnections; i++ {
			base := i * rasConnWSize
			entry := buf[base : base+rasConnWSize]
			handle := uintptr(binary.LittleEndian.Uint64(entry[4:12]))
			luid := binary.LittleEndian.Uint64(entry[1364:1372])
			res = append(res, ActiveRasConn{
				Handle:     handle,
				EntryName:  readUTF16FromBytes(entry[12:526]),
				DeviceType: readUTF16FromBytes(entry[526:560]),
				DeviceName: readUTF16FromBytes(entry[560:818]),
				Phonebook:  readUTF16FromBytes(entry[818:1338]),
				LUID:       luid,
			})
		}
		return res, nil
	}
	return nil, fmt.Errorf("RasEnumConnectionsW exceeded buffer resize attempts")
}

// RasDialAsync starts an asynchronous L2TP dial using in-memory credentials.
// Progress and completion/errors are delivered to cb.
func RasDialAsync(entryName, username, password string, cb DialCallback) (uintptr, error) {
	var params [rasDialParamsWSize]byte
	binary.LittleEndian.PutUint32(params[0:4], rasDialParamsWSize)
	writeUTF16ToBytes(params[4:518], entryName)
	writeUTF16ToBytes(params[1034:1548], username)
	writeUTF16ToBytes(params[1548:2062], password)

	setGlobalDialCallback(cb)

	var handle uintptr
	r1, _, _ := procRasDialW.Call(
		0, // lpRasDialExtensions
		0, // lpszPhonebook (default user phonebook)
		uintptr(unsafe.Pointer(&params[0])),
		1, // dwNotifierType = 1 (RASDIALFUNC1)
		getRasDialCallbackPtr(),
		uintptr(unsafe.Pointer(&handle)),
	)
	if r1 != 0 {
		if handle != 0 {
			_, _, _ = procRasHangUpW.Call(handle)
		}
		info := ExplainRasError(uint32(r1), RasGetErrorString(uint32(r1)))
		return 0, fmt.Errorf("%s — %s", info.Summary, info.Hint)
	}
	return handle, nil
}

// RasHangUp disconnects an active RAS handle.
func RasHangUp(handle uintptr) error {
	if handle == 0 {
		return nil
	}
	r1, _, _ := procRasHangUpW.Call(handle)
	if r1 != 0 && r1 != 6 { // 6 = ERROR_INVALID_HANDLE (already closed)
		return fmt.Errorf("RasHangUpW failed (%d): %s", r1, RasGetErrorString(uint32(r1)))
	}
	return nil
}

// RasGetConnectStatus queries the connection status of an active RAS handle.
func RasGetConnectStatus(handle uintptr) (RasConnStatus, error) {
	var buf [rasConnStatusWSize]byte
	binary.LittleEndian.PutUint32(buf[0:4], rasConnStatusWSize)
	r1, _, _ := procRasGetConnectStatusW.Call(
		handle,
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r1 != 0 {
		return RasConnStatus{}, fmt.Errorf("RasGetConnectStatusW failed (%d): %s", r1, RasGetErrorString(uint32(r1)))
	}
	return RasConnStatus{
		State: binary.LittleEndian.Uint32(buf[4:8]),
		Error: binary.LittleEndian.Uint32(buf[8:12]),
	}, nil
}

// RasGetConnectionStatistics queries live byte counters and connection duration.
func RasGetConnectionStatistics(handle uintptr) (RasStats, error) {
	var buf [rasStatsSize]byte
	binary.LittleEndian.PutUint32(buf[0:4], rasStatsSize)
	r1, _, _ := procRasGetConnectionStatistics.Call(
		handle,
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r1 != 0 {
		return RasStats{}, fmt.Errorf("RasGetConnectionStatistics failed (%d): %s", r1, RasGetErrorString(uint32(r1)))
	}
	return RasStats{
		BytesSent:      binary.LittleEndian.Uint32(buf[4:8]),
		BytesReceived:  binary.LittleEndian.Uint32(buf[8:12]),
		FramesSent:     binary.LittleEndian.Uint32(buf[12:16]),
		FramesReceived: binary.LittleEndian.Uint32(buf[16:20]),
		Bps:            binary.LittleEndian.Uint32(buf[52:56]),
		DurationMs:     binary.LittleEndian.Uint32(buf[56:60]),
	}, nil
}

// RasGetIPInfo retrieves the PPP-assigned client and server IPv4 addresses.
func RasGetIPInfo(handle uintptr) (RasIPInfo, error) {
	var buf [rasPPPIPWSize]byte
	binary.LittleEndian.PutUint32(buf[0:4], rasPPPIPWSize)
	cb := uint32(rasPPPIPWSize)
	r1, _, _ := procRasGetProjectionInfoW.Call(
		handle,
		uintptr(rasPPPIPProtocol),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&cb)),
	)
	if r1 != 0 {
		return RasIPInfo{}, fmt.Errorf("RasGetProjectionInfoW failed (%d): %s", r1, RasGetErrorString(uint32(r1)))
	}
	return RasIPInfo{
		ClientIP: readUTF16FromBytes(buf[8:40]),
		ServerIP: readUTF16FromBytes(buf[40:72]),
	}, nil
}

func readUTF16FromBytes(b []byte) string {
	n := len(b) / 2
	u16 := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint16(b[i*2 : i*2+2])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	return string(utf16.Decode(u16))
}

func writeUTF16ToBytes(dst []byte, s string) {
	for i := range dst {
		dst[i] = 0
	}
	maxChars := (len(dst) / 2) - 1
	if maxChars <= 0 {
		return
	}
	encoded := utf16.Encode([]rune(s))
	if len(encoded) > maxChars {
		encoded = encoded[:maxChars]
	}
	for i, v := range encoded {
		binary.LittleEndian.PutUint16(dst[i*2:i*2+2], v)
	}
}
