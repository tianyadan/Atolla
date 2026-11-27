# Leader Actions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 Leader 对话受控派发、敏感操作确认及强制插队后的进度记录与安全续做。

**Architecture:** 模型仅提交结构化提案，服务端按认证身份和当前 Leader 会话复核并执行。动作和确认卡持久化；打断任务先停稳再通过条件事务暂停和调整队列，摘要独立异步记录。

**Tech Stack:** Go、Gin、MySQL/SQLite、React/Vite。

**Spec:** `/Users/tianhaowen/Desktop/Atolla-Leader-三项能力详细实践方案.html`

## Global Constraints

- 不重启 Go 服务；不执行 rm/unlink；保留现有未提交改动，不自行提交。
- 全局唯一 Leader、只有 PC 聊天触发；清空默认仅 queued，paused 须显式确认。
- 敏感卡五分钟到期，同一消息动作幂等；无可靠进度不能盲目续做。

## Review Focus

- 模型伪造已执行或随意输出 JSON：不是合法结构化提案不写平台数据。
- 并发确认或重发：同一消息只有一次动作，重复确认不重复执行。
- 确认前任务/Leader 变化：卡片 stale，原运行不受影响。
- 慢速停止/失败：新任务不能与原任务并行，失败能恢复或保持 hold。
- 连续插队和摘要失败：C→B→A，已完成不重跑，缺摘要不盲目续做。

### Task 1: 持久动作、匹配与对话派发

**Files:** `server/internal/store/leader_actions.go`, `server/internal/service/leader_actions.go`, `server/internal/service/leader_context.go`, `server/internal/service/managed_agents.go`, `server/internal/store/store.go`, 对应测试。

- [ ] 先写 SQLite 行为测试：唯一消息动作、显式目标、唯一项目/方向/路径候选、歧义不入队、容量与 Leader 边界。
- [ ] 运行定点测试确认失败。
- [ ] 实现双数据库建表、模型提案解析和服务端判定；回执真实任务 ID。
- [ ] 运行测试确认通过。

### Task 2: 确认卡与 PC 展示

**Files:** `server/internal/handler/leader_actions.go`, `server/internal/handler/handler.go`, `web/src/ManagedAgents.jsx`, 样式与测试。

- [ ] 先写确认状态与路由测试：发起人、拒绝、过期、重放、状态变化、范围绑定。
- [ ] 运行定点测试确认失败。
- [ ] 实现卡片 GET/decision、持久元数据渲染、刷新状态恢复；清空仅目标状态。
- [ ] 运行 Go 与前端测试确认通过。

### Task 3: 强制插队、异步进度与续做

**Files:** `server/internal/store/agent_task_queue.go`, `server/internal/store/task_progress_snapshots.go`, `server/internal/service/agent_task_queue.go`, `server/internal/service/managed_agents.go`, 对应测试。

- [ ] 先写 A→B→C、停止超时/存储失败、进度待处理/失败与恢复提示测试。
- [ ] 运行定点测试确认失败。
- [ ] 加调度屏障、停稳信号、条件事务、异步进度采集和可恢复扫描。
- [ ] 运行 Go 全套、前端测试和构建；仅在真实通过后更新验收状态。
