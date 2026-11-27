# Leader V1.2 Message Collaboration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有 Leader、任务队列和消息系统上补齐多次主动消息、Worker 完整结果、会话未读和前端交付闭环。

**Architecture:** 继续以 `messages` 作为唯一聊天内容存储，以 `meta_json` 标记来源和任务关系；Leader MCP 仅调用平台消息服务，不自行推送 SSE。Worker 结果继续以现有队列和 Ask 审计为事实源，完整结果按 `task_id` 查询，不无条件注入 Leader 上下文。

**Tech Stack:** Go、SQLite/MySQL、MCP stdio、Gin SSE、React、Node test。

**Spec:** 用户提供的 “Atolla Leader V1.2 — 消息通信与 Agent 协作能力升级”。

## Global Constraints

- 不重写 CLI Agent Loop、Intent Router、任务调度或 agentFleet。
- 不增加模型 API Key，不放宽权限、幂等和敏感动作确认。
- Worker 不直接操作 Leader 数据库；消息由统一 Store/Service 边界写入。
- 每个 PR 独立测试和验收，本轮只实施 PR-01。

## Review Focus

- HTTP 断线后消息已持久化，重连历史可见。
- 同一 CLI 回合多次调用不会因 stage 唯一键丢失或覆盖。
- related_task_id 必须属于有效 Worker 任务，不接受 Leader 自身或不存在任务。
- 非法 message_type、空正文和虚假成功声明均不落库。
- 最终 CLI 回复与主动消息并存，不把工具消息错误当成动作成功依据。

---

### Task 1: PR-01 Leader 消息工具升级

**Files:**
- Modify: `server/internal/leaderbridge/stdio.go`
- Modify: `server/internal/agent/agent.go`
- Modify: `server/internal/service/leader_chat.go`
- Modify: `server/internal/service/leader_tool_bridge.go`
- Modify: `server/internal/store/leader_chat_requests.go`
- Test: `server/internal/leaderbridge/stdio_test.go`
- Test: `server/internal/service/leader_tool_bridge_test.go`
- Test: `server/internal/handler/leader_e2e_test.go`

**Interfaces:**
- Produces: MCP `send_user_message(content, message_type, related_task_id?)`。
- Produces: Store 原子写入一条 Leader 消息及唯一可见 stage，返回真实 message ID。

- [x] 先增加失败测试：同轮两次发送、meta、task 关联、校验失败不落库、SSE 与历史恢复。
- [x] 最小实现工具 Schema、服务端校验、原子持久化和提示词更新。
- [x] 运行 Leader bridge/service/handler 定向测试、Go 全量测试和 race 定向测试。
- [x] 检查 diff，不提交 PR-02 之后的生产改动。

### Task 2: PR-02 Worker 完整结果回传

**Files:**
- Modify: `server/internal/service/agent_task_queue.go`
- Modify: `server/internal/service/leader_tool_bridge.go`
- Modify: `server/internal/store/leader_actions.go`
- Modify: `server/internal/store/agent_ask_logs.go`
- Test: corresponding store/service/handler tests

**Interfaces:**
- Produces: 可靠终态事件引用，以及 `task_status` 按需返回完整结果引用/正文的能力。

- [x] 先刻画现有完整输出定位、reported_at 幂等与重启补报。
- [x] 区分 done、failed、cancelled、paused，暂停不生成终态完成事件。
- [x] 仅在现有记录不能提供稳定消费游标时新增单一终态事件表（现有 task_id、消息 ID 与 reported_at 足够，未新增表）。
- [x] 验证离线完成、重启补发和重复消费。

### Task 3: PR-03 会话已读游标

**Files:**
- Modify: Store schema/migration and message query store
- Modify: `server/internal/handler/managed_agents.go`
- Test: store and handler unread tests

**Interfaces:**
- Produces: `(conversation_id, reader_key, last_read_message_id, updated_at)` 游标与未读统计。

- [ ] 先确认 JWT 中稳定的管理员身份字段，禁止虚构 user_id。
- [ ] 新增向前兼容游标表，保留 `task_unread*` 的任务终态语义。
- [ ] 复用 mark-read 显式推进游标，普通消息查询不写已读。
- [ ] 验证离线、跨会话隔离、刷新保持。

### Task 4: PR-04 前端消息整合

**Files:**
- Modify: `web/src/ManagedAgents.jsx`
- Modify: existing message model/style files only where needed
- Test: `web/src/leaderChatUI.test.js` and related model tests

**Interfaces:**
- Consumes: PR-01 message meta、PR-02 task/result reference、PR-03 unread API。

- [ ] 展示普通、progress、result、notification 和失败消息，保持单层聊天气泡。
- [ ] 任务关联可打开对应 Worker 对话/任务详情，工具日志仍在运行明细。
- [ ] 合并 SSE 与历史补拉并按持久消息 ID/created_at 去重排序。
- [ ] 展示会话未读并在显式进入会话后清零。
- [ ] 运行前端测试和构建。
