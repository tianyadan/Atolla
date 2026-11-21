import { useCallback, useEffect, useRef, useState } from 'react'
import {
  ANNOTATION_BACKGROUND,
  HistoryStack,
  annotationFileName,
  beginAnnotationSave,
  fitAnnotationSize,
} from './imageAnnotation.js'

const COLORS = [
  ['#ff453a', '红色'],
  ['#ffd60a', '黄色'],
  ['#30d158', '绿色'],
  ['#0a84ff', '蓝色'],
  ['#ffffff', '白色'],
  ['#111111', '黑色'],
]
const WIDTHS = [
  [3, '细'],
  [6, '中'],
  [10, '粗'],
]

function ToolIcon({ name }) {
  if (name === 'select') return <path d="M6 3l11 10-6 1 3 6-2 1-3-6-4 4z" />
  if (name === 'draw') return <path d="M4 17c3-1 3-7 7-7 3 0 1 5 4 5 2 0 3-2 5-3M15 5l4 4M5 19h5" />
  if (name === 'text') return <path d="M5 5h14M12 5v14M8 19h8" />
  if (name === 'arrow') return <path d="M4 18L19 5M13 5h6v6" />
  if (name === 'undo') return <path d="M9 7L4 11l5 4M5 11h8a6 6 0 016 6" />
  if (name === 'redo') return <path d="M15 7l5 4-5 4M19 11h-8a6 6 0 00-6 6" />
  if (name === 'fit') return <path d="M8 4H4v4M16 4h4v4M8 20H4v-4M16 20h4v-4" />
  if (name === 'delete') return <><path d="M5 7h14M9 7V4h6v3M8 10v8M12 10v8M16 10v8M7 7l1 14h8l1-14" /></>
  return null
}

function ToolButton({ name, label, active = false, disabled = false, onClick }) {
  return (
    <button
      type="button"
      className={`annotation-tool${active ? ' active' : ''}`}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
    >
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <ToolIcon name={name} />
      </svg>
      <span>{label}</span>
    </button>
  )
}

export default function ImageAnnotationEditor({ sourceFile, sourceUrl, onCancel, onSave, onError }) {
  const canvasElementRef = useRef(null)
  const stageRef = useRef(null)
  const fabricCanvasRef = useRef(null)
  const fabricRef = useRef(null)
  const historyRef = useRef(new HistoryStack(50))
  const restoringRef = useRef(false)
  const savingRef = useRef(false)
  const toolRef = useRef('draw')
  const colorRef = useRef(COLORS[0][0])
  const widthRef = useRef(WIDTHS[1][0])
  const arrowStartRef = useRef(null)
  const arrowPreviewRef = useRef(null)
  const pointerGestureRef = useRef(new Map())
  const gestureRef = useRef(null)
  const onCancelRef = useRef(onCancel)
  const onSaveRef = useRef(onSave)
  const onErrorRef = useRef(onError)
  const [tool, setToolState] = useState('draw')
  const [color, setColorState] = useState(COLORS[0][0])
  const [strokeWidth, setStrokeWidthState] = useState(WIDTHS[1][0])
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [historyState, setHistoryState] = useState({ canUndo: false, canRedo: false })
  const [textDraft, setTextDraft] = useState(null)
  const textInputRef = useRef(null)

  useEffect(() => {
    onCancelRef.current = onCancel
    onSaveRef.current = onSave
    onErrorRef.current = onError
  }, [onCancel, onError, onSave])

  const pushSnapshot = useCallback(() => {
    const canvas = fabricCanvasRef.current
    if (!canvas || restoringRef.current) return
    historyRef.current.push(JSON.stringify(canvas.toJSON()))
    setHistoryState({ canUndo: historyRef.current.canUndo, canRedo: historyRef.current.canRedo })
  }, [])

  const setTool = useCallback((next) => {
    toolRef.current = next
    setToolState(next)
    const canvas = fabricCanvasRef.current
    if (!canvas) return
    canvas.isDrawingMode = next === 'draw'
    canvas.selection = next === 'select'
    canvas.forEachObject((object) => {
      object.selectable = next === 'select'
      object.evented = next === 'select'
    })
    canvas.discardActiveObject()
    canvas.defaultCursor = next === 'text' ? 'text' : next === 'select' ? 'default' : 'crosshair'
    canvas.requestRenderAll()
  }, [])

  const applyBrush = useCallback(() => {
    const canvas = fabricCanvasRef.current
    if (!canvas?.freeDrawingBrush) return
    canvas.freeDrawingBrush.color = colorRef.current
    canvas.freeDrawingBrush.width = widthRef.current
  }, [])

  const restoreSnapshot = useCallback(async (snapshot) => {
    const canvas = fabricCanvasRef.current
    if (!canvas || !snapshot) return
    restoringRef.current = true
    try {
      await canvas.loadFromJSON(JSON.parse(snapshot))
      setTool(toolRef.current)
      canvas.requestRenderAll()
    } finally {
      restoringRef.current = false
    }
  }, [setTool])

  const undo = useCallback(() => {
    void restoreSnapshot(historyRef.current.undo())
    setHistoryState({ canUndo: historyRef.current.canUndo, canRedo: historyRef.current.canRedo })
  }, [restoreSnapshot])

  const redo = useCallback(() => {
    void restoreSnapshot(historyRef.current.redo())
    setHistoryState({ canUndo: historyRef.current.canUndo, canRedo: historyRef.current.canRedo })
  }, [restoreSnapshot])

  const deleteSelected = useCallback(() => {
    const canvas = fabricCanvasRef.current
    const active = canvas?.getActiveObjects() || []
    if (!canvas || !active.length) return
    active.forEach((object) => canvas.remove(object))
    canvas.discardActiveObject()
    canvas.requestRenderAll()
    setDirty(true)
    pushSnapshot()
  }, [pushSnapshot])

  const requestClose = useCallback(() => {
    if (savingRef.current) return
    if (dirty && !window.confirm('放弃尚未保存的图片标注吗？')) return
    onCancelRef.current?.()
  }, [dirty])

  useEffect(() => {
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { document.body.style.overflow = previousOverflow }
  }, [])

  useEffect(() => {
    let cancelled = false
    let resizeObserver
    let cleanupPointers = () => {}
    const canvasElement = canvasElementRef.current
    if (!canvasElement || !sourceUrl) return undefined

    void (async () => {
      try {
        const fabric = await import('fabric')
        if (cancelled) return
        fabricRef.current = fabric
        const background = await fabric.FabricImage.fromURL(sourceUrl)
        const size = fitAnnotationSize(background.width, background.height)
        const canvas = new fabric.Canvas(canvasElement, {
          width: size.width,
          height: size.height,
          // JPEG 不支持透明通道，显式铺白避免透明 PNG 保存后出现黑底。
          backgroundColor: ANNOTATION_BACKGROUND,
          preserveObjectStacking: true,
          selection: false,
        })
        fabricCanvasRef.current = canvas
        canvas.freeDrawingBrush = new fabric.PencilBrush(canvas)
        applyBrush()

        background.set({
          left: 0,
          top: 0,
          originX: 'left',
          originY: 'top',
          selectable: false,
          evented: false,
          scaleX: size.width / Math.max(1, background.width),
          scaleY: size.height / Math.max(1, background.height),
        })
        canvas.backgroundImage = background
        canvas.requestRenderAll()

        const fitDisplay = () => {
          const stage = stageRef.current
          if (!stage) return
          const scale = Math.min(1, stage.clientWidth / size.width, stage.clientHeight / size.height)
          canvas.setDimensions({ width: Math.round(size.width * scale), height: Math.round(size.height * scale) }, { cssOnly: true })
        }
        fitDisplay()
        resizeObserver = new ResizeObserver(fitDisplay)
        resizeObserver.observe(stageRef.current)

        const markChanged = () => {
          if (restoringRef.current) return
          setDirty(true)
          pushSnapshot()
        }
        canvas.on('path:created', markChanged)
        canvas.on('object:modified', markChanged)
        canvas.on('mouse:wheel', (event) => {
          const nativeEvent = event.e
          let zoom = canvas.getZoom() * (0.999 ** nativeEvent.deltaY)
          zoom = Math.max(0.5, Math.min(5, zoom))
          canvas.zoomToPoint(new fabric.Point(nativeEvent.offsetX, nativeEvent.offsetY), zoom)
          nativeEvent.preventDefault()
          nativeEvent.stopPropagation()
        })
        canvas.on('mouse:down', (event) => {
          if (pointerGestureRef.current.size > 1) return
          const currentTool = toolRef.current
          if (currentTool === 'text') {
            const point = canvas.getScenePoint(event.e)
            setTextDraft({ x: point.x, y: point.y, value: '' })
            return
          }
          if (currentTool !== 'arrow') return
          const point = canvas.getScenePoint(event.e)
          arrowStartRef.current = point
          const preview = new fabric.Line([point.x, point.y, point.x, point.y], {
            stroke: colorRef.current,
            strokeWidth: widthRef.current,
            selectable: false,
            evented: false,
          })
          arrowPreviewRef.current = preview
          canvas.add(preview)
        })
        canvas.on('mouse:move', (event) => {
          if (!arrowStartRef.current || !arrowPreviewRef.current) return
          const point = canvas.getScenePoint(event.e)
          arrowPreviewRef.current.set({ x2: point.x, y2: point.y })
          arrowPreviewRef.current.setCoords()
          canvas.requestRenderAll()
        })
        canvas.on('mouse:up', (event) => {
          const start = arrowStartRef.current
          const preview = arrowPreviewRef.current
          arrowStartRef.current = null
          arrowPreviewRef.current = null
          if (!start || !preview) return
          canvas.remove(preview)
          const end = canvas.getScenePoint(event.e)
          const distance = Math.hypot(end.x - start.x, end.y - start.y)
          if (distance < 8) return
          const angle = Math.atan2(end.y - start.y, end.x - start.x) * 180 / Math.PI
          const line = new fabric.Line([start.x, start.y, end.x, end.y], {
            stroke: colorRef.current,
            strokeWidth: widthRef.current,
            strokeLineCap: 'round',
          })
          const head = new fabric.Triangle({
            left: end.x,
            top: end.y,
            width: Math.max(12, widthRef.current * 2.8),
            height: Math.max(15, widthRef.current * 3.4),
            fill: colorRef.current,
            angle: angle + 90,
            originX: 'center',
            originY: 'center',
          })
          const arrow = new fabric.Group([line, head], { selectable: false, evented: false })
          canvas.add(arrow)
          setDirty(true)
          pushSnapshot()
        })

        const pointers = pointerGestureRef.current
        const upper = canvas.upperCanvasEl
        const pointerDown = (event) => {
          pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
          if (pointers.size !== 2) return
          const [a, b] = [...pointers.values()]
          gestureRef.current = {
            distance: Math.hypot(b.x - a.x, b.y - a.y),
            midpoint: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 },
            viewport: [...canvas.viewportTransform],
          }
          canvas.isDrawingMode = false
          event.preventDefault()
        }
        const pointerMove = (event) => {
          if (!pointers.has(event.pointerId)) return
          pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
          if (pointers.size !== 2 || !gestureRef.current) return
          const [a, b] = [...pointers.values()]
          const distance = Math.max(1, Math.hypot(b.x - a.x, b.y - a.y))
          const midpoint = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
          const original = gestureRef.current
          const ratio = Math.max(0.5, Math.min(5, distance / Math.max(1, original.distance)))
          const viewport = [...original.viewport]
          viewport[0] *= ratio
          viewport[3] *= ratio
          viewport[4] += midpoint.x - original.midpoint.x
          viewport[5] += midpoint.y - original.midpoint.y
          canvas.setViewportTransform(viewport)
          event.preventDefault()
          event.stopPropagation()
        }
        const pointerUp = (event) => {
          pointers.delete(event.pointerId)
          if (pointers.size < 2) {
            gestureRef.current = null
            setTool(toolRef.current)
          }
        }
        upper.addEventListener('pointerdown', pointerDown, { capture: true, passive: false })
        upper.addEventListener('pointermove', pointerMove, { capture: true, passive: false })
        upper.addEventListener('pointerup', pointerUp, { capture: true })
        upper.addEventListener('pointercancel', pointerUp, { capture: true })
        cleanupPointers = () => {
          upper.removeEventListener('pointerdown', pointerDown, { capture: true })
          upper.removeEventListener('pointermove', pointerMove, { capture: true })
          upper.removeEventListener('pointerup', pointerUp, { capture: true })
          upper.removeEventListener('pointercancel', pointerUp, { capture: true })
        }

        historyRef.current.push(JSON.stringify(canvas.toJSON()))
        setHistoryState({ canUndo: historyRef.current.canUndo, canRedo: historyRef.current.canRedo })
        setTool('draw')
        setLoading(false)
      } catch (error) {
        if (cancelled) return
        setLoading(false)
        onErrorRef.current?.(error instanceof Error ? error.message : '图片无法编辑')
      }
    })()

    return () => {
      cancelled = true
      resizeObserver?.disconnect()
      cleanupPointers()
      fabricCanvasRef.current?.dispose()
      fabricCanvasRef.current = null
      fabricRef.current = null
    }
  }, [applyBrush, pushSnapshot, setTool, sourceUrl])

  useEffect(() => {
    if (!textDraft) return undefined
    requestAnimationFrame(() => textInputRef.current?.focus())
    return undefined
  }, [textDraft])

  useEffect(() => {
    const onKey = (event) => {
      if (textDraft) return
      if (event.key === 'Escape') {
        event.preventDefault()
        requestClose()
        return
      }
      const modifier = event.metaKey || event.ctrlKey
      if (modifier && event.key.toLowerCase() === 'z') {
        event.preventDefault()
        if (event.shiftKey) redo()
        else undo()
        return
      }
      if (event.key === 'Delete' || event.key === 'Backspace') deleteSelected()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [deleteSelected, redo, requestClose, textDraft, undo])

  const confirmText = () => {
    const value = String(textDraft?.value || '').trim()
    const canvas = fabricCanvasRef.current
    const fabric = fabricRef.current
    if (value && canvas && fabric) {
      const textbox = new fabric.Textbox(value, {
        left: textDraft.x,
        top: textDraft.y,
        width: Math.min(500, canvas.width * 0.7),
        fontSize: Math.max(22, Math.round(canvas.width / 42)),
        fontFamily: '-apple-system, BlinkMacSystemFont, sans-serif',
        fontWeight: 600,
        fill: colorRef.current,
        stroke: colorRef.current === '#ffffff' ? '#111111' : '',
        strokeWidth: colorRef.current === '#ffffff' ? 0.5 : 0,
        selectable: false,
        evented: false,
      })
      canvas.add(textbox)
      canvas.requestRenderAll()
      setDirty(true)
      pushSnapshot()
    }
    setTextDraft(null)
  }

  const save = async () => {
    const gate = beginAnnotationSave({ saving: savingRef.current })
    if (!gate.started) return
    savingRef.current = true
    setSaving(true)
    try {
      const canvas = fabricCanvasRef.current
      if (!canvas) throw new Error('图片编辑器尚未就绪')
      canvas.discardActiveObject()
      canvas.requestRenderAll()
      const dataUrl = canvas.toDataURL({ format: 'jpeg', quality: 0.9, multiplier: 1 })
      const blob = await fetch(dataUrl).then((response) => response.blob())
      const file = new File([blob], annotationFileName(sourceFile?.name), { type: 'image/jpeg', lastModified: Date.now() })
      const previewUrl = URL.createObjectURL(file)
      try {
        await onSaveRef.current?.({ file, previewUrl })
      } catch (error) {
        URL.revokeObjectURL(previewUrl)
        throw error
      }
    } catch (error) {
      onErrorRef.current?.(error instanceof Error ? error.message : '保存图片失败')
      savingRef.current = false
      setSaving(false)
    }
  }

  return (
    <div className="annotation-editor" role="dialog" aria-modal="true" aria-label="编辑图片">
      <header className="annotation-editor-head">
        <button type="button" className="annotation-cancel" disabled={saving} onClick={requestClose}>取消</button>
        <strong>编辑图片</strong>
        <button type="button" className="annotation-save" disabled={loading || saving} onClick={() => void save()}>{saving ? '保存中…' : '保存'}</button>
      </header>
      <div ref={stageRef} className="annotation-canvas-stage" aria-busy={loading}>
        {loading && <div className="annotation-loading"><span />正在加载编辑器…</div>}
        <canvas ref={canvasElementRef} />
      </div>
      <div className="annotation-toolbar" aria-label="图片标注工具">
        <ToolButton name="select" label="选择" active={tool === 'select'} onClick={() => setTool('select')} />
        <ToolButton name="draw" label="画笔" active={tool === 'draw'} onClick={() => setTool('draw')} />
        <ToolButton name="text" label="文字" active={tool === 'text'} onClick={() => setTool('text')} />
        <ToolButton name="arrow" label="箭头" active={tool === 'arrow'} onClick={() => setTool('arrow')} />
        <span className="annotation-separator" />
        <div className="annotation-colors" aria-label="标注颜色">
          {COLORS.map(([value, label]) => (
            <button
              key={value}
              type="button"
              className={color === value ? 'active' : ''}
              style={{ '--annotation-color': value }}
              aria-label={label}
              title={label}
              onClick={() => { colorRef.current = value; setColorState(value); applyBrush() }}
            />
          ))}
        </div>
        <select
          className="annotation-width"
          value={strokeWidth}
          aria-label="线条粗细"
          onChange={(event) => { const value = Number(event.target.value); widthRef.current = value; setStrokeWidthState(value); applyBrush() }}
        >
          {WIDTHS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
        <span className="annotation-separator" />
        <ToolButton name="undo" label="撤销" disabled={!historyState.canUndo} onClick={undo} />
        <ToolButton name="redo" label="重做" disabled={!historyState.canRedo} onClick={redo} />
        <ToolButton name="delete" label="删除" onClick={deleteSelected} />
        <ToolButton name="fit" label="适合屏幕" onClick={() => { const canvas = fabricCanvasRef.current; if (canvas) { canvas.setViewportTransform([1, 0, 0, 1, 0, 0]); canvas.requestRenderAll() } }} />
      </div>
      {textDraft && (
        <div className="annotation-text-sheet" role="dialog" aria-label="添加文字">
          <form onSubmit={(event) => { event.preventDefault(); confirmText() }}>
            <label htmlFor="annotation-text">添加文字</label>
            <textarea id="annotation-text" ref={textInputRef} value={textDraft.value} rows={3} maxLength={300} onChange={(event) => setTextDraft((draft) => ({ ...draft, value: event.target.value }))} />
            <div>
              <button type="button" className="ghost" onClick={() => setTextDraft(null)}>取消</button>
              <button type="submit" disabled={!textDraft.value.trim()}>添加</button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}
