import { useEffect, useRef, useState, type PointerEvent as RPointerEvent } from 'react'
import { Camera, Trash2, ZoomIn, ZoomOut } from 'lucide-react'
import { Button, Modal, cx, errorText } from './ui'
import { rasterUrl } from '../lib/blobs'
import { tr } from '../lib/i18n'

// A person's picture, round; their initials on a colour of their own
// without one (or while it loads).

const COLORS = ['#0369a1', '#7c3aed', '#db2777', '#c2410c', '#047857', '#a16207', '#4f46e5', '#0f766e', '#dc2626', '#4d7c0f'] // white can be read on all

export function colorFor(name: string) {
  let h = 0
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return COLORS[h % COLORS.length]
}

export function initials(name: string) {
  const parts = name.split(/[\s._-]+/).filter(Boolean)
  const s = parts.length > 1 ? parts[0][0] + parts[1][0] : name.slice(0, 2)
  return s.toUpperCase()
}

export const avatarSrc = (id: number, version?: number) => (version ? `/api/avatars/${id}?v=${version}` : '')

export default function Avatar({ id, name, version, size = 32, className }: { id: number; name: string; version?: number; size?: number; className?: string }) {
  const [broken, setBroken] = useState(false)
  useEffect(() => setBroken(false), [version])
  const style = { width: size, height: size, fontSize: Math.max(10, Math.round(size * 0.4)) }
  if (version && !broken) {
    return <img src={avatarSrc(id, version)} alt="" style={style} className={cx('shrink-0 rounded-full bg-lift object-cover', className)} onError={() => setBroken(true)} />
  }
  return (
    <span aria-hidden style={{ ...style, background: colorFor(name) }} className={cx('inline-flex shrink-0 select-none items-center justify-center rounded-full font-semibold text-white', className)}>
      {initials(name)}
    </span>
  )
}

// ---- choosing a picture: drag and zoom it under a round mask ----

const VIEW = 288 // the crop area on screen, px
const OUT = 512 // the picture sent, px

type Pos = { x: number; y: number; scale: number }

// current is a person here, src another picture there is now.
export function AvatarEditor({ title, current, src, onSave, onRemove, onClose }: {
  title: string
  current?: { id: number; name: string; version?: number }
  src?: string
  onSave: (img: Blob) => Promise<void>
  onRemove?: () => Promise<void>
  onClose: () => void
}) {
  const [img, setImg] = useState<HTMLImageElement | null>(null)
  const [pos, setPos] = useState<Pos>({ x: 0, y: 0, scale: 1 })
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)
  const pointers = useRef(new Map<number, { x: number; y: number }>())
  const pinch = useRef<{ dist: number; scale: number } | null>(null)

  const minScale = img ? Math.max(VIEW / img.naturalWidth, VIEW / img.naturalHeight) : 1
  const maxScale = minScale * 5

  // Keep the picture covering the whole circle.
  const clamp = (p: Pos): Pos => {
    if (!img) return p
    const scale = Math.min(maxScale, Math.max(minScale, p.scale))
    const w = img.naturalWidth * scale
    const h = img.naturalHeight * scale
    return { scale, x: Math.min(0, Math.max(VIEW - w, p.x)), y: Math.min(0, Math.max(VIEW - h, p.y)) }
  }

  // Zoom around a point of the crop area (its centre by default).
  const zoomTo = (scale: number, cx = VIEW / 2, cy = VIEW / 2) =>
    setPos((p) => {
      const k = Math.min(maxScale, Math.max(minScale, scale)) / p.scale
      return clamp({ scale: p.scale * k, x: cx - (cx - p.x) * k, y: cy - (cy - p.y) * k })
    })

  function pick(f: File | undefined) {
    if (!f) return
    setErr('')
    const url = rasterUrl(f, f.name)
    if (!url) {
      setErr(tr('Choose a picture (JPEG, PNG, WebP…).'))
      return
    }
    const el = new Image()
    el.onload = () => {
      const s = Math.max(VIEW / el.naturalWidth, VIEW / el.naturalHeight)
      setImg(el)
      setPos({ scale: s, x: (VIEW - el.naturalWidth * s) / 2, y: (VIEW - el.naturalHeight * s) / 2 })
    }
    el.onerror = () => {
      URL.revokeObjectURL(url)
      setErr(tr('This browser can’t open that picture. Try a JPEG or PNG (iPhone HEIC photos may need converting).'))
    }
    el.src = url
  }

  useEffect(() => () => void (img && URL.revokeObjectURL(img.src)), [img])

  function down(e: RPointerEvent) {
    ;(e.target as Element).setPointerCapture(e.pointerId)
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()]
      pinch.current = { dist: Math.hypot(a.x - b.x, a.y - b.y), scale: pos.scale }
    }
  }
  function move(e: RPointerEvent) {
    const prev = pointers.current.get(e.pointerId)
    if (!prev) return
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.current.size === 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()]
      const box = (e.currentTarget as Element).getBoundingClientRect()
      zoomTo((pinch.current.scale * Math.hypot(a.x - b.x, a.y - b.y)) / pinch.current.dist, (a.x + b.x) / 2 - box.left, (a.y + b.y) / 2 - box.top)
      return
    }
    setPos((p) => clamp({ ...p, x: p.x + e.clientX - prev.x, y: p.y + e.clientY - prev.y }))
  }
  function up(e: RPointerEvent) {
    pointers.current.delete(e.pointerId)
    if (pointers.current.size < 2) pinch.current = null
  }

  async function save() {
    if (!img) return
    setBusy(true)
    setErr('')
    try {
      const canvas = document.createElement('canvas')
      canvas.width = canvas.height = OUT
      const ctx = canvas.getContext('2d')!
      ctx.fillStyle = '#fff'
      ctx.fillRect(0, 0, OUT, OUT)
      ctx.imageSmoothingQuality = 'high'
      const side = VIEW / pos.scale
      ctx.drawImage(img, -pos.x / pos.scale, -pos.y / pos.scale, side, side, 0, 0, OUT, OUT)
      const blob = await new Promise<Blob | null>((res) => canvas.toBlob(res, 'image/jpeg', 0.9))
      if (!blob) throw new Error(tr('could not make the picture'))
      await onSave(blob)
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!onRemove) return
    setBusy(true)
    try {
      await onRemove()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const step = (dir: 1 | -1) => zoomTo(pos.scale * (dir > 0 ? 1.2 : 1 / 1.2))

  return (
    <Modal title={title} onClose={onClose}>
      <input ref={fileRef} type="file" accept="image/*" className="hidden" onChange={(e) => pick(e.target.files?.[0])} />
      <div className="flex flex-col items-center gap-4">
        {img ? (
          <>
            <div
              className="relative touch-none select-none overflow-hidden rounded-control bg-ground"
              style={{ width: VIEW, height: VIEW, cursor: 'grab' }}
              onPointerDown={down}
              onPointerMove={move}
              onPointerUp={up}
              onPointerCancel={up}
              onWheel={(e) => {
                const box = e.currentTarget.getBoundingClientRect()
                zoomTo(pos.scale * (e.deltaY < 0 ? 1.1 : 1 / 1.1), e.clientX - box.left, e.clientY - box.top)
              }}
              role="img"
              aria-label={tr('Drag to move the picture, pinch or scroll to zoom')}
            >
              <img
                src={img.src}
                alt=""
                draggable={false}
                className="pointer-events-none absolute left-0 top-0 max-w-none origin-top-left"
                style={{ width: img.naturalWidth * pos.scale, height: img.naturalHeight * pos.scale, transform: `translate(${pos.x}px, ${pos.y}px)` }}
              />
              {/* The round mask: everything outside the circle is dimmed. */}
              <div className="pointer-events-none absolute inset-0 rounded-full ring-2 ring-white/80" style={{ boxShadow: '0 0 0 9999px rgba(2, 6, 23, 0.7)' }} />
            </div>
            <div className="flex w-full max-w-[288px] items-center gap-2">
              <button type="button" aria-label={tr('Zoom out')} className="rounded-mark p-1 text-soft hover:bg-lift" onClick={() => step(-1)}>
                <ZoomOut className="h-4 w-4" />
              </button>
              <input
                type="range"
                aria-label={tr('Zoom')}
                className="flex-1 accent-accent"
                min={0}
                max={1000}
                value={Math.round((Math.log(pos.scale / minScale) / Math.log(maxScale / minScale)) * 1000) || 0}
                onChange={(e) => zoomTo(minScale * Math.pow(maxScale / minScale, Number(e.target.value) / 1000))}
              />
              <button type="button" aria-label={tr('Zoom in')} className="rounded-mark p-1 text-soft hover:bg-lift" onClick={() => step(1)}>
                <ZoomIn className="h-4 w-4" />
              </button>
            </div>
            <p className="text-center text-side text-faint">{tr('Drag to move, pinch or scroll to zoom.')}</p>
          </>
        ) : (
          <button
            type="button"
            onClick={() => fileRef.current?.click()}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault()
              pick(e.dataTransfer.files[0])
            }}
            className="flex flex-col items-center gap-3 rounded-full border-2 border-dashed border-edge text-soft hover:border-accent"
            style={{ width: 200, height: 200, justifyContent: 'center' }}
          >
            {current?.version ? <Avatar id={current.id} name={current.name} version={current.version} size={120} /> : src ? <img src={src} alt="" className="h-[120px] w-[120px] rounded-full object-cover" /> : <Camera className="h-10 w-10 text-faint" />}
            <span className="text-read">{tr('Choose a picture')}</span>
          </button>
        )}
        {err && <p className="text-read text-bad">{err}</p>}
        <div className="flex w-full flex-wrap justify-end gap-2">
          {onRemove && (current?.version || src) ? (
            <Button variant="ghost" className="mr-auto text-bad" onClick={remove} disabled={busy}>
              <Trash2 className="h-4 w-4" /> {tr('Remove picture')}
            </Button>
          ) : null}
          {img && (
            <Button variant="ghost" onClick={() => fileRef.current?.click()} disabled={busy}>
              {tr('Another picture')}
            </Button>
          )}
          <Button onClick={onClose} disabled={busy}>
            {tr('Cancel')}
          </Button>
          <Button variant="primary" onClick={save} busy={busy} disabled={!img}>
            {tr('Save')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
