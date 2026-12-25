# 설정 및 데이터 경로 (Configuration)

L2TPGuard가 사용하는 설정 파일, `.conf` 형식, 레지스트리 경로 및 실행 플래그를 정리합니다.

## 파일 및 레지스트리 위치

| 항목 | 경로 | 설명 |
| --- | --- | --- |
| 터널 프로필 | `%APPDATA%\L2TPGuard\profiles.json` | 등록된 L2TP 터널 목록. `password`와 `preSharedKey`는 DPAPI(`dpapi:<base64>`)로 암호화 저장 |
| 앱 시작 설정 | `%APPDATA%\L2TPGuard\settings.json` | 자동 시작, 트레이 시작, 재부팅 후 자동 연결 및 마지막 연결 터널 ID |
| WebView2 데이터 | `%APPDATA%\L2TPGuard\webview2\` | Edge WebView2 사용자 데이터 디렉터리 |
| Windows 전화번호부 | `%APPDATA%\Microsoft\Network\Connections\Pbk\rasphone.pbk` | `[L2TPGuard_<id앞8자리>]` 섹션에 분할 터널·DNS·클래스 라우팅 차단 플래그 반영 |
| 자동 시작 등록 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` → `L2TPGuard` | 값 예: `"C:\path\to\L2TPGuard.exe" --autostart` (관리자 권한 불필요) |
| 시작 앱 허용 여부 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run` → `L2TPGuard` | 작업 관리자 [시작 앱] 비활성화 상태 감지용 (재등록 시 해당 override 값 제거) |
| NAT-T 레지스트리 | `HKLM\SYSTEM\CurrentControlSet\Services\PolicyAgent` → `AssumeUDPEncapsulationContextOnSendRule` | 원클릭 진단 실행 시 `DWORD = 2` 설정 (UAC 필요) |

> `profiles.json`과 `settings.json`은 저장소 `.gitignore`에 포함되어 있어 Git에 커밋되지 않습니다.

## `.conf` 설정 파일 형식

UI의 **가져오기 / 내보내기** 및 편집 모달의 **`.conf 텍스트`** 탭은 WireGuard와 유사한 INI 형식을 사용합니다. 키 이름은 대소문자를 구분하지 않습니다.

### `[Interface]` 섹션

| 키 (별칭) | 필수 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `Name` | 선택 | 파일명 또는 fallback | UI에 표시되는 터널 이름 |
| `Username` (`User`) | 필수 | — | VPN 계정 ID |
| `Password` (`Pass`) | 선택 | `""` | VPN 계정 비밀번호 (내보내기 시 포함 여부 선택 가능) |
| `DNS` | 선택 | 서버 자동 할당 | 쉼표/줄바꿈 구분 IPv4 DNS 주소 (최대 2개를 `rasphone.pbk`에 적용) |

### `[Peer]` 섹션

| 키 (별칭) | 필수 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `Endpoint` (`Server`, `ServerAddress`, `Host`) | 필수 | — | VPN 서버 도메인 또는 IP 주소 |
| `PreSharedKey` (`PSK`, `Secret`) | 선택 | `""` | IPsec 사전 공유 키 (내보내기 시 포함 여부 선택 가능) |
| `AuthMethod` (`Auth`) | 선택 | `MSChapv2` | `MSChapv2` (`ms-chap-v2`, `mschap2`), `Chap`, `Pap` |
| `EncryptionLevel` (`Encryption`) | 선택 | `Optional` | `Optional`, `Required`, `Maximum`, `NoEncryption` |
| `AllowedIPs` (`AllowedIP`, `Routes`) | 필수 | — | VPN을 경유할 IPv4 CIDR/IP 목록 (쉼표·세미콜론·줄바꿈 구분) |
| `DisableClassBasedRoute` (`DisableClassRoute`) | 선택 | `true` | 분할 터널 시 Windows 클래스 기반 자동 라우팅 차단 (`true` / `false`) |
| `AutoReconnect` (`Reconnect`) | 선택 | `true` | 절전 복귀 및 연결 끊김 시 자동 재연결 (`true` / `false`) |
| `RouteMetric` (`Metric`) | 선택 | `1` | 분할 라우트 메트릭 (`1`~`9999`, 범위 외는 `1`로 보정) |
| `Notes` (`Note`) | 선택 | `""` | 메모 (줄바꿈은 공백으로 치환) |

### `AllowedIPs` 파싱 및 정규화 예시

| 입력값 | 정규화 결과 | 비고 |
| --- | --- | --- |
| `192.168.0.1/16` | `192.168.0.0/16` | 호스트 비트 자동 제거 및 안내 경고 표시 |
| `172.16.5.4` | `172.16.5.4/32` | 단일 IPv4는 `/32` 호스트 경로로 변환 |
| `192.168.0.0/16, 10.10.0.0/16` | `10.10.0.0/16`, `192.168.0.0/16` | 네트워크 주소 오름차순 정렬, 중복 자동 제거 |
| `0.0.0.0/0` | `0.0.0.0/0` | 전체 터널(Full Tunnel) 모드 활성화 |

> 현재 IPv4 대역만 지원합니다. IPv6 주소/CIDR은 파싱 단계에서 거부됩니다.

### 전체 예시

```ini
# L2TPGuard Tunnel Configuration Example
[Interface]
Name = 회사 내부망 (예시)
Username = myuser
Password = mypassword
# 선택 사항: 특정 DNS를 지정하려면 아래 주석을 해제하세요
# DNS = 192.168.0.1

[Peer]
Endpoint = vpn.example.com
PreSharedKey = my-ipsec-preshared-key
AuthMethod = MSChapv2
EncryptionLevel = Optional
AllowedIPs = 192.168.0.0/16, 10.10.0.0/16
DisableClassBasedRoute = true
AutoReconnect = true
RouteMetric = 1
```

## `settings.json` 스키마

```json
{
  "launchAtStartup": false,
  "startMinimized": true,
  "autoConnectOnStartup": true,
  "autoConnectProfileId": "",
  "lastActiveProfileId": ""
}
```

| 필드 | 기본값 | 설명 |
| --- | --- | --- |
| `launchAtStartup` | `false` | 실제 `HKCU\...\Run` 등록 상태와 시작 시 동기화됨 |
| `startMinimized` | `true` | `--autostart` 실행 시 메인 창을 숨기고 트레이로 시작 |
| `autoConnectOnStartup` | `true` | `--autostart` 실행 시 자동으로 VPN 터널 연결 시도 |
| `autoConnectProfileId` | `""` | 고정 자동 연결 터널 ID. 빈 문자열이면 `lastActiveProfileId` 사용 |
| `lastActiveProfileId` | `""` | 연결 성공 시 자동 저장, 수동 연결 해제 시 초기화 |

### 시작 시 자동 연결 대상 결정 규칙

1. `--autostart`(또는 `--minimized`) 인자로 실행된 경우에만 동작합니다.
2. `autoConnectOnStartup`이 `false`면 자동 연결하지 않습니다.
3. `autoConnectProfileId`가 비어 있지 않으면 해당 ID가 `profiles.json`에 존재할 때만 연결합니다. (삭제된 ID를 가리키면 연결하지 않음)
4. `autoConnectProfileId`가 비어 있으면 `lastActiveProfileId`가 존재할 때만 연결합니다.

## 실행 플래그 (CLI Flags)

| 플래그 | 동작 |
| --- | --- |
| `--autostart` | Windows 자동 시작 런치로 인식. `startMinimized` 및 `autoConnectOnStartup` 설정 적용 (대소문자 무관) |
| `--minimized` | `--autostart`와 동일하게 처리 |
