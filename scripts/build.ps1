param(
    [string]$Version = "dev",
    [string]$OutputDir = "",
    [switch]$SkipTests,
    [switch]$Package
)

$ErrorActionPreference = "Stop"

$repo = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $repo "bin"
}

$exe = Join-Path $OutputDir "wg-quick-win.exe"
$commit = (git -C $repo rev-parse --short HEAD).Trim()
$dirty = (git -C $repo status --porcelain)
if ($dirty) {
    $commit = "$commit-dirty"
}
$date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")

New-Item -ItemType Directory -Force $OutputDir | Out-Null

Push-Location $repo
try {
    if (-not $SkipTests) {
        Write-Host "Running tests..."
        go test ./...
    }

    Write-Host "Building $exe"
    $ldflags = "-s -w " +
        "-X github.com/wg-quick-win/wg-quick-win/internal/buildinfo.Version=$Version " +
        "-X github.com/wg-quick-win/wg-quick-win/internal/buildinfo.Commit=$commit " +
        "-X github.com/wg-quick-win/wg-quick-win/internal/buildinfo.Date=$date"
    go build -trimpath -ldflags $ldflags -o $exe .\cmd\wg-quick-win

    $versionOutput = & $exe version 2>$null
    Write-Host "Built version:"
    Write-Host $versionOutput

    if ($Package) {
        $zip = Join-Path $OutputDir "wg-quick-win-$Version-windows-amd64.zip"
        $packageRoot = Join-Path $OutputDir "package"
        if (Test-Path $packageRoot) {
            Remove-Item -LiteralPath $packageRoot -Recurse -Force
        }
        New-Item -ItemType Directory -Force $packageRoot | Out-Null
        Copy-Item -LiteralPath $exe -Destination (Join-Path $packageRoot "wg-quick-win.exe") -Force
        Copy-Item -LiteralPath (Join-Path $repo "README.md") -Destination $packageRoot -Force
        Copy-Item -LiteralPath (Join-Path $repo "README.en.md") -Destination $packageRoot -Force
        Copy-Item -LiteralPath (Join-Path $repo "examples") -Destination $packageRoot -Recurse -Force
        if (Test-Path $zip) {
            Remove-Item -LiteralPath $zip -Force
        }
        Compress-Archive -Path (Join-Path $packageRoot "*") -DestinationPath $zip -Force
        Write-Host "Packaged $zip"
    }
} finally {
    Pop-Location
}
