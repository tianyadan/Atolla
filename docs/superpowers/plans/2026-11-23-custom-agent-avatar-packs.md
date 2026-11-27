# Atolla 自定义数字员工像素头像包 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用户可导入符合规范的多动作 PNG ZIP，Atolla 自动生成精灵图并让自定义头像在 PC、macOS 灵动岛、中继 Web、iOS App、灵动岛和 Widget 中可靠显示。

**Architecture:** Go 本机端负责不可信 ZIP 校验、精灵合成、本机版本化存储和管理 API；同步器先把不可变素材上传到中继持久化目录，再发布包含头像引用的数字员工镜像。远程 Web 使用版本 URL 与 Cache Storage，iOS 通过 Capacitor 桥接写入 App Group，所有渲染端在资源缺失或校验失败时统一回退 `jelly_color`。

**Tech Stack:** Go 1.26、Gin、SQLite/MySQL、React 19、Node test runner、TypeScript、Express、Vitest、Capacitor、Swift、SwiftUI、ActivityKit、WidgetKit

**Spec:** `docs/superpowers/specs/2026-11-23-custom-agent-avatar-packs-design.md`

## 实施状态（2026-11-23）

- 已完成 ZIP 安全导入、标准精灵合成、本机版本化存储、设置页管理和数字员工头像选择。
- 已完成素材优先同步、中继持久化、不可变下载缓存，以及 PC、远程 Web、iOS App、灵动岛、Widget、macOS AtollaIsland 渲染与回退。
- 已完成素材替换升版：旧版本保留，可选择是否把该素材包所有旧版本引用的员工原子升级到新版本。
- 已完成删除引用保护和持久化墓碑队列；Mac 离线删除后会在中继恢复时自动补发，重复发送保持幂等。
- 已完成导入预览主动取消与过期清理、完整 AI 生成提示词、ZIP 尾随 JSON/APNG/压缩比等安全边界，以及 PC 管理员 JWT 授权精灵加载。
- 已完成 Web/iOS 墓碑缓存清理：目录立即隐藏已删除素材，不可变直链保留 7 天，过期后即使物理清理尚未运行也返回 404。
- 全量 Go、PC Web、Relay Server/Web、Swift 测试与构建通过；iOS Simulator 工程构建通过。`ios:widget` 工程生成脚本因本机未安装 Ruby `xcodeproj` 未执行，工程引用已直接维护并由最终 Xcode 构建验证。
- 本轮未创建提交；以下 Commit 步骤仅保留为历史拆分建议。

## Global Constraints

- 首版固定 `atolla.avatar-pack.v1`：9 个动作、每动作 8 帧、共 72 张 RGBA PNG；动作顺序为 `idle/typing/sleep/eat/alert/error/celebrate/ponder/coding`。
- 输入只接受 16×16、32×32、48×48；ZIP 最大 12 MB、解压后最大 40 MB、最多 100 个文件。
- 标准输出固定为 `manifest.json`、`preview.png`、`sprite@16.png`、`sprite@32.png`、`sprite@48.png`，布局为 8 列 × 9 行，缩放必须使用最近邻。
- 原始 ZIP 和 72 张源帧仅用于导入，不长期保存；不可执行素材中的脚本、SVG、外链或其他主动内容。
- 本机与中继都采用 `pack_id + version` 不可变版本；元数据编辑不升版，替换素材必须新建版本。
- 同步顺序必须是“先素材、后引用”；素材未同步时 PC 可用，但远程镜像只能发布 `jelly_color` 回退，成功后自动重推镜像。
- Mac 离线后，中继已同步素材仍可下载；App/Web 已缓存素材离线仍须显示。
- 被数字员工引用的素材包禁止删除；中继墓碑立即隐藏素材，未引用旧文件保留 7 天后才清理。
- `managed_agents.jelly_color` 必须保留，任何下载、校验、解码或版本兼容失败都显示系统水母，禁止破图。
- 不引入 OSS/S3，不把素材写入前端 `dist`；中继目录必须位于持久化数据卷。
- 不启动或重启 Go 后端；验证使用单元测试、构建和静态检查。
- 当前工作区已有大量未提交变更。实施时不得覆盖、回滚或混入无关改动；每次只暂存本任务明确列出的文件。

## Review Focus

- ZIP 路径穿越、符号链接、重复/大小写冲突路径和高压缩比输入必须在写入正式目录前被拒绝；Task 2 的表驱动测试锁定。
- 同一 `package_checksum` 重复导入不得创建第二个素材包；确认 token 过期或被重复使用不得重复安装；Task 3 的服务测试锁定。
- 素材同步失败时不得把自定义引用提前写入 agents mirror；成功后必须自动重推；Task 7 的同步状态机测试锁定。
- 自定义精灵损坏、checksum 不一致、离线缓存缺失或旧镜像无头像字段时，所有客户端必须回退 `jelly_color`；Tasks 6、9、10、11、12 分端测试锁定。
- 替换素材产生新版本后，仍引用旧版本的员工和离线客户端不得被旧 URL 覆盖或立即失效；Tasks 3、8、9 的版本与保留测试锁定。

---

### Task 1: 本机数据库、领域类型与数字员工头像引用

**Files:**
- Create: `server/internal/store/avatar_pack_migrate.go`
- Create: `server/internal/store/avatar_packs.go`
- Create: `server/internal/store/avatar_packs_test.go`
- Modify: `server/internal/store/store.go`
- Modify: `server/internal/store/managed_agents.go`
- Modify: `server/internal/store/managed_agents_test.go`
- Modify: `server/internal/store/schema.sqlite.sql`
- Modify: `db/schema.sqlite.sql`
- Modify: `db/schema.sql`
- Create: `db/migrate_v0.6.10.sql`

**Interfaces:**
- Produces: `store.AvatarPack`, `store.AvatarPackVersion`, `store.AvatarPackRef`；`CreateAvatarPack`、`ListAvatarPacks`、`GetAvatarPackVersion`、`UpdateAvatarPackMetadata`、`MarkAvatarPackSyncState`、`DeleteUnreferencedAvatarPack`。
- Produces: `ManagedAgent.AvatarPackID string`、`ManagedAgent.AvatarPackVersion int` 和对应 `ManagedAgentInput` 字段。
- Consumes: 现有 `store.Store` 方言辅助、`managedSelectCols` 和启动时幂等迁移模式。

- [ ] **Step 1: 写失败的 Store 测试**

覆盖建表幂等、`(pack_id, version)` 唯一约束、checksum 去重、元数据编辑不改版本、被引用删除返回明确错误、未引用物理删除本机记录，以及旧 `managed_agents` 行默认 `avatar_pack_id='' / avatar_pack_version=0`。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd server && go test ./internal/store -run 'AvatarPack|ManagedAgentAvatar' -count=1`

Expected: FAIL，缺少头像包表、类型和方法。

- [ ] **Step 3: 实现幂等迁移与 Store API**

表字段严格采用设计文档第 9 节；`sync_status` 仅接受 `pending/syncing/synced/error`。在 `EnsureSchema` 中接入迁移，并同步三份 schema 与 MySQL 迁移脚本。

- [ ] **Step 4: 扩展数字员工扫描、创建、复制与更新 SQL**

所有 select/scan/insert/update 顺序保持一致；自定义引用为空时继续完全按现有 `jelly_color` 行为运行。

- [ ] **Step 5: 运行测试确认 GREEN**

Run: `cd server && go test ./internal/store -run 'AvatarPack|ManagedAgent' -count=1`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(avatar): add local avatar pack schema`

### Task 2: 安全 ZIP 校验与标准精灵图生成

**Files:**
- Create: `server/internal/avatarpack/types.go`
- Create: `server/internal/avatarpack/import.go`
- Create: `server/internal/avatarpack/import_test.go`
- Create: `server/internal/avatarpack/sprite.go`
- Create: `server/internal/avatarpack/sprite_test.go`
- Create: `server/internal/avatarpack/testdata/README.md`

**Interfaces:**
- Produces: `avatarpack.ProcessZIP(ctx context.Context, archive io.ReaderAt, archiveSize int64, stagingRoot string) (avatarpack.BuildResult, error)`。
- Produces: `BuildResult.Manifest`、`BuildResult.PackageChecksum`、`BuildResult.FileChecksums`、`BuildResult.OutputDir`、`BuildResult.SizeBytes`。
- Consumers: Task 3 的导入预览与确认服务。

- [ ] **Step 1: 写 ZIP 安全边界表驱动测试**

至少覆盖合法 72 帧、缺动作、缺帧、多帧、错文件名、错尺寸、非 RGBA/APNG、损坏 PNG、额外文件、绝对路径、`..`、符号/硬链接、重复路径、大小写冲突、超过 100 文件、12 MB 压缩包、40 MB 解压体积和异常压缩比。

- [ ] **Step 2: 写精灵与 checksum 失败测试**

断言输出尺寸分别为 128×144、256×288、384×432；固定像素落在正确动作行/帧列；缩放无插值；重复输入生成完全相同的逐文件 checksum 与 `package_checksum`。

- [ ] **Step 3: 运行测试确认 RED**

Run: `cd server && go test ./internal/avatarpack -count=1`

Expected: FAIL，包尚不存在。

- [ ] **Step 4: 实现最小安全处理管线**

先读取并校验中央目录，再解压到随机 staging；使用 Go 标准图像解码后重新编码 PNG，剥离元数据；按固定动作/帧顺序合成，任何失败都不得发布正式目录。

- [ ] **Step 5: 运行测试确认 GREEN**

Run: `cd server && go test ./internal/avatarpack -count=1`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(avatar): validate and compose avatar packs`

### Task 3: 本机素材管理服务、临时预览与版本规则

**Files:**
- Create: `server/internal/service/avatar_packs.go`
- Create: `server/internal/service/avatar_packs_test.go`
- Modify: `server/internal/service/service.go`

**Interfaces:**
- Produces: `PrepareAvatarPackImport(ctx context.Context, archive io.ReaderAt, size int64) (AvatarPackPreview, error)`。
- Produces: `ConfirmAvatarPackImport(ctx context.Context, token string) (store.AvatarPack, error)`、`ReplaceAvatarPack(ctx context.Context, packID string, archive io.ReaderAt, size int64, upgradeAgents bool) (AvatarPackPreview, error)`。
- Produces: `ListAvatarPacks`、`UpdateAvatarPackMetadata`、`DeleteAvatarPack`、`RetryAvatarPackSync`、`OpenAvatarPackFile`。
- Consumes: Task 1 Store API 和 Task 2 `avatarpack.ProcessZIP`。

- [ ] **Step 1: 写服务失败测试**

覆盖预览不落正式库、确认后原子发布到 `~/.atolla/avatar-packs/{pack_id}/{version}`、token 不可猜测且短期过期/单次使用、重复 checksum 指向已有素材、替换生成递增版本、默认升级引用员工、选择不升级时保留旧引用、引用保护删除和同步状态转换。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd server && go test ./internal/service -run AvatarPack -count=1`

Expected: FAIL，缺少管理服务。

- [ ] **Step 3: 实现服务与受控临时目录生命周期**

正式文件先写同文件系统临时目录、校验后原子重命名；测试通过可注入 storage root 和 clock。不得用宽泛目录删除；清理仅针对服务创建且已校验前缀的 staging 目录。

- [ ] **Step 4: 实现元数据编辑、替换、引用升级和删除事务**

数据库提交与文件发布失败必须可恢复；删除本机记录前再次在事务内检查引用。

- [ ] **Step 5: 运行测试确认 GREEN**

Run: `cd server && go test ./internal/service -run AvatarPack -count=1`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(avatar): add local avatar pack service`

### Task 4: 本机管理 API、提示词与模板下载

**Files:**
- Create: `server/internal/handler/avatar_packs.go`
- Create: `server/internal/handler/avatar_packs_test.go`
- Modify: `server/internal/handler/handler.go`

**Interfaces:**
- Produces routes: `GET /api/admin/avatar-packs`、`GET /prompt`、`GET /template`、`POST /import`、`POST /import/:token/confirm`、`DELETE /import/:token`、`PATCH /:packId`、`POST /:packId/replace`、`POST /:packId/retry-sync`、`DELETE /:packId`、`GET /:packId/:version/sprite@:scale.png`。
- Consumes: Task 3 服务接口；所有路由沿用管理员 JWT。

- [ ] **Step 1: 写 Gin handler 失败测试**

覆盖未登录 401、非 ZIP/超限 400、合法导入预览、确认安装、错误精确到 `action/frame`、提示词内容包含九动作与规格、模板 ZIP 结构、资源 MIME/ETag、引用中删除 409 和不存在 404。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd server && go test ./internal/handler -run AvatarPack -count=1`

Expected: FAIL，路由不存在。

- [ ] **Step 3: 实现 handler 与固定文案/模板生成**

multipart 只接收一个 `file`；模板不包含生成图片；资源读取只能通过数据库记录解析，不允许 URL 参数直接拼文件路径。

- [ ] **Step 4: 接入路由并运行测试确认 GREEN**

Run: `cd server && go test ./internal/handler -run AvatarPack -count=1`

Expected: PASS。

- [ ] **Step 5: Commit**

Commit message: `feat(avatar): expose avatar pack admin api`

### Task 5: PC 设置页素材库与导入交互

**Files:**
- Create: `web/src/avatarPacks.js`
- Create: `web/src/avatarPacks.test.js`
- Create: `web/src/AvatarPackSettings.jsx`
- Create: `web/src/AvatarPackSettings.test.js`
- Modify: `web/src/App.jsx`
- Modify: `web/src/App.css`
- Modify: `web/src/i18n/messages.js`

**Interfaces:**
- Produces: `fetchAvatarPacks`、`importAvatarPack`、`confirmAvatarPack`、`replaceAvatarPack`、`updateAvatarPackMetadata`、`deleteAvatarPack`、`retryAvatarPackSync`。
- Produces: 设置页“自定义 Agent 头像”折叠模块和九动作预览。
- Consumers: Task 6 的头像选择器使用同一列表与类型规范。

- [ ] **Step 1: 写纯 API/状态机失败测试**

覆盖 `idle → extracting → validating → composing → saving → syncing`、导入失败保留错误、确认按钮防重复、删除引用中提示、重复 checksum 定位已有卡片和同步失败手动重试。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd web && node --test src/avatarPacks.test.js src/AvatarPackSettings.test.js`

Expected: FAIL，模块不存在。

- [ ] **Step 3: 实现设置模块**

支持复制提示词、下载模板、点击/拖放 ZIP、九动作预览确认、素材卡片、元数据编辑、替换、删除和同步状态；沿用现有深色设置页层级，不新增独立导航页面。

- [ ] **Step 4: 补 i18n 与简约样式并验证**

Run: `cd web && node --test src/avatarPacks.test.js src/AvatarPackSettings.test.js && npm run lint && npm run build`

Expected: tests、lint、build 全部 PASS。

- [ ] **Step 5: Commit**

Commit message: `feat(avatar): add custom avatar pack settings`

### Task 6: 数字员工选择器、PC 渲染与本机 macOS 灵动岛字段

**Files:**
- Create: `web/src/AvatarPicker.jsx`
- Create: `web/src/avatarPackRef.js`
- Create: `web/src/avatarPackRef.test.js`
- Modify: `web/src/JellyAvatar.jsx`
- Modify: `web/src/JellyAvatar.test.js`
- Modify: `web/src/ManagedAgents.jsx`
- Modify: `web/src/TalentMarket.jsx`
- Modify: `web/src/DigitalHumanCards.jsx`
- Modify: `web/src/ModernWorkspace.jsx`
- Modify: `web/src/LegacyMemoryShelf.jsx`
- Modify: `server/internal/handler/managed_agents.go`
- Modify: `server/internal/handler/managed_agents_test.go`
- Modify: `server/internal/service/agent_clone.go`
- Modify: `server/internal/service/agent_clone_test.go`
- Modify: `server/internal/service/island_events.go`
- Modify: `server/internal/service/island_events_test.go`

**Interfaces:**
- Produces: `resolveAvatarPackRef(agent) -> { packId, version, checksum? } | null` 和 `AvatarPicker`；本机对象可不带 checksum，远程镜像必须带 checksum。
- Produces: `JellyAvatar` 新增可选 `pack`；加载失败时仍按 `color` 渲染。
- Produces API fields: `avatar_pack_id`、`avatar_pack_version`，并在本机岛事件中透传。
- Consumes: Task 1 字段、Task 4 本机资源 URL、Task 5 素材列表。

- [ ] **Step 1: 写前后端失败测试**

覆盖创建/复制/编辑保存自定义引用、系统头像清空引用、人才市场招聘复用选择器、所有 PC 列表/对话入口传递 pack、精灵加载失败回退色水母、旧响应无字段仍兼容。

- [ ] **Step 2: 运行测试确认 RED**

Run PC: `cd web && node --test src/avatarPackRef.test.js src/JellyAvatar.test.js`

Run Go: `cd server && go test ./internal/handler ./internal/service -run 'ManagedAgentAvatar|CloneAvatar|IslandAvatar' -count=1`

Expected: FAIL，字段和选择器尚未接入。

- [ ] **Step 3: 扩展管理接口和复制逻辑**

保存前确认 pack/version 存在；切回系统头像时原子清空自定义引用但保留所选 `jelly_color`。

- [ ] **Step 4: 实现统一选择器与 `JellyAvatar` 双来源渲染**

系统头像与自定义头像分组展示；所有已知 PC 头像入口改用同一 `resolveAvatarPackRef`，不得只改员工设置弹窗。

- [ ] **Step 5: 运行测试、lint、build 确认 GREEN**

Run: `cd web && node --test src/avatarPackRef.test.js src/JellyAvatar.test.js && npm run lint && npm run build`

Run: `cd server && go test ./internal/handler ./internal/service -run 'ManagedAgent|Clone|Island' -count=1`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(avatar): select and render custom agent avatars`

### Task 7: Mac 到中继的素材优先同步状态机

**Files:**
- Create: `server/internal/remotebridge/avatar_packs.go`
- Create: `server/internal/remotebridge/avatar_packs_test.go`
- Modify: `server/internal/remotebridge/client.go`
- Modify: `server/internal/remotebridge/agent_snapshot.go`
- Modify: `server/internal/remotebridge/agent_actions_test.go`
- Modify: `server/internal/remotebridge/handlers.go`
- Modify: `server/internal/remotebridge/bridge.go`
- Modify: `server/internal/remotebridge/registry.go`

**Interfaces:**
- Produces: `RelayClient.PutAvatarPackVersion`、`RelayClient.DeleteAvatarPack`。
- Produces: `SyncAvatarPack(ctx, packID, version)`，状态转换 `pending → syncing → synced|error`，有上限且带抖动的重试。
- Produces mirror payload: `avatar_pack_id`、`avatar_pack_version`、`avatar_pack_checksum`；仅 `synced` 时发布。
- Consumes: Tasks 1/3 的元数据和本机文件。

- [ ] **Step 1: 写同步状态机失败测试**

覆盖素材上传成功后才推引用、上传失败只推 `jelly_color`、重试成功自动重推相关员工、重复上传幂等、checksum 冲突报错、删除发送墓碑，以及并发重试单飞。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd server && go test ./internal/remotebridge -run AvatarPack -count=1`

Expected: FAIL，客户端和状态机不存在。

- [ ] **Step 3: 实现 multipart 上传客户端和同步编排**

上传 manifest、preview 和三档 sprite 及逐文件 checksum；沿用设备身份认证。任何文件未确认前不得把数据库状态置为 `synced`。

- [ ] **Step 4: 扩展镜像构造与成功后重推**

`buildAgentMirrorPayloadEx` 仅在对应版本已同步时附加三字段；失败和 pending 情况保持旧客户端兼容 payload。

- [ ] **Step 5: 运行测试确认 GREEN**

Run: `cd server && go test ./internal/remotebridge -run 'AvatarPack|AgentMirror' -count=1`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(avatar): sync packs before agent mirrors`

### Task 8: 中继数据库、持久化上传、下载与墓碑

**Files:**
- Create: `remote-relay/server/src/avatarPacks.ts`
- Create: `remote-relay/server/src/avatarPacks.test.ts`
- Modify: `remote-relay/server/src/db.ts`
- Modify: `remote-relay/server/src/routes/device.ts`
- Modify: `remote-relay/server/src/routes/site.ts`
- Modify: `remote-relay/server/src/app.ts`
- Modify: `remote-relay/server/package.json`
- Modify: `remote-relay/package-lock.json`
- Modify: `remote-relay/README.md`

**Interfaces:**
- Produces device routes: `PUT /api/device/avatar-packs/:packId/:version`、`DELETE /api/device/avatar-packs/:packId`。
- Produces site route: `GET /api/instances/:id/avatar-packs/:packId/:version/sprite@:scale.png`。
- Produces: `resolveAvatarPackDataRoot()`、`installAvatarPackVersion()`、`tombstoneAvatarPack()`、`openAvatarPackAsset()`、`cleanupExpiredAvatarPackVersions(now)`。
- Consumes: Task 7 multipart/checksum contract和现有 instance/site 解锁认证。

- [ ] **Step 1: 写中继失败测试**

覆盖设备鉴权、五文件 checksum、同版本相同 checksum 幂等、同版本不同 checksum 409、临时目录不对外可见、原子发布、站点未解锁 401/403、跨实例隔离、合法 ETag/Cache-Control、墓碑隐藏、被镜像引用旧版本保留、7 天后未引用清理。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd remote-relay/server && npm test -- src/avatarPacks.test.ts`

Expected: FAIL，表和路由不存在。

- [ ] **Step 3: 实现 schema 与持久化目录**

新增 `avatar_packs` 与 `avatar_pack_versions`；multipart 流式解析固定使用并精确锁定 `busboy@1.6.0` 与对应类型包；数据根由环境变量配置并默认位于 relay `data/avatar-packs`，README/docker 部署说明必须要求持久化挂载。

- [ ] **Step 4: 实现上传、读取、墓碑和清理**

URL 参数先查数据库再取文件；强 ETag 使用当前文件 checksum；不可变版本返回长期缓存；清理只处理数据库登记且超过保留期的精确目录。

- [ ] **Step 5: 运行测试与构建确认 GREEN**

Run: `cd remote-relay/server && npm test -- src/avatarPacks.test.ts && npm run build`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(relay): persist and serve avatar packs`

### Task 9: 远程 Web/App 的不可变缓存与自定义头像渲染

**Files:**
- Create: `remote-relay/web/src/jelly/avatarPack.ts`
- Create: `remote-relay/web/src/jelly/avatarPack.test.ts`
- Create: `remote-relay/web/src/jelly/useAvatarPackSprite.ts`
- Modify: `remote-relay/web/src/jelly/JellyAvatar.tsx`
- Modify: `remote-relay/web/src/jelly/jellySprite.test.ts`
- Modify: `remote-relay/web/src/api.ts`
- Modify: `remote-relay/web/src/pages/Agents.tsx`
- Modify: `remote-relay/web/src/pages/ChatHistory.tsx`
- Modify: `remote-relay/web/src/pages/HomeRestore.tsx`
- Modify: `remote-relay/web/src/components/MobileChatHeader.tsx`
- Modify: `remote-relay/web/src/components/ChatThinkingTip.tsx`
- Modify: `remote-relay/web/src/components/AgentSettingsSheet.tsx`
- Modify: `remote-relay/web/src/index.css`

**Interfaces:**
- Produces: `resolveMirrorAvatarPackRef(agent)`、`avatarPackAssetUrl(instanceId, ref, scale)`。
- Produces: `getAvatarPackSprite(request, expectedChecksum) -> Promise<Blob>`，使用 Cache Storage 持久化并核对 checksum/ETag。
- Produces: `JellyAvatar` 可选 `pack` 和 `instanceId`，异步资源失败时回退颜色精灵。
- Consumes: Tasks 7/8 的镜像字段与不可变下载 URL。

- [ ] **Step 1: 写缓存与兼容失败测试**

覆盖 DPR 选择 16/32/48、在线首次写缓存、离线命中、checksum 不符淘汰并回退、新版本 URL 不覆盖旧缓存、旧镜像无字段回退、组件卸载撤销 object URL。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd remote-relay/web && npm test -- src/jelly/avatarPack.test.ts src/jelly/jellySprite.test.ts`

Expected: FAIL，缓存模块不存在。

- [ ] **Step 3: 实现缓存、hook 与 `JellyAvatar` 双来源**

先显示 `jelly_color`，自定义资源校验成功后无破图切换；失败记录可重试状态，但不得形成紧密重试循环。

- [ ] **Step 4: 接入所有远程头像展示入口**

员工列表、聊天头像、恢复页、标题栏、思考提示和设置预览必须使用同一解析函数，避免页面间头像不一致。

- [ ] **Step 5: 测试、lint、build 确认 GREEN**

Run: `cd remote-relay/web && npm test -- src/jelly/avatarPack.test.ts src/jelly/jellySprite.test.ts && npm run lint && npm run build`

Expected: PASS。

- [ ] **Step 6: Commit**

Commit message: `feat(mobile): cache and render custom avatars`

### Task 10: iOS App Group 素材桥接与主动预取

**Files:**
- Create: `remote-relay/web/ios/App/App/AtollaAvatarPackPlugin.swift`
- Create: `remote-relay/web/src/nativeAvatarPacks.ts`
- Create: `remote-relay/web/src/nativeAvatarPacks.test.ts`
- Modify: `remote-relay/web/ios/App/App/AtollaAppGroup.swift`
- Modify: `remote-relay/web/ios/App/App.xcodeproj/project.pbxproj`
- Modify: `remote-relay/web/ios/scripts/ensure_island_widget.rb`
- Modify: `remote-relay/web/src/components/IslandBusySyncHost.tsx`

**Interfaces:**
- Produces Capacitor plugin: `installPack({packId, version, files:[{name, base64, checksum}]})`、`hasPack({packId, version, checksum})`、`deletePackVersion(...)`。
- Produces JS: `prefetchMirroredAvatarPacks(instanceId, agents)`，对去重后的当前引用主动下载并写 App Group。
- Consumes: Task 9 已鉴权 fetch/cache 和 Task 7 镜像字段。

- [ ] **Step 1: 写 TypeScript 失败测试**

覆盖 agents 引用去重、只在 Capacitor iOS 调桥、已安装跳过、三档文件全部校验后提交、部分失败不标记完成、失败后退避重试以及删除墓碑清理。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd remote-relay/web && npm test -- src/nativeAvatarPacks.test.ts`

Expected: FAIL，桥接模块不存在。

- [ ] **Step 3: 实现原生 App Group 原子写入**

路径固定为 `avatar-packs/{pack_id}/{version}/`；先写同目录临时文件并逐个 SHA-256 校验，三档齐全后原子发布完成标记。严格规范 pack/version/file name，拒绝路径字符。

- [ ] **Step 4: 接入 mirror 到达后的主动预取**

不得依赖用户先打开某个对话；Mac 离线不影响从中继下载。主 App 至少成功同步一次后才认为原生入口可用。

- [ ] **Step 5: 测试、Web 构建与 iOS 工程生成校验**

Run: `cd remote-relay/web && npm test -- src/nativeAvatarPacks.test.ts && npm run build && npm run ios:widget`

Expected: PASS，工程脚本幂等且插件文件属于 App target。

- [ ] **Step 6: Commit**

Commit message: `feat(ios): cache avatar packs in app group`

### Task 11: iOS 灵动岛与 Widget 显示自定义头像

**Files:**
- Modify: `remote-relay/web/src/islandEvents.ts`
- Modify: `remote-relay/web/src/islandEvents.test.ts`
- Modify: `remote-relay/web/src/islandLiveActivity.ts`
- Create: `remote-relay/web/src/islandLiveActivity.avatar.test.ts`
- Modify: `remote-relay/web/ios/App/App/AtollaBusyAttributes.swift`
- Modify: `remote-relay/web/ios/App/App/AtollaIslandPlugin.swift`
- Modify: `remote-relay/web/ios/App/AtollaIslandWidget/JellyAvatarView.swift`
- Modify: `remote-relay/web/ios/App/AtollaIslandWidget/AtollaBusyLiveActivity.swift`
- Modify: `remote-relay/web/ios/App/AtollaIslandWidget/AtollaUsageWidget.swift`

**Interfaces:**
- Produces event fields: `avatarPackId`、`avatarPackVersion`、`avatarPackChecksum`，并继续传 `jellyColor`。
- Produces Swift fields: `avatarPackId`、`avatarPackVersion`、`avatarPackChecksum` on `IslandItemSlice`。
- Consumes: Task 10 App Group 路径和完成标记。

- [ ] **Step 1: 写 TS 字段传播失败测试**

断言 mirror → `IslandEvent` → native payload 完整保留三个引用字段；字段缺失、非法版本或未同步时只传回退色。

- [ ] **Step 2: 运行测试确认 RED**

Run: `cd remote-relay/web && npm test -- src/islandEvents.test.ts src/islandLiveActivity.avatar.test.ts`

Expected: FAIL，事件模型无自定义头像字段。

- [ ] **Step 3: 扩展 ActivityKit 数据模型与解析**

保持旧活动状态可解码；原生插件对 ID/版本/checksum 限长和校验，签名去重必须把头像版本变化视为一次真实更新。

- [ ] **Step 4: 改造 Widget `JellyAvatarView`**

优先从 App Group 完成版本读取适配尺寸的 sprite，并把现有 7 行读取逻辑统一升级为设计约定的 9 行动作；缺文件、checksum/完成标记不符或解码失败立即走内置水母。所有灵动岛紧凑态、展开态、锁屏及 Widget 使用同一读取器。

- [ ] **Step 5: 运行 Web 与 iOS 构建验证**

Run Web: `cd remote-relay/web && npm test -- src/islandEvents.test.ts src/islandLiveActivity.avatar.test.ts && npm run build`

Run iOS: `cd remote-relay/web/ios/App && xcodebuild -workspace App.xcworkspace -scheme App -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build`

Expected: tests、Web build、iOS build 全部成功；未缓存素材仍显示系统水母。

- [ ] **Step 6: Commit**

Commit message: `feat(ios): show custom avatars in island and widgets`

### Task 12: macOS AtollaIsland 显示本机自定义头像

**Files:**
- Modify: `macos/AtollaIsland/Sources/AtollaIsland/AgentAPI.swift`
- Modify: `macos/AtollaIsland/Sources/AtollaIsland/JellyAvatarView.swift`
- Modify: `macos/AtollaIsland/Sources/AtollaIsland/IslandViews.swift`
- Modify: `macos/AtollaIsland/Package.swift`
- Create: `macos/AtollaIsland/Tests/AtollaIslandTests/AvatarPackPathTests.swift`

**Interfaces:**
- Produces: macOS `IslandEvent.avatar_pack_id/avatar_pack_version`。
- Produces: `JellySpriteStore.image(packID:version:scale:fallbackColor:)`，优先读取本机 `~/.atolla/avatar-packs/{pack_id}/{version}`。
- Consumes: Task 6 本机岛 API 字段和 Task 3 本机标准目录。

- [ ] **Step 1: 写安全路径与回退失败测试**

覆盖合法 UUID/正整数版本、路径字符拒绝、16/32/48 选择、存在自定义素材读取、文件损坏/缺失回退系统精灵。

- [ ] **Step 2: 运行测试确认 RED**

Run: `swift test --package-path macos/AtollaIsland`

Expected: FAIL，事件字段和 resolver 不存在。

- [ ] **Step 3: 扩展事件模型与渲染入口**

运行中、审批、终态等所有显示水母的位置均传自定义引用；不可直接用网络 URL，不改变现有动画状态映射。

- [ ] **Step 4: 运行 Swift 测试和构建确认 GREEN**

Run: `swift test --package-path macos/AtollaIsland && swift build --package-path macos/AtollaIsland`

Expected: PASS。

- [ ] **Step 5: Commit**

Commit message: `feat(island): render local custom agent avatars`

### Task 13: 删除墓碑、版本保留、缓存清理与全链路回归

**Files:**
- Modify: `server/internal/service/avatar_packs_test.go`
- Modify: `server/internal/remotebridge/avatar_packs_test.go`
- Modify: `remote-relay/server/src/avatarPacks.test.ts`
- Modify: `remote-relay/web/src/jelly/avatarPack.test.ts`
- Modify: `remote-relay/web/src/nativeAvatarPacks.test.ts`
- Modify: `docs/superpowers/specs/2026-11-23-custom-agent-avatar-packs-design.md` only if implementation reveals an approved contract correction
- Modify: `remote-relay/CHANGELOG.md`

**Interfaces:**
- Consumes: Tasks 1–12 的稳定接口；不再引入新协议。
- Produces: 可对照验收标准逐项签字的回归证据。

- [ ] **Step 1: 补跨层生命周期测试**

覆盖导入 → PC 选择 → 素材同步 → mirror 引用 → Web/iOS/macOS 显示 → 替换升版 → 保留旧引用 → 解除引用 → 删除墓碑 → 7 天后清理；断网、损坏和旧客户端路径各执行一次回退断言。

- [ ] **Step 2: 运行 Go 全量测试**

Run: `cd server && go test ./... -count=1`

Expected: PASS。

- [ ] **Step 3: 运行 PC 全量测试、lint 和 build**

Run: `cd web && node --test src/*.test.js && npm run lint && npm run build`

Expected: PASS；不得提交 `dist`。

- [ ] **Step 4: 运行中继 Server/Web 全量验证**

Run: `cd remote-relay && npm test -w server && npm run build`

Run: `cd remote-relay/web && npm test && npm run lint`

Expected: PASS；持久化资源不位于 `web/dist`。

- [ ] **Step 5: 运行 iOS 与 macOS 构建验证**

Run iOS: `cd remote-relay/web/ios/App && xcodebuild -workspace App.xcworkspace -scheme App -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build`

Run macOS: `swift test --package-path macos/AtollaIsland && swift build --package-path macos/AtollaIsland`

Expected: PASS。

- [ ] **Step 6: 人工验收重点检查**

逐项确认：九动作预览；创建/复制/编辑/招聘选择；PC 所有头像入口；中继断开时“仅本机可用”；同步后 Mac 关机仍可从 Web/App 查看；iOS 主 App 同步后灵动岛/Widget 生效；清缓存或损坏文件时无破图且回退水母。

- [ ] **Step 7: 检查构建产物与工作区边界**

Run: `git status --short && git diff --check`

Expected: 无新增 `dist`、Xcode DerivedData、临时 ZIP、源帧或本地素材目录；无空白错误；原有无关 WIP 保持不变。

- [ ] **Step 8: Commit**

Commit message: `test(avatar): verify custom avatar pack lifecycle`

## 重点实现核对清单

- [ ] 数据结构区分素材稳定身份与不可变版本，数字员工引用精确到版本。
- [ ] 导入先校验 ZIP 中央目录和资源上限，后解压、解码、重编码、合成。
- [ ] `package_checksum` 与五个输出文件 checksum 均稳定、可复算。
- [ ] 预览确认前不写正式库；确认 token 短期、单次、不可猜测。
- [ ] 同 checksum 重复导入定位已有素材，不创建重复数据。
- [ ] 本机文件发布、中继文件发布、App Group 写入都采用临时文件校验后原子切换。
- [ ] 创建、复制、编辑、人才市场四条员工入口共用同一头像选择器和校验逻辑。
- [ ] PC 列表、对话、状态、设置预览和 macOS AtollaIsland 均显示自定义头像。
- [ ] 中继必须先确认素材同步成功，再允许镜像携带自定义头像引用。
- [ ] 远程 Web/App 按 DPR 选 16/32/48，缓存键包含 `pack_id/version/checksum/scale`。
- [ ] iOS agents mirror 到达即主动预取，不依赖先打开某个对话。
- [ ] iOS 主 App、灵动岛、锁屏和 Widget 共用 App Group 中同一不可变版本。
- [ ] 所有平台缺失、损坏、校验失败、未同步、旧协议时均回退 `jelly_color`。
- [ ] 替换产生新版本；旧版本在仍被引用或 7 天安全期内继续可读。
- [ ] 删除前本机事务内复查引用；中继墓碑立即隐藏但不提前破坏旧客户端。
- [ ] 全量测试、lint、Go/TS/Swift 构建通过，且不提交任何构建产物或用户素材。
