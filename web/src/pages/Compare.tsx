import { useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeftRight, CircleCheck, Folder, File as FileIcon, ShieldCheck } from 'lucide-react'
import { api, rawUrl, thumbUrl, type CompareItem, type Side } from '../api'
import { useActivity } from '../lib/activity'
import { diffLines } from '../lib/diff'
import TextDiffView from '../components/TextDiffView'
import { browserImage, formatBytes, formatDate, kindOf, parentOf } from '../lib/format'
import PageHeader from '../components/PageHeader'
import PathPicker from '../components/PathPicker'
import { Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { usePinchedPicture } from '../components/Zoom'
import { filesUrl } from './Browser'
import { compareUrl, fmtSide } from '../lib/urls'
import Choice from '../components/Choice'
import { count } from '../lib/counts'
import { locale, tr, trServer, trn } from '../lib/i18n'

// Sides travel in the URL as "disk:path" (see compareUrl).
const parseSide = (v: string | null): Side | null => {
  if (!v) return null
  const i = v.indexOf(':')
  return i < 0 ? { disk: v, path: '' } : { disk: v.slice(0, i), path: v.slice(i + 1) }
}
const label = (s: Side) => (s.path ? `${s.disk}/${s.path}` : s.disk)
const join = (...p: string[]) => p.filter(Boolean).join('/')

export default function Compare() {
  const [params, setParams] = useSearchParams()
  const type = params.get('type') === 'file' ? 'file' : 'dir'
  const a = parseSide(params.get('a'))
  const b = parseSide(params.get('b'))
  const [picking, setPicking] = useState<'a' | 'b' | null>(null)
  const set = (k: string, v: string | null) => {
    const next = new URLSearchParams(params)
    if (v === null) next.delete(k)
    else next.set(k, v)
    setParams(next, { replace: true })
  }

  return (
    <div>
      <PageHeader title={tr('Compare')} />
      <div className="mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6">
        <Choice tabs label={tr('What to compare')} value={type} onChange={(t) => setParams({ type: t }, { replace: true })} options={[['dir', tr('Two folders')], ['file', tr('Two files')]]} />
        <div className="grid items-center gap-2 sm:grid-cols-[1fr_auto_1fr]">
          <Slot name="A" side={a} type={type} onPick={() => setPicking('a')} />
          <button
            className="justify-self-center rounded-full p-2 text-faint hover:bg-lift disabled:opacity-30"
            aria-label={tr('Swap sides')}
            title={tr('Swap sides')}
            disabled={!a || !b}
            onClick={() => a && b && setParams({ type, a: fmtSide(b), b: fmtSide(a) }, { replace: true })}
          >
            <ArrowLeftRight className="h-5 w-5" />
          </button>
          <Slot name="B" side={b} type={type} onPick={() => setPicking('b')} />
        </div>
        {a && b && (type === 'dir' ? <DirCompare a={a} b={b} /> : <FileCompare a={a} b={b} />)}
      </div>
      {picking && (
        <PathPicker
          title={type === 'dir' ? tr('Choose folder {letter}', { letter: picking.toUpperCase() }) : tr('Choose file {letter}', { letter: picking.toUpperCase() })}
          mode={type === 'dir' ? 'folder' : 'file'}
          initial={(picking === 'a' ? a : b) ?? (picking === 'b' && a ? { disk: a.disk, path: parentOf(a.path) } : undefined)}
          onClose={() => setPicking(null)}
          onPick={(s) => {
            setPicking(null)
            set(picking, fmtSide(s))
          }}
        />
      )}
    </div>
  )
}

function Slot({ name, side, type, onPick }: { name: string; side: Side | null; type: 'dir' | 'file'; onPick: () => void }) {
  const Icon = type === 'dir' ? Folder : FileIcon
  return (
    <button onClick={onPick} className="flex min-w-0 items-center gap-3 rounded-card bg-raised p-3 text-left hover:bg-lift">
      <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-lift text-read font-semibold">{name}</span>
      <Icon className="h-5 w-5 shrink-0 text-faint" />
      <span className={cx('min-w-0 flex-1 truncate', !side && 'text-faint')} title={side ? label(side) : undefined}>
        {side ? label(side) : type === 'dir' ? tr('Choose a folder…') : tr('Choose a file…')}
      </span>
    </button>
  )
}

// ---- folders ----

function DirCompare({ a, b }: { a: Side; b: Side }) {
  const q = useQuery({ queryKey: ['compare', 'dir', a, b], queryFn: () => api.compareDir(a, b), placeholderData: (p) => p })
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const canWrite = (d: string) => disks.data?.some((x) => x.name === d && x.access === 'write' && x.mounted) ?? false
  const { jobs } = useActivity()
  const [verifyJob, setVerifyJob] = useState<string | null>(null)
  const vj = jobs.find((j) => j.id === verifyJob)
  const verifying = !!vj && (vj.status === 'running' || vj.status === 'queued')
  const toast = useToast()
  const dialogs = useDialogs()

  const verify = async () => {
    try {
      const j = await api.compareVerify(a, b)
      setVerifyJob(j.id)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  // Copies items (paths relative to the compared folders) from one side to
  // the other, one transfer per parent folder.
  const copy = async (items: CompareItem[], from: Side, to: Side, update: boolean) => {
    const ok = await dialogs.confirm({
      title: update ? trn(items.length, 'Replace {n} file in {to}?', 'Replace {n} files in {to}?', { to: label(to) }) : trn(items.length, 'Copy {n} item to {to}?', 'Copy {n} items to {to}?', { to: label(to) }),
      message: update
        ? tr('The newer version is copied over the older one. The older one goes to the trash, so you can still restore it.')
        : tr('Items are copied with their folders. Nothing on the other side is changed.'),
      confirm: update ? tr('Replace') : tr('Copy'),
    })
    if (!ok) return
    const byParent = new Map<string, string[]>()
    for (const it of items) {
      const p = parentOf(it.path)
      byParent.set(p, [...(byParent.get(p) ?? []), it.path.slice(p ? p.length + 1 : 0)])
    }
    try {
      for (const [p, names] of byParent) {
        await api.transfer({ op: 'copy', disk: from.disk, dir: join(from.path, p), names, destDisk: to.disk, destDir: join(to.path, p), conflict: update ? 'overwrite' : 'skip' })
      }
      toast(trn(items.length, 'Started copying {n} item; see Activity', 'Started copying {n} items; see Activity'))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  if (q.isLoading) return <Spinner />
  if (q.isError) return <p className="text-bad">{errorText(q.error)}</p>
  const r = q.data!
  const newerA = r.changed.filter((c) => c.newer === 'a' && !c.isDir && c.reason !== 'file on one side, folder on the other')
  const newerB = r.changed.filter((c) => c.newer === 'b' && !c.isDir && c.reason !== 'file on one side, folder on the other')
  const identical = r.onlyA.length === 0 && r.onlyB.length === 0 && r.changed.length === 0
  const unchecked = r.unverified + r.changed.filter((c) => c.reason === 'same size, different date').length

  return (
    <div className={cx('space-y-4', q.isPlaceholderData && 'opacity-60')}>
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-card border border-lift bg-lift sm:grid-cols-4">
        <Stat label={tr('Only in A')} value={r.onlyA.length} />
        <Stat label={tr('Only in B')} value={r.onlyB.length} />
        <Stat label={tr('Different')} value={r.changed.length} />
        <Stat label={tr('Same')} value={r.same} sub={`${formatBytes(r.sameBytes)}${r.verified ? tr(' · {n} checked', { n: r.verified }) : ''}`} />
      </div>
      {identical && (
        <p className="flex items-center gap-2 text-read text-soft">
          <CircleCheck className="h-5 w-5" style={{ color: '#0aac23' }} /> {tr('Both folders hold the same files')}{r.unverified > 0 && tr(' (by size and date)')}.
        </p>
      )}
      {r.truncated && <p className="text-read text-warn">{tr('Very many differences: only the first 5,000 of each kind are listed.')}</p>}
      {unchecked > 0 && (
        <section className="flex flex-wrap items-center gap-3 rounded-card bg-raised p-3 text-read">
          <ShieldCheck className="h-5 w-5 shrink-0 text-faint" />
          <p className="min-w-0 flex-1 text-soft">
            {tr('{unchecked} files match by size only. Check their contents to be sure they are identical.', { unchecked: unchecked.toLocaleString(locale) })}
            {verifying && vj && vj.bytesTotal > 0 && (
              <span className="block text-side text-faint">
                {tr('Reading… {size} of {size2}', { size: formatBytes(vj.bytesDone), size2: formatBytes(vj.bytesTotal) })}
              </span>
            )}
          </p>
          <Button onClick={verify} busy={verifying}>
            {tr('Check contents')}
          </Button>
        </section>
      )}

      <ItemList
        title={tr('Only in A · {x}', { x: label(a) })}
        items={r.onlyA}
        action={r.onlyA.length > 0 && canWrite(b.disk) ? <Button onClick={() => copy(r.onlyA, a, b, false)}>{tr('Copy all to B')}</Button> : null}
        side={a}
      />
      <ItemList
        title={tr('Only in B · {x}', { x: label(b) })}
        items={r.onlyB}
        action={r.onlyB.length > 0 && canWrite(a.disk) ? <Button onClick={() => copy(r.onlyB, b, a, false)}>{tr('Copy all to A')}</Button> : null}
        side={b}
      />
      {r.changed.length > 0 && (
        <section className="rounded-card bg-raised">
          <div className="flex flex-wrap items-center gap-2 border-b border-lift p-3">
            <h2 className="flex-1 text-read font-semibold">{tr('Different in A and B')}</h2>
            {newerA.length > 0 && canWrite(b.disk) && <Button onClick={() => copy(newerA, a, b, true)}>{tr('Update B ({n} newer in A)', { n: newerA.length })}</Button>}
            {newerB.length > 0 && canWrite(a.disk) && <Button onClick={() => copy(newerB, b, a, true)}>{tr('Update A ({n} newer in B)', { n: newerB.length })}</Button>}
          </div>
          <ul className="max-h-[32rem] divide-y divide-lift overflow-y-auto">
            {r.changed.map((c) => (
              <li key={c.path} className="flex items-center gap-3 px-3 py-2 text-read">
                <div className="min-w-0 flex-1">
                  <p className="truncate" title={c.path}>
                    {c.path}
                  </p>
                  <p className="text-side text-faint">
                    {trServer(c.reason)}
                    {c.newer && tr(' · newer in {newer}', { newer: c.newer.toUpperCase() })}
                  </p>
                </div>
                <div className="shrink-0 text-right text-side text-faint tabular-nums max-sm:hidden">
                  <p>A: {formatBytes(c.size)} · {formatDate(new Date(c.mtime * 1000).toISOString())}</p>
                  <p>B: {formatBytes(c.sizeB ?? 0)} · {formatDate(new Date((c.mtimeB ?? 0) * 1000).toISOString())}</p>
                </div>
                {!c.isDir && (
                  <Link to={compareUrl('file', { disk: a.disk, path: join(a.path, c.path) }, { disk: b.disk, path: join(b.path, c.path) })} className="shrink-0 rounded-control px-2 py-1 text-accent hover:bg-lift">
                    {tr('Compare')}
                  </Link>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}

function Stat({ label, value, sub }: { label: string; value: number; sub?: string }) {
  return (
    <div className="bg-raised p-3">
      <p className="text-side text-faint">{label}</p>
      <p className="text-xl font-semibold tabular-nums">{value.toLocaleString(locale)}</p>
      {sub && <p className="truncate text-side text-faint">{sub}</p>}
    </div>
  )
}

function ItemList({ title, items, action, side }: { title: string; items: CompareItem[]; action: React.ReactNode; side: Side }) {
  if (items.length === 0) return null
  const total = items.reduce((n, i) => n + i.size, 0)
  return (
    <section className="rounded-card bg-raised">
      <div className="flex flex-wrap items-center gap-2 border-b border-lift p-3">
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-read font-semibold">{title}</h2>
          <p className="text-side text-faint">
            {tr('{n} items · {size}', { n: items.length.toLocaleString(locale), size: formatBytes(total) })}
          </p>
        </div>
        {action}
      </div>
      <ul className="max-h-80 divide-y divide-lift overflow-y-auto">
        {items.map((it) => (
          <li key={it.path} className="flex items-center gap-3 px-3 py-2 text-read">
            {it.isDir ? <Folder className="h-4 w-4 shrink-0 text-accent" /> : <FileIcon className="h-4 w-4 shrink-0 text-faint" />}
            <Link to={it.isDir ? filesUrl(side.disk, join(side.path, it.path)) : `${filesUrl(side.disk, join(side.path, parentOf(it.path)))}?view=${encodeURIComponent(it.path.split('/').pop()!)}`} className="min-w-0 flex-1 truncate hover:underline" title={it.path}>
              {it.path}
            </Link>
            <span className="shrink-0 text-side text-faint tabular-nums">
              {formatBytes(it.size)}
              {it.isDir && ` · ${count(it.files, 'file')}`}
            </span>
          </li>
        ))}
      </ul>
    </section>
  )
}

// ---- files ----

const TEXT_LIMIT = 2 * 1024 * 1024

function FileCompare({ a, b }: { a: Side; b: Side }) {
  const q = useQuery({ queryKey: ['compare', 'file', a, b], queryFn: () => api.compareFile(a, b) })
  const nameA = a.path.split('/').pop() ?? ''
  const nameB = b.path.split('/').pop() ?? ''
  if (q.isLoading) return <Spinner />
  if (q.isError) return <p className="text-bad">{errorText(q.error)}</p>
  const r = q.data!
  const images = kindOf(nameA) === 'image' && kindOf(nameB) === 'image'
  const text = r.a.isText && r.b.isText && r.a.size <= TEXT_LIMIT && r.b.size <= TEXT_LIMIT
  return (
    <div className="space-y-4">
      <div className="grid gap-px overflow-hidden rounded-card border border-lift bg-lift sm:grid-cols-2">
        {([['A', r.a], ['B', r.b]] as const).map(([n, info]) => (
          <div key={n} className="bg-raised p-3 text-read">
            <p className="text-side text-faint">{n}</p>
            <p className="tabular-nums">
              {tr('{size} ({size2} bytes)', { size: formatBytes(info.size), size2: info.size.toLocaleString(locale) })}
            </p>
            <p className="text-side text-faint">{tr('Modified {date}', { date: formatDate(new Date(info.mtime * 1000).toISOString()) })}</p>
          </div>
        ))}
      </div>
      {r.same ? (
        <p className="flex items-center gap-2 rounded-card bg-raised p-4 text-read">
          <CircleCheck className="h-5 w-5 shrink-0" style={{ color: '#0aac23' }} />
          {tr('The two files are identical, byte for byte.')}
        </p>
      ) : (
        <p className="rounded-card bg-raised p-4 text-read">
          {tr('The files differ{x}.', { x: r.firstDiff >= 0 && r.firstDiff === Math.min(r.a.size, r.b.size) ? tr(': one is {x} with extra data at the end', { x: r.a.size < r.b.size ? 'A' : 'B' }) : r.firstDiff >= 0 ? tr(', starting at byte {firstDiff}', { firstDiff: r.firstDiff.toLocaleString(locale) }) : '' })}
        </p>
      )}
      {!r.same && images && <ImageCompare a={a} b={b} nameA={nameA} nameB={nameB} />}
      {!r.same && text && <TextDiff a={a} b={b} />}
      {!r.same && !text && r.a.isText && r.b.isText && <p className="text-read text-faint">{tr('The files are too large to show the differences line by line.')}</p>}
    </div>
  )
}

function TextDiff({ a, b }: { a: Side; b: Side }) {
  const q = useQuery({
    queryKey: ['compare', 'text', a, b],
    queryFn: async () => {
      const get = async (s: Side) => {
        const res = await fetch(rawUrl(s.disk, s.path))
        if (!res.ok) throw new Error(tr('Could not read {path}', { path: s.path }))
        return res.text()
      }
      const [ta, tb] = await Promise.all([get(a), get(b)])
      const split = (t: string) => t.replace(/\r\n/g, '\n').split('\n')
      return diffLines(split(ta), split(tb))
    },
    staleTime: Infinity,
  })
  if (q.isLoading) return <Spinner />
  if (q.isError) return <p className="text-bad">{errorText(q.error)}</p>
  if (!q.data) return <p className="text-read text-faint">{tr('The files differ in too many lines to show side by side.')}</p>
  const added = q.data.filter((l) => l.op === '+').length
  const removed = q.data.filter((l) => l.op === '-').length
  if (added + removed === 0) return <p className="text-read text-faint">{tr('The text is the same; only line endings or encoding differ.')}</p>
  return <TextDiffView lines={q.data} />
}

function ImageCompare({ a, b, nameA, nameB }: { a: Side; b: Side; nameA: string; nameB: string }) {
  const [mode, setMode] = useState<'side' | 'slider'>('side')
  const [pos, setPos] = useState(50)
  const box = useRef<HTMLElement>(null)
  const picture = usePinchedPicture(box)
  const src = (s: Side, name: string) => (browserImage(name) ? rawUrl(s.disk, s.path) : thumbUrl(s.disk, s.path, 1600))
  return (
    <section ref={box} className="space-y-2">
      {picture}
      <Choice tabs label={tr('How to show them')} value={mode} onChange={setMode} options={[['side', tr('Side by side')], ['slider', tr('Slider')]]} />
      {mode === 'side' ? (
        <div className="grid gap-2 sm:grid-cols-2">
          {([['A', a, nameA], ['B', b, nameB]] as const).map(([n, s, name]) => (
            <figure key={n} className="m-0 rounded-card border border-lift bg-ground p-2">
              <img src={src(s, name)} alt={`${n}: ${name}`} className="mx-auto max-h-[60vh] object-contain" />
              <figcaption className="mt-1 text-center text-side text-faint">{n}</figcaption>
            </figure>
          ))}
        </div>
      ) : (
        <div className="relative overflow-hidden rounded-card border border-lift bg-ground">
          <img src={src(b, nameB)} alt={`B: ${nameB}`} className="block max-h-[70vh] w-full object-contain" />
          <img src={src(a, nameA)} alt={`A: ${nameA}`} className="absolute inset-0 block h-full w-full object-contain" style={{ clipPath: `inset(0 ${100 - pos}% 0 0)` }} />
          <div className="pointer-events-none absolute inset-y-0 w-0.5 bg-white/80" style={{ left: `${pos}%` }} />
          <span className="absolute top-2 left-2 rounded-mark bg-black/60 px-2 text-side">A</span>
          <span className="absolute top-2 right-2 rounded-mark bg-black/60 px-2 text-side">B</span>
          <input type="range" min={0} max={100} value={pos} onChange={(e) => setPos(Number(e.target.value))} aria-label={tr('Slider position')} className="absolute inset-x-4 bottom-3 accent-accent" />
        </div>
      )}
    </section>
  )
}
