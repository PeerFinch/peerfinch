"""Build unsigned Microsoft Store candidates from verified PeerFinch release ZIPs.

No accounts, downloads, signing, installation or submission. Python 3.10+.
"""

import argparse
import base64
from hashlib import sha256
import json
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
import xml.etree.ElementTree as ET
from xml.sax.saxutils import escape
from zipfile import ZipFile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
TAG = "v0.5.0"
MANIFEST_SHA256 = "9e97b447266d16925d3dfd4ac2bcb6a93af058a106284cc7b1ec17e40f798d68"
ARCH = {"x64": ("amd64", 0x8664), "arm64": ("arm64", 0xAA64)}
ICONS = {"StoreLogo": 50, "Square44x44Logo": 44, "Square150x150Logo": 150}
DRAFT = {
    "name": "PeerFinch.LocalDraft",
    "publisher": "CN=PeerFinch Local Draft",
    "publisher_display_name": "PeerFinch Local Draft",
    "display_name": "PeerFinch",
}


def require(condition, detail):
    if not condition:
        raise ValueError(detail)


def package_version(tag):
    # The Store disallows a zero major and owns the revision. Keep the mapping
    # strictly increasing when the product goes from 0.x to 1.x.
    require(re.fullmatch(r"v\d+\.\d+\.\d+", tag), "Expected a stable release tag")
    major, minor, patch = (int(n) for n in tag[1:].split("."))
    require(major < 65535 and max(minor, patch) <= 65535, "Version exceeds MSIX range")
    return f"{major+1}.{minor}.{patch}.0"


def identity(config):
    if config is None:
        return DRAFT.copy()
    values = json.loads(config.read_text(encoding="utf-8-sig"))
    require(isinstance(values, dict) and values.keys() == DRAFT.keys(), "Unexpected identity fields")
    for k, v in values.items():
        require(isinstance(v, str) and v == v.strip() and v.isprintable() and 1 <= len(v) <= 256,
                f"Invalid {k}")
        if k != "display_name":
            require(v.casefold() != DRAFT[k].casefold(), "Use the assigned Partner Center identity")
    require(re.fullmatch(r"[a-zA-Z0-9.-]{3,50}", values["name"]), "Invalid Store package name")
    require(values["publisher"].startswith("CN=") and len(values["publisher"]) > 3,
            "Use the full Publisher value including CN=")
    return values


def manifest(info, arch):
    require(arch in ARCH, "Unknown architecture")
    values = {k: escape(v, {'"': '&quot;', "'": '&apos;'}) for k, v in info.items()}
    template = (HERE / "AppxManifest.xml.in").read_text(encoding="utf-8")
    data = template.format(**values, arch=arch, version=package_version(TAG)).encode()
    xml = ET.fromstring(data)
    require(xml.find("{*}Identity").attrib == {
        "Name": info["name"], "Publisher": info["publisher"],
        "Version": package_version(TAG), "ProcessorArchitecture": arch,
    }, "Unexpected package identity")
    return data


def trusted_sources(release):
    digests = (ROOT / "docs/releases" / f"{TAG}.SHA256SUMS").read_bytes()
    require(sha256(digests).hexdigest() == MANIFEST_SHA256, "Unexpected release manifest")
    sums = {name: h for h, name in [line.split("  ") for line in digests.decode().splitlines()]}
    found = {}
    for arch, (goarch, machine) in ARCH.items():
        filename = f"peerfinch-{TAG}-windows-{goarch}.zip"
        path = release / filename
        require(not path.is_symlink() and path.is_file(), f"Missing {filename}")
        with path.open("rb") as f:
            require(sha256(f.read()).hexdigest() == sums[filename], f"Checksum mismatch for {filename}")
            with ZipFile(f) as z:
                require(sorted(z.namelist()) == ["LICENSE", "START-HERE.txt", "THIRD-PARTY.txt", "peerfinch.exe"],
                        "Unexpected ZIP contents")
                exe = z.read("peerfinch.exe")
                offset = struct.unpack_from("<I", exe, 60)[0]
                require(exe[:2] == b"MZ" and exe[offset:offset+4] == b"PE\x00\x00" and
                        struct.unpack_from("<H", exe, offset+4)[0] == machine, "Wrong Windows architecture")
                found[arch] = {"peerfinch.exe": exe, "LICENSE.txt": z.read("LICENSE"),
                               "THIRD-PARTY.txt": z.read("THIRD-PARTY.txt")}
    return found


def inputs(sources, arch, info):
    payload = {**sources[arch], "AppxManifest.xml": manifest(info, arch)}
    for logo, size in ICONS.items():
        path = f"Assets/{logo}.png"
        data = (HERE / path).read_bytes()
        require(data[:8] == b"\x89PNG\r\n\x1a\n" and struct.unpack_from(">II", data, 16) == (size, size),
                f"Incorrect logo size for {path}")
        payload[path] = data
    return payload


def check_msix(path, payload):
    """Compare the signed-off inputs and every 64 KiB logical block."""
    with ZipFile(path) as z:
        require(sorted(z.namelist()) == sorted([*payload, "AppxBlockMap.xml", "[Content_Types].xml"]),
                "Unexpected files in MSIX")
        block_map = ET.fromstring(z.read("AppxBlockMap.xml"))
        require(block_map.attrib.get("HashMethod") == "http://www.w3.org/2001/04/xmlenc#sha256",
                "Expected SHA-256 block map")
        entries = {e.attrib["Name"].replace("\\", "/"): e for e in block_map}
        require(len(entries) == len(block_map) and entries.keys() == payload.keys(), "Bad block map entries")
        for name, data in payload.items():
            require(z.read(name) == data, f"Unexpected package data for {name}")
            require(int(entries[name].attrib["Size"]) == len(data), f"Bad package size for {name}")
            blocks = entries[name].findall("{*}Block")
            require(len(blocks) == (len(data) + 65535) // 65536, "Unexpected block count")
            for i, block in enumerate(blocks):
                digest = sha256(data[i*65536:(i+1)*65536]).digest()
                require(base64.b64decode(block.attrib["Hash"], validate=True) == digest,
                        f"Block checksum failed for {name}")


def check_bundle(path, packages, info):
    with ZipFile(path) as z:
        manifest_path = "AppxMetadata/AppxBundleManifest.xml"
        require(sorted(z.namelist()) == sorted([manifest_path, "[Content_Types].xml", "AppxBlockMap.xml",
                                                *[p.name for p in packages.values()]]), "Unexpected bundle files")
        xml = ET.fromstring(z.read(manifest_path))
        spec = xml.find("{*}Identity").attrib
        require((spec["Name"], spec["Publisher"], spec["Version"]) ==
                (info["name"], info["publisher"], package_version(TAG)), "Bundle identity mismatch")
        pending = packages.copy()
        for entry in xml.find("{*}Packages"):
            p = pending.pop(entry.attrib["Architecture"])
            require(entry.attrib["Type"] == "application" and entry.attrib["FileName"] == p.name
                    and z.read(p.name) == p.read_bytes(), "Unexpected inner package")
        require(not pending, "Missing architecture")


def build(tool, release, output, config=None):
    tool, release, output = tool.resolve(), release.resolve(), output.absolute()
    windows_sdk = tool.name.lower() == "makeappx.exe"
    require(tool.is_file() and (windows_sdk or tool.name == "makemsix"), "Specify MakeAppx.exe or makemsix")
    require(not output.exists() and not output.is_symlink(), "Choose a new output directory")
    info, sources = identity(config), trusted_sources(release)
    output.parent.mkdir(exist_ok=True, parents=True)
    variant = "LocalDraft" if config is None else "Unsigned"
    stem = f"PeerFinch-{package_version(TAG)}-{variant}"
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        work = Path(tmp)
        inner = work / "packages"
        inner.mkdir()
        packages = {}
        for arch in ARCH:
            folder, extracted = work / arch, work / f"{arch}-check"
            payload = inputs(sources, arch, info)
            for name, data in payload.items():
                p = folder / name
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_bytes(data)
            pkg = inner / f"{stem}-{arch}.msix"
            if windows_sdk:
                subprocess.run([tool, "pack", "/d", folder, "/p", pkg, "/h", "SHA256"], check=True)
                subprocess.run([tool, "unpack", "/p", pkg, "/d", extracted], check=True)
            else:
                subprocess.run([tool, "pack", "-d", folder, "-p", pkg], check=True)
                # The local staging packages have no signature. Validate the block map and inputs independently.
                subprocess.run([tool, "unpack", "-ss", "-p", pkg, "-d", extracted], check=True)
            check_msix(pkg, payload)
            for name, data in payload.items():
                require((extracted / name).read_bytes() == data, f"SDK round trip failed for {name}")
            packages[arch] = pkg
            print(f"Verified {arch} package, block map and executable {sha256(payload['peerfinch.exe']).hexdigest()}")
        if windows_sdk:
            bundle = work / (stem + ".msixbundle")
            subprocess.run([tool, "bundle", "/d", inner, "/p", bundle, "/bv", package_version(TAG)], check=True)
            check_bundle(bundle, packages, info)
            subprocess.run([tool, "unbundle", "/p", bundle, "/d", work / "unbundled"], check=True)
            for pkg in packages.values():
                require((work / "unbundled" / pkg.name).read_bytes() == pkg.read_bytes(), "SDK unbundle mismatch")
            shutil.move(bundle, inner / bundle.name)
        sums = "".join(f"{sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in sorted(inner.iterdir()))
        (inner / "SHA256SUMS").write_bytes(sums.encode())
        inner.rename(output)
    print(f"{variant} only. No signature or submission. Output in {output}")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--tool", type=Path, required=True, help="Microsoft MakeAppx.exe or makemsix")
    cli.add_argument("--release", type=Path, default=ROOT / "artifacts" / TAG)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--identity", type=Path, help="Local Partner Center JSON. Omit to create drafts.")
    args = cli.parse_args()
    build(args.tool, args.release, args.out, args.identity)
