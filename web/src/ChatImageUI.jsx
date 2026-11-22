import { useCallback, useEffect, useMemo, useRef } from 'react'

/**
 * 发送前图片预览条：缩略图可点放大 + 删除。
 */
export function ChatAttachPreview({ items, onRemove, onOpen }) {
  if (!items?.length) return null
  return (
    <div className="chat-attach-preview" aria-label="待发送图片">
      {items.map((it) => {
        const src = it.previewUrl || it.uploaded?.url || ''
        return (
          <div
            key={it.localId}
            className={`chat-attach-thumb ${it.uploading ? 'uploading' : ''} ${it.error ? 'err' : ''}`}
          >
            <button
              type="button"
              className="chat-attach-thumb-open"
              title="查看大图"
              aria-label="查看大图"
              disabled={!src}
              onClick={() => {
                if (src) onOpen?.(src, it.localId)
              }}
            >
              <img src={src} alt="" draggable={false} />
            </button>
            {it.uploading && <span className="chat-attach-spin" aria-hidden />}
            {it.error && <span className="chat-attach-err" title={it.error}>!</span>}
            <button
              type="button"
              className="chat-attach-rm"
              aria-label="移除图片"
              title="移除"
              onClick={(e) => {
                e.stopPropagation()
                onRemove?.(it.localId)
              }}
            >
              ×
            </button>
          </div>
        )
      })}
    </div>
  )
}

/**
 * 消息图片预览。用户消息可使用扑克牌式堆叠，避免多图占满对话区域。
 */
export function ChatMessageImages({ attachments, onOpen, stacked = false }) {
  const list = (attachments || []).filter((a) => a?.url)
  if (!list.length) return null
  const imageUrls = list.map((item) => item.url)
  return (
    <div className={`chat-msg-images ${stacked ? 'stacked' : ''}`} aria-label={`${list.length} 张图片`}>
      {list.map((a, i) => (
        <button
          key={a.id || a.url || i}
          type="button"
          className="chat-msg-img"
          onClick={() => onOpen?.(a.url, i, imageUrls)}
          title={a.name || '查看大图'}
          aria-label={`查看第 ${i + 1} 张图片`}
        >
          <img src={a.url} alt={a.name || ''} loading="lazy" />
        </button>
      ))}
    </div>
  )
}

/**
 * 全屏 Lightbox 放大查看；多图时支持按钮、圆点、键盘和触摸滑动切换。
 */
export function ChatLightbox({ src, images = [], onNavigate, onClose, onEdit, editDisabled = false, editTitle = '' }) {
  const touchStartXRef = useRef(null)
  const gallery = useMemo(() => {
    const unique = [...new Set((images || []).filter(Boolean))]
    if (src && !unique.includes(src)) unique.unshift(src)
    return unique
  }, [images, src])
  const activeIndex = Math.max(0, gallery.indexOf(src))
  const hasPrevious = activeIndex > 0
  const hasNext = activeIndex < gallery.length - 1

  const move = useCallback((offset) => {
    const next = activeIndex + offset
    if (next < 0 || next >= gallery.length) return
    onNavigate?.(gallery[next], next)
  }, [activeIndex, gallery, onNavigate])

  useEffect(() => {
    if (!src) return undefined
    const onKey = (e) => {
      if (e.key === 'Escape') onClose?.()
      if (e.key === 'ArrowLeft') move(-1)
      if (e.key === 'ArrowRight') move(1)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [src, move, onClose])

  if (!src) return null
  return (
    <div
      className="chat-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label="图片预览"
      onClick={() => onClose?.()}
    >
      <button type="button" className="chat-lightbox-close" aria-label="关闭" onClick={() => onClose?.()}>
        ×
      </button>
      {onEdit && (
        <button
          type="button"
          className="chat-lightbox-edit"
          disabled={editDisabled}
          title={editTitle || '编辑图片'}
          onClick={(event) => { event.stopPropagation(); onEdit() }}
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M12 20h9M16.5 3.5a2.1 2.1 0 013 3L8 18l-4 1 1-4z" />
          </svg>
          编辑图片
        </button>
      )}
      <div
        className="chat-lightbox-stage"
        onClick={(event) => event.stopPropagation()}
        onTouchStart={(event) => { touchStartXRef.current = event.touches[0]?.clientX ?? null }}
        onTouchEnd={(event) => {
          const start = touchStartXRef.current
          touchStartXRef.current = null
          if (start == null) return
          const distance = (event.changedTouches[0]?.clientX ?? start) - start
          if (Math.abs(distance) < 48) return
          move(distance > 0 ? -1 : 1)
        }}
      >
        <div className="chat-lightbox-media">
          {gallery.length > 1 && (
            <button
              type="button"
              className="chat-lightbox-nav chat-lightbox-prev"
              aria-label="查看上一张图片"
              disabled={!hasPrevious}
              onClick={() => move(-1)}
            >
              ‹
            </button>
          )}
          <img key={src} src={src} alt={`第 ${activeIndex + 1} 张图片`} />
          {gallery.length > 1 && (
            <button
              type="button"
              className="chat-lightbox-nav chat-lightbox-next"
              aria-label="查看下一张图片"
              disabled={!hasNext}
              onClick={() => move(1)}
            >
              ›
            </button>
          )}
        </div>
        {gallery.length > 1 && (
          <div className="chat-lightbox-dots" aria-label={`共 ${gallery.length} 张图片`}>
            {gallery.map((image, index) => (
              <button
                key={image}
                type="button"
                className={index === activeIndex ? 'active' : ''}
                aria-label={`查看第 ${index + 1} 张图片`}
                aria-current={index === activeIndex ? 'true' : undefined}
                onClick={() => onNavigate?.(image, index)}
              />
            ))}
          </div>
        )}
      </div>
    </div>
  )
}
