# Distribution

The CMake project targets `v2.0.0`. The untagged artifact is called `tuna-dev`.
Identify the exact build by commit, workflow run and attempt, artifact ID,
archive digest and executable SHA-256. Every v2 download requires the owner's
[detached ML-DSA-87 proof](../docs/signatures.md). A successful build or a
matching checksum alone does not authenticate a download.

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

Before extracting a candidate, [verify the original Actions ZIP](../docs/signatures.md#verify-offline)
with the approved identity and proof. Then on Linux run `sha256sum --strict --check SHA256SUMS`.
On macOS use `shasum -a 256 -c SHA256SUMS`. On Windows use
`Get-FileHash -Algorithm SHA256` on each file and compare the results with the
manifest. Set the executable bit on the selected Unix file after extraction if
needed. The build record identifies the exact revision and tool versions.

## Offline setup

Use a trusted checkout, Python 3 and OpenSSL 3.5+ to
[authenticate the full distribution](../docs/installation.md#verify-the-download).
Keep the proof separate. Do not extract, install or run portable binaries if
verification fails or proof is missing. The bundled scripts check integrity,
not the owner's signature.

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

After the reproducibility check and artifact upload, assembly writes the
unsigned `tuna-v2.txt` in the separate `release-notes` artifact for eligible
builds. It binds the exact tag or run identity to all thirteen files. Only
the owner can authorize a build by signing offline. No official signature
is produced by Actions.

The candidate summary or release notes provide Unix, PowerShell and
[agent commands](../docs/agents.md). Set `TUNA_PROOF` to an absolute private
directory with the manifest, `tuna-v2.sig` and `tuna-mldsa87.pub.pem`.
Commands check the manifest digest, pinned key, signature and identity
before download. They check the candidate archive digest before reading
the setup ZIP and verify that ZIP before extraction on both channels.
Tagged notes also include the verified changelog section. Publication
checks the notes digest and package checksums before attestation. No
installation runs in the publishing job.

Each native job also downloads the original Actions ZIP by assembly artifact
ID without extracting it. It checks the archive SHA-256 and compares all
thirteen members byte for byte with the separate extracted download.
For eligible development builds, offline preparation from both inputs must
reproduce `release-notes/tuna-v2.txt` exactly. The job verifies the original
ZIP with a temporary proof over that manifest. The log records
`Verified original Actions ZIP` with the artifact ID, digest and native platform.

The direct commands and [agent helper](../docs/agents.md) use local transport
that returns the same original candidate ZIP, not a recompressed copy.
The jobs compare the commands and agent arguments with the received notes.
Only temporary copies trust a freshly generated test key in place of the
owner's key. The unmodified verifier, commands and agent must reject it.
Tests cover agent JSON output, invalid proofs, failed transfers, digest
mismatches, repeat installs and preservation of existing files.
Tagged builds use the asset directory for offline verification and the
setup ZIP for direct installs. Each build simulates the other channel's
layout and transport; these checks do not prove live URL availability.

## Publication boundary

A push to `development` runs CI separately. Check CI, Release and Performance
on the same commit, including the comparison against the external v1.3.0
reference. Expect the duplicate suite and publish jobs in Release to be
skipped on that push. The assembled artifact has a 14-day retention setting.
A manual rehearsal also keeps the `dev` identity and cannot publish.

Only `seatrunk/tuna` at `refs/heads/development` is eligible for a candidate
manifest. Release manifests require the matching upstream tag. Other refs
and forks retain native checks but export only a `channel=rehearsal`
inventory (`tuna-rehearsal.txt`) instead of an installable manifest.
The run summary omits installation commands. Commands in those test notes
pin the incompatible inventory and cannot authorize installation.
Rehearsal tests sign only a separate local test manifest, never the inventory.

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
release. Check the bundle and attested repository, workflow, tag, commit
and asset digests independently of the owner's signature. Neither mechanism
provides Apple notarization or Windows Authenticode.
