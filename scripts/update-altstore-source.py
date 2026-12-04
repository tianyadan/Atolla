#!/usr/bin/env python3
"""校验 GitHub Release 中的 IPA，并更新 AltStore Classic Source。"""

import argparse
import hashlib
import json
import plistlib
import re
import sys
import zipfile
from datetime import datetime
from pathlib import Path
from urllib.parse import urlparse


DEFAULT_BUNDLE_ID = "com.atolla.mobile"
DEFAULT_SOURCE_IDENTIFIER = "com.atolla.altstore.source"
REQUIRED_VERSION_KEYS = {
    "version",
    "buildVersion",
    "date",
    "downloadURL",
    "size",
}


class SourceError(RuntimeError):
    """可直接展示给发布者的校验错误。"""


def load_json(path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    except FileNotFoundError as exc:
        raise SourceError(f"文件不存在: {path}") from exc
    except json.JSONDecodeError as exc:
        raise SourceError(f"JSON 格式无效: {path}: {exc}") from exc


def is_https_url(value):
    if not isinstance(value, str):
        return False
    parsed = urlparse(value)
    return parsed.scheme == "https" and bool(parsed.netloc)


def parse_iso8601(value):
    if not isinstance(value, str) or not value:
        raise SourceError("版本发布时间必须是非空 ISO 8601 字符串")
    normalized = value[:-1] + "+00:00" if value.endswith("Z") else value
    try:
        datetime.fromisoformat(normalized)
    except ValueError as exc:
        raise SourceError(f"版本发布时间不是有效 ISO 8601: {value}") from exc


def find_app(source, bundle_id):
    apps = source.get("apps")
    if not isinstance(apps, list) or not apps:
        raise SourceError("AltSource apps 必须是非空数组")
    matches = [app for app in apps if app.get("bundleIdentifier") == bundle_id]
    if len(matches) != 1:
        raise SourceError(f"AltSource 中必须且只能存在一个 Bundle ID 为 {bundle_id} 的应用")
    return matches[0]


def validate_source(source, bundle_id=DEFAULT_BUNDLE_ID):
    if not isinstance(source, dict):
        raise SourceError("AltSource 根节点必须是对象")
    for key in ("name", "identifier"):
        if not isinstance(source.get(key), str) or not source[key].strip():
            raise SourceError(f"AltSource 缺少有效字段: {key}")
    if source["identifier"] != DEFAULT_SOURCE_IDENTIFIER:
        raise SourceError(
            "AltSource identifier 不符合预期: "
            f"{source['identifier']}（应为 {DEFAULT_SOURCE_IDENTIFIER}）"
        )

    app = find_app(source, bundle_id)
    for key in ("name", "developerName", "localizedDescription", "iconURL"):
        if not isinstance(app.get(key), str) or not app[key].strip():
            raise SourceError(f"应用缺少有效字段: {key}")
    if not is_https_url(app["iconURL"]):
        raise SourceError("应用 iconURL 必须是 HTTPS 地址")

    versions = app.get("versions")
    if not isinstance(versions, list):
        raise SourceError("应用 versions 必须是数组")
    seen = set()
    for index, version in enumerate(versions):
        if not isinstance(version, dict):
            raise SourceError(f"versions[{index}] 必须是对象")
        missing = REQUIRED_VERSION_KEYS - version.keys()
        if missing:
            raise SourceError(
                f"versions[{index}] 缺少字段: {', '.join(sorted(missing))}"
            )
        identity = (str(version["version"]), str(version["buildVersion"]))
        if identity in seen:
            raise SourceError(f"versions 存在重复版本: {identity[0]} ({identity[1]})")
        seen.add(identity)
        parse_iso8601(version["date"])
        if not is_https_url(version["downloadURL"]):
            raise SourceError(f"versions[{index}].downloadURL 必须是 HTTPS 地址")
        if not isinstance(version["size"], int) or version["size"] <= 0:
            raise SourceError(f"versions[{index}].size 必须是正整数")
    return app


def sha256_file(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def verify_checksum(ipa_path, checksum_path):
    lines = [
        line.strip()
        for line in Path(checksum_path).read_text(encoding="utf-8").splitlines()
        if line.strip()
    ]
    if len(lines) != 1:
        raise SourceError("SHA-256 文件必须且只能包含一条校验记录")
    match = re.fullmatch(r"([0-9a-fA-F]{64})\s+\*?(.+)", lines[0])
    if not match:
        raise SourceError("SHA-256 文件格式无效")
    expected, listed_name = match.groups()
    if Path(listed_name).name != Path(ipa_path).name:
        raise SourceError(
            f"SHA-256 文件指向 {listed_name}，与 IPA {Path(ipa_path).name} 不一致"
        )
    actual = sha256_file(ipa_path)
    if actual.lower() != expected.lower():
        raise SourceError(f"IPA SHA-256 校验失败: expected={expected}, actual={actual}")
    return actual


def read_ipa_info(ipa_path):
    try:
        with zipfile.ZipFile(ipa_path, "r") as archive:
            candidates = [
                name
                for name in archive.namelist()
                if re.fullmatch(r"Payload/[^/]+\.app/Info\.plist", name)
            ]
            if len(candidates) != 1:
                raise SourceError(
                    "IPA 必须且只能包含一个主应用 Info.plist，"
                    f"当前找到 {len(candidates)} 个"
                )
            try:
                return plistlib.loads(archive.read(candidates[0]))
            except (plistlib.InvalidFileException, ValueError) as exc:
                raise SourceError("IPA 内的 Info.plist 无法解析") from exc
    except FileNotFoundError as exc:
        raise SourceError(f"IPA 文件不存在: {ipa_path}") from exc
    except zipfile.BadZipFile as exc:
        raise SourceError(f"IPA 不是有效 ZIP 文件: {ipa_path}") from exc


def release_value(release, camel_key, snake_key):
    return release.get(camel_key, release.get(snake_key))


def find_release_asset(release, ipa_path):
    assets = release.get("assets")
    if not isinstance(assets, list):
        raise SourceError("Release JSON 缺少 assets 数组")
    ipa_name = Path(ipa_path).name
    matches = [asset for asset in assets if asset.get("name") == ipa_name]
    if len(matches) != 1:
        raise SourceError(f"Release 资产中必须且只能存在一个 {ipa_name}")
    asset = matches[0]
    url = asset.get("url") or asset.get("browser_download_url")
    if not is_https_url(url):
        raise SourceError("Release IPA 下载地址必须是 HTTPS URL")
    size = asset.get("size")
    if not isinstance(size, int) or size <= 0:
        raise SourceError("Release IPA 文件大小无效")
    local_size = Path(ipa_path).stat().st_size
    if size != local_size:
        raise SourceError(f"Release IPA 文件大小不一致: release={size}, local={local_size}")
    return asset, url, size


def build_version(info, release, asset_url, asset_size):
    required = (
        "CFBundleIdentifier",
        "CFBundleShortVersionString",
        "CFBundleVersion",
    )
    missing = [key for key in required if not str(info.get(key, "")).strip()]
    if missing:
        raise SourceError(f"IPA Info.plist 缺少字段: {', '.join(missing)}")
    published_at = release_value(release, "publishedAt", "published_at")
    parse_iso8601(published_at)
    body = str(release.get("body") or "").strip()
    marker_match = re.search(
        r"<!--\s*ALTSTORE_NOTES_START\s*-->(.*?)"
        r"<!--\s*ALTSTORE_NOTES_END\s*-->",
        body,
        flags=re.DOTALL,
    )
    notes = (marker_match.group(1).strip() if marker_match else body) or "Atolla iOS 更新。"
    version = {
        "version": str(info["CFBundleShortVersionString"]),
        "buildVersion": str(info["CFBundleVersion"]),
        "date": published_at,
        "localizedDescription": notes,
        "downloadURL": asset_url,
        "size": asset_size,
    }
    minimum_os = str(info.get("MinimumOSVersion") or "").strip()
    if minimum_os:
        version["minOSVersion"] = minimum_os
    return version


def update_source(args):
    source = load_json(args.source)
    app = validate_source(source, args.bundle_id)
    ipa_path = Path(args.ipa)
    checksum = verify_checksum(ipa_path, args.checksum)
    info = read_ipa_info(ipa_path)
    actual_bundle_id = str(info.get("CFBundleIdentifier") or "")
    if actual_bundle_id != args.bundle_id:
        raise SourceError(
            f"IPA Bundle ID 不符合预期: {actual_bundle_id}（应为 {args.bundle_id}）"
        )

    release = load_json(args.release_json)
    _, asset_url, asset_size = find_release_asset(release, ipa_path)
    latest = build_version(info, release, asset_url, asset_size)
    identity = (latest["version"], latest["buildVersion"])

    # 新版始终位于首位；相同版本和构建号会被替换，其他历史版本完整保留。
    historical = [
        item
        for item in app["versions"]
        if (str(item["version"]), str(item["buildVersion"])) != identity
    ]
    app["versions"] = [latest, *historical]
    validate_source(source, args.bundle_id)
    Path(args.source).write_text(
        json.dumps(source, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    print(
        f"AltSource 已更新: {latest['version']} ({latest['buildVersion']}), "
        f"size={asset_size}, sha256={checksum}"
    )


def validate_command(args):
    source = load_json(args.source)
    app = validate_source(source, args.bundle_id)
    print(
        f"AltSource 校验通过: {source['identifier']}, "
        f"{app['bundleIdentifier']}, versions={len(app['versions'])}"
    )


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    validate_parser = subparsers.add_parser("validate", help="校验 altstore.json")
    validate_parser.add_argument("--source", required=True)
    validate_parser.add_argument("--bundle-id", default=DEFAULT_BUNDLE_ID)
    validate_parser.set_defaults(handler=validate_command)

    update_parser = subparsers.add_parser("update", help="从 IPA 和 Release 更新 Source")
    update_parser.add_argument("--source", required=True)
    update_parser.add_argument("--ipa", required=True)
    update_parser.add_argument("--checksum", required=True)
    update_parser.add_argument("--release-json", required=True)
    update_parser.add_argument("--bundle-id", default=DEFAULT_BUNDLE_ID)
    update_parser.set_defaults(handler=update_source)
    return parser


def main():
    args = build_parser().parse_args()
    try:
        args.handler(args)
    except (OSError, SourceError) as exc:
        print(f"错误: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
