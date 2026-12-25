param(
    [switch]$RebuildResources
)

$ErrorActionPreference = "Stop"

$sysoPath = "cmd\l2tpguard\rsrc_windows_amd64.syso"
if ($RebuildResources -or -not (Test-Path $sysoPath)) {
    Write-Host "[0/3] Generating app icon and Windows resources ($sysoPath)..." -ForegroundColor Cyan
    go run ./tools/genicon
    if ($LASTEXITCODE -ne 0) { throw "Failed to generate icon assets." }
    go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out cmd/l2tpguard/rsrc --arch amd64
    if ($LASTEXITCODE -ne 0) { throw "Failed to compile Windows resources (.syso)." }
}

Write-Host "[1/3] Running unit & Windows API tests..." -ForegroundColor Cyan
go test -v ./...
if ($LASTEXITCODE -ne 0) { throw "Tests failed." }

Write-Host "[2/3] Building standalone Windows GUI binary (dist\L2TPGuard.exe)..." -ForegroundColor Cyan
New-Item -ItemType Directory -Force -Path "dist" | Out-Null
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-H=windowsgui -s -w" -o "dist\L2TPGuard.exe" .\cmd\l2tpguard
if ($LASTEXITCODE -ne 0) { throw "Build failed." }

$info = Get-Item "dist\L2TPGuard.exe"
Write-Host "[3/3] Build complete: $($info.FullName) ($([Math]::Round($info.Length / 1MB, 2)) MB)" -ForegroundColor Green
