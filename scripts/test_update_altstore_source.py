#!/usr/bin/env python3
"""AltSource 更新脚本的端到端单元测试。"""

import hashlib
import json
import plistlib
import subprocess
import tempfile
import unittest
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "update-altstore-source.py"


def base_source():
    return {
        "name": "Atolla",
        "identifier": "com.atolla.altstore.source",
        "apps": [
            {
                "name": "Atolla",
                "bundleIdentifier": "com.atolla.mobile",
                "developerName": "Atolla Team",
                "localizedDescription": "Atolla 多设备移动终端。",
                "iconURL": "https://example.com/icon.png",
                "versions": [
                    {
                        "version": "0.2.7",
                        "buildVersion": "4",
                        "date": "2026-12-01T00:00:00Z",
                        "localizedDescription": "历史版本",
                        "downloadURL": "https://example.com/old.ipa",
                        "size": 123,
                        "minOSVersion": "16.2",
                    }
                ],
            }
        ],
        "news": [],
    }


class UpdateAltStoreSourceTests(unittest.TestCase):
    def setUp(self):
        # 权限策略禁止删除命令，因此测试目录保留在系统临时目录中。
        self.temp_dir = Path(tempfile.mkdtemp(prefix="atolla-altstore-test-"))
        self.source_path = self.temp_dir / "altstore.json"
        self.ipa_path = self.temp_dir / "Atolla-test.ipa"
        self.checksum_path = self.temp_dir / "Atolla-test.ipa.sha256"
        self.release_path = self.temp_dir / "release.json"

    def write_source(self, source=None):
        payload = source if source is not None else base_source()
        self.source_path.write_text(
            json.dumps(payload, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )

    def write_ipa(self, bundle_id="com.atolla.mobile", version="0.2.8", build="5"):
        info = {
            "CFBundleDisplayName": "Atolla",
            "CFBundleIdentifier": bundle_id,
            "CFBundleShortVersionString": version,
            "CFBundleVersion": build,
            "MinimumOSVersion": "16.2",
        }
        with zipfile.ZipFile(self.ipa_path, "w", zipfile.ZIP_DEFLATED) as archive:
            archive.writestr(
                "Payload/Atolla.app/Info.plist",
                plistlib.dumps(info, fmt=plistlib.FMT_BINARY),
            )
        digest = hashlib.sha256(self.ipa_path.read_bytes()).hexdigest()
        self.checksum_path.write_text(
            f"{digest}  {self.ipa_path.name}\n", encoding="utf-8"
        )
        return digest

    def write_release(self, size=None, asset_name=None, body=None):
        payload = {
            "tagName": "ios-v0.2.8-build5-test",
            "publishedAt": "2026-12-04T06:55:02Z",
            "body": body or "修复历史记录加载并优化移动端体验。",
            "url": "https://github.com/tianyadan/Atolla/releases/tag/test",
            "assets": [
                {
                    "name": asset_name or self.ipa_path.name,
                    "size": self.ipa_path.stat().st_size if size is None else size,
                    "url": (
                        "https://github.com/tianyadan/Atolla/releases/download/"
                        "ios-v0.2.8-build5-test/Atolla-test.ipa"
                    ),
                }
            ],
        }
        self.release_path.write_text(
            json.dumps(payload, ensure_ascii=False), encoding="utf-8"
        )

    def run_update(self):
        return subprocess.run(
            [
                "python3",
                str(SCRIPT),
                "update",
                "--source",
                str(self.source_path),
                "--ipa",
                str(self.ipa_path),
                "--checksum",
                str(self.checksum_path),
                "--release-json",
                str(self.release_path),
                "--bundle-id",
                "com.atolla.mobile",
            ],
            text=True,
            capture_output=True,
            check=False,
        )

    def test_update_inserts_latest_version_and_preserves_history(self):
        self.write_source()
        digest = self.write_ipa()
        self.write_release()

        result = self.run_update()

        self.assertEqual(result.returncode, 0, result.stderr)
        updated = json.loads(self.source_path.read_text(encoding="utf-8"))
        versions = updated["apps"][0]["versions"]
        self.assertEqual(len(versions), 2)
        self.assertEqual(versions[0]["version"], "0.2.8")
        self.assertEqual(versions[0]["buildVersion"], "5")
        self.assertEqual(versions[0]["date"], "2026-12-04T06:55:02Z")
        self.assertEqual(versions[0]["size"], self.ipa_path.stat().st_size)
        self.assertEqual(versions[0]["minOSVersion"], "16.2")
        self.assertEqual(
            versions[0]["localizedDescription"],
            "修复历史记录加载并优化移动端体验。",
        )
        self.assertEqual(versions[1]["version"], "0.2.7")
        self.assertIn(digest, result.stdout)

    def test_same_version_and_build_is_replaced_without_duplicate(self):
        source = base_source()
        source["apps"][0]["versions"].insert(
            0,
            {
                "version": "0.2.8",
                "buildVersion": "5",
                "date": "2026-12-03T00:00:00Z",
                "downloadURL": "https://example.com/stale.ipa",
                "size": 1,
            },
        )
        self.write_source(source)
        self.write_ipa()
        self.write_release()

        result = self.run_update()

        self.assertEqual(result.returncode, 0, result.stderr)
        versions = json.loads(self.source_path.read_text(encoding="utf-8"))["apps"][0]["versions"]
        matching = [
            item
            for item in versions
            if item["version"] == "0.2.8" and item["buildVersion"] == "5"
        ]
        self.assertEqual(len(matching), 1)
        self.assertIn("github.com/tianyadan/Atolla/releases/download", matching[0]["downloadURL"])

    def test_altstore_note_markers_exclude_build_metadata(self):
        self.write_source()
        self.write_ipa()
        self.write_release(
            body=(
                "# Atolla iOS\n\n<!-- ALTSTORE_NOTES_START -->\n"
                "新增设备管理入口。\n<!-- ALTSTORE_NOTES_END -->\n\n"
                "## 构建信息\n- SHA-256: example"
            )
        )

        result = self.run_update()

        self.assertEqual(result.returncode, 0, result.stderr)
        latest = json.loads(self.source_path.read_text(encoding="utf-8"))["apps"][0]["versions"][0]
        self.assertEqual(latest["localizedDescription"], "新增设备管理入口。")

    def test_wrong_bundle_identifier_is_rejected(self):
        self.write_source()
        self.write_ipa(bundle_id="com.example.wrong")
        self.write_release()

        result = self.run_update()

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Bundle ID", result.stderr)

    def test_bad_checksum_is_rejected(self):
        self.write_source()
        self.write_ipa()
        self.checksum_path.write_text(
            f"{'0' * 64}  {self.ipa_path.name}\n", encoding="utf-8"
        )
        self.write_release()

        result = self.run_update()

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("SHA-256", result.stderr)

    def test_release_asset_size_mismatch_is_rejected(self):
        self.write_source()
        self.write_ipa()
        self.write_release(size=self.ipa_path.stat().st_size + 1)

        result = self.run_update()

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("文件大小", result.stderr)

    def test_release_missing_matching_ipa_asset_is_rejected(self):
        self.write_source()
        self.write_ipa()
        self.write_release(asset_name="Other.ipa")

        result = self.run_update()

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Release 资产", result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
