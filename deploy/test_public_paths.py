import hashlib
import importlib.util
import json
from pathlib import Path
import re
import sys
import tempfile
import types
import unittest


HERE = Path(__file__).resolve().parent
if sys.platform == "win32":
    # verify() itself is portable; only publish/rollback need POSIX flock.
    sys.modules.setdefault("fcntl", types.ModuleType("fcntl"))
spec = importlib.util.spec_from_file_location("nexusmeta_publish", HERE / "publish.py")
publish = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publish)


def export_with_files(root, files):
    entries = []
    for path, data in files.items():
        entries.append({
            "path": path,
            "size": len(data),
            "sha256": hashlib.sha256(data).hexdigest(),
        })
    manifest = json.dumps({"schemaVersion": 1, "files": entries}).encode()
    snapshot = hashlib.sha256(manifest).hexdigest()
    directory = root / "v1" / "snapshots" / snapshot
    for path, data in files.items():
        target = directory / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    (directory / "manifest.json").write_bytes(manifest)
    (root / "v1" / "index.json").write_text(json.dumps({
        "schemaVersion": 1,
        "snapshotId": snapshot,
        "manifestUrl": f"/v1/snapshots/{snapshot}/manifest.json",
    }))
    (root / "v1" / "status.json").write_text('{"ready":true}')
    return snapshot


class BedrockPublicPaths(unittest.TestCase):
    def test_publisher_accepts_bedrock_provider_and_plain_text_source(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            snapshot = export_with_files(root, {
                "catalogs/bedrock-server.json": b'{"provider":"bedrock-server"}',
                "sources/bedrock-server/0.json": b'{"links":[]}',
                "sources/endstone/0.txt": b"# Supported Versions\n",
            })
            self.assertEqual(publish.verify(root), snapshot)

    def test_publisher_rejects_unknown_source_extension_and_bad_provider_path(self):
        for path in (
            "sources/endstone/0.html",
            "sources/bedrock--server/0.txt",
        ):
            with self.subTest(path=path), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                export_with_files(root, {path: b"untrusted"})
                with self.assertRaisesRegex(ValueError, "invalid public path"):
                    publish.verify(root)

    def test_nginx_serves_same_paths_as_plain_text_with_nosniff(self):
        conf = (HERE / "nginx/nexusmeta.conf").read_text()
        match = re.search(r'location ~ "([^"]+)"', conf)
        self.assertIsNotNone(match)
        pattern = re.compile(match.group(1).replace("\\\\", "\\"))
        prefix = "/v1/snapshots/" + "a" * 64 + "/"
        for path in (
            "catalogs/bedrock-server.json",
            "sources/bedrock-server/0.json",
            "sources/endstone/0.txt",
        ):
            self.assertIsNotNone(pattern.fullmatch(prefix + path), path)
        self.assertIsNone(pattern.fullmatch(prefix + "sources/endstone/0.html"))
        self.assertIsNone(pattern.fullmatch(prefix + "sources/bedrock--server/0.txt"))
        self.assertIn("text/plain txt;", conf)
        self.assertIn("add_header X-Content-Type-Options nosniff always;", conf)


if __name__ == "__main__":
    unittest.main()
