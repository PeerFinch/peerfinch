# Preparing signed PeerFinch packages

This is a maintainer guide. Users can [connect in their usual chat](https://peerfinch.com/#connect). Read the [code signing policy](../../docs/code-signing.md) before handling a release.

## Existing v0.3.0 downloads

Keep the original assets, release tag and published checksums unchanged. Compare any download with [the versioned manifest](../../docs/releases/v0.3.0.SHA256SUMS). The [rebuild](../../.github/workflows/attest-v0.3.0.yml) checks out commit `9c4df202da3165d94425f1995030b5eddfc3345c`. Run it manually on the official repository's main branch. It will request GitHub attestations only when all six clients, the source ZIP and the manifest are byte-identical to the release.

A GitHub attestation corresponds to a particular digest. After a successful run, verify each file using a recent [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify). For example, in a folder containing the official download, run

```sh
gh attestation verify peerfinch-v0.3.0-linux-amd64.zip --repo PeerFinch/peerfinch --signer-workflow PeerFinch/peerfinch/.github/workflows/attest-v0.3.0.yml --source-ref refs/heads/main --deny-self-hosted-runners
```

Check the workflow revision printed by the verifier. The workflow runs on main and pins the historical source inside the build. Never report an unavailable or failed attestation as valid.

## Windows

The Windows builder is separate from the runtime and the original archive build. Use Go 1.26.12. From the repository root, prepare two executables with product metadata and verify them locally.

```sh
cd scripts/signing/windows
go mod download
go mod verify
go test ./...
go run -mod=readonly . /path/to/new-candidate-directory
```

The destination must be new. A clean temporary package receives one architecture-specific version resource, then Go builds and the tool reads back both the architecture and the product metadata. No signing key is used.

1. After Foundation approval, enable multi-factor authentication and follow [SignPath’s trusted build instructions](https://docs.signpath.io/trusted-build-systems/github). Limit the signing project to this repository, the reviewed workflow and the main branch. Use [signpath.xml](signpath.xml) for the two executables, an owner-approved signing policy and a submission-only automation user. Check these settings with the Foundation.
2. Set the GitHub Actions repository secret `SIGNPATH_API_TOKEN` and the variables `SIGNPATH_ORGANIZATION_ID`, `SIGNPATH_PROJECT_SLUG`, `SIGNPATH_SIGNING_POLICY_SLUG` and `SIGNPATH_ARTIFACT_CONFIGURATION_SLUG`. Never give the submission user power to approve a release. Restrict write access and review changes before a run.
3. Run [Build Windows packages for manual signing](../../.github/workflows/windows-signing.yml) on main. By default this builds unsigned candidates only. To request signatures, explicitly select that option after inspecting the revision and approving the build inputs. Verify both names and the four-part version in SignPath before giving final approval.
4. On a Windows runner the workflow checks both Authenticode signatures, the expected publisher, timestamps, architecture and version. It packages only validated executables, checks every ZIP entry against the input and returns `signed-windows`. It cannot publish a release. A timed-out request may still be pending. Check the original request before retrying.

## macOS

The current helper targets the unmodified release archives for v0.3.0. It verifies the published release manifest, the raw ZIP digests, member names, executable bit and Mach-O target first. Run the following from the root with Python 3.9+ to check the inputs on any platform.

```sh
python3 scripts/signing/macos.py artifacts/v0.3.0
```

On the maintainer's Mac, install current Xcode tools. Enroll in the Apple Developer Program and create a **Developer ID Application** identity in Keychain. Keep the signing key on the Mac. Set up a local profile interactively using `xcrun notarytool store-credentials peerfinch-notary`. Avoid typing private credentials in a shell command, ticket or chat.

After verifying the selected team, press ahead only when ready to submit both signed archives to Apple. In the next command, `APPLE_TEAM_ID` is the public ten-character team identifier. It contains no key.

```sh
python3 scripts/signing/macos.py artifacts/v0.3.0 --sign-and-submit --team "$APPLE_TEAM_ID" --profile peerfinch-notary --output artifacts/mac-notarized
```

The helper enforces the hardened runtime, secure timestamps and expected developer team. It requires both accepted reports to identify the submitted ZIPs by name, ID and SHA-256. Inspect any Apple warnings before retrying. Use `xcrun notarytool history --keychain-profile peerfinch-notary` to check an interrupted submission. Standalone command-line binaries and ZIPs [cannot carry a stapled ticket](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow/). Allow network access to Apple for the Gatekeeper check. Test each signed download on a clean Mac before publishing.

## Verification before release

Run `python3 -B tests/signing.py` with the original v0.3.0 archives in `artifacts/v0.3.0`. The tests use local files and never submit anything. Check both desktop platforms on clean systems using their usual security settings. Publish new filenames and signed-package checksums only after verification. Keep `public/start.md`, download links and platform notices in sync with the files actually available.
