# Leader V1.3 Worker 自动汇报实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Worker 进入 done、failed 或 cancelled 后，由 Go 后端向原 Leader 会话写入一条可追溯、幂等的平台事件消息。

**Architecture:** 复用 `ReportLeaderTaskTerminal`、`leader_actions.reported_at`、`messages` 和 `leader_chat_stages`。终态消息与 reported_at 在同一事务提交；活动中的原 Leader SSE 通过 `task_<id>` stage 读取，离线用户通过现有历史补拉恢复。

**Tech Stack:** Go、database/sql、SQLite/MySQL、Gin SSE、现有 Store/Service 测试框架。

**Spec:** 用户本轮《Atolla Leader V1.3 — Worker 自动汇报与 Leader 上下文同步》，本计划只实施 PR-03A。

## Global Constraints

- 不启动或恢复 Leader CLI。
- 不新增模型 API Key、消息中心、事件总线、调度系统或数据库表。
- 不重新实现 `send_user_message` 与 `task_status`。
- 暂停不是终态，不生成完成通知。
- 消息先持久化，再允许现有 SSE/历史查询读取。

## Review Focus

- 终态报告重试与启动补报不能产生第二条消息。
- 失败、取消和无可验证输出不能伪造成成功结果。
- Leader 请求已结束或用户离线时，历史消息仍可读取。
- 所有完成/失败/取消入口都必须触发同一回执方法。
- 平台通知必须能与 Leader 模型回复区分。

---

### Task 1: 平台终态消息

**Files:**
- Modify: `server/internal/store/leader_actions.go`
- Modify: `server/internal/store/leader_chat_requests.go`
- Test: `server/internal/store/leader_dispatch_atomic_test.go`

**Interfaces:**
- Consumes: `ReportLeaderTaskTerminal(ctx, taskID)` 与 `leader_actions.reported_at`。
- Produces: 一条带 `sender_type=platform`、任务/Worker/状态/时间/结果引用元数据的消息，以及 `task_<id>` 可见 stage。

- [x] 写失败测试：成功、失败、取消、暂停、无结果、重复回执、离线历史和 stage。
- [x] 运行定向测试并确认因缺少平台事件字段失败。
- [x] 最小扩展 `ReportLeaderTaskTerminal`，保持事务原子性和短摘要。
- [x] 运行 Store 定向测试。

### Task 2: 补齐终态入口

**Files:**
- Modify: `server/internal/service/agent_task_queue.go`
- Modify: `server/internal/service/task_plan_ops.go`
- Test: `server/internal/service/agent_task_queue_execution_test.go`

**Interfaces:**
- Consumes: Task 1 的幂等 `ReportLeaderTaskTerminal`。
- Produces: 所有 Service 终态入口统一尝试报告；无 Leader action 时安全空操作。

- [x] 写失败测试：取消 Leader 派发的 queued/running 任务会生成一次通知。
- [x] 提取只记录错误的幂等报告辅助方法，并接入完成、失败、取消入口。
- [x] 运行 Service 定向测试。

### Task 3: HTTP/SSE 与回归验证

**Files:**
- Test: `server/internal/handler/leader_e2e_test.go`

**Interfaces:**
- Consumes: `task_<id>` stage 与持久化平台消息。
- Produces: 活动流可读取已提交消息，断线后历史仍有且不重复。

- [x] 增加隔离 HTTP/SSE/历史验证，不启动真实 CLI 或生产任务。
- [x] 运行定向 race、Go 全量测试与 `git diff --check`。
