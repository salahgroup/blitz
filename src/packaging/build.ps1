param([string]$Version = "1.1.0")
$ErrorActionPreference = "Stop"
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
$dist = "$root\dist"
if (Test-Path $dist) { Remove-Item "$dist\*" -Recurse -Force }
New-Item -ItemType Directory -Force $dist | Out-Null
Push-Location "$root\src"

function Build($os, $arch, $out, $package, $extra = "") {
    $env:GOOS = $os; $env:GOARCH = $arch; $env:CGO_ENABLED = "0"
    go build -trimpath -ldflags "-s -w -X blitz/internal/version.Number=$Version $extra" -o "$dist\$out" $package
    if ($LASTEXITCODE) { throw "build $out failed" }
}

try {
    go vet ./...
    if ($LASTEXITCODE) { throw "vet failed" }
    go test -count=1 ./...
    if ($LASTEXITCODE) { throw "tests failed" }

    Build windows amd64 "Blitz.exe" ./cmd/blitz-app "-H=windowsgui"
    Build windows amd64 "blitz-cli.exe" ./cmd/blitz
    Build linux amd64 "blitz-linux-amd64" ./cmd/blitz
    Build linux arm64 "blitz-linux-arm64" ./cmd/blitz
}
finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

$iscc = @("$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe", "C:\Program Files (x86)\Inno Setup 6\ISCC.exe") |
    Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) { throw "Inno Setup is missing: winget install JRSoftware.InnoSetup" }
& $iscc /Q "/DAppVersion=$Version" "$PSScriptRoot\installer.iss"
if ($LASTEXITCODE) { throw "installer failed" }

$sums = Get-ChildItem $dist -File | ForEach-Object { "{0}  {1}" -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower(), $_.Name }
$sums | Set-Content "$dist\SHA256SUMS.txt"
Get-ChildItem $dist -File | Select-Object Name, @{n = "MB"; e = { [math]::Round($_.Length / 1MB, 1) } }
