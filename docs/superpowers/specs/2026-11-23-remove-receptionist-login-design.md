# 移除前台数字人与 Atolla 登录入口设计

## 决策

- 移除公开访客首页、访客登记、前台数字人标记与全部 `/api/public/*` 访客接口。
- Siri 功能保留，默认数字人改为 `app_settings.siri_default_agent_id` 独立配置。
- `receptionist.ask` 仅作为已发布的中继协议兼容名保留，内部执行链使用 Siri 语义。
- 未来超级管理 Agent 单独设计权限与调度模型，不复用 `is_receptionist`。

## 数据迁移

旧实例首次升级时，将 `is_receptionist=1` 的数字人迁移为 Siri 默认数字人；随后物理删除：

- `managed_agents.is_receptionist`
- `conversations.visitor_id`
- `visitors` 表

Siri 使用 `mode=siri` 的独立会话，不写入数字员工当前 PC 对话。数字员工被解聘时自动清空失效的 Siri 默认配置。

## 登录入口

未登录时直接进入 Atolla 全屏登录页，不再先展示访客页面或弹出登录框。视觉采用深石墨背景、冷银水母与单一冰蓝强调色；动画仅使用 `transform`、`opacity`，并支持 `prefers-reduced-motion`。

登录页覆盖启动检查、首位管理员注册、正常登录、后端不可达和认证失败状态。引擎与数据库首次初始化流程继续保留。
