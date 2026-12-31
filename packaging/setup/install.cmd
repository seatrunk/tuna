@echo off
setlocal EnableExtensions DisableDelayedExpansion
rem Offline installer for Tuna @VERSION@. All paths are passed as data.
set "TUNA_BUNDLE=%~dp0"
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -NonInteractive -Command ^
  "$ErrorActionPreference = 'Stop';" ^
  "$arch = [Environment]::GetEnvironmentVariable('PROCESSOR_ARCHITECTURE','Machine');" ^
  "if (!$arch) { $arch = $env:PROCESSOR_ARCHITEW6432 };" ^
  "if (!$arch) { $arch = $env:PROCESSOR_ARCHITECTURE };" ^
  "switch ($arch) {" ^
  "  'AMD64' { $target = 'windows-amd64'; $expected = '@WINDOWS_AMD64@' }" ^
  "  'ARM64' { $target = 'windows-arm64'; $expected = '@WINDOWS_ARM64@' }" ^
  "  default { throw 'Tuna requires Windows x64 or ARM64.' }" ^
  "};" ^
  "$src = [IO.Path]::Combine($env:TUNA_BUNDLE,'bin',$target,'tuna.exe');" ^
  "$dir = $env:TUNA_INSTALL_DIR;" ^
  "if (!$dir) { $dir = [IO.Path]::Combine($env:LOCALAPPDATA,'@WINDOWS_DIR@') };" ^
  "if ($dir -notmatch '^[A-Za-z]:[\\/]') { throw 'Use an absolute local path for TUNA_INSTALL_DIR.' };" ^
  "$dst = [IO.Path]::Combine($dir,'tuna.exe');" ^
  "function Confirm-Binary([string] $file) {" ^
  "  if (![IO.File]::Exists($file)) { throw ('Missing file. Extract the entire ZIP first. ' + $file) };" ^
  "  if ([IO.File]::GetAttributes($file) -band [IO.FileAttributes]::ReparsePoint) { throw ('Unexpected link at ' + $file) };" ^
  "  $sha = [Security.Cryptography.SHA256]::Create();" ^
  "  try {" ^
  "    $stream = [IO.File]::OpenRead($file);" ^
  "    try { $actual = [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-','') } finally { $stream.Dispose() }" ^
  "  } finally { $sha.Dispose() };" ^
  "  if ($actual -ne $expected) { throw ('SHA-256 mismatch at ' + $file) }" ^
  "};" ^
  "Confirm-Binary $src;" ^
  "if ([IO.File]::Exists($dst) -or [IO.Directory]::Exists($dst)) {" ^
  "  try { Confirm-Binary $dst } catch { throw ('Keeping existing ' + $dst + '. Choose another TUNA_INSTALL_DIR.') }" ^
  "} else {" ^
  "  [void][IO.Directory]::CreateDirectory($dir);" ^
  "  $tmp = [IO.Path]::Combine($dir,[IO.Path]::GetRandomFileName());" ^
  "  [IO.File]::Copy($src,$tmp);" ^
  "  try { Confirm-Binary $tmp; [IO.File]::Move($tmp,$dst) } catch { [IO.File]::Delete($tmp); throw }" ^
  "};" ^
  "Write-Host ('Tuna @VERSION@ (@SHORT@) installed at ' + $dst);" ^
  "Write-Host ('Add this folder to your user Path for new terminals: ' + $dir);" ^
  "Write-Host 'See INSTALL.txt for the PowerShell command to use now.'"
set "result=%ERRORLEVEL%"
if /i not "%~1"=="--no-pause" pause
exit /b %result%
