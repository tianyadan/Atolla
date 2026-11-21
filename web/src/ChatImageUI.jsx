import { useEffect } from 'react'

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
 * 消息内缩略图网格，点击放大。
 */
export function ChatMessageImages({ attachments, onOpen }) {
  const list = (attachments || []).filter((a) => a?.url)
  if (!list.length) return null
  return (
    <div className="chat-msg-images">
      {list.map((a, i) => (
        <button
          key={a.id || a.url || i}
          type="button"
          className="chat-msg-img"
          onClick={() => onOpen?.(a.url)}
          title={a.name || '查看大图'}
        >
          <img src={a.url} alt={a.name || ''} loading="lazy" />
        </button>
      ))}
    </div>
  )
}

/**
 * 全屏 Lightbox 放大查看。
 */
export function ChatLightbox({ src, onClose, onEdit, editDisabled = false, editTitle = '' }) {
  useEffect(() => {
    if (!src) return undefined
    const onKey = (e) => {
      if (e.key === 'Escape') onClose?.()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [src, onClose])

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
      <img
        src={src}
        alt=""
        onClick={(e) => e.stopPropagation()}
      />
    </div>
  )
}
