# Verifying Tuna v2 distributions

An eligible build produces an **unsigned** manifest. A usable proof consists
of `tuna-v2.txt`, the owner's detached binary signature `tuna-v2.sig` and
the public key `tuna-mldsa87.pub.pem`.

- **Candidate:** obtain `tuna-v2.txt` from the `release-notes` artifact of
  the [approved assembly](installation.md#download-a-candidate). Obtain the
  signature and public key from the owner after separate approval and offline signing.
- **Release:** use **Assets** of the exact upstream release for all three
  files. They are separate from the thirteen distribution files and available
  over HTTPS without a GitHub account only if specifically authorized and
  attached after offline signing. Publication does not attach proof automatically.

Keep these three files together, outside the distribution,
in a private local directory. Set `TUNA_PROOF` to its absolute path for direct
installation. If the proof is unavailable or verification fails, stop.

Only `seatrunk/tuna` at `refs/heads/development` is eligible for a candidate
manifest. A release must match its upstream tag. Forks and other rehearsal
refs produce `tuna-rehearsal.txt` instead. Never sign or install a rehearsal.

Use an independently trusted checkout, Python 3 and [trusted OpenSSL 3.5+](installation.md#get-openssl)
with ML-DSA-87 support. Run from the checkout root, never from a download.
Trust the installer commands, verifier, shell, PATH and OpenSSL configuration
independently of the package. Do not execute code from an artifact to verify
it. The verifier pins the SHA-256 of the public SubjectPublicKeyInfo in DER:

```text
2e44cbafdafe7eff9acb1df596c5f5aa63882bf1636eb004b81bd7493ef7ed64
```

Confirm this fingerprint with the owner through an independent channel. The
[reference PEM](../packaging/tuna-mldsa87.pub.pem) is public. Replacing the
downloaded PEM cannot change the approved fingerprint. Stop if the key does
not match this independently confirmed pin.

## Release attestations

Download `tuna.sigstore.json` from the same release's **Assets** over HTTPS.
Keep this bundle outside the distribution and proof directories. Before
installation, use a trusted [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify)
to check the setup ZIP against the bundle. Set `TAG` and `COMMIT` from the
independently confirmed tag and full commit, `BUNDLE` to the bundle path and
`FILE` to the downloaded ZIP path. For a full distribution, repeat for each
of the thirteen files. Example for a POSIX shell:

```sh
gh attestation verify "$FILE" --repo seatrunk/tuna --bundle "$BUNDLE" \
  --signer-workflow seatrunk/tuna/.github/workflows/release.yml \
  --source-ref "refs/tags/$TAG" --source-digest "$COMMIT"
```

Require exit zero for each file and match the verified subject digest to
the approved file. For direct install, check a separate copy of the ZIP and
confirm its SHA-256 matches the setup pin in the reviewed command. The CLI
may require authentication for verification, not for the HTTPS downloads.
Stop on missing attestations or any mismatch. These checks complement the
owner's signature; neither replaces the other.

## Verify offline

Use the full expected commit and source from trusted records, not values
copied from an unverified proof. The signature authenticates a specific build;
it does not establish that the build is the newest one.

- **Candidate:** obtain the original Actions ZIP as a file, without automatic
  extraction. Confirm the repository `seatrunk/tuna`, branch `development`,
  commit, run ID, assembly attempt, artifact ID and outer ZIP SHA-256 against
  the approved workflow run. `ATTEMPT` identifies the successful `assemble`
  job, not a later `install` rerun. Use the digest of the actual download, not the
  setup ZIP digest. Do not repackage it.
- **Release:** confirm the exact tag and its commit. Use a directory with
  just the thirteen original assets. Keep attestations, notes and proofs
  elsewhere. Check the [GitHub/Sigstore attestations](#release-attestations).

Set the variables in the applicable example to those independently checked
values. Use lowercase hexadecimal for both commit (40 digits) and SHA-256
(64 digits). Run **one** of the following from the trusted checkout.

```sh
python3 -I packaging/signatures.py verify "$ACTIONS_ZIP" "$TUNA_PROOF" \
  "run-$RUN_ID" "$COMMIT" "$ATTEMPT" "$ARTIFACT_ID" "$ARCHIVE_SHA"
```

```sh
python3 -I packaging/signatures.py verify "$ASSETS" "$TUNA_PROOF" \
  "$TAG" "$COMMIT" - - -
```

In PowerShell use the same arguments, for example:

```powershell
python -I packaging/signatures.py verify $ActionsZip $env:TUNA_PROOF "run-$RunId" $Commit $Attempt $ArtifactId $ArchiveSha
if ($LASTEXITCODE -ne 0) { throw 'Tuna verification failed' }
```

Require exit status zero and `ML-DSA-87 manifest verified`. Only then open
the verified package, keeping the files private and unchanged until use.
Verification makes a private snapshot of the proof, checks the expected
header, pins the key and verifies the signature before reading the assets.
For a candidate ZIP it hashes the entire download **before** opening it in
memory. It checks the exact file set, `SHA256SUMS`, provenance identity and
all thirteen signed hashes. It never writes ZIP members to disk or runs Tuna.
The offline tool limits both the outer ZIP and the total size of the thirteen
files to 32 MiB each.

## Owner only: prepare, compare, then sign offline

Signing is separate from build, verification and publication. Only the owner
may sign after independent review and authorization. Keep the encrypted
private key on the owner's offline computer. Never give it or its passphrase
to a runner, agent, server or repository. The native checks use disposable
keys with a separate copy of the verifier. These keys cannot authorize an
official install.

Transfer the original build inputs described above and the unmodified
`tuna-v2.txt` from the corresponding notes to the offline computer. Set
`BUILD_MANIFEST` to that text file's path and `TUNA_PROOF` to a new absolute
directory. Use a trusted POSIX shell. Choose **one** identity and context:

```sh
# Candidate: the raw outer ZIP, not the setup ZIP.
set -eu
umask 077
set -- "$ACTIONS_ZIP" "$TUNA_PROOF" "run-$RUN_ID" "$COMMIT" "$ATTEMPT" "$ARTIFACT_ID" "$ARCHIVE_SHA"
context=seatrunk/tuna/candidate/v2
```

```sh
# Release: the exact tagged assets, not a renamed candidate.
set -eu
umask 077
set -- "$ASSETS" "$TUNA_PROOF" "$TAG" "$COMMIT" - - -
context=seatrunk/tuna/release/v2
```

In the same shell, reconstruct the unsigned manifest and compare it byte for
byte with the build output. Stop on any difference. Review the identity and
all hashes before authorizing a signature.

```sh
python3 -I packaging/signatures.py prepare "$@"
cmp "$BUILD_MANIFEST" "$TUNA_PROOF/tuna-v2.txt"
cat "$TUNA_PROOF/tuna-v2.txt"
```

For an additional comparison with an independently obtained directory of the
thirteen candidate files, run `prepare` with that directory in place of
`ACTIONS_ZIP` and a different empty output directory. Compare both generated
manifests with `cmp`. Directory input checks the contents but **cannot**
confirm the outer ZIP digest. Always use the actual ZIP for candidate approval.

Only after approval, set the shell variable `owner_key` to the encrypted key
file's local path, not its contents. Let OpenSSL prompt for the passphrase.
Use the same positional arguments and context as above.

```sh
cp packaging/tuna-mldsa87.pub.pem "$TUNA_PROOF/"
openssl pkeyutl -sign -rawin -inkey "$owner_key" \
  -pkeyopt "context-string:$context" -in "$TUNA_PROOF/tuna-v2.txt" \
  -out "$TUNA_PROOF/tuna-v2.sig"
python3 -I packaging/signatures.py verify "$@"
```

Retain only the three public proof files for any separately approved transfer.
Never reuse a candidate signature for a release or a v1 signature for v2.

## Byte format

The [verifier](../packaging/signatures.py) generates an ASCII header with one
line each for `tuna-manifest-v2`, repository, channel, ref, commit, version,
source, attempt, artifact, archive-sha256 and algorithm. The source is
`run-ID` with version `dev`, or a canonical `vX.Y.Z` tag with that same
version. Positive decimal IDs have no leading zeros. Releases use literal
`-` for the attempt, artifact and archive fields.

Immediately after `algorithm=ML-DSA-87` come thirteen lines in ASCII filename
order: lowercase SHA-256, two spaces, then the filename. They cover five
binaries for six platforms, the setup ZIP, four license and notice files,
the SPDX SBOM, provenance and `SHA256SUMS` itself. Every line ends in LF,
including the last. Sign the raw bytes, not a digest or a text conversion.
The detached signature is exactly 4,627 bytes. Keeping it and the manifest
outside the ZIP avoids a circular digest.
