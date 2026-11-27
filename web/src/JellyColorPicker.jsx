import { useState } from 'react'
import JellyAvatar from './JellyAvatar.jsx'
import { JELLY_COLORS } from './jellyColor.js'
import { useLocale } from './i18n/useLocale.js'
import { isAvatarOptionSelected } from './avatarPacks.js'
import SettingsSelect from './SettingsSelect.jsx'

/** Color id list for aria / title i18n keys (`agentSettings.jelly.*`) */
export const JELLY_COLOR_IDS = [
  'orange', 'yellow', 'blue', 'green', 'purple', 'red',
  'cyan', 'teal', 'pink', 'lime', 'coral', 'sky',
]

/** @deprecated Prefer t(`agentSettings.jelly.${id}`) — kept for non-React callers */
export const JELLY_COLOR_LABEL = {
  orange: '橙',
  yellow: '黄',
  blue: '蓝',
  green: '绿',
  purple: '紫',
  red: '红',
  cyan: '青',
  teal: '青绿',
  pink: '粉',
  lime: '柠绿',
  coral: '珊瑚',
  sky: '天蓝',
}

/**
 * 创建/编辑时可手动预览的精灵动作（与 JellyAvatar 已支持的行一致）。
 * 仅影响预览，不写入 jelly_color。
 */
export const JELLY_PREVIEW_ACTIONS = [
  { id: 'idle', label: 'idle' },
  { id: 'typing', label: 'typing' },
  { id: 'sleep', label: 'sleep' },
  { id: 'eat', label: 'eat' },
  { id: 'waiting', label: 'alert' },
  { id: 'error', label: 'error' },
  { id: 'celebrate', label: 'celebrate' },
  { id: 'ponder', label: 'ponder' },
  { id: 'coding', label: 'coding' },
]

/**
 * 十二色水母选择行 + 大预览（创建 / 编辑员工头像）。
 * 选色立即驱动上方 JellyAvatar 播放对应色精灵动画。
 * @param {{
 *   value: string,
 *   onChange: (color: string) => void,
 *   packId?: string,
 *   packVersion?: number,
 *   disabled?: boolean,
 *   label?: string,
 *   showPreview?: boolean,
 *   previewSize?: number,
 *   showActions?: boolean,
 * }} props
 */
export default function JellyColorPicker({
  value,
  onChange,
  packId = '',
  packVersion = 0,
  disabled = false,
  label,
  showPreview = true,
  previewSize = 64,
  showActions = true,
}) {
  const { t } = useLocale()
  const colorLabel = label || t('agentSettings.jellyColor')
  const [previewAction, setPreviewAction] = useState('idle')
  const [colorsExpanded, setColorsExpanded] = useState(false)
  // 折叠时仍保留当前颜色，避免选中项在“更多”中消失。
  const defaultColors = JELLY_COLORS.slice(0, 6)
  const visibleColors = colorsExpanded
    ? JELLY_COLORS
    : (defaultColors.includes(value) ? defaultColors : [...defaultColors.slice(0, 5), value])

  return (
    <div className="jelly-color-picker">
      {showPreview ? (
        <div className="jelly-color-picker-preview">
          <JellyAvatar color={value} packId={packId} packVersion={packVersion} size={previewSize} state={previewAction} />
          {showActions ? (
            <div className="jelly-color-picker-action">
              <span>{t('agentSettings.actionPreview')}</span>
              <SettingsSelect
                value={previewAction}
                disabled={disabled}
                ariaLabel={t('agentSettings.actionPreview')}
                options={JELLY_PREVIEW_ACTIONS.map((action) => ({ value: action.id, label: action.label }))}
                onChange={setPreviewAction}
                className="settings-select-compact"
              />
            </div>
          ) : null}
        </div>
      ) : null}
      <span className="jelly-color-picker-label">{colorLabel}</span>
      <div className="jelly-color-picker-row" role="radiogroup" aria-label={colorLabel}>
        {visibleColors.map((c) => {
          const selected = isAvatarOptionSelected(
            { type: 'system', color: c },
            { color: value, packId, packVersion },
          )
          const name = t(`agentSettings.jelly.${c}`)
          return (
            <button
              key={c}
              type="button"
              role="radio"
              aria-checked={selected}
              aria-label={name}
              title={name}
              className={`jelly-color-swatch${selected ? ' is-selected' : ''}`}
              disabled={disabled}
              onClick={() => onChange?.(c)}
            >
              <JellyAvatar color={c} size={32} state="idle" />
            </button>
          )
        })}
        <button
          type="button"
          className="jelly-color-more"
          disabled={disabled}
          aria-expanded={colorsExpanded}
          onClick={() => setColorsExpanded((current) => !current)}
        >
          {colorsExpanded ? t('agentSettings.jellyLess') : t('agentSettings.jellyMore')}
        </button>
      </div>
    </div>
  )
}
