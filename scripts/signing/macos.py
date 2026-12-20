"""Check the released Mac archives. Only --sign-and-submit talks to Apple."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
MANIFEST = HERE.parents[1] / "docs/releases/v0.3.0.SHA256SUMS"
MANIFEST_SHA256 = "aff59305f20223c21f6837889e26fc20846462ff0cb4bc1c96983b88c6382806"
CPUS = {"amd64": 0x01000007, "arm64": 0x0100000C}
NAMES = {"peerfinch", "START-HERE.txt", "LICENSE", "THIRD-PARTY.txt"}
BUNDLE_ID = "com.peerfinch.client"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def unpack(blob, arch):
    with zipfile.ZipFile(io.BytesIO(blob)) as z:
        require(len(z.infolist()) == len(NAMES) and set(z.namelist()) == NAMES,
                "Unexpected ZIP members")
        require(z.getinfo("peerfinch").external_attr >> 16 == 0o100755,
                "Missing executable permissions")
        data = {name: z.read(name) for name in NAMES}
    exe = data["peerfinch"]
    require(exe[:4] == bytes.fromhex("cffaedfe") and
            int.from_bytes(exe[4:8], "little") == CPUS[arch] and
            int.from_bytes(exe[12:16], "little") == 2, "Wrong Mach-O binary")
    return data


def inputs(folder):
    manifest = MANIFEST.read_bytes()
    require(digest(manifest) == MANIFEST_SHA256, "Release manifest mismatch")
    expected = {name: h for h, name in
                (row.split("  ") for row in manifest.decode().splitlines())}
    checked = {}
    for arch in CPUS:
        name = f"peerfinch-v0.3.0-darwin-{arch}.zip"
        source = folder / name
        require(source.is_file() and not source.is_symlink(), f"Expected {name}")
        blob = source.read_bytes()
        require(digest(blob) == expected[name], f"Wrong SHA-256 for {name}")
        checked[arch] = unpack(blob, arch)
        print(f"Verified original {name}")
    return checked


def tool(*args):
    result = subprocess.run(args, capture_output=True, text=True, check=False)
    # Never print the Keychain listing, personal identity or credential metadata.
    if result.returncode:
        raise RuntimeError(f"{Path(args[0]).name} {args[1]} failed ({result.returncode})")
    return result


def identity(team):
    require(re.fullmatch(r"[A-Z0-9]{10}", team), "Invalid Team ID")
    listing = tool("/usr/bin/security", "find-identity", "-v", "-p", "codesigning").stdout
    matches = re.findall(r'^\s*\d+\)\s+([0-9A-Fa-f]{40})\s+"Developer ID Application: '
                         r'[^"\n]+ \(' + team + r'\)"\s*$', listing, re.MULTILINE)
    require(len(matches) == 1, "Expected one valid Developer ID Application identity for this team")
    return matches[0]


def verify(executable, team):
    tool("/usr/bin/codesign", "--verify", "--strict", str(executable))
    details = tool("/usr/bin/codesign", "-d", "--verbose=4", str(executable)).stderr
    lines = details.splitlines()
    require(f"TeamIdentifier={team}" in lines and f"Identifier={BUNDLE_ID}" in lines and
            any(s.startswith("Authority=Developer ID Application: ") and s.endswith(f"({team})")
                for s in lines) and any(s.startswith("Timestamp=") and len(s) > 10 for s in lines)
            and any(s.startswith("CodeDirectory ") and "runtime" in s for s in lines),
            "Missing Developer ID, team, secure timestamp or hardened runtime")


def pack(files, target):
    with zipfile.ZipFile(target, "x", compression=zipfile.ZIP_DEFLATED) as z:
        for name in sorted(NAMES):
            item = zipfile.ZipInfo(name)
            item.create_system = 3
            item.external_attr = (0o100755 if name == "peerfinch" else 0o100644) << 16
            z.writestr(item, files[name], compress_type=zipfile.ZIP_DEFLATED)


def sign(checked, team, profile, output):
    require(platform.system() == "Darwin", "A Mac with Apple signing tools is required")
    require(re.fullmatch(r"[A-Za-z0-9_.][A-Za-z0-9_.-]{0,79}", profile),
            "Provide a Keychain profile label only")
    require(output.parent.is_dir() and not output.exists() and not output.is_symlink(),
            "Choose an unused output path in an existing folder")
    cert = identity(team)
    tool("/usr/bin/xcrun", "--find", "notarytool")
    # Prepare both locally before submitting either. Only accepted ZIPs are exported.
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        work = Path(scratch)
        release = work / "packages"
        release.mkdir(mode=0o700)
        checks = {}
        for arch, files in checked.items():
            exe = work / arch / "peerfinch"
            exe.parent.mkdir()
            exe.write_bytes(files["peerfinch"])
            exe.chmod(0o755)
            tool("/usr/bin/codesign", "--force", "--sign", cert, "--options", "runtime",
                 "--timestamp", "--identifier", BUNDLE_ID, str(exe))
            verify(exe, team)
            files["peerfinch"] = exe.read_bytes()
            files["START-HERE.txt"] = (HERE / "START-HERE.txt").read_bytes()
            archive = release / f"peerfinch-v0.3.0-darwin-{arch}-signed.zip"
            pack(files, archive)
            blob = archive.read_bytes()
            require(unpack(blob, arch) == files, "ZIP changed after signing")
            checks[archive] = digest(blob)
        for archive, sha in checks.items():
            print(f"Submitting {archive.name} to Apple", flush=True)
            response = tool("/usr/bin/xcrun", "notarytool", "submit", str(archive),
                            "--keychain-profile", profile, "--wait", "--output-format", "json")
            receipt = json.loads(response.stdout)
            ticket = receipt["id"]
            require(re.fullmatch(r"[0-9A-Fa-f-]{36}", ticket), "Unexpected submission ID")
            print(f"Submission {ticket} — {receipt.get('status')}", flush=True)
            require(receipt.get("status") == "Accepted", "Apple did not accept this archive")
            report = json.loads(tool("/usr/bin/xcrun", "notarytool", "log", ticket,
                                     "--keychain-profile", profile).stdout)
            require(report.get("status") == "Accepted" and report.get("sha256") == sha and
                    report.get("jobId") == ticket and report.get("archiveFilename") == archive.name,
                    "Apple log does not match the submitted ZIP")
            require(not report.get("issues"), "Review Apple's notarization log before distribution")
            require(digest(archive.read_bytes()) == sha, "Archive changed during notarization")
        (release / "SHA256SUMS").write_text("".join(f"{h}  {a.name}\n" for a, h in checks.items()),
                                            encoding="ascii")
        require(not output.exists() and not output.is_symlink(), "Output path already exists")
        release.rename(output)
    print("Two Developer ID signed and notarized archives prepared locally. Nothing published.")


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archives", type=Path, help="Directory containing both original v0.3.0 Mac ZIPs")
    parser.add_argument("--sign-and-submit", action="store_true")
    parser.add_argument("--team", help="Apple Developer Team ID")
    parser.add_argument("--profile", help="Local notarytool Keychain profile label")
    parser.add_argument("--output", type=Path, help="New folder for the two verified ZIPs")
    args = parser.parse_args()
    if args.sign_and_submit and not (args.team and args.profile and args.output):
        parser.error("--sign-and-submit requires --team, --profile and --output")
    if not args.sign_and_submit and (args.team or args.profile or args.output):
        parser.error("Signing options require --sign-and-submit")
    sources = inputs(args.archives)
    if args.sign_and_submit:
        sign(sources, args.team, args.profile, args.output.absolute())
    else:
        print("Input check only. No signing, upload or changes.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, zipfile.BadZipFile) as error:
        raise SystemExit(str(error)) from None
