import { useEffect, useRef, useState } from 'react'
import JellyAvatar from './JellyAvatar.jsx'
import SettingsFold from './SettingsFold.jsx'
import {
  confirmAvatarPack,
  deleteAvatarPack,
  discardAvatarPackPreview,
  downloadAvatarPackTemplate,
  fetchAvatarPackPrompt,
  fetchAvatarPacks,
  importAvatarPack,
  replaceAvatarPack,
  retryAvatarPackSync,
  updateAvatarPackMetadata,
} from './avatarPacks.js'

const AVATAR_ACTIONS = [
  ['idle', '待机'], ['typing', '输入'], ['sleep', '休眠'],
  ['eat', '进食'], ['alert', '提醒'], ['error', '错误'],
  ['celebrate', '庆祝'], ['ponder', '思考'], ['coding', '编码'],
]

function AvatarActionPreview({ sprite }) {
  return <div className="avatar-pack-action-preview" aria-label="九动作头像预览">
    {AVATAR_ACTIONS.map(([action, label], row) => <div className="avatar-pack-action-cell" key={action}>
      <span style={{ backgroundImage: `url(${sprite})`, '--avatar-action-row': row }} />
      <small>{label}</small>
    </div>)}
  </div>
}

export default function AvatarPackSettings({ authHeaders, onUnauthorized, active }) {
  const [open, setOpen] = useState(false)
  const [items, setItems] = useState([])
  const [preview, setPreview] = useState(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const inputRef = useRef(null)
  const replaceInputRef = useRef(null)
  const [replaceTarget, setReplaceTarget] = useState(null)

  async function load() {
    try {
      const data = await fetchAvatarPacks(authHeaders())
      setItems(data.items || [])
    } catch (err) {
      if (err.status === 401) onUnauthorized?.()
      else setError(err.message)
    }
  }

  useEffect(() => {
    if (active) void load()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])

  async function copyPrompt() {
    setError('')
    try {
      const data = await fetchAvatarPackPrompt(authHeaders())
      await navigator.clipboard.writeText(data.prompt || '')
    } catch (err) {
      setError(err.message)
    }
  }

  async function downloadTemplate() {
    setError('')
    try {
      const blob = await downloadAvatarPackTemplate(authHeaders())
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = 'atolla-avatar-pack-template.zip'
      link.click()
      URL.revokeObjectURL(url)
    } catch (err) {
      if (err.status === 401) onUnauthorized?.()
      else setError(err.message)
    }
  }

  async function upload(file) {
    if (!file || busy) return
    setBusy(true)
    setError('')
    try {
      setPreview(await importAvatarPack(file, authHeaders()))
    } catch (err) {
      setError(err.message)
    } finally {
      if (inputRef.current) inputRef.current.value = ''
      setBusy(false)
    }
  }

  async function replace(file) {
    if (!file || !replaceTarget || busy) return
    const target = replaceTarget
    setReplaceTarget(null)
    setBusy(true)
    setError('')
    try {
      const upgradeAgents = window.confirm('新版本安装后，是否将正在使用旧版本的数字员工一并升级？')
      setPreview(await replaceAvatarPack(target.pack_id, file, upgradeAgents, authHeaders()))
    } catch (err) {
      setError(err.message)
    } finally {
      if (replaceInputRef.current) replaceInputRef.current.value = ''
      setBusy(false)
    }
  }

  async function install() {
    if (!preview?.token || busy) return
    setBusy(true)
    try {
      await confirmAvatarPack(preview.token, authHeaders())
      setPreview(null)
      await load()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  async function cancelPreview() {
    const token = preview?.token
    setPreview(null)
    if (!token) return
    try {
      await discardAvatarPackPreview(token, authHeaders())
    } catch (err) {
      if (err.status === 401) onUnauthorized?.()
      else setError(err.message)
    }
  }

  async function remove(item) {
    if (busy || item.usage_count > 0 || !window.confirm(`删除头像“${item.name}”？`)) return
    setBusy(true)
    try {
      await deleteAvatarPack(item.pack_id, authHeaders())
      await load()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  async function edit(item) {
    const name = window.prompt('头像名称', item.name)
    if (!name?.trim() || busy) return
    const author = window.prompt('作者说明', item.author || '')
    if (author == null) return
    const license = window.prompt('许可说明', item.license || '')
    if (license == null) return
    setBusy(true)
    try {
      await updateAvatarPackMetadata(item.pack_id, { name: name.trim(), author: author.trim(), license: license.trim() }, authHeaders())
      await load()
    } catch (err) { setError(err.message) } finally { setBusy(false) }
  }

  async function retry(item) {
    if (busy) return
    setBusy(true)
    try { await retryAvatarPackSync(item.pack_id, authHeaders()); await load() }
    catch (err) { setError(err.message) } finally { setBusy(false) }
  }

  return (
    <SettingsFold title="自定义 Agent 头像" desc="导入多动作 PNG 素材包，并同步到 App 与 Web" open={open} onToggle={() => setOpen((value) => !value)}>
      <div className="avatar-pack-settings">
        <div
          className="avatar-pack-actions avatar-pack-dropzone"
          onDragOver={(event) => event.preventDefault()}
          onDrop={(event) => {
            event.preventDefault()
            void upload(event.dataTransfer.files?.[0])
          }}
        >
          <button type="button" className="ghost" onClick={copyPrompt}>复制生成提示词</button>
          <button type="button" className="ghost" onClick={() => void downloadTemplate()}>下载素材模板</button>
          <button type="button" onClick={() => inputRef.current?.click()} disabled={busy}>{busy ? '处理中…' : '上传 ZIP'}</button>
          <input ref={inputRef} hidden type="file" accept=".zip,application/zip" onChange={(event) => void upload(event.target.files?.[0])} />
          <input ref={replaceInputRef} hidden type="file" accept=".zip,application/zip" onChange={(event) => void replace(event.target.files?.[0])} />
        </div>
        {error ? <p className="error avatar-pack-error">{error}</p> : null}
        {preview ? (
          <div className="avatar-pack-preview">
            <AvatarActionPreview sprite={preview.sprite48_data_url} />
            <div className="avatar-pack-preview-summary"><strong>{preview.manifest?.name}</strong><p>已校验 9 个动作、72 帧。{preview.target_pack_id ? `确认后生成不可变版本 v${preview.target_version}。` : '确认后安装。'}</p></div>
            <div className="avatar-pack-preview-actions"><button type="button" onClick={install} disabled={busy}>{preview.target_pack_id ? '确认替换' : '确认安装'}</button>
            <button type="button" className="ghost" onClick={() => void cancelPreview()} disabled={busy}>取消</button></div>
          </div>
        ) : null}
        <div className="avatar-pack-library">
          {items.map((item) => {
            const version = item.latest_version?.version || 1
            return <article className="avatar-pack-card" key={item.pack_id}>
              <JellyAvatar className="avatar-pack-sprite" color="blue" packId={item.pack_id} packVersion={version} size={48} state="idle" />
              <div className="avatar-pack-meta"><strong>{item.name}</strong><span>v{item.latest_version?.source_version || version} · {item.usage_count || 0} 位员工</span><span className={`avatar-pack-sync is-${item.sync_status}`}>{item.sync_status === 'synced' ? '已同步' : item.sync_status === 'error' ? '同步失败' : '仅本机可用'}</span></div>
              <button type="button" className="ghost" disabled={busy} onClick={() => void edit(item)}>编辑</button>
              <button type="button" className="ghost" disabled={busy} onClick={() => { setReplaceTarget(item); replaceInputRef.current?.click() }}>替换素材</button>
              {item.sync_status === 'error' ? <button type="button" className="ghost" disabled={busy} onClick={() => void retry(item)}>重试同步</button> : null}
              <button type="button" className="danger ghost" disabled={busy || item.usage_count > 0} onClick={() => void remove(item)}>删除</button>
            </article>
          })}
          {!items.length ? <p className="muted">尚未导入自定义头像。</p> : null}
        </div>
      </div>
    </SettingsFold>
  )
}
