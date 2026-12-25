# L2TPGuard (Windows)

WireGuard의 `AllowedIPs` 방식으로 **지정한 IP 대역(예: `192.168.0.0/16`)만 L2TP/IPsec VPN을 경유**하게 만드는 Windows 전용 네이티브 데스크톱 프로그램입니다.

## 주요 기능

- **WireGuard 스타일 `AllowedIPs` 분할 터널링 (Split Tunneling)**
  - `192.168.0.1/16`처럼 호스트 비트가 포함된 CIDR을 입력해도 자동으로 `192.168.0.0/16`으로 정규화합니다.
  - 여러 대역(`192.168.0.0/16, 10.10.0.0/16, 172.16.5.4/32`)을 지정하면 해당 대역만 VPN으로 라우팅되고 나머지 인터넷 트래픽은 기존 로컬 회선을 유지합니다.
  - `0.0.0.0/0`을 입력하면 전체 터널(Full Tunnel) 모드로 동작합니다.
  - **`DisableClassBasedDefaultRoute=1` 자동 적용**: Windows RAS가 VPN 할당 IP(예: `10.x.x.x`)를 기준으로 `10.0.0.0/8` 전체를 임의로 라우팅하는 누수를 차단합니다.
- **실시간 Windows 커널 라우팅 테이블 검증**
  - 연결 시 `iphlpapi.dll` (`GetIpForwardTable2`)로 실제 VPN 인터페이스에 설치된 IPv4 라우팅 테이블을 실시간 표시해 분할 터널이 정상 적용됐는지 즉시 확인할 수 있습니다.
- **Windows L2TP/IPsec NAT-T 원클릭 진단 및 해결**
  - 공유기/클라우드 NAT 환경에서 흔히 발생하는 **오류 809 / 789**의 원인인 `AssumeUDPEncapsulationContextOnSendRule` 레지스트리 및 `IKEEXT`, `PolicyAgent`, `RasMan` 서비스 상태를 점검하고, 버튼 한 번(UAC 관리자 권한)으로 활성화합니다.
- **보안 저장 & `.conf` 가져오기/내보내기**
  - 비밀번호와 사전 공유 키(PSK)는 **Windows DPAPI (`CryptProtectData`)**로 암호화하여 `%APPDATA%\L2TPGuard\profiles.json`에 저장합니다.
  - WireGuard 스타일의 `.conf` 파일 가져오기/내보내기 및 텍스트 직접 편집을 지원합니다.
- **네이티브 Windows 실행 파일 + 아이콘 & 시스템 트레이**
  - Go + Windows 내장 Edge WebView2 기반 단일 `.exe` 파일로 별도 런타임 설치가 필요 없습니다.
  - 다중 해상도(16~256px) `.exe` 아이콘, 버전 정보(파일 속성), **Per-Monitor DPI V2** 매니페스트가 바이너리에 내장되어 있습니다.
  - 연결/해제 상태에 따라 색상이 변하는 안티앨리어싱 시스템 트레이 아이콘을 제공합니다.
- **Windows 시작 시 자동 실행 및 재부팅 후 자동 연결**
  - **관리자 권한(UAC) 없이** `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`에 등록되어 PC 종료·재부팅 후에도 자동으로 실행됩니다.
  - 부팅 직후 창을 띄우지 않고 **시스템 트레이로 조용히 시작**할 수 있습니다.
  - 네트워크(Wi-Fi/이더넷)가 준비되면 **마지막으로 연결했던 터널 자동 복구** 또는 **지정한 특정 터널 자동 연결**을 지원합니다.
  - 실행 파일 위치가 변경되어도 다음 실행 시 시작 프로그램 경로를 자동으로 갱신하며, 작업 관리자에서 비활성화된 상태도 UI에서 감지해 알려줍니다.

## 빌드 및 실행

```powershell
.\build.ps1
```

아이콘이나 Windows 리소스(`winres/winres.json`, `cmd/l2tpguard/rsrc_windows_amd64.syso`)를 다시 생성하면서 빌드하려면:

```powershell
.\build.ps1 -RebuildResources
```

빌드가 완료되면 `dist\L2TPGuard.exe`를 바로 실행할 수 있습니다.

## GitHub Releases 자동 배포

`dist\L2TPGuard.exe`는 Git 저장소에 커밋하지 않고, GitHub Actions([`.github/workflows/release.yml`](.github/workflows/release.yml))가 `windows-latest` 환경에서 자동으로 테스트·빌드한 뒤 Release 자산(`L2TPGuard.exe`, `SHA256SUMS.txt`)으로 첨부합니다.

버전 태그를 푸시하면 릴리스가 자동 생성됩니다.

```powershell
git tag v1.0.0
git push origin v1.0.0
```

또는 GitHub 저장소의 **Actions → Release Windows Binary → Run workflow**에서 태그를 입력해 수동으로 릴리스를 생성할 수도 있습니다.

## 참고 사항

- 분할 터널 연결 자체는 Windows `RasMan` 서비스가 라우트를 자동 설치/정리하므로 **일반 사용자 권한**으로도 동작합니다.
- 단, 최초 1회 **NAT-T 레지스트리 활성화** 시에만 UAC 관리자 권한 승인이 필요하며, NAT-T 설정을 처음 켠 경우 Windows 커널 반영을 위해 PC 재부팅이 필요합니다.
