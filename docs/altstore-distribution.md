# Atolla AltStore 自动更新分发

## Source 地址

在 iPhone 的 AltStore Classic 中添加以下 Source：

```text
https://raw.githubusercontent.com/tianyadan/Atolla/main/altstore.json
```

应用 Bundle ID 固定为 `com.atolla.mobile`。保持该值不变，AltStore 才会将新版本识别为已安装 Atolla 的更新。

## 自动发布流程

1. 公司 Mac 执行本地脚本构建移动端 Web、同步 Capacitor、生成 Xcode archive 和未签名 IPA：

   ```bash
   scripts/local-ios-release.sh --yes --release-notes-file /path/to/release-notes.md
   ```

2. 脚本从 Xcode 构建设置及归档后的 `Info.plist` 读取版本、构建号和 Bundle ID，随后上传以下两个 GitHub Release 资产：

   - `*.ipa`
   - `*.ipa.sha256`

3. Release 发布后，`Update AltStore Source` GitHub Actions 工作流自动执行：

   - 下载且确认 Release 中只有一份 IPA 和对应 SHA-256；
   - 解包 IPA，读取 `CFBundleShortVersionString`、`CFBundleVersion`、`CFBundleIdentifier` 和 `MinimumOSVersion`；
   - 校验 Bundle ID、SHA-256、Release 资产文件名及字节大小；
   - 从 Release 的发布时间、正文和下载资产生成版本记录；
   - 将新版本插入 `versions` 数组首位，同版本加同构建号自动去重，其他历史版本保留；
   - 再次验证 JSON 后提交到公共仓库 `main` 分支。

4. AltStore 下次刷新 Source 时即可看到更新。未签名 IPA 由 AltStore 使用用户自己的 Apple ID 在本地重新签名，仓库和 Actions 不需要 Apple ID 密码、证书私钥或描述文件。

## 更新说明

使用 `--release-notes-file` 指定本次功能变化和修复内容。本地脚本会用专用标记将其写入 GitHub Release，Actions 只提取该区域作为 AltStore 的 `localizedDescription`；未使用该参数时则回退到完整 Release 正文。更新说明中不要写入凭据或内部敏感信息。

## 手动补跑

如果 Release 已发布但工作流未运行，可在 GitHub Actions 中打开 `Update AltStore Source`，选择 `Run workflow`，填写已存在的 Release tag。补跑会按版本号和构建号去重，不会重复添加历史记录。

## 发布前检查

本地可运行：

```bash
python3 scripts/test_update_altstore_source.py
python3 scripts/update-altstore-source.py validate \
  --source altstore.json \
  --bundle-id com.atolla.mobile
```

GitHub 仓库需要允许 Actions 写入内容：`Settings → Actions → General → Workflow permissions → Read and write permissions`。工作流仅使用 GitHub 自动提供的短期 `GITHUB_TOKEN`，不需要新增长期密钥。

## 故障保护

- IPA 缺失、存在多个 IPA、SHA-256 不一致、文件大小不一致或 Bundle ID 改变时，工作流会失败且不会修改 Source。
- 相同版本号和构建号再次补跑时会替换对应记录，其余旧版本不受影响。
- Xcode 工程签名配置不会被工作流或 Source 更新脚本修改。
