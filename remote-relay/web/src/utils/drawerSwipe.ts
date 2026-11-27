type TouchPoint = { x: number; y: number }

/** 拖拽距离映射到抽屉可见比例；纵向滚动及非左缘起手不参与预览。 */
export function drawerSwipeProgress(start: TouchPoint, current: TouchPoint, drawerWidth: number, horizontalLocked = false): number | null {
  const dx = current.x - start.x
  const dy = Math.abs(current.y - start.y)
  if (start.x > 36 || dx < 8 || drawerWidth <= 0 || (!horizontalLocked && (dy > 60 || dx <= dy * 1.2))) return null
  return Math.min(1, dx / drawerWidth)
}

/** 仅响应左缘明确的水平右滑，避免把聊天记录的纵向滚动识别成开抽屉。 */
export function isDrawerOpenSwipe(start: TouchPoint, end: TouchPoint, horizontalLocked = false): boolean {
  const dx = end.x - start.x
  const dy = Math.abs(end.y - start.y)
  return start.x <= 36 && dx >= 56 && (horizontalLocked || (dy <= 60 && dx > dy * 1.2))
}
