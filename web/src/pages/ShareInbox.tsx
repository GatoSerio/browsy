import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { FileText, FolderInput, Share2, User as UserIcon } from 'lucide-react'
import { api, type Conflict, type User } from '../api'
import { useEnqueue } from '../lib/activity'
import { formatBytes } from '../lib/format'
import { rasterType, rasterUrl } from '../lib/blobs'
import FolderPicker from '../components/FolderPicker'
import { filesUrl } from './Browser'
import { Button, Input, Spinner } from '../components/ui'
import { rich, tr, trn } from '../lib/i18n'
import { count } from '../lib/counts'

// Files and text shared to Browsy from another app (see public/share-target.js).
const SHARE_CACHE = 'browsy-share'
const DEST_KEY = 'browsy.shareDest'

type Meta = { files: { path: string; name: string; size: number; lastModified: number }[]; title: string; text: string; url: string }
type Item = { file: File; name: string; preview?: string }
type Dest = { disk: string; dir: string }

async function loadShare(): Promise<{ items: Item[]; note: string; title: string } | null> {
  if (!('caches' in window)) return null
  const cache = await caches.open(SHARE_CACHE)
  const res = await cache.match('/share-target/meta')
  if (!res) return null
  const meta = (await res.json()) as Meta
  const items: Item[] = []
  const used = new Set<string>()
  for (const f of meta.files) {
    const r = await cache.match(f.path)
    if (!r) continue
    const blob = await r.blob()
    const name = uniqueName(f.name.replace(/[/\\]/g, '_') || tr('shared file'), used)
    // Whatever sent the share (any app, or any website) chose the files'
    // types and contents: the type comes from the name, and only raster
    // pictures are previewed (see lib/blobs).
    const file = new File([blob], name, { type: rasterType(name) ?? '', lastModified: f.lastModified || Date.now() })
    items.push({ file, name, preview: rasterUrl(blob, name) ?? undefined })
  }
  // A shared link or text: the text, and the link unless the text already
  // has it. Only ever shown and saved as plain text.
  const str = (v: unknown, max: number) => (typeof v === 'string' ? v.slice(0, max) : '')
  const text = str(meta.text, 100_000)
  const url = str(meta.url, 8_000)
  const note = [text, url && !text.includes(url) ? url : ''].filter(Boolean).join('\n')
  return { items, note, title: str(meta.title, 500) }
}

// Some apps name every shared photo the same; uploads of one batch must differ.
function uniqueName(name: string, used: Set<string>) {
  let out = name
  const dot = name.lastIndexOf('.')
  const [base, ext] = dot > 0 ? [name.slice(0, dot), name.slice(dot)] : [name, '']
  for (let n = 2; used.has(out.toLowerCase()); n++) out = `${base} (${n})${ext}`
  used.add(out.toLowerCase())
  return out
}

const clearShare = () => ('caches' in window ? caches.delete(SHARE_CACHE) : Promise.resolve(false))

function noteName(title: string) {
  const d = new Date()
  const stamp = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  const base = title.replace(/[/\\:*?"<>|]+/g, ' ').trim().slice(0, 80) || tr('Shared note')
  return `${base} ${stamp}.txt`
}

function savedDest(): Dest | null {
  try {
    const d = JSON.parse(localStorage.getItem(DEST_KEY) ?? 'null')
    return d && typeof d.disk === 'string' && typeof d.dir === 'string' ? d : null
  } catch {
    return null
  }
}

export default function ShareInbox({ user }: { user: User }) {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const enqueue = useEnqueue()
  const share = useQuery({ queryKey: ['share-inbox'], queryFn: loadShare, staleTime: Infinity, gcTime: 0 })
  const home = user.home ? { disk: user.home.disk, dir: user.home.path } : null
  const [dest, setDest] = useState<Dest | null>(() => savedDest() ?? home)
  const [conflict, setConflict] = useState<Conflict>('rename')
  const [picking, setPicking] = useState(false)
  const [noteFile, setNoteFile] = useState('')
  const [saveNote, setSaveNote] = useState(true)

  // The remembered folder may have gone, or access to it.
  const check = useQuery({ queryKey: ['list', dest?.disk, dest?.dir], queryFn: () => api.list(dest!.disk, dest!.dir), enabled: !!dest, retry: false })
  const destOk = !!check.data?.canWrite && !check.data.readOnly

  const data = share.data
  useEffect(() => {
    if (data) setNoteFile(noteName(data.title))
    return () => data?.items.forEach((i) => i.preview && URL.revokeObjectURL(i.preview))
  }, [data])

  const files = useMemo(() => {
    if (!data) return []
    const out = data.items.map((i) => ({ file: i.file, name: i.name }))
    if (data.note && saveNote && noteFile.trim()) {
      const name = noteFile.trim().replace(/[/\\]/g, '_')
      out.push({ file: new File([data.note + '\n'], name, { type: 'text/plain' }), name })
    }
    return out
  }, [data, saveNote, noteFile])

  const save = async () => {
    if (!dest || !files.length) return
    localStorage.setItem(DEST_KEY, JSON.stringify(dest))
    enqueue(dest.disk, dest.dir, files, conflict)
    await clearShare()
    navigate(filesUrl(dest.disk, dest.dir))
  }
  const discard = async () => {
    await clearShare()
    navigate('/')
  }

  const destLabel = dest ? (home && dest.disk === home.disk && dest.dir === home.dir ? tr('My files') : [dest.disk, dest.dir].filter(Boolean).join('/')) : ''
  const total = files.reduce((n, f) => n + f.file.size, 0)

  return (
    <div className="mx-auto max-w-2xl p-4 md:p-8">
      <h1 className="mb-1 flex items-center gap-2 text-xl font-semibold">
        <Share2 className="h-5 w-5 text-accent" /> {tr('Save to Browsy')}
      </h1>
      {share.isLoading && <Spinner className="mt-6 h-6 w-6" />}
      {!share.isLoading && !data && (
        <div className="mt-4 space-y-3 text-read text-faint">
          {params.get('missed') ? (
            <p className="text-warn">{tr('Browsy wasn’t ready to receive that share. Open the Browsy app once, then share again.')}</p>
          ) : params.get('failed') ? (
            <p className="text-bad">{tr('That share couldn’t be read. Try again, or upload the files from Browsy.')}</p>
          ) : (
            <p>{tr('Nothing waiting to be saved.')}</p>
          )}
          <p>
            {rich('On Android, choose <strong>Browsy</strong> in another app’s Share menu (Photos, Files, WhatsApp…) to save photos, videos, documents or links here. Browsy has to be installed (“Add to Home screen” or “Install app”).', { strong: (x) => <strong>{x}</strong> })}
          </p>
        </div>
      )}
      {data && (
        <>
          <p className="mb-5 text-read text-faint">
            {data.items.length > 0 ? `${count(data.items.length, 'file')}, ${formatBytes(total)}${data.note ? tr(', and a link or text') : ''}` : tr('A link or text')}
          </p>

          {data.items.length > 0 && (
            <ul className="mb-5 grid grid-cols-3 gap-2 sm:grid-cols-4">
              {data.items.map((i) => (
                <li key={i.name} className="overflow-hidden rounded-control border border-lift bg-ground">
                  <div className="flex aspect-square items-center justify-center bg-raised">
                    {i.preview ? <img src={i.preview} alt="" className="h-full w-full object-cover" /> : <FileText className="h-8 w-8 text-faint" />}
                  </div>
                  <p className="truncate px-2 py-1 text-side" title={i.name}>
                    {i.name}
                  </p>
                  <p className="px-2 pb-1 text-tiny text-faint">{formatBytes(i.file.size)}</p>
                </li>
              ))}
            </ul>
          )}

          {data.note && (
            <div className="mb-5 rounded-control border border-lift bg-ground p-3">
              <p className="mb-2 whitespace-pre-wrap break-words text-read text-soft">{data.note}</p>
              <label className="flex items-center gap-2 text-read">
                <input type="checkbox" checked={saveNote} onChange={(e) => setSaveNote(e.target.checked)} /> {tr('Save as a text file')}
              </label>
              {saveNote && <Input className="mt-2" value={noteFile} onChange={(e) => setNoteFile(e.target.value)} aria-label={tr('Text file name')} />}
            </div>
          )}

          <div className="mb-5">
            <p className="mb-2 text-read text-faint">{tr('Save in')}</p>
            <button onClick={() => setPicking(true)} className="flex w-full items-center gap-3 rounded-control bg-lift/50 px-3 py-3 text-left hover:bg-lift">
              {destLabel === tr('My files') ? <UserIcon className="h-5 w-5 text-accent" /> : <FolderInput className="h-5 w-5 text-accent" />}
              <span className="min-w-0 flex-1 truncate">{destLabel || tr('Choose a folder…')}</span>
              <span className="text-read text-accent">{tr('Change')}</span>
            </button>
            {dest && check.isError && <p className="mt-1 text-side text-bad">{tr('That folder can’t be opened any more. Choose another.')}</p>}
            {dest && check.data && !destOk && <p className="mt-1 text-side text-bad">{tr('You can’t add files to that folder. Choose another.')}</p>}
          </div>

          <div className="flex justify-end gap-2">
            <Button onClick={discard}>{tr('Discard')}</Button>
            <Button variant="primary" disabled={!dest || !destOk || files.length === 0} onClick={save}>
              {files.length > 1 ? trn(files.length, 'Save {n} file', 'Save {n} files') : tr('Save')}
            </Button>
          </div>
        </>
      )}
      {picking && (
        <FolderPicker
          op="save"
          count={files.length || 1}
          initialDisk={dest?.disk ?? ''}
          initialPath={dest?.dir ?? ''}
          onClose={() => setPicking(false)}
          onPick={(disk, dir, c) => {
            setDest({ disk, dir })
            setConflict(c)
            setPicking(false)
          }}
        />
      )}
    </div>
  )
}
