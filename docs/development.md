# 개발 및 릴리스 (Development & Release)

로컬 빌드, 아이콘/리소스 재생성, 테스트 및 GitHub Actions 자동 배포 절차를 정리합니다.

## 사전 요구 사항

- **OS**: Windows 10 / 11 (x64)
- **Go**: `1.27.5` 이상 (`go.mod` 기준)
- **PowerShell**: Windows PowerShell 5.1 또는 PowerShell 7+ (`pwsh`)
- **네트워크** (최초 1회): Go 모듈 및 `go-winres` 다운로드

## 로컬 빌드

```powershell
.\build.ps1
```

실행 순서:

1. `cmd\l2tpguard\rsrc_windows_amd64.syso`가 없을 경우 아이콘과 Windows 리소스를 자동 생성
2. `go test -v ./...`로 전체 단위 테스트 실행
3. `CGO_ENABLED=0 GOOS=windows GOARCH=amd64`로 `dist\L2TPGuard.exe` 단일 GUI 바이너리 빌드 (`-trimpath -ldflags="-H=windowsgui -s -w"`)

## 아이콘 및 Windows 리소스 재생성

앱 아이콘([`tools/genicon/main.go`](../tools/genicon/main.go))이나 버전·매니페스트 설정([`winres/winres.json`](../winres/winres.json))을 변경한 경우 `-RebuildResources` 스위치를 붙여 빌드합니다.

```powershell
.\build.ps1 -RebuildResources
```

수동으로 단계별 실행하려면:

```powershell
go run ./tools/genicon
go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out cmd/l2tpguard/rsrc --arch amd64
```

내장되는 리소스:

- `RT_GROUP_ICON` (`#1`): `16, 24, 32, 48, 64, 128, 256px` 다중 해상도 PNG 아이콘
- `RT_MANIFEST` (`#1`): `asInvoker`, `per monitor v2` DPI 인식, `common-controls-v6`, `long-path-aware`
- `RT_VERSION` (`#1`): `ProductName`, `FileDescription`, `OriginalFilename`, `FileVersion`, `ProductVersion`

## 테스트

### 단위 테스트

```powershell
go test -v ./...
```

포함되는 주요 검증:

- `internal/cidr`: CIDR 정규화, 전체 터널 판별, 잘못된 입력 오류 처리, DNS 목록 파싱
- `internal/config`: DPAPI 암호화 왕복, 프로필/설정 저장·복원, `.conf` 왕복, 레거시 기본값, 시작 대상 터널 결정
- `internal/vpn`: `MIB_IPFORWARD_ROW2` 구조체 크기(104바이트), RAS 연결 열거 및 오류 문자열, 커널 라우트 조회, 시스템 진단, `rasphone.pbk` 섹션 패치
- `internal/winui`: 자동 시작 명령어 포맷/파싱, 런치 인자 감지, 임시 `go run` 경로 필터, Per-Monitor DPI 스케일링

### Windows RAS 통합 테스트 (선택)

실제 사용자 `rasphone.pbk`에 테스트용 VPN 프로필(`L2TPGuard_selftest99`)을 생성·검증한 뒤 삭제합니다.

```powershell
$env:L2TPGUARD_INTEGRATION = "1"
go test -v ./internal/vpn -run TestSyncAndDeleteWindowsVPNProfile
```

## GitHub Releases 자동 배포

[`.github/workflows/release.yml`](../.github/workflows/release.yml)이 `windows-latest` 러너에서 자동으로 빌드·테스트·배포합니다.

### 사용 액션

- `actions/checkout@v7`
- `actions/setup-go@v7` (`go-version-file: go.mod`, `check-latest: true`, `cache: true`)
- `softprops/action-gh-release@v3`

### 릴리스 트리거

1. **태그 푸시** (권장):
   ```powershell
   git tag v1.0.0
   git push origin v1.0.0
   ```
2. **수동 실행**: GitHub 저장소 **Actions → Release Windows Binary → Run workflow**에서 태그(예: `v1.0.0`)를 입력해 실행합니다.

### 워크플로 동작

1. 태그에서 버전을 파싱해 `winres/winres.json`의 매니페스트 및 파일/제품 버전을 갱신합니다.
2. `.\build.ps1 -RebuildResources`로 리소스 재생성, 테스트, `dist\L2TPGuard.exe` 빌드를 수행합니다.
3. `dist\SHA256SUMS.txt`를 생성합니다.
4. `generate_release_notes: true`로 GitHub Release를 만들고 `L2TPGuard.exe`와 `SHA256SUMS.txt`를 첨부합니다.
