import { useEffect, useState } from 'react'
import JellyAvatar from './JellyAvatar.jsx'
import JellyColorPicker from './JellyColorPicker.jsx'
import { fetchAvatarPacks, isAvatarOptionSelected } from './avatarPacks.js'

export default function AvatarPicker({ color, onColorChange, packId = '', packVersion = 0, onPackChange, authHeaders, disabled, label = '数字员工头像', previewSize = 56 }) {
  const [packs, setPacks] = useState([])

  useEffect(() => {
    let cancelled = false
    if (!authHeaders) return undefined
    fetchAvatarPacks(authHeaders()).then((data) => {
      if (!cancelled) setPacks(data.items || [])
    }).catch(() => {})
    return () => { cancelled = true }
  }, [authHeaders])

  return (
    <div className="avatar-picker">
      <JellyColorPicker value={color} packId={packId} packVersion={packVersion} onChange={(next) => { onColorChange(next); onPackChange?.('', 0) }} disabled={disabled} label={label} previewSize={previewSize} />
      {packs.length ? <div className="avatar-picker-custom"><span className="avatar-picker-label">自定义头像</span><div className="avatar-picker-grid">
        {packs.map((pack) => {
          const version = pack.latest_version?.version || 1
          const selected = isAvatarOptionSelected(
            { type: 'custom', packId: pack.pack_id, packVersion: version },
            { color, packId, packVersion },
          )
          return <button type="button" key={pack.pack_id} className={`avatar-picker-pack${selected ? ' is-selected' : ''}`} disabled={disabled} title={pack.name} onClick={() => onPackChange?.(pack.pack_id, version)}>
            <JellyAvatar color={color} packId={pack.pack_id} packVersion={version} size={48} state="idle" />
            <small>{pack.name}</small>
          </button>
        })}
      </div></div> : null}
    </div>
  )
}
