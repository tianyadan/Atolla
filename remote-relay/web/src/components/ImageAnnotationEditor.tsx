import { App } from '@capacitor/app'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import {
  ANNOTATION_BACKGROUND,
  HistoryStack,
  annotationFileName,
  fitAnnotationSize,
} from '../utils/imageAnnotation'

type Tool = 'select' | 'draw' | 'text' | 'arrow'
type SaveResult = { file: File; previewUrl: string }
type TextDraft = { x: number; y: number; value: string; fontSize: number; editing: boolean }
type Point = { x: number; y: number }
type CallbackHandlers = Pick<Props, 'onCancel' | 'onSave' | 'onError'>

type Props = {
  sourceFile: File
  sourceUrl: string
  onCancel: () => void
  onSave: (result: SaveResult) => void | Promise<void>
  onError: (message: string) => void
}

const COLORS = [
  ['#ff453a', '红色'], ['#ffd60a', '黄色'], ['#30d158', '绿色'],
  ['#0a84ff', '蓝色'], ['#ffffff', '白色'], ['#111111', '黑色'],
] as const
const WIDTHS = [[3, '细'], [6, '中'], [10, '粗']] as const

function ToolIcon({ name }: { name: string }) {
  if (name === 'select') return <path d="M6 3l11 10-6 1 3 6-2 1-3-6-4 4z" />
  if (name === 'draw') return <path d="M4 17c3-1 3-7 7-7 3 0 1 5 4 5 2 0 3-2 5-3M15 5l4 4M5 19h5" />
  if (name === 'text') return <path d="M5 5h14M12 5v14M8 19h8" />
  if (name === 'arrow') return <path d="M4 18L19 5M13 5h6v6" />
  if (name === 'undo') return <path d="M9 7L4 11l5 4M5 11h8a6 6 0 016 6" />
  if (name === 'redo') return <path d="M15 7l5 4-5 4M19 11h-8a6 6 0 00-6 6" />
  if (name === 'fit') return <path d="M8 4H4v4M16 4h4v4M8 20H4v-4M16 20h4v-4" />
  return <path d="M5 7h14M9 7V4h6v3M8 10v8M12 10v8M16 10v8M7 7l1 14h8l1-14" />
}

function ToolButton({ name, label, active, disabled, onClick }: {
  name: string
  label: string
  active?: boolean
  disabled?: boolean
  onClick: () => void
}) {
  return (
    <button type="button" className={`annotation-tool${active ? ' active' : ''}`} aria-label={label} title={label} disabled={disabled} onClick={onClick}>
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><ToolIcon name={name} /></svg>
      <span>{label}</span>
    </button>
  )
}

export function ImageAnnotationEditor({ sourceFile, sourceUrl, onCancel, onSave, onError }: Props) {
  const elementRef = useRef<HTMLCanvasElement | null>(null)
  const stageRef = useRef<HTMLDivElement | null>(null)
  const canvasRef = useRef<import('fabric').Canvas | null>(null)
  const fabricRef = useRef<typeof import('fabric') | null>(null)
  const historyRef = useRef(new HistoryStack<string>(50))
  const restoringRef = useRef(false)
  const savingRef = useRef(false)
  const toolRef = useRef<Tool>('draw')
  const colorRef = useRef<string>(COLORS[0][0])
  const widthRef = useRef<number>(WIDTHS[1][0])
  const arrowStartRef = useRef<Point | null>(null)
  const arrowPreviewRef = useRef<import('fabric').Line | null>(null)
  const pointersRef = useRef(new Map<number, Point>())
  const gestureRef = useRef<{ distance: number; midpoint: Point; viewport: import('fabric').TMat2D } | null>(null)
  const callbacksRef = useRef<CallbackHandlers | null>(null)
  const [tool, setToolState] = useState<Tool>('draw')
  const [color, setColor] = useState<string>(COLORS[0][0])
  const [strokeWidth, setStrokeWidth] = useState<number>(WIDTHS[1][0])
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [historyState, setHistoryState] = useState({ canUndo: false, canRedo: false })
  const [textDraft, setTextDraft] = useState<TextDraft | null>(null)
  const textTargetRef = useRef<import('fabric').Textbox | null>(null)
  const [selectedText, setSelectedText] = useState(false)
  const [textSize, setTextSize] = useState(64)
  const textSizeRef = useRef(64)
  const textInputRef = useRef<HTMLTextAreaElement | null>(null)

  useEffect(() => { callbacksRef.current = { onCancel, onSave, onError } }, [onCancel, onError, onSave])

  const syncHistory = useCallback(() => {
    setHistoryState({ canUndo: historyRef.current.canUndo, canRedo: historyRef.current.canRedo })
  }, [])

  const snapshot = useCallback(() => {
    const canvas = canvasRef.current
    if (!canvas || restoringRef.current) return
    historyRef.current.push(JSON.stringify(canvas.toJSON()))
    syncHistory()
  }, [syncHistory])

  const setTool = useCallback((next: Tool) => {
    toolRef.current = next
    setToolState(next)
    const canvas = canvasRef.current
    if (!canvas) return
    canvas.isDrawingMode = next === 'draw'
    canvas.selection = next === 'select'
    canvas.forEachObject((object) => object.set({ selectable: next === 'select', evented: next === 'select' }))
    canvas.discardActiveObject()
    setSelectedText(false)
    canvas.defaultCursor = next === 'text' ? 'text' : next === 'select' ? 'default' : 'crosshair'
    canvas.requestRenderAll()
  }, [])

  const applyBrush = useCallback(() => {
    const brush = canvasRef.current?.freeDrawingBrush
    if (!brush) return
    // Fabric 画笔是可变对象，颜色与线宽只能通过实例属性实时更新。
    // oxlint-disable-next-line react/immutability
    brush.color = colorRef.current
    brush.width = widthRef.current
  }, [])

  const restore = useCallback(async (value: string | null) => {
    const canvas = canvasRef.current
    if (!canvas || !value) return
    restoringRef.current = true
    try {
      await canvas.loadFromJSON(JSON.parse(value))
      setTool(toolRef.current)
      canvas.requestRenderAll()
    } finally {
      restoringRef.current = false
    }
  }, [setTool])

  const undo = useCallback(() => { void restore(historyRef.current.undo()); syncHistory() }, [restore, syncHistory])
  const redo = useCallback(() => { void restore(historyRef.current.redo()); syncHistory() }, [restore, syncHistory])

  const removeSelected = useCallback(() => {
    const canvas = canvasRef.current
    const selected = canvas?.getActiveObjects() || []
    if (!canvas || selected.length === 0) return
    selected.forEach((object) => canvas.remove(object))
    canvas.discardActiveObject()
    setSelectedText(false)
    canvas.requestRenderAll()
    setDirty(true)
    snapshot()
  }, [snapshot])

  const requestClose = useCallback(() => {
    if (savingRef.current) return
    if (dirty && !window.confirm('放弃尚未保存的图片标注吗？')) return
    callbacksRef.current?.onCancel()
  }, [dirty])

  useEffect(() => {
    let handle: { remove: () => Promise<void> } | undefined
    void App.addListener('backButton', () => requestClose()).then((listener) => { handle = listener })
    return () => { void handle?.remove() }
  }, [requestClose])

  useEffect(() => {
    const onVisibility = () => {
      if (document.visibilityState === 'hidden' && dirty) canvasRef.current?.discardActiveObject()
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [dirty])

  useEffect(() => {
    const oldOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { document.body.style.overflow = oldOverflow }
  }, [])

  useEffect(() => {
    const element = elementRef.current
    if (!element) return undefined
    let cancelled = false
    let observer: ResizeObserver | undefined
    let removePointers = () => {}

    void (async () => {
      try {
        const fabric = await import('fabric')
        if (cancelled) return
        fabricRef.current = fabric
        const background = await fabric.FabricImage.fromURL(sourceUrl)
        const size = fitAnnotationSize(background.width, background.height)
        textSizeRef.current = Math.max(32, Math.min(120, Math.round(size.width / 18)))
        setTextSize(textSizeRef.current)
        const canvas = new fabric.Canvas(element, {
          width: size.width,
          height: size.height,
          // JPEG 不支持透明通道，显式铺白避免透明 PNG 保存后出现黑底。
          backgroundColor: ANNOTATION_BACKGROUND,
          preserveObjectStacking: true,
          selection: false,
        })
        canvasRef.current = canvas
        canvas.freeDrawingBrush = new fabric.PencilBrush(canvas)
        applyBrush()
        background.set({ left: 0, top: 0, originX: 'left', originY: 'top', selectable: false, evented: false, scaleX: size.width / Math.max(1, background.width), scaleY: size.height / Math.max(1, background.height) })
        canvas.backgroundImage = background
        canvas.requestRenderAll()

        const fitDisplay = () => {
          const stage = stageRef.current
          if (!stage) return
          const scale = Math.min(1, stage.clientWidth / size.width, stage.clientHeight / size.height)
          canvas.setDimensions({ width: Math.round(size.width * scale), height: Math.round(size.height * scale) }, { cssOnly: true })
        }
        fitDisplay()
        observer = new ResizeObserver(fitDisplay)
        if (stageRef.current) observer.observe(stageRef.current)

        const changed = () => { if (!restoringRef.current) { setDirty(true); snapshot() } }
        canvas.on('path:created', changed)
        canvas.on('object:modified', changed)
        const selectionChanged = () => setSelectedText(canvas.getActiveObject() instanceof fabric.Textbox)
        canvas.on('selection:created', selectionChanged)
        canvas.on('selection:updated', selectionChanged)
        canvas.on('selection:cleared', selectionChanged)
        canvas.on('mouse:down', (event) => {
          if (pointersRef.current.size > 1) return
          const point = canvas.getScenePoint(event.e)
          if (toolRef.current === 'text') {
            textTargetRef.current = null
            setTextDraft({ x: point.x, y: point.y, value: '', fontSize: textSizeRef.current, editing: false })
            return
          }
          if (toolRef.current !== 'arrow') return
          arrowStartRef.current = point
          const line = new fabric.Line([point.x, point.y, point.x, point.y], { stroke: colorRef.current, strokeWidth: widthRef.current, selectable: false, evented: false })
          arrowPreviewRef.current = line
          canvas.add(line)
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
          if (Math.hypot(end.x - start.x, end.y - start.y) < 8) return
          const angle = Math.atan2(end.y - start.y, end.x - start.x) * 180 / Math.PI
          const line = new fabric.Line([start.x, start.y, end.x, end.y], { stroke: colorRef.current, strokeWidth: widthRef.current, strokeLineCap: 'round' })
          const head = new fabric.Triangle({ left: end.x, top: end.y, width: Math.max(12, widthRef.current * 2.8), height: Math.max(15, widthRef.current * 3.4), fill: colorRef.current, angle: angle + 90, originX: 'center', originY: 'center' })
          canvas.add(new fabric.Group([line, head], { selectable: false, evented: false }))
          setDirty(true)
          snapshot()
        })

        const pointers = pointersRef.current
        const upper = canvas.upperCanvasEl
        const down = (event: PointerEvent) => {
          pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
          if (pointers.size !== 2) return
          const [a, b] = [...pointers.values()]
          gestureRef.current = { distance: Math.hypot(b.x - a.x, b.y - a.y), midpoint: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }, viewport: [...canvas.viewportTransform] as import('fabric').TMat2D }
          canvas.isDrawingMode = false
          event.preventDefault()
        }
        const move = (event: PointerEvent) => {
          if (!pointers.has(event.pointerId)) return
          pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
          if (pointers.size !== 2 || !gestureRef.current) return
          const [a, b] = [...pointers.values()]
          const current = gestureRef.current
          const ratio = Math.max(0.5, Math.min(5, Math.hypot(b.x - a.x, b.y - a.y) / Math.max(1, current.distance)))
          const midpoint = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
          const viewport = [...current.viewport] as import('fabric').TMat2D
          viewport[0] *= ratio
          viewport[3] *= ratio
          viewport[4] += midpoint.x - current.midpoint.x
          viewport[5] += midpoint.y - current.midpoint.y
          canvas.setViewportTransform(viewport)
          event.preventDefault()
          event.stopPropagation()
        }
        const up = (event: PointerEvent) => {
          pointers.delete(event.pointerId)
          if (pointers.size < 2) { gestureRef.current = null; setTool(toolRef.current) }
        }
        upper.addEventListener('pointerdown', down, { capture: true, passive: false })
        upper.addEventListener('pointermove', move, { capture: true, passive: false })
        upper.addEventListener('pointerup', up, { capture: true })
        upper.addEventListener('pointercancel', up, { capture: true })
        removePointers = () => {
          upper.removeEventListener('pointerdown', down, { capture: true })
          upper.removeEventListener('pointermove', move, { capture: true })
          upper.removeEventListener('pointerup', up, { capture: true })
          upper.removeEventListener('pointercancel', up, { capture: true })
        }

        historyRef.current.push(JSON.stringify(canvas.toJSON()))
        syncHistory()
        setTool('draw')
        setLoading(false)
      } catch (error) {
        if (!cancelled) { setLoading(false); callbacksRef.current?.onError(error instanceof Error ? error.message : '图片无法编辑') }
      }
    })()

    return () => {
      cancelled = true
      observer?.disconnect()
      removePointers()
      canvasRef.current?.dispose()
      canvasRef.current = null
      fabricRef.current = null
    }
  }, [applyBrush, setTool, snapshot, sourceUrl, syncHistory])

  useEffect(() => {
    if (textDraft) requestAnimationFrame(() => textInputRef.current?.focus())
  }, [textDraft])

  const editSelectedText = () => {
    const object = canvasRef.current?.getActiveObject()
    if (!object || !(object instanceof fabricRef.current!.Textbox)) return
    textTargetRef.current = object
    setTextDraft({ x: object.left, y: object.top, value: object.text || '', fontSize: object.fontSize || textSizeRef.current, editing: true })
  }

  const deleteDraftText = () => {
    const canvas = canvasRef.current
    if (canvas && textTargetRef.current) {
      canvas.remove(textTargetRef.current)
      canvas.discardActiveObject()
      canvas.requestRenderAll()
      setSelectedText(false)
      setDirty(true)
      snapshot()
    }
    textTargetRef.current = null
    setTextDraft(null)
  }

  const addText = () => {
    const value = textDraft?.value.trim() || ''
    const canvas = canvasRef.current
    const fabric = fabricRef.current
    if (value && textDraft && canvas && fabric) {
      if (textTargetRef.current) {
        textTargetRef.current.set({ text: value, fontSize: textDraft.fontSize })
        textTargetRef.current.setCoords()
      } else {
        canvas.add(new fabric.Textbox(value, { left: textDraft.x, top: textDraft.y, width: Math.min(500, canvas.width * 0.8), fontSize: textDraft.fontSize, fontFamily: '-apple-system, BlinkMacSystemFont, sans-serif', fontWeight: 600, fill: colorRef.current, selectable: toolRef.current === 'select', evented: toolRef.current === 'select' }))
      }
      canvas.requestRenderAll()
      setDirty(true)
      snapshot()
    }
    textTargetRef.current = null
    setTextDraft(null)
  }

  const save = async () => {
    if (savingRef.current) return
    savingRef.current = true
    setSaving(true)
    try {
      const canvas = canvasRef.current
      if (!canvas) throw new Error('图片编辑器尚未就绪')
      canvas.discardActiveObject()
      canvas.requestRenderAll()
      const dataUrl = canvas.toDataURL({ format: 'jpeg', quality: 0.9, multiplier: 1 })
      const blob = await fetch(dataUrl).then((response) => response.blob())
      const file = new File([blob], annotationFileName(sourceFile.name), { type: 'image/jpeg', lastModified: Date.now() })
      const previewUrl = URL.createObjectURL(file)
      try { await callbacksRef.current?.onSave({ file, previewUrl }) } catch (error) { URL.revokeObjectURL(previewUrl); throw error }
    } catch (error) {
      callbacksRef.current?.onError(error instanceof Error ? error.message : '保存图片失败')
      savingRef.current = false
      setSaving(false)
    }
  }

  return (
    <div className="annotation-editor annotation-editor--mobile" role="dialog" aria-modal="true" aria-label="编辑图片">
      <header className="annotation-editor-head">
        <button type="button" className="annotation-cancel" disabled={saving} onClick={requestClose}>取消</button>
        <strong>编辑图片</strong>
        <button type="button" className="annotation-save" disabled={loading || saving} onClick={() => void save()}>{saving ? '保存中…' : '保存'}</button>
      </header>
      <div ref={stageRef} className="annotation-canvas-stage" aria-busy={loading}>
        {loading ? <div className="annotation-loading"><span />正在加载编辑器…</div> : null}
        <canvas ref={elementRef} />
      </div>
      <div className="annotation-toolbar" aria-label="图片标注工具">
        <ToolButton name="select" label="选择" active={tool === 'select'} onClick={() => setTool('select')} />
        <ToolButton name="draw" label="画笔" active={tool === 'draw'} onClick={() => setTool('draw')} />
        <ToolButton name="text" label="文字" active={tool === 'text'} onClick={() => setTool('text')} />
        <ToolButton name="text" label="编辑文字" disabled={!selectedText} onClick={editSelectedText} />
        <ToolButton name="arrow" label="箭头" active={tool === 'arrow'} onClick={() => setTool('arrow')} />
        <span className="annotation-separator" />
        <div className="annotation-colors" aria-label="标注颜色">
          {COLORS.map(([value, label]) => <button key={value} type="button" className={color === value ? 'active' : ''} style={{ '--annotation-color': value } as CSSProperties} aria-label={label} title={label} onClick={() => { colorRef.current = value; setColor(value); applyBrush() }} />)}
        </div>
        <select className="annotation-width" value={strokeWidth} aria-label="线条粗细" onChange={(event) => { const value = Number(event.target.value); widthRef.current = value; setStrokeWidth(value); applyBrush() }}>
          {WIDTHS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
        <label className="annotation-text-size">字号 <input type="range" min="16" max="180" step="2" value={textSize} onChange={(event) => { textSizeRef.current = Number(event.target.value); setTextSize(textSizeRef.current) }} /><output>{textSize}</output></label>
        <span className="annotation-separator" />
        <ToolButton name="undo" label="撤销" disabled={!historyState.canUndo} onClick={undo} />
        <ToolButton name="redo" label="重做" disabled={!historyState.canRedo} onClick={redo} />
        <ToolButton name="delete" label="删除" disabled={tool !== 'select'} onClick={removeSelected} />
        <ToolButton name="fit" label="适合屏幕" onClick={() => { const canvas = canvasRef.current; if (canvas) { canvas.setViewportTransform([1, 0, 0, 1, 0, 0]); canvas.requestRenderAll() } }} />
      </div>
      {textDraft ? (
        <div className="annotation-text-sheet" role="dialog" aria-label={textDraft.editing ? '编辑文字' : '添加文字'}>
          <form onSubmit={(event) => { event.preventDefault(); addText() }}>
            <label htmlFor="mobile-annotation-text">{textDraft.editing ? '编辑文字' : '添加文字'}</label>
            <textarea id="mobile-annotation-text" ref={textInputRef} value={textDraft.value} rows={3} maxLength={300} onChange={(event) => setTextDraft((draft) => draft ? { ...draft, value: event.target.value } : null)} />
            <label className="annotation-text-size">字号 <input type="range" min="16" max="180" step="2" value={textDraft.fontSize} onChange={(event) => setTextDraft((draft) => draft ? { ...draft, fontSize: Number(event.target.value) } : null)} /><output>{textDraft.fontSize}</output></label>
            <div>{textDraft.editing ? <button type="button" className="ghost" onClick={deleteDraftText}>删除文字</button> : null}<button type="button" className="ghost" onClick={() => { textTargetRef.current = null; setTextDraft(null) }}>取消</button><button type="submit" disabled={!textDraft.value.trim()}>{textDraft.editing ? '完成' : '添加'}</button></div>
          </form>
        </div>
      ) : null}
    </div>
  )
}
