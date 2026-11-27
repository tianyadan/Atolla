/** 为聊天页生成稳定的路由身份，避免切换数字人时复用上一页运行态。 */
export function chatRouteKey(instanceId: string, agentId: string): string {
  return `${instanceId.length}:${instanceId}${agentId.length}:${agentId}`
}

/** 只有当前路由的首屏请求完成后，才允许展示该数字人的消息和运行状态。 */
export function isChatRouteLoading(
  loading: boolean,
  loadedRouteKey: string,
  instanceId: string,
  agentId: string,
): boolean {
  return loading || loadedRouteKey !== chatRouteKey(instanceId, agentId)
}
