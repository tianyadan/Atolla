const priority = (item) => item.status === 'running' ? 3 :
  (item.status === 'paused' || item.pause_rank != null) ? 2 : 1

/** 与服务端出队一致：运行中、最新置顶/待续、普通 FIFO。 */
export function sortLiveTasks(items) {
  return items.slice().sort((a, b) => {
    const order = priority(b) - priority(a)
    if (order) return order
    if (priority(a) === 2) return (Number(b.pause_rank) || 0) - (Number(a.pause_rank) || 0)
    return (Number(a.position) - Number(b.position)) || (Number(a.id) - Number(b.id))
  })
}
