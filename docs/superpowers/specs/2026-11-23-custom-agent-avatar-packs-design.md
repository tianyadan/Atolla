# Atolla 自定义数字员工像素头像包设计

日期：2026-11-23

## 1. 背景与目标

Atolla 当前使用内置像素水母精灵图：12 种颜色、8 帧、9 种动作，由 PC Web、远程 Web 和 iOS 资源包分别内置。数字员工只保存 `jelly_color`，中继镜像也只同步颜色。

本功能允许用户复制标准提示词，使用外部 AI 生成按动作目录组织的多张 PNG，打包为 ZIP 后导入 Atolla。Atolla 校验并自动合成为标准精灵图，加入头像素材库，并允许数字员工选择。自定义头像必须同步到中继服务器；Mac 离线后，已同步素材仍需在 App/Web 正常显示。

## 2. 用户目标

- 不要求用户手工制作精灵图大图。
- 用户只需准备符合规范的多 PNG ZIP 包。
- 在设置页统一完成提示词复制、ZIP 上传、预览、编辑、删除和同步状态查看。
- 创建、复制、编辑数字员工时均能选择系统水母或自定义头像。
- PC、远程 Web、iOS App、灵动岛和 Widget 使用同一套头像和动作状态。
- Mac 离线时，中继端和已缓存客户端仍可读取头像。

## 3. 非目标

- 首版不在 Atolla 内调用第三方图片生成 API。
- 首版不提供逐像素编辑器、逐帧绘制或裁剪工具。
- 首版不建设公开头像市场、跨用户分享或版权交易系统。
- 不允许自定义 JavaScript、SVG、GIF、视频或可执行内容。
- 不改变现有数字员工状态与动作状态的业务含义。

## 4. 已选方案与备选方案

### 4.1 已选：中继文件目录 + 数据库元数据 + 客户端缓存

- Mac 仅保存标准化后的 manifest、预览图和精灵图；原始 ZIP 和源帧只用于导入过程，不长期保留。
- 中继服务器持久化保存标准精灵图文件。
- Mac 与中继数据库只保存素材元数据、版本、校验值和引用关系。
- App/Web 按素材 ID 和版本下载，并持久化到本地缓存。
- 中继静态资源接口支持 ETag 和不可变版本 URL。

选择原因：符合当前单体、自托管、小规模设备管理定位；不引入 OSS；相比数据库 BLOB 更易缓存、备份和排查。

### 4.2 未选：数据库 BLOB

优点是事务集中，缺点是数据库膨胀、静态资源响应和备份成本高。

### 4.3 未选：OSS/S3

优点是扩展性强，缺点是增加外部服务、凭据、签名 URL 和部署复杂度，不符合当前产品规模。

## 5. 素材包规范

### 5.1 ZIP 目录

```text
avatar-pack.zip
├── manifest.json
└── frames/
    ├── idle/000.png ... 007.png
    ├── typing/000.png ... 007.png
    ├── sleep/000.png ... 007.png
    ├── eat/000.png ... 007.png
    ├── alert/000.png ... 007.png
    ├── error/000.png ... 007.png
    ├── celebrate/000.png ... 007.png
    ├── ponder/000.png ... 007.png
    └── coding/000.png ... 007.png
```

首版要求 9 个动作全部存在，每个动作严格 8 帧，共 72 张 PNG。固定文件名避免依赖目录遍历顺序。

### 5.2 manifest.json

```json
{
  "schema": "atolla.avatar-pack.v1",
  "name": "蓝色机械水母",
  "version": "1.0.0",
  "author": "local-user",
  "license": "personal-use",
  "frameSize": 48,
  "framesPerAction": 8,
  "actions": [
    "idle", "typing", "sleep", "eat", "alert",
    "error", "celebrate", "ponder", "coding"
  ]
}
```

### 5.3 PNG 要求

- RGBA PNG，透明背景。
- 所有帧尺寸一致。
- 首版接受 16×16、32×32 或 48×48；推荐 AI 输出 48×48。
- 角色主体不得超出画布，帧之间不得改变画布尺寸。
- 禁止 APNG、调色板动画、ICC 外链和附加文件。
- 导入后以最近邻缩放生成 16、32、48 三档资源，避免像素插值发虚。
- 每个标准化输出文件分别计算 SHA-256；另按固定文件顺序计算整包 `package_checksum`。

### 5.4 标准生成结果

每次导入生成：

```text
pack-root/{pack_id}/{version}/
├── manifest.json
├── preview.png
├── sprite@16.png   # 128×144
├── sprite@32.png   # 256×288
└── sprite@48.png   # 384×432
```

布局固定为 8 列帧 × 9 行动作，与现有 `JellyAvatar` 播放逻辑一致。

## 6. 提示词与模板

设置页提供：

- “复制生成提示词”按钮：复制完整角色一致性、透明背景、动作清单、帧序号和像素规格要求。
- “下载素材包模板”按钮：下载仅含 `manifest.json`、目录结构和说明的模板 ZIP。
- 提示词明确要求同一角色、同一画布、同一视角、固定配色和轮廓，仅改变动作。
- 提示词不承诺第三方 AI 一次直接返回 ZIP；用户可以按模板整理生成结果。

导入校验负责发现角色尺寸漂移、缺帧和格式问题，但不尝试判断角色美术是否一致；最终由用户在动作预览中确认。

## 7. PC 设置页

设置菜单新增“自定义 Agent 头像”模块，沿用现有设置页文字层级和深色主题。

### 7.1 页面区域

1. 使用说明
   - 简述“复制提示词 → 使用 AI 生成 → 按模板打包 → 上传 ZIP”。
   - 提供复制提示词和下载模板两个操作。

2. 上传区域
   - 支持点击选择和拖放 ZIP。
   - 显示解压、校验、合成、保存、同步五个阶段。
   - 校验完成后先展示九动作预览，用户确认后安装。

3. 已安装素材库
   - 卡片展示动画预览、名称、版本、使用人数和中继同步状态。
   - 支持预览、重命名/修改作者与许可说明、替换素材、删除。
   - 替换 PNG 必须产生新版本，禁止原地覆盖同一版本 URL。

### 7.2 删除规则

- 被任一数字员工引用时禁止删除，提示先更换这些员工的头像。
- 未被引用时允许删除本机素材，并向中继发送删除墓碑。
- 系统内置水母不可编辑、不可删除。
- 中继收到删除后记录 `deleted_at` 并立即从素材列表隐藏；旧版本文件继续提供 7 天，避免离线客户端恢复时瞬间破图。
- 素材目录接口返回目录版本和删除墓碑；客户端联网后清理对应缓存，7 天后中继物理清理文件。

## 8. 数字员工头像选择

现有颜色选择器升级为头像选择器：

- “系统头像”分组：保留 12 色水母。
- “自定义头像”分组：展示已安装素材包的 idle 动画预览。
- 未选择自定义素材时继续使用 `jelly_color`。
- 自定义素材缺失、同步失败或版本不兼容时回退对应 `jelly_color`，不能显示破图。

创建、复制、人才市场招聘后的设置页和数字员工编辑页复用同一选择器。

## 9. 本机数据模型

新增 `avatar_packs` 表，保存素材包稳定身份和可编辑元数据：

| 字段 | 说明 |
|---|---|
| `id` | 本机自增主键 |
| `pack_id` | UUID，素材包稳定标识，唯一 |
| `name` | 用户可编辑名称 |
| `author` | 作者说明 |
| `license` | 许可说明 |
| `sync_status` | `pending/syncing/synced/error` |
| `sync_error` | 最近一次同步错误 |
| `created_at/updated_at` | 时间 |

新增 `avatar_pack_versions` 表，保存不可变版本：

| 字段 | 说明 |
|---|---|
| `pack_id` | 关联素材包 UUID |
| `version` | 递增整数版本，与 `pack_id` 联合唯一 |
| `source_version` | manifest 中的展示版本 |
| `package_checksum` | 整包标准化输出 SHA-256 |
| `file_checksums_json` | manifest、preview、三档 sprite 各自 SHA-256 |
| `frame_size` | 导入源帧尺寸 |
| `storage_path` | 本机相对存储路径 |
| `size_bytes` | 标准化输出总大小 |
| `created_at` | 版本创建时间 |

`managed_agents` 新增：

- `avatar_pack_id VARCHAR(64) NOT NULL DEFAULT ''`
- `avatar_pack_version INTEGER NOT NULL DEFAULT 0`

保留 `jelly_color` 作为系统头像选择和故障回退，不复用历史 `avatar_url`。

## 10. 本机存储与 API

建议本机目录：

```text
~/.atolla/avatar-packs/{pack_id}/{version}/
```

管理 API：

- `GET /api/admin/avatar-packs`
- `GET /api/admin/avatar-packs/prompt`
- `GET /api/admin/avatar-packs/template`
- `POST /api/admin/avatar-packs/import`（multipart ZIP，先校验并返回临时预览）
- `POST /api/admin/avatar-packs/import/{token}/confirm`
- `PATCH /api/admin/avatar-packs/{pack_id}`（仅元数据）
- `POST /api/admin/avatar-packs/{pack_id}/replace`（新版本）
- `DELETE /api/admin/avatar-packs/{pack_id}`
- `GET /api/admin/avatar-packs/{pack_id}/{version}/sprite@{scale}.png`

数字员工创建、复制、更新接口增加 `avatar_pack_id` 和 `avatar_pack_version`。

## 11. ZIP 安全边界

- 最大压缩包 12 MB。
- 最大解压体积 40 MB。
- 最大文件数量 100。
- 只接受根目录 `manifest.json` 和 `frames/**/*.png`。
- 拒绝绝对路径、`..`、符号链接、硬链接、重复路径和大小写冲突路径。
- 读取前检查压缩比，防止 ZIP 炸弹。
- PNG 必须能由 Go 标准图像解码器完整解码；解码后重新编码，剥离无关元数据。
- 临时文件使用独立随机目录；失败或取消后通过可恢复/受控清理机制处理，不执行宽泛删除命令。
- 安装前计算整包与逐文件 SHA-256；同一 `package_checksum` 重复导入时拒绝新建，并引导用户打开已有素材包。
- 导入完成后不保留原始 ZIP 和 72 张源帧；替换素材时需要重新上传 ZIP。

## 12. 中继持久化

### 12.1 文件目录

```text
{relay-data}/avatar-packs/{instance_id}/{pack_id}/{version}/
├── manifest.json
├── preview.png
├── sprite@16.png
├── sprite@32.png
└── sprite@48.png
```

目录必须挂载到中继服务器持久化卷，不得放进前端构建 `dist`。

### 12.2 中继数据库

新增 `avatar_packs` 元数据表和 `avatar_pack_versions` 不可变版本表；版本表包含：

- `instance_id`
- `pack_id`
- `version`
- `name`
- `package_checksum`
- `file_checksums_json`
- `manifest_json`
- `storage_path`
- `size_bytes`
- `synced_at`
- 联合唯一键 `(instance_id, pack_id, version)`

### 12.3 同步协议

Mac 导入确认后：

1. 本机写入数据库与标准化文件。
2. 标记 `pending`，后台上传 manifest 和三个精灵图。
3. 中继先写临时版本目录，校验整包和逐文件 checksum 后原子切换为可见版本。
4. 中继返回成功，本机标记 `synced`。
5. 推送 agents mirror，数字员工 payload 增加：
   - `avatar_pack_id`
   - `avatar_pack_version`
   - `avatar_pack_checksum`
6. 网络失败保留本机安装结果，指数退避重试；设置页显示错误和手动重试。
7. 未同步素材允许在 PC 选择，但镜像在素材同步成功前只发送 `jelly_color` 回退值；素材同步成功后自动重新推送相关数字员工镜像，保证“先资源、后引用”。

上传使用设备现有中继身份认证，不允许站点访客直接上传素材。

### 12.4 下载接口

站点接口提供带实例鉴权的资源读取：

```text
GET /api/site/instances/{instance_id}/avatar-packs/{pack_id}/{version}/sprite@{scale}.png
```

- 返回当前精灵图自己的文件 checksum 作为强 ETag。
- 版本 URL 不可变，使用长期缓存。
- 未解锁实例不得读取。
- 不允许目录参数直接参与文件路径拼接；只能通过数据库解析已登记资源。

## 13. App/Web 缓存与展示

- 远程 Web 的 `JellyAvatar` 扩展为系统素材或自定义素材两种来源。
- 根据显示尺寸和 DPR 选择 16/32/48 资源。
- 首次读取从中继下载；成功后写入浏览器 Cache Storage，并记录 checksum。
- 离线时优先使用缓存；缓存缺失则回退系统水母。
- 新版本使用新 URL，不污染旧缓存。
- App 的 Capacitor WebView复用同一下载与缓存逻辑。
- iOS 主 App 必须通过 Capacitor 原生桥接把已下载并校验的三档精灵图写入 App Group 共享目录。
- App 收到 agents mirror 后主动预取当前数字员工引用的素材包，不依赖用户先打开某个对话。
- Live Activity / Widget 数据增加 `avatar_pack_id`、`avatar_pack_version`、`avatar_pack_checksum`，同时保留 `jelly_color` 回退值。
- `JellyAvatarView` 优先从 App Group 的 `{pack_id}/{version}/sprite@{scale}.png` 读取；缺失、校验失败或版本不兼容时回退内置水母。
- App Group 写入采用临时文件校验后原子替换，Widget 不能读取半写入资源。
- iOS 系统不保证 App 长期未启动时完成后台下载；因此新素材至少成功同步到主 App 一次后，灵动岛和 Widget 才能使用，未同步期间使用系统水母而不是破图。

Mac 离线不影响中继文件接口，因此已上传和已缓存素材均可显示。

## 14. 编辑与版本规则

- 名称、作者、许可说明属于元数据编辑，不递增素材版本。
- 替换任意 PNG 会重新校验、合成并创建新版本。
- 数字员工切换到新版本后再推送镜像；旧版本在仍有引用时保留。
- 首版不自动把使用旧版本的员工升级到新版本；用户在替换确认页选择“将使用旧版本的员工一并升级”，默认开启。
- 中继仅在没有任何镜像引用且超过安全保留期后清理旧版本；首版安全保留期为 7 天。

## 15. 错误与回退

- 导入错误精确到动作、帧和原因，例如“coding/005.png 尺寸为 64×64，应为 48×48”。
- 中继同步失败不阻断 PC 使用，但明确显示“仅本机可用”。
- App/Web 下载失败、checksum 不一致、解码失败时回退系统水母并安排后台重试。
- 素材包被删除或权限失效时不保留破图 URL。
- 客户端不执行素材内脚本，不解析外部 URL。

## 16. 验收标准

1. 用户可以复制提示词、下载模板并导入合法 ZIP。
2. 非法 ZIP、缺帧、错尺寸、目录穿越和压缩炸弹均被拒绝。
3. 导入预览可切换九个动作，确认后才安装。
4. 设置页可查看、编辑、替换和删除未使用素材包。
5. 数字员工可选择自定义头像，所有 PC 展示入口一致更新。
6. 中继同步成功后，远程 Web、App、灵动岛和 Widget 展示同一头像和动作；iOS 原生入口在主 App 完成一次素材同步后生效。
7. Mac 离线后，中继端已同步素材仍可下载；已缓存 App/Web 离线时仍可显示。
8. 素材缺失或损坏时统一回退系统水母。
9. 替换素材产生新版本，不发生旧缓存覆盖。
10. 系统内置水母和现有 `jelly_color` 用户数据保持兼容。

## 17. 测试范围

- Go：ZIP 安全校验、PNG 解码/重编码、精灵合成、数据表 CRUD、引用保护、同步重试。
- PC Web：设置模块、导入阶段、预览、头像选择器、回退显示。
- 中继 Server：上传认证、文件原子写入、checksum、下载鉴权、ETag、删除保护。
- 远程 Web：动态素材 URL、Cache Storage、离线回退、镜像字段解析。
- iOS：Capacitor 缓存、原生桥接下载、App Group 原子写入、Live Activity 字段传递、Widget 自定义精灵读取与回退。
- 兼容：没有 `avatar_pack_id` 的旧镜像继续按 `jelly_color` 渲染。

## 18. 实现者可自行决定

- 具体数据库索引名、Go 类型名、React 组件拆分和 CSS 类名。
- 预览动画控件的微交互细节，但必须遵循当前设置页主题。
- 后台重试的精确退避参数，只要有上限、抖动且可手动重试。
- 临时预览 token 的具体格式，只要不可猜测且短期过期。
