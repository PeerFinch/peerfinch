"""Offline checks for the two Store architectures and the local draft boundary."""

from hashlib import sha256
import json
from pathlib import Path
import tempfile
import unittest
import xml.etree.ElementTree as ET
from zipfile import ZipFile

import build


class StoreChecks(unittest.TestCase):
    def test_versions_increase_through_one(self):
        versions = ["v0.5.0", "v0.5.1", "v0.6.0", "v1.0.0"]
        self.assertEqual([build.package_version(v) for v in versions],
                         ["1.5.0.0", "1.5.1.0", "1.6.0.0", "2.0.0.0"])
        for v in ["v0.5.0-rc", "v65535.0.0", "v0.0.65536", "0.5.0"]:
            with self.assertRaises(ValueError):
                build.package_version(v)

    def test_assigned_identity_is_explicit_and_escaped(self):
        valid = dict(name="1234.Example", publisher="CN=00000000-0000-0000-0000-000000000001",
                     display_name='Bird & "Flight"', publisher_display_name="A & B")
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "identity.json"
            path.write_text(json.dumps(valid))
            xml = ET.fromstring(build.manifest(build.identity(path), "x64"))
            self.assertEqual(xml.find("{*}Properties/{*}PublisherDisplayName").text, "A & B")
            self.assertEqual(xml.find(".//{*}VisualElements").get("DisplayName"), valid["display_name"])
            for bad in [build.DRAFT, {}, dict(valid, publisher=""), dict(valid, name="../Outside"),
                        dict(valid, publisher=build.DRAFT["publisher"]), dict(valid, extra="value")]:
                path.write_text(json.dumps(bad))
                with self.assertRaises(ValueError):
                    build.identity(path)

    def test_executable_and_exact_capabilities(self):
        for arch in build.ARCH:
            xml = ET.fromstring(build.manifest(build.identity(None), arch))
            self.assertEqual(xml.find("{*}Identity").get("ProcessorArchitecture"), arch)
            self.assertEqual(xml.find("{*}Identity").get("Name"), "PeerFinch.LocalDraft")
            self.assertEqual([n.get("Executable") for n in xml.findall(".//{*}Application")], ["peerfinch.exe"])
            desktop4 = "{http://schemas.microsoft.com/appx/manifest/desktop/windows10/4}"
            self.assertEqual(xml.find(".//{*}AppExecutionAlias").get(desktop4+"Subsystem"), "console")
            self.assertEqual(xml.find(".//{*}Application").get(desktop4+"SupportsMultipleInstances"), "true")
            self.assertEqual([n.get("Category") for n in xml.findall(".//{*}Extension")],
                             ["windows.appExecutionAlias"])
            self.assertEqual(xml.find(".//{*}ExecutionAlias").get("Alias"), "peerfinch.exe")
            self.assertEqual({n.get("Name") for n in xml.findall(".//{*}Capability")},
                             {"runFullTrust", "unvirtualizedResources"})
            self.assertEqual([n.text for n in xml.findall(".//{*}ExcludedDirectory")],
                             [r"$(KnownFolder:RoamingAppData)\peerfinch"])
            self.assertFalse(xml.findall(".//{*}RegistryWriteVirtualization"))

    def test_changed_archive_is_refused_before_unpacking(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / f"peerfinch-{build.TAG}-windows-amd64.zip"
            path.write_bytes(b"broken zip")
            with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
                build.trusted_sources(Path(d))

    def test_only_complete_block_maps(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "bad.msix"
            with ZipFile(p, "w") as z:
                z.writestr("peerfinch.exe", b"x")
                z.writestr("[Content_Types].xml", b"")
                z.writestr("AppxBlockMap.xml", '<BlockMap HashMethod="http://www.w3.org/2001/04/xmlenc#sha256">'
                           '<File Name="peerfinch.exe" Size="1"></File></BlockMap>')
            with self.assertRaisesRegex(ValueError, "block count"):
                build.check_msix(p, {"peerfinch.exe": b"x"})

    def test_reviewed_release(self):
        path = build.ROOT / "docs/releases" / (build.TAG + ".SHA256SUMS")
        self.assertEqual(sha256(path.read_bytes()).hexdigest(), build.MANIFEST_SHA256)
        for arch in build.ARCH:
            self.assertIn(f"peerfinch-{build.TAG}-windows-{build.ARCH[arch][0]}.zip", path.read_text())


if __name__ == "__main__":
    unittest.main()
