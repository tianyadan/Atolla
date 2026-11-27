import { useEffect, useState } from 'react'
import { isJellyColor, normalizeJellyColor } from './jellyColor.js'
import {
  JELLY_ACTION_ROWS,
  JELLY_CELL,
  JELLY_FRAMES,
  jellyActionRow,
  jellySpriteUrl,
  pickSpriteScale,
  prefersReducedMotion,
} from './jellySprite.js'
import { fetchAvatarPackSprite } from './avatarPacks.js'

/** 漂浮 / 跳动时序（与 animations.json 一致） */
const FLOAT_MS = 3000
const JUMP_MS = 600
const ALERT_MS = 800
const ERROR_MS = 889
/** ponder：约 8fps（125ms/帧），介于 idle 触手摆动与 typing 跳动之间 */
const PONDER_MS = 1000
/** coding：约 8–10fps（100–125ms/帧），笔记本打字闪烁 */
const CODING_MS = 1000
const FRAME_MS_FLOAT = FLOAT_MS / JELLY_FRAMES
const FRAME_MS_JUMP = JUMP_MS / JELLY_FRAMES
const FRAME_MS_ALERT = ALERT_MS / JELLY_FRAMES
const FRAME_MS_ERROR = ERROR_MS / JELLY_FRAMES
const FRAME_MS_PONDER = PONDER_MS / JELLY_FRAMES
const FRAME_MS_CODING = CODING_MS / JELLY_FRAMES

/**
 * 可复用像素水母头像（v3：9 行动作精灵表，含 ponder / coding）。
 * @param {{
 *   color?: string,
 *   size?: number,
 *   state?: 'idle'|'working'|'typing'|'waiting'|'error'|'sleep'|'eat'|'celebrate'|'ponder'|'coding',
 *   className?: string,
 *   title?: string,
 *   'aria-label'?: string,
 * }} props
 */
export default function JellyAvatar({
  color = 'blue',
  size = 32,
  state = 'idle',
  className = '',
  title,
  'aria-label': ariaLabel,
  packId = '',
  packVersion = 0,
}) {
  const safeColor = isJellyColor(color) ? normalizeJellyColor(color) : 'blue'
  const px = Math.max(8, Math.round(Number(size) || 32))
  const cellPx = px / JELLY_CELL
  const [frame, setFrame] = useState(0)
  const [reduced, setReduced] = useState(() => prefersReducedMotion())
  const [flashOn, setFlashOn] = useState(true)
  const [customObjectURL, setCustomObjectURL] = useState('')

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return undefined
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(mq.matches)
    onChange()
    mq.addEventListener?.('change', onChange)
    return () => mq.removeEventListener?.('change', onChange)
  }, [])

  const row = jellyActionRow(state)
  const frameMs =
    state === 'waiting'
      ? FRAME_MS_ALERT
      : state === 'error'
        ? FRAME_MS_ERROR
        : state === 'working' || state === 'typing'
          ? FRAME_MS_JUMP
          : state === 'ponder'
            ? FRAME_MS_PONDER
            : state === 'coding'
              ? FRAME_MS_CODING
              : FRAME_MS_FLOAT

  // 帧循环；减少动效时定格第 0 帧
  useEffect(() => {
    if (reduced) {
      setFrame(0)
      return undefined
    }
    const t = setInterval(() => {
      setFrame((f) => (f + 1) % JELLY_FRAMES)
    }, frameMs)
    return () => clearInterval(t)
  }, [state, frameMs, reduced])

  // waiting：叠加透明度闪
  useEffect(() => {
    if (state !== 'waiting' || reduced) {
      setFlashOn(true)
      return undefined
    }
    let bright = true
    setFlashOn(true)
    const t = setInterval(() => {
      bright = !bright
      setFlashOn(bright)
    }, 700)
    return () => clearInterval(t)
  }, [state, reduced])

  const dpr = typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1
  const scale = pickSpriteScale(px, dpr)
  const hasCustomPack = Boolean(packId && Number(packVersion) > 0)

  useEffect(() => {
    if (!hasCustomPack || typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
      setCustomObjectURL('')
      return undefined
    }
    let active = true
    let objectURL = ''
    setCustomObjectURL('')
    void fetchAvatarPackSprite(packId, packVersion, scale).then((blob) => {
      if (!active) return
      objectURL = URL.createObjectURL(blob)
      setCustomObjectURL(objectURL)
    }).catch(() => {
      if (active) setCustomObjectURL('')
    })
    return () => {
      active = false
      if (objectURL) URL.revokeObjectURL(objectURL)
    }
  }, [hasCustomPack, packId, packVersion, scale])
  const sheetW = JELLY_FRAMES * px
  const sheetH = JELLY_ACTION_ROWS * px
  const bgX = -frame * px
  const bgY = -row * px

  let transform = 'translateY(0)'
  let filter = 'none'
  let opacity = 1
  let animClass = ''

  // error 行已烘焙变暗；只需轻微下沉。waiting 用 alert 行 + 闪。
  if (state === 'error' && !reduced) {
    transform = `translateY(${cellPx * 1.5}px)`
  } else if (state === 'waiting') {
    opacity = flashOn ? 1 : 0.35
  } else if (!reduced && state === 'idle') {
    animClass = 'jelly-avatar--bob'
  } else if (!reduced && (state === 'working' || state === 'typing')) {
    animClass = 'jelly-avatar--jump'
  }

  const classes = ['jelly-avatar', animClass, className].filter(Boolean).join(' ')

  return (
    <span
      className={classes}
      title={title}
      role="img"
      aria-label={ariaLabel || `jelly ${safeColor}`}
      style={{
        width: px,
        height: px,
        '--jelly-cell': `${cellPx}px`,
        backgroundImage: `url(${customObjectURL || jellySpriteUrl(safeColor, scale)})`,
        backgroundSize: `${sheetW}px ${sheetH}px`,
        backgroundPosition: `${bgX}px ${bgY}px`,
        transform,
        filter,
        opacity,
      }}
    />
  )
}
