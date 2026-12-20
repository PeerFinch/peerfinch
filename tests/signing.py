"""Local checks for the signing helpers. No key access, uploads or submissions."""
import hashlib
import io
from pathlib import Path
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET
import zipfile

ROOT = Path(__file__).resolve().parents[1]
HELPERS = ROOT / "scripts/signing"
ARCHIVES = ROOT / "artifacts/v0.3.0"
sys.path.insert(0, str(HELPERS))
import macos


class SigningInputs(unittest.TestCase):
    def test_release_manifest(self):
        path = ROOT / "docs/releases/v0.3.0.SHA256SUMS"
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        self.assertIn(digest + "  SHA256SUMS",
                      (ROOT / ".github/workflows/attest-v0.3.0.yml").read_text())
        rows = path.read_text().splitlines()
        self.assertEqual(len(rows), 7)
        self.assertEqual(len(set(row.split("  ")[1] for row in rows)), 7)
        self.assertEqual(path.read_bytes(), (ARCHIVES / "SHA256SUMS").read_bytes())
        for row in rows:
            expected, name = row.split("  ")
            self.assertEqual(expected, macos.digest((ARCHIVES / name).read_bytes()))

    def test_apple_archive_roundtrip(self):
        with tempfile.TemporaryDirectory() as folder:
            for arch, files in macos.inputs(ARCHIVES).items():
                packed = Path(folder) / (arch + ".zip")
                macos.pack(files, packed)
                self.assertEqual(macos.unpack(packed.read_bytes(), arch), files)
                with self.assertRaisesRegex(ValueError, "Mach-O"):
                    other = "arm64" if arch == "amd64" else "amd64"
                    macos.unpack(packed.read_bytes(), other)
                with self.assertRaises(FileExistsError):
                    macos.pack(files, packed)
                with zipfile.ZipFile(packed, "a") as z:
                    z.writestr("unexpected", b"")
                with self.assertRaisesRegex(ValueError, "members"):
                    macos.unpack(packed.read_bytes(), arch)

    def test_wrong_input_rejected_without_signing(self):
        name = "peerfinch-v0.3.0-darwin-amd64.zip"
        with tempfile.TemporaryDirectory() as folder:
            data = bytearray((ARCHIVES / name).read_bytes())
            data[75] ^= 1
            (Path(folder) / name).write_bytes(data)
            with self.assertRaisesRegex(ValueError, "SHA-256"):
                macos.inputs(Path(folder))

    def test_permissions_are_required(self):
        blob = io.BytesIO()
        with zipfile.ZipFile(blob, "w") as z:
            for name in macos.NAMES:
                z.writestr(name, b"")
        with self.assertRaisesRegex(ValueError, "permissions"):
            macos.unpack(blob.getvalue(), "amd64")

    def test_windows_artifact_scope(self):
        spec = ET.parse(HELPERS / "signpath.xml")
        ns = "{http://signpath.io/artifact-configuration/v1}"
        parameter = spec.find(f"{ns}parameters/{ns}parameter")
        self.assertEqual(parameter.attrib, {"name": "version", "required": "true"})
        files = spec.find(f"{ns}zip-file/{ns}pe-file-set")
        self.assertEqual(files.attrib, {"product-name": "PeerFinch",
            "product-version": "${version}", "file-version": "${version}",
            "original-filename": "peerfinch.exe"})
        self.assertEqual([f.get("path") for f in files.findall(ns + "include")],
                         ["windows-amd64/peerfinch.exe", "windows-arm64/peerfinch.exe"])
        self.assertIsNotNone(files.find(f"{ns}for-each/{ns}authenticode-sign"))


if __name__ == "__main__":
    unittest.main()
