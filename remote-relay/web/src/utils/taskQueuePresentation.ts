/** 加入队列只进入任务队列；等真正执行时再由服务端消息进入聊天区。 */
export function shouldRenderOptimisticAsk(mode?: string): boolean {
  return mode !== 'enqueue'
}
