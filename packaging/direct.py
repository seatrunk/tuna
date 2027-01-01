"""Install a pinned Tuna ZIP or generate the same commands for the release page."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def commands(source, digest):
    """Only insert validated constants. Paths supplied by users stay in the environment."""
    if not re.fullmatch(r"[a-f0-9]{64}", digest):
        raise ValueError("Expected the complete lowercase SHA-256 of the setup ZIP")
    if re.fullmatch(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", source):
        tag = source
        url = f"https://github.com/seatrunk/tuna/releases/download/{tag}/tuna-{tag}-setup.zip"
        options = f"-qfsSL --proto '=https' --max-time 120 --max-filesize 4194304 '{url}'"
        unix = f'curl {options} -o "$zip"'
        windows = f"curl.exe {options} -o $zip"
    elif re.fullmatch(r"run-[1-9][0-9]*", source):
        tag = "dev"
        download = f"gh run download {source[4:]} -R seatrunk/tuna -n tuna-dev"
        unix = f'{download} -D "$d/incoming"'
        windows = f'{download} -D "$d\\incoming"'
    else:
        raise ValueError("Expected vMAJOR.MINOR.PATCH or run-ID")
    sh = r'''(
  set -eu
  umask 077
  unset UNZIP UNZIPOPT
  d=$(mktemp -d)
  trap 'rm -rf -- "$d"' EXIT
  trap 'exit 1' HUP INT TERM
  zip="$d/@INPUT@"
  @DOWNLOAD@ || exit 1
  if command -v sha256sum >/dev/null; then h=$(sha256sum < "$zip"); else h=$(shasum -a 256 < "$zip"); fi
  [ "${h%% *}" = '@SHA@' ] || { echo 'Tuna ZIP checksum mismatch' >&2; exit 1; }
  unzip -q "$zip" -d "$d/setup" || exit 1
  sh "$d/setup/tuna-@TAG@/install.sh"
)'''
    ps = r'''& {
  $ErrorActionPreference = 'Stop'
  $d = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
  $null = New-Item -ItemType Directory -Path $d
  try {
    $zip = "$d\@INPUT@"
    @DOWNLOAD@
    if ($LASTEXITCODE) { throw 'Tuna download failed' }
    if ((Get-Item -LiteralPath $zip).Length -gt 4194304) { throw 'Unexpected ZIP size' }
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $h = [BitConverter]::ToString($sha.ComputeHash([IO.File]::ReadAllBytes($zip))).Replace('-','') } finally { $sha.Dispose() }
    if ($h -ne '@SHA@') { throw 'Tuna ZIP checksum mismatch' }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::ExtractToDirectory($zip, "$d\setup")
    Push-Location -LiteralPath "$d\setup\tuna-@TAG@"
    try {
      & "$env:SystemRoot\System32\cmd.exe" /d /c .\install.cmd --no-pause
      if ($LASTEXITCODE) { throw 'Tuna installation failed' }
    } finally { Pop-Location }
  } finally { Remove-Item -LiteralPath $d -Recurse -Force }
}'''

    name = ("incoming/" if tag == "dev" else "") + f"tuna-{tag}-setup.zip"

    def render(template, download, path):
        return (template.replace("@DOWNLOAD@", download).replace("@TAG@", tag)
                .replace("@INPUT@", path).replace("@SHA@", digest))

    return render(sh, unix, name), render(ps, windows, name.replace("/", "\\"))


def install(source, digest, directory):
    """Agent interface. Never select another tuna executable via PATH."""
    if not directory.is_absolute():
        raise ValueError("Use an absolute installation directory")
    unix, windows = commands(source, digest)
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
    expected = "dev" if source.startswith("run-") else source
    if (info["ok"] is not True or info["command"] != "version" or info["errors"] or
            info["data"]["version"] != expected or not re.fullmatch("[a-f0-9]{40}", info["data"]["commit"])):
        raise ValueError("Unexpected Tuna identity")
    sys.stdout.buffer.write(version)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Install the specified release or Actions candidate without prompts.")
    parser.add_argument("source", help="vMAJOR.MINOR.PATCH or run-ID")
    parser.add_argument("sha256", help="approved SHA-256 of the inner setup ZIP")
    parser.add_argument("--dir", type=Path, required=True, help="absolute executable directory")
    args = parser.parse_args()
    try:
        install(args.source, args.sha256, args.dir)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        sys.exit(f"Tuna setup failed: {error}")
