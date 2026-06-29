$ErrorActionPreference = "Stop"

$repo = Split-Path -Parent $PSScriptRoot
$binDir = Join-Path $repo "bin"
$exe = Join-Path $binDir "wg-quick-win.exe"

New-Item -ItemType Directory -Force $binDir | Out-Null

Write-Host "Running unit tests..."
Push-Location $repo
try {
    go test ./...

    Write-Host "Building CLI..."
    go build -o $exe .\cmd\wg-quick-win

    Write-Host "Checking CLI help..."
    & $exe --help | Out-Host

    Write-Host ""
    Write-Host "Integration preflight complete."
    Write-Host "Next: copy the binary and examples into C:\opt\bin\wg-quick-win, edit real keys, then run PowerShell as Administrator to install/start the service."
} finally {
    Pop-Location
}
