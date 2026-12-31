$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

switch ($env:TUNA_TARGET) {
    'windows-amd64' { $arch = 'amd64'; $component = 'x86.x64' }
    'windows-arm64' { $arch = 'arm64'; $component = 'ARM64' }
    default { throw 'Expected a native Windows target' }
}

$installer = Join-Path ([Environment]::GetFolderPath([Environment+SpecialFolder]::ProgramFilesX86)) 'Microsoft Visual Studio\Installer'
$vswhere = Join-Path $installer 'vswhere.exe'
$installation = & $vswhere -latest -products '*' -requires "Microsoft.VisualStudio.Component.VC.Tools.$component" -property installationPath
if (-not $installation) { throw "Missing Visual Studio $arch tools" }
$devcmd = Join-Path $installation 'Common7\Tools\VsDevCmd.bat'

# Keep the environment local to this process. No environment file or secrets
# are copied to the repository, runner logs or build artifacts.
$command = 'call "{0}" -no_logo -arch={1} -host_arch={1} && set' -f $devcmd, $arch
$lines = cmd.exe /d /c $command
if ($LASTEXITCODE -ne 0) { throw 'Visual Studio environment setup failed' }
foreach ($line in $lines) {
    if ($line -match '^([^=]+)=(.*)$') {
        [Environment]::SetEnvironmentVariable($Matches[1], $Matches[2], 'Process')
    }
}
if ($env:VSCMD_ARG_TGT_ARCH -ne $arch -or -not $env:VCToolsInstallDir) {
    # Visual Studio reports x64 for the amd64 selector on some versions.
    if ($arch -ne 'amd64' -or $env:VSCMD_ARG_TGT_ARCH -ne 'x64' -or -not $env:VCToolsInstallDir) {
        throw 'Unexpected Visual Studio architecture'
    }
}
python packaging/distribution.py build out
if ($LASTEXITCODE -ne 0) { throw 'Packaging failed' }
