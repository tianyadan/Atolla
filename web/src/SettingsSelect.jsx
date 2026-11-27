import { useEffect, useId, useMemo, useRef, useState } from 'react'

/**
 * 设置中心统一选择器：避免系统原生下拉菜单破坏深色界面的视觉一致性。
 */
export default function SettingsSelect({
  value,
  options,
  onChange,
  disabled = false,
  ariaLabel,
  className = '',
}) {
  const [open, setOpen] = useState(false)
  const rootRef = useRef(null)
  const listboxId = useId()
  const normalizedValue = String(value ?? '')
  const selectedIndex = Math.max(0, options.findIndex((item) => String(item.value) === normalizedValue))
  const selectedOption = useMemo(
    () => options.find((item) => String(item.value) === normalizedValue) || options[0],
    [normalizedValue, options],
  )

  useEffect(() => {
    if (!open) return undefined
    const close = (event) => {
      if (!rootRef.current?.contains(event.target)) setOpen(false)
    }
    window.addEventListener('pointerdown', close)
    return () => window.removeEventListener('pointerdown', close)
  }, [open])

  function choose(nextValue) {
    if (disabled || String(nextValue) === normalizedValue) {
      setOpen(false)
      return
    }
    onChange?.(String(nextValue))
    setOpen(false)
  }

  function handleKeyDown(event) {
    if (disabled) return
    if (event.key === 'Escape') {
      setOpen(false)
      return
    }
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      setOpen((current) => !current)
      return
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const lastIndex = Math.max(0, options.length - 1)
    let nextIndex = selectedIndex
    if (event.key === 'ArrowDown') nextIndex = Math.min(selectedIndex + 1, lastIndex)
    if (event.key === 'ArrowUp') nextIndex = Math.max(selectedIndex - 1, 0)
    if (event.key === 'Home') nextIndex = 0
    if (event.key === 'End') nextIndex = lastIndex
    choose(options[nextIndex]?.value)
  }

  return (
    <div ref={rootRef} className={`settings-select ${open ? 'is-open' : ''} ${className}`.trim()}>
      <button
        type="button"
        className="settings-select-trigger"
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-controls={listboxId}
        aria-expanded={open}
        disabled={disabled}
        onClick={() => setOpen((current) => !current)}
        onKeyDown={handleKeyDown}
      >
        <span>{selectedOption?.label || '—'}</span>
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="m4 6 4 4 4-4" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.5" />
        </svg>
      </button>
      {open ? (
        <div id={listboxId} className="settings-select-menu" role="listbox" aria-label={ariaLabel}>
          {options.map((item) => {
            const selected = String(item.value) === normalizedValue
            return (
              <button
                type="button"
                role="option"
                aria-selected={selected}
                className={selected ? 'is-selected' : ''}
                key={item.value}
                onClick={() => choose(item.value)}
              >
                <span>{item.label}</span>
                {selected ? <span className="settings-select-check" aria-hidden="true">✓</span> : null}
              </button>
            )
          })}
        </div>
      ) : null}
    </div>
  )
}
