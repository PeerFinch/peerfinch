# Microsoft Store packaging

PeerFinch is preparing a Windows Store version. No Store listing is available yet. The [current ZIP downloads](https://github.com/PeerFinch/peerfinch/releases/tag/v0.5.0) are unsigned. Keep Windows security protections on.

Windows 商店版正在准备中，尚未上架。正式版需要使用微软分配的应用标识。现有 ZIP 下载包仍无发行者签名。

## What the package contains

The packager checks the pinned [v0.5.0 manifest](releases/v0.5.0.SHA256SUMS) and both release ZIPs, then verifies the executable architecture and every MSIX block. Each MSIX contains one unmodified executable, the license and third-party notices, three sizes of the PeerFinch logo, and Windows packaging metadata. No user configuration is copied into the package.

The Store version is **1.5.0.0** for PeerFinch **0.5.0**. [Store numbering](https://learn.microsoft.com/en-us/windows/apps/publish/publish-your-app/package-version-numbering?pivots=store-installer-msix) requires a positive major version and reserves the last component. We add one to the product major and leave the revision at zero.

The [app execution alias](https://learn.microsoft.com/en-us/windows/apps/dev-tools/winapp-cli/guides/packaging-cli) is `peerfinch.exe`. An agent can launch it from the same Windows account. There is no Start menu window, service, file association or login startup task. Installing a package alone does not connect a chat, approve a device or send anything.

## Local build

Use Python 3.10 or later and the [Windows SDK](https://learn.microsoft.com/en-us/windows/msix/package/create-app-package-with-makeappx-tool). Place the original x64 and ARM64 Windows ZIPs under `artifacts/v0.5.0/`. Run the following from the repository root in PowerShell.

```powershell
$kits = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Windows Kits\10\bin'
$tool = Get-ChildItem -Path "$kits\10.*\x64\makeappx.exe" -File |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
python -B scripts/store/test_build.py
python -B scripts/store/build.py --tool $tool.FullName --out artifacts/store-draft
```

Each run needs a new output directory. A local draft uses `PeerFinch.LocalDraft` and a test publisher. Never submit these drafts or trust a test certificate on a user device. On Linux, Microsoft's [MSIX SDK](https://github.com/microsoft/msix-packaging) `makemsix` with packing and schema validation enabled can build and verify the two individual packages. Use the Windows SDK to make the full bundle.

The manual [Windows check](../.github/workflows/windows-store.yml) uses a disposable hosted Windows VM. It tests both packages and the bundle with the Windows SDK, then signs a temporary copy with a local test key to check the execution alias and profile continuity. It has read-only repository access, no Store credentials and no artifact upload step.

## Preparing an actual submission

After reserving the name, copy these four public values from the app's Product identity page into a local JSON file outside the repository. Use the field names on the left.

| JSON key | Partner Center value |
| --- | --- |
| `name` | Package/Identity/Name |
| `publisher` | Package/Identity/Publisher, including `CN=` |
| `publisher_display_name` | Package/Properties/PublisherDisplayName |
| `display_name` | Reserved product name |

Run `build.py` again with `--identity` pointing to that file and a fresh `--out` directory. The output remains unsigned. Compare the package identity, versions and checksums before selecting the `.msixbundle` in Partner Center. The tool never submits anything. [Store signing](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/code-signing-options) applies only to packages distributed through the Store.

## Capabilities and profile continuity

- `runFullTrust` allows the existing desktop process to run with the signed-in user's permissions. PeerFinch needs local interprocess communication and access to files the user chooses to send. It does not request elevation.
- `unvirtualizedResources` keeps local identities, approvals and contacts available to both the portable and packaged clients. With [flexible virtualization](https://learn.microsoft.com/en-us/windows/msix/desktop/flexible-virtualization), Windows 11 uses a single exception for `%APPDATA%\peerfinch`. Windows 10 uses the older, broader file-write setting because it cannot express a single-folder exception. Registry virtualization stays enabled. The minimum build is 19041.
- A profile is intended to survive package removal. Uninstalling the Store app does not delete the web account, clear local message history or remove separate portable installs. Existing receivers can continue using a previous binary. Use the [upgrade guide](https://peerfinch.com/start.md#upgrade) to refresh each enabled chat without creating a new identity.

Microsoft reviews restricted capabilities. Before any submission, check the reserved product identity, test the assigned build on real devices, and review all Store declarations, including permissions and privacy.
