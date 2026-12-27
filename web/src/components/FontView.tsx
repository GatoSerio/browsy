import { useEffect, useMemo, useState } from 'react'
import { unzlibSync } from 'fflate'
import { formatBytes } from '../lib/format'
import { Spinner, cx } from './ui'
import { locale, tr } from '../lib/i18n'

// A font file (TrueType, OpenType, WOFF, WOFF2) shown in its own letters:
// a sample at several sizes, the characters it has, and what it says
// about itself (name, version, designer, licence).

type FontInfo = { names: Record<number, string>; chars: number[]; glyphs?: number }

function readFont(buf: ArrayBuffer): FontInfo | null {
  const dv = new DataView(buf)
  if (buf.byteLength < 12) return null
  const tag = (o: number) => String.fromCharCode(dv.getUint8(o), dv.getUint8(o + 1), dv.getUint8(o + 2), dv.getUint8(o + 3))
  const tables = new Map<string, DataView>()
  const sig = tag(0)
  try {
    if (sig === 'wOFF') {
      const n = dv.getUint16(12)
      for (let i = 0; i < n; i++) {
        const e = 44 + i * 20
        const [off, comp, orig] = [dv.getUint32(e + 4), dv.getUint32(e + 8), dv.getUint32(e + 12)]
        const raw = new Uint8Array(buf, off, comp)
        const data = comp < orig ? unzlibSync(raw) : raw
        tables.set(tag(e), new DataView(data.buffer, data.byteOffset, data.byteLength))
      }
    } else if (sig === 'wOF2') {
      return null // compressed with Brotli, which browsers don't offer to pages
    } else {
      let base = 0
      if (sig === 'ttcf') base = dv.getUint32(12) // the first font of a collection
      const n = dv.getUint16(base + 4)
      for (let i = 0; i < n; i++) {
        const e = base + 12 + i * 16
        const [off, len] = [dv.getUint32(e + 8), dv.getUint32(e + 12)]
        if (off + len <= buf.byteLength) tables.set(tag(e), new DataView(buf, off, len))
      }
    }
  } catch {
    return null
  }
  const names: Record<number, string> = {}
  const name = tables.get('name')
  if (name) {
    try {
      const count = name.getUint16(2)
      const strings = name.getUint16(4)
      const best: Record<number, number> = {}
      for (let i = 0; i < count; i++) {
        const r = 6 + i * 12
        const [platform, enc, lang, id, len, off] = [0, 2, 4, 6, 8, 10].map((k) => name.getUint16(r + k))
        // Windows English first, then any Windows, then Mac, then Unicode.
        const score = platform === 3 && lang === 0x409 ? 4 : platform === 3 ? 3 : platform === 1 && enc === 0 ? 2 : platform === 0 ? 1 : 0
        if (!score || (best[id] ?? 0) >= score) continue
        const start = strings + off
        if (start + len > name.byteLength) continue
        let s = ''
        if (platform === 1) for (let j = 0; j < len; j++) s += String.fromCharCode(name.getUint8(start + j))
        else for (let j = 0; j + 1 < len; j += 2) s += String.fromCharCode(name.getUint16(start + j))
        names[id] = s.trim()
        best[id] = score
      }
    } catch {
      /* no names */
    }
  }
  const chars = new Set<number>()
  const cmap = tables.get('cmap')
  if (cmap) {
    try {
      const n = cmap.getUint16(2)
      const subs: { p: number; e: number; off: number }[] = []
      for (let i = 0; i < n; i++) subs.push({ p: cmap.getUint16(4 + i * 8), e: cmap.getUint16(6 + i * 8), off: cmap.getUint32(8 + i * 8) })
      const rank = (s: { p: number; e: number; off: number }) => {
        const f = cmap.getUint16(s.off)
        if (f === 12 && (s.p === 3 || s.p === 0)) return 3
        if (f === 4 && ((s.p === 3 && s.e === 1) || s.p === 0)) return 2
        return 0
      }
      const sub = subs.filter((s) => s.off < cmap.byteLength && rank(s)).sort((a, b) => rank(b) - rank(a))[0]
      if (sub) {
        const o = sub.off
        if (cmap.getUint16(o) === 12) {
          const groups = cmap.getUint32(o + 12)
          for (let g = 0; g < groups && chars.size < 70000; g++) {
            const [a, b] = [cmap.getUint32(o + 16 + g * 12), cmap.getUint32(o + 20 + g * 12)]
            for (let c = a; c <= b && chars.size < 70000; c++) chars.add(c)
          }
        } else {
          const segs = cmap.getUint16(o + 6) / 2
          const ends = o + 14
          const starts = ends + segs * 2 + 2
          const deltas = starts + segs * 2
          const ranges = deltas + segs * 2
          for (let i = 0; i < segs; i++) {
            const [end, start] = [cmap.getUint16(ends + i * 2), cmap.getUint16(starts + i * 2)]
            const delta = cmap.getInt16(deltas + i * 2)
            const ro = cmap.getUint16(ranges + i * 2)
            for (let c = start; c <= end && c !== 0xffff; c++) {
              let g: number
              if (ro === 0) g = (c + delta) & 0xffff
              else {
                const at = ranges + i * 2 + ro + (c - start) * 2
                g = at + 1 < cmap.byteLength ? cmap.getUint16(at) : 0
                if (g) g = (g + delta) & 0xffff
              }
              if (g) chars.add(c)
            }
          }
        }
      }
    } catch {
      /* no character map */
    }
  }
  const maxp = tables.get('maxp')
  return { names, chars: [...chars].filter((c) => c > 0x20 && !(c >= 0x7f && c <= 0xa0)).sort((a, b) => a - b), glyphs: maxp && maxp.byteLength >= 6 ? maxp.getUint16(4) : undefined }
}

const SIZES = [12, 16, 24, 36, 48, 72]
const SAMPLE = tr('The quick brown fox jumps over the lazy dog')

export default function FontView({ url, name, size }: { url: string; name: string; size: number }) {
  const [state, setState] = useState<{ family?: string; info?: FontInfo | null; error?: string }>({})
  const [text, setText] = useState(SAMPLE)
  const [showAll, setShowAll] = useState(false)
  useEffect(() => {
    if (size > 50 * 1024 * 1024) {
      setState({ error: tr('This font is too big to show ({size}).', { size: formatBytes(size) }) })
      return
    }
    let face: FontFace | null = null
    const ctl = new AbortController()
    const family = `browsy-font-${Math.random().toString(36).slice(2)}`
    fetch(url, { signal: ctl.signal })
      .then((r) => r.arrayBuffer())
      .then(async (buf) => {
        const info = readFont(buf)
        face = new FontFace(family, buf)
        await face.load()
        document.fonts.add(face)
        setState({ family, info })
      })
      .catch(() => !ctl.signal.aborted && setState({ error: tr('This font couldn’t be read.') }))
    return () => {
      ctl.abort()
      if (face) document.fonts.delete(face)
    }
  }, [url, size])
  const chars = useMemo(() => state.info?.chars ?? [], [state.info])
  if (state.error) return <p className="p-6 text-center text-soft">{state.error}</p>
  if (!state.family) return <Spinner className="h-8 w-8" />
  const n = state.info?.names ?? {}
  const family = n[16] || n[1] || name.replace(/\.[^.]+$/, '')
  const style = n[17] || n[2]
  const font = { fontFamily: `'${state.family}', system-ui` }
  const details: [string, string | undefined][] = [
    [tr('Version'), n[5]?.replace(/^Version\s*/i, '')],
    [tr('Designer'), n[9]],
    [tr('Made by'), n[8]],
    [tr('Copyright'), n[0]],
    [tr('Licence'), n[13]],
  ]
  return (
    <div className="h-full w-full overflow-y-auto bg-ground p-4 text-soft sm:p-8">
      <div className="mx-auto max-w-5xl space-y-8">
        <header>
          <h2 className="text-4xl leading-tight break-words text-ink sm:text-6xl" style={font}>
            {family}
          </h2>
          <p className="mt-1 text-faint">
            {[style, chars.length > 0 && tr('{n} characters', { n: chars.length.toLocaleString(locale) }), state.info?.glyphs && tr('{glyphs} glyphs', { glyphs: state.info.glyphs.toLocaleString(locale) })].filter(Boolean).join(' · ')}
          </p>
          <dl className="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-read">
            {details
              .filter(([, v]) => v)
              .map(([k, v]) => (
                <div key={k} className="contents">
                  <dt className="text-faint">{k}</dt>
                  <dd className="line-clamp-3 break-words whitespace-pre-line text-soft">{v}</dd>
                </div>
              ))}
            {(n[14] || n[11]) && (
              <>
                <dt className="text-faint">{tr('Website')}</dt>
                <dd className="truncate">
                  <a href={n[14] || n[11]} target="_blank" rel="noopener noreferrer" className="text-accent hover:underline">
                    {n[14] || n[11]}
                  </a>
                </dd>
              </>
            )}
          </dl>
        </header>
        <section>
          <input value={text} onChange={(e) => setText(e.target.value)} aria-label={tr('Sample text')} placeholder={tr('Type to try the font')} className="field w-full" />
          <div className="mt-4 space-y-3">
            {SIZES.map((s) => (
              <div key={s} className="flex items-baseline gap-3 overflow-hidden">
                <span className="w-10 shrink-0 text-right text-side text-faint">{s}</span>
                <p className="truncate leading-tight text-ink" style={{ ...font, fontSize: s }}>
                  {text || SAMPLE}
                </p>
              </div>
            ))}
          </div>
          <p className="mt-6 text-2xl leading-relaxed wrap-anywhere text-ink" style={font}>
            ABCDEFGHIJKLMNOPQRSTUVWXYZ
            <br />
            abcdefghijklmnopqrstuvwxyz
            <br />
            0123456789 &amp;@?!.,;:’“”()[]{'{}'} € £ $ %
            <br />
            áàâãäçéèêëíîïñóôõöúûüœæß
          </p>
        </section>
        {chars.length > 0 && (
          <section>
            <h3 className="mb-2 text-read font-medium text-faint">{tr('Characters')}</h3>
            <div className="grid grid-cols-[repeat(auto-fill,minmax(3rem,1fr))] gap-1">
              {(showAll ? chars : chars.slice(0, 600)).map((c) => (
                <div key={c} title={`U+${c.toString(16).toUpperCase().padStart(4, '0')}`} className="flex aspect-square items-center justify-center rounded-mark border border-lift text-2xl text-ink" style={font}>
                  {String.fromCodePoint(c)}
                </div>
              ))}
            </div>
            {chars.length > 600 && (
              <button onClick={() => setShowAll((s) => !s)} className={cx('mt-3 text-read text-accent hover:underline')}>
                {showAll ? tr('Show fewer') : tr('Show all {n}', { n: chars.length.toLocaleString(locale) })}
              </button>
            )}
          </section>
        )}
      </div>
    </div>
  )
}
