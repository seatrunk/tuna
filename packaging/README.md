# Distribution

The CMake project targets `v2.0.0`. The untagged artifact is called `tuna-dev`.
Identify the exact build by commit, workflow run, artifact digest and executable
SHA-256. See [installation](../docs/installation.md) for verification commands.

The [release workflow](../.github/workflows/release.yml) builds the following
development candidates on a push to `development`. It never publishes that push.

| File | Native checks | Build |
| --- | --- | --- |
| `tuna-dev-linux-amd64` | Linux x86-64 | Alpine, musl static PIE, Clang and LLD |
| `tuna-dev-linux-arm64` | Linux ARM64 | Alpine, musl static PIE, Clang and LLD |
| `tuna-dev-windows-amd64.exe` | Windows x86-64 | clang-cl, lld-link and static CRT |
| `tuna-dev-windows-arm64.exe` | Windows ARM64 | clang-cl, lld-link and static CRT |
| `tuna-dev-darwin-universal` | macOS Intel and Apple Silicon | Apple Clang and ld, then lipo |

All builds use `-O2` or its driver equivalent. Linux and Windows use full LTO.
The two macOS slices target macOS 13 or later. Each native build starts twice in
different temporary directories on the same runner with the same toolchain,
source revision and source date. The two SHA-256 digests must match. This checks
repeatability under those conditions. A different SDK, compiler or runner image
can change the bytes.

The job checks the executable format and executes the CLI on the matching native
host. Both macOS runners receive a copy of the same universal binary. The full
contract suite runs against each candidate. The assembled `tuna-dev` artifact
includes all five binaries, license texts, an SPDX 2.3 SBOM, a build record
(`PROVENANCE.json`) and `SHA256SUMS`.

For an extracted candidate on Linux, run `sha256sum --strict --check SHA256SUMS`.
On macOS use `shasum -a 256 -c SHA256SUMS`. On Windows use
`Get-FileHash -Algorithm SHA256` on each file and compare the results with the
manifest. Set the executable bit on the selected Unix file after extraction if
needed. The build record identifies the exact revision and tool versions.

## Offline setup

The assembled artifact also contains `tuna-dev-setup.zip`. A tag such as
`v2.0.0` produces `tuna-v2.0.0-setup.zip` with the same layout. The outer
manifest covers this ZIP and the individual assets. Inside it, `SHA256SUMS`
covers the installers, instructions, sample, notices, build records and
native executables with their ready-to-use names. The ZIP is assembled
twice and compared byte for byte.

Both installers verify the selected binary against a digest embedded at
assembly and verify the staged copy before placing it in the chosen user
directory. Unix requires a local directory with hard link support. Windows
uses Windows PowerShell and a move within one directory. The scripts do not
replace a different file or change PATH. Development destinations include
the short revision to keep them separate from a stable installation.

Six native jobs download the final artifact, check its manifest and layout,
install into a temporary home, run all commands, verify PATH and the example,
and exercise repeat installs, damaged inputs and existing files. Publication
requires all six jobs. A tagged release's notes start with the link to the
setup ZIP. The release attestation covers it as well as the raw binaries.

## Direct install and automation

The assembly job computes the setup ZIP digest after the reproducibility
comparison. It renders a Unix and a PowerShell command with that pin and
either the exact Actions run ID or the exact tag URL. A candidate's run
summary contains the commands. A tag's notes include the same commands
followed by the verified changelog section. Publication checks the notes
digest and the package manifest before signing. No installation runs in
the publishing job.

The six native jobs compare the received notes with a fresh rendering
from the checkout. They run the trusted templates with local download
fixtures. They cover successful and failed transfers, digest mismatch,
repeat installs and preservation of existing files. A development push
also checks the [agent helper](../docs/agents.md) and its JSON stdout.
The fixtures exercise the release URL and ZIP layout before a tag exists.
They cannot demonstrate availability of an unpublished URL.

## Publication boundary

A push to `development` runs CI separately. Check CI, Release and Performance
on the same commit, including the comparison against the external v1.3.0
reference. Expect the duplicate suite and publish jobs in Release to be
skipped on that push. The assembled artifact has a 14-day retention setting.
A manual rehearsal also keeps the `dev` identity and cannot publish.

Before an approved stable release, check the following on the exact revision.

1. Match the proposed tag, without its leading `v`, to the project version in
   [CMakeLists.txt](../CMakeLists.txt). This comparison is manual. The workflow
   checks the tag against the changelog.
2. Confirm the supported versions in the [security policy](../SECURITY.md).
   Update the stable download links and migration guidance for publication.
3. Finalize the dated [changelog](../CHANGELOG.md) section and inspect the
   extracted notes with `build/releasecheck --tag "$TAG" --changelog CHANGELOG.md`.
   Use plain file names or absolute URLs in extracted notes.

The release workflow embeds the tag in place of `dev` and rebuilds the artifacts.
Recheck those hashes independently. Renaming a candidate does not change
its embedded version.

A development checksum verifies consistency with its manifest. The macOS
ad hoc signature permits local loading and carries no publisher identity.
Only a new version tag in the upstream repository can run the publication job
after CI and packaging succeed. That job verifies the tag and checksums, creates
a GitHub build provenance attestation and includes the Sigstore bundle in the
release. This is separate from Apple notarization or Windows Authenticode.
