# Atolla 多 Agent CLI 完成通知适配器设计

日期：2026-11-24
状态：设计稿，待确认后实施

## 1. 背景与问题

当前 Codex、Cursor 的完成通知依赖用户目录中的独立 Hook 脚本。Atolla 的 Bark 通知服务虽然正常，但 CLI Hook 被移除或被 CLI 升级覆盖后，平台无法发现、修复或展示故障状态，最终出现“任务摘要已写入、无人发送”的断链。

本次不再恢复某一个 Codex Hook，而是在 Atolla 内新增统一的 **CLI Hook 适配器管理层**，由平台负责检测、安装、启停、修复和诊断多个 Agent CLI 的完成事件。

## 2. 核心决策

采用“CLI 专属适配器 + 统一事件入口 + Atolla 通知中心”的单一路径：

```text
Codex / Claude Code / Cursor Agent
              │ 各自原生 Hook
              ▼
      Atolla CLI Hook Bridge
       解析、校验、标准化
              │ localhost + 本机令牌
              ▼
      Atolla 后端通知事件入口
       去重、开关、来源判定
              ▼
     现有 Bark Notifier / 后续渠道
```

不让各 CLI 直接读取 Bark Key，也不让每个 CLI 分别维护推送脚本。Bark Key、验证状态、通知策略继续只由 Atolla 管理。

## 3. 通知职责边界

### 3.1 Atolla 内部任务

Atolla 启动并管理的数字员工任务，以现有进程生命周期和任务状态为唯一完成信号，不依赖 CLI Stop Hook。启动 CLI 子进程时注入：

```text
ATOLLA_MANAGED_RUN=1
ATOLLA_RUN_ID=<平台任务唯一 ID>
```

适配器收到此类 Hook 事件时只记录健康心跳，不再次推送，避免平台完成通知与 CLI 完成通知重复。

### 3.2 Atolla 外部 CLI 任务

用户在 Terminal、IDE 或其他工具中直接运行的 CLI，由对应原生 Stop/完成 Hook 上报，统一显示为“CLI 任务完成通知”。

### 3.3 不支持 Hook 的 CLI

不通过轮询进程或读取聊天文件模拟完成事件。设置页明确显示“当前版本不支持完成 Hook”，待对应 CLI 提供稳定协议后新增适配器。

## 4. 首期支持范围

| CLI | provider | 检测依据 | 完成事件 | 首期策略 |
| --- | --- | --- | --- | --- |
| Codex CLI | `codex` | 可执行文件、版本、Hook 配置能力 | Stop | 支持 |
| Claude Code | `claude` | 可执行文件、版本、`settings.json` Hook 能力 | Stop | 支持 |
| Cursor Agent | `cursor-agent` | `agent`/Cursor CLI、版本、`hooks.json` 能力 | stop | 支持；能力检测不通过时禁用 |

适配器必须声明自身支持的版本范围和事件名。不能仅凭二进制存在就判定可安装。

## 5. 统一事件协议

Bridge 将各 CLI 的 stdin JSON 转换为统一结构：

```json
{
  "event_id": "provider:session_id:event_timestamp",
  "provider": "codex",
  "event": "run.completed",
  "session_id": "...",
  "run_id": "...",
  "cwd": "/workspace/project",
  "status": "success",
  "summary": "任务完成摘要",
  "duration_ms": 120000,
  "occurred_at": "2026-11-24T10:00:00+08:00",
  "managed_by_atolla": false,
  "raw_schema_version": "codex-stop-v1"
}
```

约束：

- `summary` 只取 CLI 明确提供的最终摘要；没有摘要时使用稳定兜底文案，不上传完整会话。
- `cwd` 只用于展示项目目录名，不在 Bark 中暴露完整用户路径。
- 原始 Hook payload 默认不落库，避免保存提示词、命令和敏感内容。
- `event_id` 进入持久化去重，同一完成事件即使 Hook 重试也只推送一次。

## 6. Hook Bridge

扩展现有 `server/cmd/avatar-hook`，拆出统一入口，或新增职责更清晰的 `server/cmd/atolla-cli-hook`。推荐新增独立二进制，避免授权、压缩和完成通知互相影响。

命令形式：

```text
atolla-cli-hook --provider codex --event stop
atolla-cli-hook --provider claude --event stop
atolla-cli-hook --provider cursor-agent --event stop
```

Bridge 职责：

1. 从 stdin 读取 Hook payload。
2. 使用 provider 解析器标准化事件。
3. 从权限为 `0600` 的本机文件读取安装令牌。
4. POST 到 `127.0.0.1` 的内部事件接口。
5. 后端未运行时快速退出，不阻塞 CLI 结束；错误写入 Atolla 本地诊断日志。

Bridge 不直接调用 Bark，不保存 Bark Key，不执行远程请求。

## 7. 适配器管理器

新增后端模块建议：

```text
server/internal/clihooks/
  manager.go          检测、启停、启动时对账
  adapter.go          Adapter 接口与能力模型
  config_merge.go     安全合并用户配置
  event.go            标准事件与校验
  codex.go
  claude.go
  cursor_agent.go
```

Adapter 接口至少包含：

```go
type Adapter interface {
    Provider() string
    Detect(ctx context.Context) Capability
    Enable(ctx context.Context, bridgePath string) error
    Disable(ctx context.Context) error
    Inspect(ctx context.Context) InstallState
    ParseEvent(raw []byte) (Event, error)
}
```

### 7.1 配置合并规则

- 始终读取最新用户配置，只增删 Atolla 自己的唯一标识项。
- 保留用户原有 Hook、插件、环境变量及未知字段。
- 禁止整份覆盖 `hooks.json` / `settings.json`。
- 写入前校验 JSON，采用同目录临时文件 + 原子替换。
- 保存最近一次 Atolla 管理项的哈希，不保存用户完整配置副本。
- 关闭开关时只移除 Atolla 注册项，不碰其他 Hook；Bridge 文件可保留，避免破坏性清理。

### 7.2 启动对账

Atolla 启动后执行一次轻量对账：

1. 检测 CLI 与版本能力。
2. 读取平台期望开关。
3. 已启用但注册项缺失时，安全合并恢复 Atolla 项。
4. 配置非法或存在无法安全合并的冲突时，不覆盖，状态标记为 `needs_attention`。
5. 将最后检测时间和错误原因提供给设置页。

平台开关是 Atolla 管理项的事实来源，因此 CLI 升级清掉 Hook 后可自动恢复；用户关闭平台开关后不会恢复。

## 8. 数据结构

继续使用现有 `app_settings` 存放全局开关：

```text
notify_cli_done = 0/1
```

新增 `cli_hook_adapters`，存放各 CLI 的独立状态：

```sql
CREATE TABLE cli_hook_adapters (
  provider             VARCHAR(32)  PRIMARY KEY,
  enabled              TINYINT      NOT NULL DEFAULT 0,
  detected             TINYINT      NOT NULL DEFAULT 0,
  capability_status    VARCHAR(32)  NOT NULL DEFAULT 'unknown',
  cli_version          VARCHAR(64)  NOT NULL DEFAULT '',
  config_path          VARCHAR(512) NOT NULL DEFAULT '',
  managed_entry_hash   VARCHAR(128) NOT NULL DEFAULT '',
  last_event_at        DATETIME     NULL,
  last_check_at        DATETIME     NULL,
  last_error           TEXT         NULL,
  updated_at           DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

新增 `cli_hook_event_receipts` 做持久化去重和短期诊断：

```sql
CREATE TABLE cli_hook_event_receipts (
  event_id       VARCHAR(191) PRIMARY KEY,
  provider       VARCHAR(32)  NOT NULL,
  event_type     VARCHAR(32)  NOT NULL,
  status         VARCHAR(16)  NOT NULL,
  notify_result  VARCHAR(32)  NOT NULL,
  created_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

该表不保存提示词、完整路径或原始 payload；保留 30 天后由定时维护清理。

## 9. 后端接口

管理员接口：

```text
GET  /api/admin/cli-hooks
POST /api/admin/cli-hooks/detect
PUT  /api/admin/cli-hooks/:provider
POST /api/admin/cli-hooks/:provider/test
POST /api/admin/cli-hooks/:provider/repair
```

`PUT` 请求仅接受：

```json
{ "enabled": true }
```

内部事件接口：

```text
POST /api/internal/cli-hooks/events
Authorization: Bearer <local-install-token>
```

内部接口只监听本机地址并校验安装令牌，不通过远程中继公开。测试接口生成平台测试事件并发送一条明确标注“测试”的 Bark，用于端到端验证。

## 10. 通知策略

发送 CLI 完成通知需同时满足：

1. Bark 已验证。
2. 全局“CLI 完成通知”已开启。
3. 对应 provider 适配器已开启且健康。
4. 事件不是 `ATOLLA_MANAGED_RUN=1`。
5. `event_id` 未推送过。
6. 事件状态属于 `success` 或 `failed`，不对中间状态推送。

Bark 建议文案：

```text
标题：Codex · 任务完成
正文：项目名\n完成摘要
分组：Atolla CLI
```

失败事件标题改为“任务未完成”，正文使用脱敏后的短错误，不传完整终端输出。

## 11. 设置页设计

在现有“设置 → 通知”右侧内容中增加“Agent CLI 完成通知”，不再新增一级菜单。

布局：

1. 顶部总开关：`CLI 任务完成后通知`。
2. 下方三行适配器：Codex CLI、Claude Code、Cursor Agent。
3. 每行展示图标、名称、检测版本、状态和独立开关。
4. 状态只使用四类：`可启用`、`运行正常`、`需要修复`、`当前版本不支持`。
5. 右上角提供统一“重新检测”，需要修复的行显示单一“修复”按钮。
6. 底部显示最近一次收到事件的时间，不展示用户目录中的完整配置路径。

交互规则：

- Bark 未验证时，开启总开关沿用现有验证码流程。
- CLI 未安装或不支持时，独立开关不可用并给出原因。
- 开启适配器后立即执行配置合并和复检；只有复检成功才显示“运行正常”。
- 关闭后立即撤销 Atolla 注册项，保留其他 Hook。
- 不使用原生下拉框，按钮和开关沿用设置弹窗现有统一组件与尺寸。

## 12. 与远程中继的关系

CLI Hook 的安装、检测和事件接收只发生在运行 Atolla 的 Mac，不将用户目录配置同步到中继服务器。

远程 Web/App 只读取和修改开关、查看适配器状态；实际配置变更通过现有远程 RPC 回到 Mac 执行。Mac 离线时展示最后状态并禁止执行检测、修复和测试操作。

## 13. 安全与故障处理

- Hook 配置中只写 Atolla Bridge 路径，不写 Bark Key。
- 本机令牌文件权限固定为 `0600`，支持重新生成。
- Bridge 请求体设置大小上限，拒绝超大 payload。
- Hook 执行设置短超时；Atolla 未运行不影响 CLI 正常退出。
- 配置文件 JSON 非法时只报告错误，不自动重建。
- CLI 配置发生外部变更时重新读取并按唯一标识合并，避免覆盖用户修改。
- 每个 provider 独立熔断，单个适配器异常不影响其他 CLI 和 Atolla 内部任务。

## 14. 重点验收项

### 配置安全

- 启用/关闭每个适配器后，用户原有 Hook 和未知字段完全保留。
- 重复启用不会生成重复 Hook。
- 非法 JSON 不被覆盖，并在 UI 显示可操作错误。
- CLI 升级移除 Atolla Hook 后，启动对账可以恢复。

### 通知正确性

- 三类外部 CLI 完成事件分别只推送一次。
- Hook 重试、Atolla 重启后仍能持久化去重。
- Atolla 内部数字员工任务不会因 CLI Hook 再推一次。
- 全局开关或单个适配器关闭时不推送。
- Bark 未验证时不能开启完成通知。

### 故障隔离

- Atolla 后端未启动时，CLI 可正常结束且 Hook 快速退出。
- 某个 CLI 配置损坏不影响其他适配器。
- 中继离线不影响 Mac 本地管理与 Bark 推送。

### UI

- PC 设置页无原生下拉、无拥挤卡片嵌套。
- Web/App 状态与 Mac 一致，离线时只读展示。
- 状态、错误和最近事件时间无乱码，长版本号可截断并查看完整值。

## 15. 实施顺序

1. 建立统一事件模型、Adapter 接口和三类能力检测。
2. 实现安全配置合并、启停及启动对账。
3. 新增 Bridge 和本机令牌校验接口。
4. 扩展通知偏好、持久化去重和 Bark 文案。
5. 接入 PC 设置页。
6. 接入远程 RPC 与 Web/App 状态展示。
7. 完成配置安全、去重、双通知隔离和真实 CLI 端到端测试。

## 16. 明确不做

- 不恢复依赖 `pending-notify.json` 的 Codex 专用发送链路。
- 不让 Hook 脚本直接访问 Bark。
- 不采集或同步完整 CLI 会话内容。
- 不用进程轮询模拟不支持的完成事件。
- 不把本机 Hook 接收接口暴露到局域网或公网。
