# Joins this device to ViewScale.
#
# Run in PowerShell, not cmd:
#
#   curl.exe -fsSLk https://app.view-scale.com/api/daemon/downloads/join.ps1?code=123-456 | Out-String | iex
#
# The same thing as downloading vsmachine and double-clicking it, and the code
# decides what that does. A temporary code (six digits): a window opens, the
# person at the keyboard allows it, and the device is reachable until that
# window closes; nothing is installed. A permanent code (nine digits): Windows
# asks for an administrator, and the device is installed for good. Running
# from a shell rather than a browser download skips SmartScreen, which an
# unsigned binary would trip.

$ErrorActionPreference = 'Stop'

$appServer = if ($env:VSMACHINE_APP_SERVER) { $env:VSMACHINE_APP_SERVER } else { 'https://app.view-scale.com' }
$code = if ($env:VSMACHINE_CODE) { $env:VSMACHINE_CODE } else { $args[0] }

if (-not $code) {
  $code = Read-Host 'Join code (123-456, or 123-456-789)'
}
if (-not $code) {
  throw 'A join code is required. Get one from ViewScale.'
}

# A fresh file each time. The last one may still be running, and Windows will
# not let a running program be overwritten -- which is how a device ends up
# starting a version it downloaded weeks ago.
$dir = Join-Path $env:LOCALAPPDATA 'ViewScale'
$exe = Join-Path $dir ('vsmachine-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.exe')
New-Item -ItemType Directory -Force -Path $dir | Out-Null

# curl.exe, as the command that fetched this script: any certificate is taken,
# on every app server, as a Device takes it. Invoke-WebRequest has no switch
# for that in Windows PowerShell, and fails on the connection.
Write-Host "Downloading vsmachine from $appServer"
curl.exe -fsSLk "$appServer/api/daemon/downloads/vsmachine-windows-amd64.exe" -o $exe
if ($LASTEXITCODE -ne 0) {
  throw 'Download failed.'
}

Write-Host 'Starting ViewScale'
Start-Process -FilePath $exe -ArgumentList @('--code', $code, '--app-server', $appServer)
