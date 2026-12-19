# Build the QSICK launcher.
#
# Plain `go build -o build\SSH-QSICKmanager-Linux.exe` fails while the launcher is running:
# Windows does not let us overwrite a running exe, and go leaves the old file as
# "SSH-QSICKmanager-Linux.exe~" behind, reporting only "Access is denied". This script stops
# the running launcher first, builds to a staging name, then swaps it in with retries.
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads a .ps1 without a BOM as
# the system ANSI codepage, and non-ASCII bytes break parsing.

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

$buildDir = Join-Path $root "build"
$target = Join-Path $buildDir "SSH-QSICKmanager-Linux.exe"
$staging = Join-Path $buildDir "SSH-QSICKmanager-Linux.new.exe"
$leftover = Join-Path $buildDir "SSH-QSICKmanager-Linux.exe~"

function Write-Step([string]$text) { Write-Host "==> $text" }

# 1) Go toolchain
$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) {
    $fallback = "C:\Program Files\Go\bin\go.exe"
    if (Test-Path $fallback) {
        $env:Path = "C:\Program Files\Go\bin;$env:Path"
        $go = Get-Command go
    }
}
if (-not $go) {
    Write-Error "go not found: install Go 1.27+ or add C:\Program Files\Go\bin to PATH."
    exit 1
}
Write-Step ("go " + (& go version))
if (-not $env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,https://goproxy.io,direct" }

# 2) Stop a running launcher, otherwise the exe is locked
$running = Get-Process "SSH-QSICKmanager" -ErrorAction SilentlyContinue
if ($running) {
    Write-Step ("stopping running launcher: " + (($running | ForEach-Object { $_.Id }) -join ", "))
    $running | Stop-Process -Force
    Start-Sleep -Milliseconds 800
}

# 3) Remove leftovers from a previous failed build
if (Test-Path $leftover) {
    Remove-Item $leftover -Force
    Write-Step "removed leftover SSH-QSICKmanager-Linux.exe~"
}
if (Test-Path $staging) {
    Remove-Item $staging -Force
}
New-Item -ItemType Directory -Force $buildDir | Out-Null

# 4) Windows resources: icon + admin manifest (rsrc.syso). Committed, but regenerate
#    when missing or when app.manifest is newer (the manifest is what makes the exe
#    always request administrator rights).
$icon = Join-Path $root "assets\qsick.ico"
$manifest = Join-Path $root "app.manifest"
$syso = Join-Path $root "rsrc.syso"
$needSyso = -not (Test-Path $syso)
if (-not $needSyso -and (Test-Path $manifest)) {
    $needSyso = (Get-Item $manifest).LastWriteTime -gt (Get-Item $syso).LastWriteTime
}
if ($needSyso -and (Test-Path $icon) -and (Test-Path $manifest)) {
    Write-Step "generating rsrc.syso (icon + admin manifest)"
    & go run github.com/akavel/rsrc@latest -ico $icon -manifest $manifest -o $syso
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $syso)) {
        Write-Error "cannot generate rsrc.syso: go run github.com/akavel/rsrc failed"
        exit 1
    }
}

# 5) Build into the staging file
Write-Step "go build (windowsgui, stripped)"
& go build -trimpath -ldflags "-H=windowsgui -s -w" -o $staging .
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $staging)) {
    Write-Error ("build failed, go build exit code " + $LASTEXITCODE)
    exit 1
}

# 6) Swap it in (retry for a few seconds in case antivirus holds the target)
$swapped = $false
for ($i = 1; $i -le 5; $i++) {
    try {
        Move-Item -Path $staging -Destination $target -Force
        $swapped = $true
        break
    } catch {
        if ($i -eq 5) {
            Write-Error ("cannot write " + $target + ": " + $_.Exception.Message)
            exit 1
        }
        Start-Sleep -Milliseconds 400
    }
}
if (-not $swapped) { exit 1 }

# 7) Report
$file = Get-Item $target
$bytes = [System.IO.File]::ReadAllBytes($target)
$pe = [BitConverter]::ToInt32($bytes, 0x3C)
$subsystem = [BitConverter]::ToUInt16($bytes, $pe + 0x5C)
$kind = if ($subsystem -eq 2) { "GUI" } else { "Console" }
Write-Step ("done: " + $target)
Write-Host ("     " + [math]::Round($file.Length / 1MB, 1) + " MB  " + $file.LastWriteTime + "  Subsystem=" + $subsystem + " (" + $kind + ")")
