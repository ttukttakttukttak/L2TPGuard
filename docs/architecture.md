# 아키텍처 (Architecture)

L2TPGuard는 Go 단일 바이너리 안에 **Windows Edge WebView2 UI**, **네이티브 Win32 트레이/창 제어**, **Windows RAS·IP Helper·DPAPI 연동 계층**을 통합한 데스크톱 애플리케이션입니다.

## 전체 시스템 아키텍처

```mermaid
---
config:
  flowchart:
    padding: 20
    wrappingWidth: 320
  themeVariables:
    fontFamily: "'Malgun Gothic', 'Apple SD Gothic Neo', 'Noto Sans KR', sans-serif"
    fontSize: "13px"
---
flowchart TB
    UI["WebView2 UI<br/>(internal/ui/assets/index.html)"]
    RPC["Go RPC Bridge & Entrypoint<br/>(cmd/l2tpguard/main.go)"]

    subgraph Core["Core Modules"]
        VPN["VPN Manager & State Machine<br/>(internal/vpn)"]
        CFG["Profile & App Settings Store<br/>(internal/config)"]
        CIDR["AllowedIPs CIDR Parser<br/>(internal/cidr)"]
        WINUI["Win32 Shell / Tray / Autostart<br/>(internal/winui)"]
    end

    subgraph OS["Windows OS Layer"]
        RAS["rasapi32.dll<br/>(RasDialW / Enum / Stats / Projection)"]
        IPHELP["iphlpapi.dll<br/>(GetIpForwardTable2)"]
        CRYPT["crypt32.dll<br/>(DPAPI CryptProtectData)"]
        PS["Hidden PowerShell<br/>(Add-VpnConnection / Route)"]
        PBK["rasphone.pbk<br/>(Per-user Phonebook INI)"]
        REG["Windows Registry & SCM<br/>(Run / PolicyAgent / Services)"]
        SHELL["user32 / shell32 / dwmapi / gdi32<br/>(Tray / DPI / Dark Titlebar)"]
    end

    UI <-->|"Bound JS ↔ Go RPC<br/>& Eval Events"| RPC
    RPC --> VPN
    RPC --> CFG
    RPC --> CIDR
    RPC --> WINUI

    VPN --> RAS
    VPN --> IPHELP
    VPN --> PS
    VPN --> PBK
    VPN --> REG
    CFG --> CRYPT
    WINUI --> SHELL
    WINUI --> REG
```

## 디렉터리 및 패키지 구조

| 경로 | 역할 |
| --- | --- |
| `cmd/l2tpguard/` | 애플리케이션 진입점, WebView2 초기화, JS↔Go RPC 바인딩, 내장 리소스(`rsrc_windows_amd64.syso`) |
| `internal/cidr/` | WireGuard 스타일 `AllowedIPs` 및 DNS 목록 파싱, 호스트 비트 정규화, 중복 제거·정렬 |
| `internal/config/` | DPAPI 암호화(`dpapi_windows.go`), 터널 프로필 저장소 및 `.conf` 직렬화(`store.go`), 앱 시작 설정(`settings.go`) |
| `internal/ui/` | `go:embed`로 단일 바이너리에 포함되는 프런트엔드(`assets/index.html`) |
| `internal/vpn/` | VPN 상태 머신(`manager.go`), RAS API 래퍼(`ras_windows.go`), 프로필/라우팅 동기화(`profile_windows.go`), 커널 라우트 조회(`routes_windows.go`), NAT-T 진단(`diag_windows.go`), 오류 코드 해석(`errors.go`) |
| `internal/winui/` | Per-Monitor DPI V2, 다크 타이틀바, 단일 인스턴스 뮤텍스, 시스템 트레이/절전 이벤트(`window_windows.go`), `HKCU\...\Run` 자동 시작(`autostart_windows.go`) |
| `tools/genicon/` | 표준 라이브러리 기반 안티앨리어싱 다중 해상도 아이콘(`.png`, `.ico`) 생성기 |
| `winres/` | `go-winres` 설정(`winres.json`) 및 생성된 아이콘 이미지 |
| `.github/workflows/` | 태그 푸시/수동 실행 기반 Windows Release 자동 빌드 워크플로 |

## 분할 터널링 및 커널 라우팅 동작 원리

### 1. `AllowedIPs` 파싱 및 정규화 (`internal/cidr/cidr.go`)

- 쉼표(`,`), 세미콜론(`;`), 줄바꿈으로 구분된 IPv4 입력을 토큰화합니다.
- 슬래시(`/`)가 없는 단일 IPv4 주소(예: `172.16.5.4`)는 `/32` 호스트 경로로 변환합니다.
- `netip.Prefix.Masked()`를 통해 호스트 비트를 제거합니다(예: `192.168.0.1/16` → `192.168.0.0/16`). 정규화가 발생하면 경고 메시지를 반환해 UI에 안내합니다.
- 중복 제거 후 네트워크 주소 오름차순(동일 네트워크는 prefix가 짧은 상위 대역 우선)으로 결정론적 정렬합니다.
- `0.0.0.0/0`(prefix length `0`)이 포함되면 `IsFullTunnel = true`로 판정합니다.

### 2. Windows VPN 프로필 동기화 (`internal/vpn/profile_windows.go`)

연결 시 프로필이 변경되었거나 최초 동기화인 경우 숨김 PowerShell(`CREATE_NO_WINDOW`)로 현재 사용자 전용 L2TP 프로필을 생성/갱신합니다.

1. 기존 동일 이름(`RasName`, 예: `L2TPGuard_<id앞8자리>`) 항목이 있으면 `Remove-VpnConnection -Force`로 제거해 잔존 라우트를 방지합니다.
2. `Add-VpnConnection -TunnelType L2tp -SplitTunneling <$true|$false> -RememberCredential $false -IdleDisconnectSeconds 0`로 항목을 생성합니다.
3. 분할 터널(`!IsFullTunnel()`)인 경우 `AllowedIPs`의 각 CIDR에 대해 `Add-VpnConnectionRoute -DestinationPrefix <cidr> -RouteMetric <metric>`을 등록합니다.

이 방식을 사용하면 **일반 사용자 권한**으로 연결·해제하더라도 `LocalSystem` 권한의 Windows `RasMan` 서비스가 커널 라우트를 자동으로 설치하고 해제 시 깔끔하게 정리합니다.

### 3. `rasphone.pbk` 패치

`Add-VpnConnection` 이후 `%APPDATA%\Microsoft\Network\Connections\Pbk\rasphone.pbk`에서 해당 `[RasName]` 섹션만 안전하게 패치(임시 파일 작성 후 `os.Rename`)합니다.

| 키 | 분할 터널 | 전체 터널 | 목적 |
| --- | --- | --- | --- |
| `IpPrioritizeRemote` | `0` | `1` | IPv4 기본 게이트웨이를 VPN으로 전환할지 여부 |
| `Ipv6PrioritizeRemote` | `0` | `1` | IPv6 기본 게이트웨이 전환 여부 |
| `IdleDisconnectSeconds` | `0` | `0` | 유휴 자동 끊김 비활성화 |
| `DisableClassBasedDefaultRoute` | `1` (옵션 활성 시) | `0` | 할당 IP 클래스 기준(`10.0.0.0/8` 등)의 원치 않는 자동 라우트 차단 |
| `IpNameAssign` / `IpDnsAddress` / `IpDns2Address` | 사용자 DNS 지정 시 `2` | 사용자 DNS 지정 시 `2` | 커스텀 DNS 서버 설정(미지정 시 `1` 자동 할당) |

### 4. 실시간 커널 라우팅 테이블 검증 (`internal/vpn/routes_windows.go`)

`iphlpapi.dll`의 `GetIpForwardTable2(AF_INET)`를 직접 호출해 현재 Windows 커널에 설치된 IPv4 라우팅 테이블을 읽습니다.

- Windows x64 `netioapi.h` 기준 **104바이트 `MIB_IPFORWARD_ROW2`** 구조체 레이아웃을 사용하며, 단위 테스트(`TestMibIPForwardRow2Size`)로 크기를 검증합니다.
- 연결된 VPN 인터페이스의 `InterfaceLuid` 또는 할당된 `clientIP`로 찾은 `InterfaceIndex`로 필터링하고, 멀티캐스트(`224.0.0.0/4`)·브로드캐스트(`255.255.255.255/32`)·자기 자신 `/32` 호스트 경로를 제외한 실제 라우트 목록을 3초 주기로 UI에 푸시합니다.
- 이를 통해 분할 터널 시 `0.0.0.0/0` 기본 경로가 VPN으로 넘어가지 않았는지 즉시 눈으로 확인할 수 있습니다.

## 연결 수명 주기 및 자동 재연결 상태 머신

```mermaid
---
config:
  themeVariables:
    fontFamily: "'Malgun Gothic', 'Apple SD Gothic Neo', 'Noto Sans KR', sans-serif"
    fontSize: "13px"
---
stateDiagram-v2
    [*] --> disconnected
    disconnected --> connecting: Connect(id)
    disconnected --> reconnecting: ConnectOnStartup(id)<br/>(--autostart)

    connecting --> connected: RASCS_Connected
    connecting --> reconnecting: 일시 오류 & 재연결 대상<br/>(단, 691 제외)
    connecting --> disconnected: 치명 오류 / 오류 691

    connected --> reconnecting: 절전 진입 / 연결 유실<br/>(AutoReconnect=true)
    connected --> disconnecting: Disconnect()
    connected --> disconnected: 외부 종료<br/>(AutoReconnect=false)

    reconnecting --> connecting: 로컬 기본 게이트웨이 감지<br/>및 백오프 대기 만료
    reconnecting --> disconnecting: Disconnect()

    disconnecting --> disconnected: RasHangUp 완료
```

### 비동기 RAS 다이얼링 (`internal/vpn/ras_windows.go`)

`rasapi32.dll`의 4바이트 정렬(`pshpack4`) 구조체를 Windows x64 정확한 크기로 다룹니다.

- `RASCONNW`: `1388` bytes (`RasEnumConnectionsW` — 앱 재시작 시 기존 연결 세션 복원 `adoptExistingConnection` 포함)
- `RASDIALPARAMSW`: `2112` bytes (`RasDialW` 비동기 `RASDIALFUNC1` 콜백)
- `RASCONNSTATUSW`: `604` bytes
- `RAS_STATS`: `60` bytes (`RasGetConnectionStatistics` — 1초 간격 RX/TX 누적 바이트 및 초당 속도 계산)
- `RASPPPIPW`: `80` bytes (`RasGetProjectionInfoW` — 할당된 클라이언트/서버 IPv4 주소 조회)

### 절전 복귀 및 재부팅 후 자동 연결 (`internal/vpn/manager.go`, `internal/winui/autostart_windows.go`)

- **절전/복귀 감지**: 트레이 메시지 루프 창에 `RegisterSuspendResumeNotification`을 등록해 `WM_POWERBROADCAST`(`PBT_APMSUSPEND`, `PBT_APMRESUMEAUTOMATIC`, `PBT_APMRESUMESUSPEND`) 이벤트를 수신합니다.
  - 복귀 시 중복 브로드캐스트를 2초 디바운스하고, 1.5초 후 실제 RAS 세션 생존 여부를 확인해 끊긴 경우 즉시 재연결 상태로 전환합니다.
- **재연결 백오프**: 연속 시도에 따라 `2s → 3s → 5s → 10s → 15s → 30s`로 대기 간격을 늘립니다.
  - 매 시도 전 `hasLocalDefaultRoute()`로 물리 네트워크(이더넷/Wi-Fi)의 `0.0.0.0/0` 기본 경로가 복구되었는지 확인합니다.
  - 인증 실패(오류 `691`)는 계정 잠금을 피하기 위해 재시도하지 않고 즉시 `disconnected`로 전환합니다.
- **재부팅 후 자동 연결**:
  - `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\L2TPGuard`에 `"<exe>" --autostart` 형태로 등록합니다.
  - `--autostart` 또는 `--minimized` 인자로 실행되면 `settings.json`에 따라 창을 숨긴 채 트레이로 시작하고, `ResolveStartupProfileID`가 반환한 터널로 `ConnectOnStartup`을 호출합니다.
  - 연결 성공 시 `onPersistActive` 콜백이 `LastActiveProfileID`를 저장하고, 사용자가 수동으로 해제(`Disconnect()`)하면 빈 문자열로 초기화합니다.

## 보안 및 비밀정보 관리

- **Windows DPAPI 암호화 (`internal/config/dpapi_windows.go`)**:
  - 비밀번호와 IPsec PSK는 `crypt32.dll`의 `CryptProtectData` / `CryptUnprotectData`(CurrentUser 범위, `CRYPTPROTECT_UI_FORBIDDEN`)로 암호화해 `dpapi:<base64>` 형식으로 `profiles.json`에 저장합니다.
  - 다른 Windows 계정이나 다른 PC에서는 복호화되지 않습니다.
- **최소 노출**:
  - Windows RAS 프로필에는 `RememberCredential = $false`로 저장하고, 다이얼링 시점에 복호화한 자격 증명을 메모리 상에서만 `RasDialW`에 전달합니다.
- **원자적 저장**:
  - `profiles.json`, `settings.json`, `rasphone.pbk`는 모두 임시 파일에 `0o600` 권한으로 쓴 뒤 `os.Rename`으로 교체해 파일 손상을 방지합니다.
- **권한 분리**:
  - 일반 실행·연결·자동 시작은 모두 `asInvoker` 일반 권한으로 동작합니다.
  - NAT-T 레지스트리 설정과 서비스 시작 시에만 `ShellExecuteExW("runas")`로 숨김 관리자 PowerShell을 호출합니다.

## 네이티브 Windows 데스크톱 셸 (`internal/winui`)

- **Per-Monitor DPI V2**: 실행 파일 매니페스트(`dpi-awareness: per monitor v2`)와 `main()` 최상단의 `SetProcessDpiAwarenessContext`, 메인 창 서브클래스의 `WM_DPICHANGED` 처리를 함께 적용해 다중 모니터/4K 환경에서 선명하게 렌더링합니다.
- **다크 타이틀바**: `dwmapi.dll`의 `DwmSetWindowAttribute(DWMWA_USE_IMMERSIVE_DARK_MODE)`를 호출합니다.
- **단일 인스턴스 보장**: `Local\L2TPGuard_SingleInstance_Mutex`로 중복 실행을 막고, 이미 실행 중이면 기존 트레이 창에 `wmTrayShowMain` 메시지를 보내 창을 앞으로 복원합니다.
- **닫기 버튼(`×`) 트레이 최소화**: WebView2 창을 서브클래싱해 `WM_CLOSE` 시 종료 대신 창을 숨기고 최초 1회 안내 풍선 알림을 띄웁니다. 완전 종료는 트레이 우클릭 메뉴의 `완전 종료`에서만 수행합니다.
- **아이콘 렌더링**:
  - 메인 창/작업 표시줄/탐색기: `winres`로 내장된 리소스 `#1` 아이콘(`16~256px`)을 `LoadImageW`로 DPI에 맞게 로드합니다.
  - 시스템 트레이: 연결 상태에 따라 파란색(비활성) / 초록색(연결됨) 방패 아이콘을 4×4 슈퍼샘플링 + Premultiplied BGRA DIB로 메모리에서 생성합니다.
