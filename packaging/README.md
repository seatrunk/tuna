# Distribution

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

A development checksum verifies consistency with its manifest. The macOS
ad hoc signature permits local loading and carries no publisher identity.
Only a new version tag in the upstream repository can run the publication job
after CI and packaging succeed. That job verifies the tag and checksums, creates
a GitHub build provenance attestation and includes the Sigstore bundle in the
release. This is separate from Apple notarization or Windows Authenticode.
