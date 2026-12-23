# Builds BurrowOlympus.exe and burrow.exe into dist\windows. The app needs only Windows itself; burrow.exe needs Go (go.dev).
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root 'dist\windows'
$version = (Get-Content (Join-Path $root 'VERSION')).Trim()
New-Item -ItemType Directory -Force $out | Out-Null
$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
& $csc /nologo /target:winexe /optimize+ /codepage:65001 /platform:x64 /r:System.Web.Extensions.dll /r:System.Windows.Forms.dll /r:System.Drawing.dll `
  "/win32icon:$PSScriptRoot\icon.ico" "/win32manifest:$PSScriptRoot\app.manifest" "/out:$out\BurrowOlympus.exe" "$PSScriptRoot\Burrow.cs"
if ($LASTEXITCODE -ne 0) { throw 'The app did not compile' }
Push-Location (Join-Path $root 'agent')
try {
  $env:CGO_ENABLED = '0'
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out\burrow.exe" .
  if ($LASTEXITCODE -ne 0) { throw 'burrow.exe did not compile' }
} finally { Pop-Location }
Write-Output $out
