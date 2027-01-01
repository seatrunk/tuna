"""Install a signed Tuna build or render the same commands for the release page."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

import signatures


# gh run download extracts before we can authenticate the Actions archive.
# Capture the original bytes instead, even on Windows PowerShell 5.1.
_API = "api repos/seatrunk/tuna/actions/artifacts/@ARTIFACT@/zip --allow-escape-sequences"
_SH_CANDIDATE = r"""gh @API@ > actions.zip || fail 'Actions download failed'
  check actions.zip '@ARCHIVE@' 33554432
  unzip -p actions.zip '@INPUT@' > "$zip" || fail 'Cannot extract setup ZIP'"""

_PS_CANDIDATE = r'''$gh = New-Object System.Diagnostics.Process
    try {
      $gh.StartInfo.FileName = Resolve-Application 'gh.exe'
      $gh.StartInfo.Arguments = '@API@'
      $gh.StartInfo.WorkingDirectory = $d
      $gh.StartInfo.UseShellExecute = $false
      $gh.StartInfo.RedirectStandardOutput = $true
      $out = [IO.File]::Create("$d\actions.zip")
      try {
        if (!$gh.Start()) { throw 'Cannot start gh' }
        $gh.StandardOutput.BaseStream.CopyTo($out)
        $gh.WaitForExit()
        if ($gh.ExitCode -ne 0) { throw 'Actions download failed' }
      } finally { $out.Dispose() }
    } finally { $gh.Dispose() }
    Confirm-Hash "$d\actions.zip" '@ARCHIVE@' 33554432
    $archive = [IO.Compression.ZipFile]::OpenRead("$d\actions.zip")
    try {
      $entry = $archive.GetEntry('@INPUT@')
      if (!$entry -or $entry.Length -gt 4194304) { throw 'Invalid setup entry' }
      [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $zip)
    } finally { $archive.Dispose() }'''


_SH = r'''(
  set -eu
  umask 077
  unset UNZIP UNZIPOPT
  export LC_ALL=C
  fail() { printf 'Tuna: %s\n' "$*" >&2; exit 1; }
  case "${TUNA_PROOF:-}" in /*) ;; *) fail 'Set TUNA_PROOF to an absolute directory' ;; esac
  [ -d "$TUNA_PROOF" ] && [ ! -L "$TUNA_PROOF" ] || fail 'Invalid proof directory'
  proof=$(cd -P "$TUNA_PROOF" && pwd -P) || exit 1
  cd / || exit 1
  case ":$PATH:" in
    *":$proof:"*|*":$proof/"*|*":$TUNA_PROOF:"*|*":$TUNA_PROOF/"*) fail 'Keep the proof out of PATH' ;;
  esac
  case "${TMPDIR:-/tmp}" in /*) ;; *) fail 'Use an absolute TMPDIR' ;; esac
  tmp=$(cd -P "${TMPDIR:-/tmp}" && pwd -P) || exit 1
  case "$tmp/" in "$proof/"*) fail 'Keep temporary files outside the proof' ;; esac
  d=$(mktemp -d "$tmp/tuna.XXXXXXXX") || exit 1
  trap 'rm -rf -- "$d"' EXIT
  trap 'exit 1' HUP INT TERM
  cd "$d" || exit 1
  for f in tuna-v2.txt tuna-v2.sig tuna-mldsa87.pub.pem; do
    src="$proof/$f"
    [ -f "$src" ] && [ ! -L "$src" ] || fail "Missing or unsafe $f"
    head -c 16385 < "$src" > "$f" || exit 1
    [ "$(wc -c < "$f")" -le 16384 ] || fail "Oversized $f"
  done
  [ "$(wc -c < tuna-v2.sig)" -eq @SIGSIZE@ ] || fail 'Invalid signature size'
  check() {
    [ "$(wc -c < "$1")" -le "$3" ] || fail "Oversized $1"
    if command -v sha256sum >/dev/null; then
      h=$(sha256sum < "$1") || exit 1
    else
      h=$(shasum -a 256 < "$1") || exit 1
    fi
    [ "${h%% *}" = "$2" ] || fail "SHA-256 mismatch: $1"
  }
  check tuna-v2.txt '@MANIFEST@' 16384
  v=$(openssl version) || fail 'OpenSSL 3.5+ required'
  printf '%s\n' "$v" | awk -F '[ .]' '
    /^OpenSSL [0-9]+\.[0-9]+\./ && ($2>3 || ($2==3 && $3>=5)) {ok=1}
    END {exit !ok}
  ' || fail 'OpenSSL 3.5+ required'
  openssl pkey -pubin -in tuna-mldsa87.pub.pem -pubout -outform DER -out spki.der </dev/null || exit 1
  check spki.der '@PIN@' 16384
  openssl pkeyutl -verify -rawin -pubin -keyform DER -inkey spki.der -pkeyopt context-string:@CONTEXT@ -in tuna-v2.txt -sigfile tuna-v2.sig </dev/null || fail 'Invalid signature'
  expected='@SHA@'
  printf '%b' '@HEADER@' > expected.txt || exit 1
  head -c @HLEN@ tuna-v2.txt > header.txt || exit 1
  cmp -s expected.txt header.txt || fail 'Wrong manifest identity'
  awk -v sha="$expected" '
    $2=="@INPUT@" {n++; if ($0!=sha "  @INPUT@") exit 1}
    END {if(n!=1) exit 1}
  ' tuna-v2.txt || fail 'Wrong setup record'
  zip="$d/@INPUT@"
  @DOWNLOAD@
  check "$zip" "$expected" 4194304
  unzip -q "$zip" -d "$d/setup" || exit 1
  sh "$d/setup/tuna-@TAG@/install.sh"
)'''


_PS = r'''& {
  $ErrorActionPreference = 'Stop'
  if ($env:TUNA_PROOF -notmatch '^[A-Za-z]:[\\/]') { throw 'Set TUNA_PROOF to an absolute local directory' }
  $proof = [IO.Path]::GetFullPath($env:TUNA_PROOF).TrimEnd('\')
  if ($proof.Length -le 2 -or ([IO.File]::GetAttributes($proof) -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'Unsafe proof directory'
  }
  $locations = ($env:PATH -split ';') + [IO.Path]::GetTempPath() + $PWD.Path
  foreach ($dir in $locations) {
    if (!$dir) { continue }
    $location = [IO.Path]::GetFullPath($dir.Trim('"')) + '\'
    if ($location.StartsWith($proof + '\', [StringComparison]::OrdinalIgnoreCase)) {
      throw 'Keep the proof separate from PATH, temporary files and the working directory'
    }
  }
  function Resolve-Application($name) {
    $app = Get-Command -Name $name -CommandType Application -ErrorAction Stop | Select-Object -First 1
    if (!$app.Path) { throw "Missing application: $name" }
    return $app.Path
  }
  function Confirm-Hash($file, $expected, $limit) {
    if ((Get-Item -LiteralPath $file).Length -gt $limit) { throw "Oversized file: $file" }
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $h = [BitConverter]::ToString($sha.ComputeHash([IO.File]::ReadAllBytes($file))).Replace('-','') } finally { $sha.Dispose() }
    if ($h -ne $expected) { throw "SHA-256 mismatch: $file" }
  }
  $d = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
  $null = New-Item -ItemType Directory -Path $d
  try {
    foreach ($f in 'tuna-v2.txt','tuna-v2.sig','tuna-mldsa87.pub.pem') {
      $src = "$proof\$f"
      if ([IO.File]::GetAttributes($src) -band [IO.FileAttributes]::ReparsePoint) { throw "Unsafe $f" }
      if ((Get-Item -LiteralPath $src).Length -gt 16384) { throw "Oversized $f" }
      [IO.File]::WriteAllBytes("$d\$f", [IO.File]::ReadAllBytes($src))
    }
    if ((Get-Item -LiteralPath "$d\tuna-v2.sig").Length -ne @SIGSIZE@) { throw 'Invalid signature size' }
    Confirm-Hash "$d\tuna-v2.txt" '@MANIFEST@' 16384
    $openssl = Resolve-Application 'openssl.exe'
    $v = & $openssl version
    if ($LASTEXITCODE -ne 0 -or !($v -cmatch '^OpenSSL ([0-9]+\.[0-9]+)\.') -or [version]($Matches[1]) -lt [version]'3.5') {
      throw 'OpenSSL 3.5+ required'
    }
    & $openssl pkey -pubin -in "$d\tuna-mldsa87.pub.pem" -pubout -outform DER -out "$d\spki.der"
    if ($LASTEXITCODE -ne 0) { throw 'Invalid public key' }
    Confirm-Hash "$d\spki.der" '@PIN@' 16384
    & $openssl pkeyutl -verify -rawin -pubin -keyform DER -inkey "$d\spki.der" -pkeyopt context-string:@CONTEXT@ -in "$d\tuna-v2.txt" -sigfile "$d\tuna-v2.sig"
    if ($LASTEXITCODE -ne 0) { throw 'Invalid signature' }
    $expected = '@SHA@'
    $message = [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes("$d\tuna-v2.txt"))
    if (!$message.StartsWith("@HEADER@", [StringComparison]::Ordinal)) { throw 'Wrong manifest identity' }
    $rows = @($message.Split("`n") | Where-Object { $_.EndsWith('  @INPUT@', [StringComparison]::Ordinal) })
    if ($rows.Count -ne 1 -or !$rows[0].Equals("$expected  @INPUT@")) { throw 'Wrong setup record' }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = "$d\@INPUT@"
    @DOWNLOAD@
    Confirm-Hash $zip $expected 4194304
    [IO.Compression.ZipFile]::ExtractToDirectory($zip, "$d\setup")
    Push-Location -LiteralPath "$d\setup\tuna-@TAG@"
    try {
      & "$env:SystemRoot\System32\cmd.exe" /d /c .\install.cmd --no-pause
      if ($LASTEXITCODE) { throw 'Tuna installation failed' }
    } finally { Pop-Location }
  } finally { Remove-Item -LiteralPath $d -Recurse -Force }
}'''


def commands(identity: signatures.Identity, digest, manifest_sha):
    """Render only validated constants. Local paths stay in the environment."""
    if not isinstance(identity, signatures.Identity):
        raise ValueError("Expected a validated Tuna identity")
    for value in (digest, manifest_sha):
        if not isinstance(value, str) or not re.fullmatch(r"[a-f0-9]{64}", value):
            raise ValueError("Expected complete lowercase SHA-256 digests")
    tag = identity.version
    name = f"tuna-{tag}-setup.zip"
    if identity.channel == "candidate":
        unix, windows = _SH_CANDIDATE, _PS_CANDIDATE
    else:
        url = f"https://github.com/seatrunk/tuna/releases/download/{tag}/{name}"
        options = f"-qfsSL --proto '=https' --max-time 120 --max-filesize 4194304 '{url}'"
        unix = f'curl {options} -o "$zip" || exit 1'
        windows = f"curl.exe {options} -o $zip\n    if ($LASTEXITCODE) {{ throw 'Tuna download failed' }}"

    def render(template, download, newline):
        values = {
            "TAG": tag, "INPUT": name, "SHA": digest, "MANIFEST": manifest_sha,
            "PIN": signatures.PIN, "SIGSIZE": str(signatures.SIGNATURE_SIZE),
            "CONTEXT": identity.context, "ARCHIVE": identity.archive, "ARTIFACT": identity.artifact,
            "HEADER": identity.header.decode("ascii").replace("\n", newline), "HLEN": str(len(identity.header)),
        }
        template = template.replace("@DOWNLOAD@", download).replace("@API@", _API)
        return re.sub(r"@([A-Z]+)@", lambda m: values[m[1]], template)

    return render(_SH, unix, r"\n"), render(_PS, windows, "`n")


def install(identity, digest, manifest_sha, directory):
    """Agent interface. Never select another tuna executable via PATH."""
    if not directory.is_absolute():
        raise ValueError("Use an absolute installation directory")
    proof = Path(os.environ.get("TUNA_PROOF", ""))
    dest = directory.resolve()
    if not proof.is_absolute() or proof.resolve() in (dest, *dest.parents):
        raise ValueError("Set TUNA_PROOF to an absolute directory separate from the installation")
    unix, windows = commands(identity, digest, manifest_sha)
    if os.name == "nt":
        ps = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
        launch = [ps, "-NoProfile", "-NonInteractive", "-Command", windows]
        binary = directory / "tuna.exe"
    else:
        launch = ["/bin/sh", "-c", unix]
        binary = directory / "tuna"
    env = dict(os.environ, TUNA_INSTALL_DIR=str(directory), GH_PROMPT_DISABLED="1")
    subprocess.run(launch, env=env, stdin=subprocess.DEVNULL, stdout=sys.stderr, check=True, timeout=240)
    version = subprocess.check_output([binary, "version"], stdin=subprocess.DEVNULL, timeout=30)
    info = json.loads(version)
    if (info["ok"] is not True or info["command"] != "version" or info["errors"] != [] or
            info["data"]["version"] != identity.version or info["data"]["commit"] != identity.commit):
        raise ValueError("Unexpected Tuna identity")
    sys.stdout.buffer.write(version)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Install a signed release or Actions candidate without prompts.")
    parser.add_argument("source", help="vMAJOR.MINOR.PATCH or run-ID")
    parser.add_argument("sha256", help="approved SHA-256 of the inner setup ZIP")
    parser.add_argument("commit", help="full expected commit")
    parser.add_argument("attempt", help="run attempt or - for releases")
    parser.add_argument("artifact", help="Actions artifact ID or - for releases")
    parser.add_argument("archive", help="Actions archive SHA-256 or - for releases")
    parser.add_argument("manifest_sha", help="approved SHA-256 of tuna-v2.txt")
    parser.add_argument("--dir", type=Path, required=True, help="absolute executable directory")
    args = parser.parse_args()
    try:
        identity = signatures.Identity(args.source, args.commit, args.attempt, args.artifact, args.archive)
        install(identity, args.sha256, args.manifest_sha, args.dir)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        sys.exit(f"Tuna setup failed: {error}")
