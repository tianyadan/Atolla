import { useEffect, useState } from 'react'
import JellyAvatar from './JellyAvatar.jsx'
import { prefersReducedMotion } from './jellySprite.js'

const SHOWCASE_JELLIES = [
  { color: 'sky', state: 'idle' },
  { color: 'purple', state: 'ponder' },
  { color: 'cyan', state: 'coding' },
  { color: 'coral', state: 'typing' },
  { color: 'yellow', state: 'celebrate' },
  { color: 'green', state: 'eat' },
]

const DISPLAY_MS = 4200
const FADE_MS = 560

/** 登录页品牌水母：仅挂载当前精灵，通过渐隐渐显轮播六种颜色和动作。 */
export default function LoginJellyShowcase({ size = 168 }) {
  const [activeIndex, setActiveIndex] = useState(0)
  const [fading, setFading] = useState(false)
  const [reducedMotion, setReducedMotion] = useState(() => prefersReducedMotion())
  const current = SHOWCASE_JELLIES[activeIndex]

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return undefined
    const mediaQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = (event) => setReducedMotion(event.matches)
    mediaQuery.addEventListener?.('change', onChange)
    return () => mediaQuery.removeEventListener?.('change', onChange)
  }, [])

  useEffect(() => {
    if (reducedMotion) return undefined

    let swapTimer = 0
    let revealFrame = 0
    const cycleTimer = window.setInterval(() => {
      setFading(true)
      swapTimer = window.setTimeout(() => {
        setActiveIndex((index) => (index + 1) % SHOWCASE_JELLIES.length)
        revealFrame = window.requestAnimationFrame(() => setFading(false))
      }, FADE_MS)
    }, DISPLAY_MS)

    return () => {
      window.clearInterval(cycleTimer)
      window.clearTimeout(swapTimer)
      window.cancelAnimationFrame(revealFrame)
    }
  }, [reducedMotion])

  return (
    <span
      className={`login-jelly-showcase${fading && !reducedMotion ? ' is-fading' : ''}`}
      aria-hidden="true"
    >
      <span className="login-jelly-showcase__avatar">
        <JellyAvatar
          key={`${current.color}-${current.state}`}
          color={current.color}
          size={size}
          state={current.state}
        />
      </span>
    </span>
  )
}
