<p align="center">
  <img src="./winres/icon.png" alt="L2TPGuard icon" width="72" />
</p>

<h1 align="center">L2TPGuard</h1>

<p align="center">
  WireGuard 스타일 <code>AllowedIPs</code>로 <strong>지정한 IP 대역만 VPN을 경유</strong>하게 만드는 Windows 전용 L2TP/IPsec 분할 터널링 클라이언트입니다.
</p>

<p align="center">
  Windows 10 / 11 (x64) · 단일 포터블 <code>.exe</code> · 별도 설치 불필요
</p>

---

## 왜 L2TPGuard인가요?

Windows 기본 VPN 설정으로 L2TP/IPsec를 사용하면 실무에서 다음과 같은 불편함이 자주 생깁니다.

| Windows 기본 L2TP의 불편함 | L2TPGuard의 해결 방식 |
| --- | --- |
| VPN에 연결하면 모든 인터넷 트래픽이 VPN으로 몰림 | `AllowedIPs`에 적은 대역만 VPN으로 보내고 나머지는 로컬 회선 유지 |
| 분할 터널을 켜도 `10.0.0.0/8` 같은 원치 않는 대역이 자동 추가됨 | **`DisableClassBasedDefaultRoute=1`** 자동 적용으로 라우팅 누수 차단 |
| 절전 모드 복귀나 PC 재부팅 후 매번 다시 연결해야 함 | **자동 재연결** 및 **Windows 시작 시 자동 실행·자동 연결** 지원 |
| 공유기/클라우드 환경에서 오류 `809` / `789`로 연결 실패 | **원클릭 시스템 진단**으로 NAT-T 레지스트리 및 필수 서비스 점검·복구 |

## 주요 기능

- **WireGuard 방식 `AllowedIPs` 분할 터널링**
  - `192.168.0.0/16, 10.10.0.0/16, 172.16.5.4/32`처럼 여러 대역을 지정하면 해당 트래픽만 VPN을 통과합니다.
  - `192.168.0.1/16`처럼 호스트 비트가 섞여 있어도 자동으로 `192.168.0.0/16`으로 정규화합니다.
  - `0.0.0.0/0`을 지정하면 전체 터널(Full Tunnel) 모드로 동작합니다.
- **절전 복귀 및 재부팅 후 자동 복구**
  - 절전 모드에서 깨어나거나 일시적으로 연결이 끊기면 네트워크 복구를 확인한 뒤 자동으로 다시 연결합니다.
  - 좌측 하단 **Windows 자동 시작** 설정에서 부팅 후 트레이로 조용히 실행하고, **마지막으로 연결했던 터널** 또는 **특정 터널**을 자동 연결할 수 있습니다.
- **실시간 상태 및 라우팅 테이블 검증**
  - 할당된 VPN IP, 송수신량/속도(RX/TX), 연결 시간과 함께 현재 Windows 커널에 설치된 VPN 인터페이스 라우팅 테이블을 실시간으로 보여줍니다.
- **NAT-T 원클릭 진단 및 해결**
  - `AssumeUDPEncapsulationContextOnSendRule` 레지스트리와 `IKEEXT`, `PolicyAgent`, `RasMan` 서비스 상태를 점검하고 UAC 승인으로 한 번에 활성화합니다.
- **안전한 자격 증명 저장 & `.conf` 호환**
  - 비밀번호와 사전 공유 키(PSK)는 Windows DPAPI(현재 사용자 범위)로 암호화되어 저장됩니다.
  - WireGuard 스타일 `.conf` 파일 가져오기/내보내기 및 텍스트 직접 편집을 지원합니다.
- **가벼운 단일 Windows 실행 파일**
  - 창을 닫아도 시스템 트레이에서 계속 실행되며, 연결 상태에 따라 트레이 아이콘 색상이 파란색(대기) ↔ 초록색(연결됨)으로 바뀝니다.
  - 다크 타이틀바 및 4K/HiDPI 모니터(Per-Monitor DPI V2)를 지원합니다.

## 다운로드 및 빠른 시작

### 요구 사항

- Windows 10 또는 Windows 11 (64-bit)
- Microsoft Edge WebView2 런타임 (Windows 10/11 최신 환경에는 기본 내장)

### 사용 방법

1. GitHub **Releases** 페이지에서 최신 `L2TPGuard.exe`를 내려받습니다.
2. 원하는 폴더에 두고 실행합니다. (설치 과정 없음)
3. 좌측 하단의 **+ 새 터널** 또는 **가져오기**(`.conf`) 버튼으로 VPN 서버 정보와 `AllowedIPs`를 등록합니다.
4. **연결 (Activate)** 버튼을 누르고, 실제 적용된 라우팅 테이블에 지정한 대역만 표시되는지 확인합니다.
5. 필요에 따라 좌측 하단 메뉴를 설정합니다.
   - **Windows 자동 시작**: 재부팅 후 자동 실행·트레이 시작·자동 연결 설정
   - **Windows L2TP 시스템 진단**: 처음 연결할 때 오류 `809` / `789`가 발생하면 NAT-T 설정 점검 및 활성화

> [!NOTE]
> **Windows SmartScreen 안내**: 오픈소스 미서명 바이너리이기 때문에 최초 실행 시 *"Windows의 PC 보호"* 보안 경고가 뜰 수 있습니다. **추가 정보 → 실행**을 눌러 실행할 수 있으며, 원할 경우 아래 안내에 따라 소스에서 직접 빌드해 사용할 수 있습니다.

## 설정 파일 (`.conf`) 예시

```ini
# L2TPGuard Tunnel Configuration Example
[Interface]
Name = 회사 내부망 (예시)
Username = myuser
Password = mypassword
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

## 자주 묻는 질문 (FAQ)

**Q. 매번 관리자 권한(UAC)이 필요한가요?**  
아니요. 일반 VPN 연결/해제, 분할 라우팅 적용, Windows 자동 시작 등록 모두 일반 사용자 권한으로 동작합니다. 최초 1회 **NAT-T 레지스트리 활성화**를 실행할 때만 UAC 승인이 필요합니다.

**Q. 오류 `809` 또는 `789`로 연결되지 않습니다.**  
공유기나 클라우드 NAT 환경에서 흔히 발생하는 Windows 기본 정책 문제입니다. 좌측 하단 **Windows L2TP 시스템 진단**에서 **관리자 권한으로 NAT-T 활성화 및 서비스 시작**을 누른 뒤 **PC를 한 번 재부팅**해 보세요. 자세한 원인과 다른 오류 코드는 [문제 해결 가이드](./docs/troubleshooting.md)를 참고하세요.

**Q. 프로필과 설정은 어디에 저장되나요?**  
`%APPDATA%\L2TPGuard\` 폴더에 `profiles.json`(비밀번호·PSK DPAPI 암호화)과 `settings.json`으로 저장됩니다.

**Q. 실행 파일(`L2TPGuard.exe`)을 다른 폴더로 옮겨도 되나요?**  
네. 자동 시작을 켜 둔 상태라면 다음 실행 시 새 위치로 시작 프로그램 경로를 자동으로 갱신합니다.

## 소스에서 빌드하기

Go 1.27 이상이 설치된 Windows 환경에서 아래 명령으로 테스트 및 단일 `.exe` 빌드를 실행합니다.

```powershell
.\build.ps1
```

빌드 산출물은 `dist\L2TPGuard.exe`에 생성됩니다. 리소스 재생성, 테스트, GitHub Releases 자동 배포 방법은 [개발 및 빌드 가이드](./docs/development.md)에서 확인할 수 있습니다.

## 상세 문서

| 문서 | 내용 |
| --- | --- |
| [아키텍처](./docs/architecture.md) | 시스템 구조, 분할 터널링·커널 라우팅 원리, 상태 머신, 보안 및 Win32 셸 |
| [설정 및 데이터 경로](./docs/configuration.md) | `.conf` 키 명세, `AllowedIPs` 정규화, `settings.json`, 저장 경로, 실행 플래그 |
| [문제 해결](./docs/troubleshooting.md) | NAT-T 오류 `809`/`789`, RAS 오류 코드표, 방화벽 포트, 자동 시작 진단 |
| [개발 및 릴리스](./docs/development.md) | 빌드, 아이콘/리소스 생성, 통합 테스트, GitHub Actions 자동 배포 |
