/** 键盘可能覆盖 WebView，也可能已缩小 visualViewport；只取两者中更小的可见高度。 */
export function loginVisibleHeight(baseHeight: number, visualHeight: number, keyboardHeight: number): number {
  const nativeVisible = keyboardHeight > 0 ? baseHeight - keyboardHeight : baseHeight
  return Math.max(200, Math.round(Math.min(visualHeight, nativeVisible)))
}
