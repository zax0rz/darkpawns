# Use only on a disposable CI account. Refuse an existing installation.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_OS -ne 'Windows') { throw 'Use a Windows runner' }
Set-Location "$PSScriptRoot\..\out"
$folder = Join-Path $env:LOCALAPPDATA 'Programs\Dark Pawns Observer'
if (Test-Path $folder) { throw 'Existing Observer installation' }
$hashes = @(Get-ChildItem *-windows-*.sha256)
if ($hashes.Count -ne 1) { throw 'Expected one checksum manifest' }
foreach ($line in Get-Content -LiteralPath $hashes[0].FullName) {
    $sha, $file = $line -split '  ', 2
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash -ne $sha) {
        throw "Checksum mismatch for $file"
    }
}
function Invoke-ObserverCheck([string]$Program, [string]$Option) {
    $process = Start-Process -FilePath $Program -ArgumentList $Option -Wait -PassThru
    if ($process.ExitCode -ne 0) { throw "Failed to run $Program" }
}
$setup = Get-Item -Path '*-setup.exe'
Invoke-ObserverCheck $setup.FullName '/S'
try {
    if (!(Test-Path "$folder\NOTICES.txt")) { throw 'Missing licenses' }
    Invoke-ObserverCheck "$folder\Dark Pawns Observer.exe" '--smoke'
} finally {
    Invoke-ObserverCheck "$folder\Uninstall.exe" '/S'
}
if (Test-Path "$folder\Dark Pawns Observer.exe") { throw 'Uninstall failed' }
