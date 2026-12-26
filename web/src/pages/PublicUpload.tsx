import { useEffect, useRef, useState } from 'react'
import { useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleCheck, CircleX, FileUp, Lock, RotateCw, Upload, X } from 'lucide-react'
import { ApiError, sharingApi, type PublicUploadRequest } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import { Button, Field, Input, Spinner, cx, errorText } from '../components/ui'

// What someone with an upload link sees: no login, no files, just a place
// to drop theirs. They may give their name.

const CHUNK = 4 * 1024 * 1024
const NAME_KEY = 'browsy-uploader-name' // remembered on this device

type Item = { key: number; file: File; sent: number; status: 'waiting' | 'uploading' | 'done' | 'failed' | 'cancelled'; error?: string; id?: string }

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

export default function PublicUpload() {
  const { token = '' } = useParams()
  const info = useQuery({ queryKey: ['upload-link', token], queryFn: () => sharingApi.publicUpload(token), retry: false })

  let body: React.ReactNode
  if (info.isLoading) body = <Spinner className="mx-auto mt-16 h-8 w-8" />
  else if (info.isError)
    body = (
      <Message title={info.error instanceof ApiError && info.error.status === 404 ? 'Link not available' : 'Something went wrong'}>{errorText(info.error)}</Message>
    )
  else if (info.data && !info.data.unlocked) body = <Unlock token={token} />
  else if (info.data) body = <Uploader token={token} info={info.data} />

  return (
    <div className="min-h-dvh">
      <header className="flex items-center gap-3 border-b border-slate-800 px-4 py-3 pt-[calc(0.75rem+env(safe-area-inset-top))]">
        <img src="/icon.svg" alt="" className="h-7 w-7" />
        <div className="min-w-0 flex-1">
          <h1 className="truncate font-semibold">{info.data?.title ?? 'Browsy'}</h1>
          {info.data?.owner && (
            <p className="truncate text-xs text-slate-400">
              {info.data.owner} asks you for files
              {info.data.expiresAt && ` · link works until ${formatDate(info.data.expiresAt)}`}
            </p>
          )}
        </div>
      </header>
      <main className="mx-auto max-w-2xl p-4">{body}</main>
    </div>
  )
}

function Message({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="mx-auto mt-16 max-w-sm p-6 text-center">
      <h2 className="mb-2 text-lg font-semibold">{title}</h2>
      <p className="text-sm text-slate-400">{children}</p>
    </div>
  )
}

function Unlock({ token }: { token: string }) {
  const qc = useQueryClient()
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <form
      className="mx-auto mt-12 w-full max-w-sm space-y-4 rounded-2xl border border-slate-800 bg-slate-900 p-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setBusy(true)
        setError('')
        try {
          await sharingApi.unlockUpload(token, password)
          await qc.invalidateQueries({ queryKey: ['upload-link', token] })
        } catch (err) {
          setError(errorText(err))
        } finally {
          setBusy(false)
        }
      }}
    >
      <div className="flex items-center gap-2 text-slate-300">
        <Lock className="h-5 w-5" /> This link is protected with a password.
      </div>
      <Field label="Password">
        <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoFocus required autoComplete="off" />
      </Field>
      {error && <p className="text-sm text-red-400">{error}</p>}
      <Button type="submit" variant="primary" busy={busy} className="w-full">
        Open
      </Button>
    </form>
  )
}

function Uploader({ token, info }: { token: string; info: PublicUploadRequest }) {
  const qc = useQueryClient()
  const [name, setName] = useState(() => {
    try {
      return localStorage.getItem(NAME_KEY) ?? ''
    } catch {
      return ''
    }
  })
  const [items, setItems] = useState<Item[]>([])
  const [dragging, setDragging] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<Item[]>([])
  const nextKey = useRef(1)
  const busy = useRef(false)
  const aborts = useRef(new Map<number, AbortController>())
  const nameRef = useRef(name)
  nameRef.current = name
  const sync = () => setItems(list.current.map((i) => ({ ...i })))

  const uploadOne = async (it: Item) => {
    const ctl = new AbortController()
    aborts.current.set(it.key, ctl)
    it.status = 'uploading'
    sync()
    try {
      // A retry goes on from where the server has it, when it still does.
      let offset = 0
      let done = false
      if (it.id) {
        const st = await sharingApi.publicUploadStatus(token, it.id).catch(() => null)
        if (st) offset = st.offset
        else it.id = undefined
      }
      if (!it.id) {
        const created = await sharingApi.startPublicUpload(token, { name: it.file.name, size: it.file.size, from: nameRef.current.trim() })
        it.id = created.id
        offset = created.offset ?? 0
        done = !!created.done
      }
      let failures = 0
      // Until the server says the file is whole (a last empty chunk asks
      // it to finish one whose bytes have all arrived).
      while (!done) {
        if (ctl.signal.aborted) throw new DOMException('cancelled', 'AbortError')
        try {
          const res = await fetch(sharingApi.publicChunkUrl(token, it.id!), {
            method: 'PATCH',
            body: it.file.slice(offset, offset + CHUNK),
            credentials: 'same-origin',
            signal: ctl.signal,
            headers: { 'X-Browsy': '1', 'Upload-Offset': String(offset), 'Content-Type': 'application/octet-stream' },
          })
          const data = await res.json().catch(() => ({}))
          if (typeof data.offset === 'number') {
            if (data.offset > offset) failures = 0 // it is moving: only stalls count
            offset = data.offset
          }
          if (res.status === 409 || res.status === 400) failures++
          else if (!res.ok) throw new ApiError(res.status, data)
          else {
            failures = 0
            if (data.done) done = true
          }
        } catch (e) {
          if (ctl.signal.aborted || (e instanceof ApiError && e.status !== 503)) throw e
          failures++
          await sleep(Math.min(30000, 1000 * 2 ** failures))
          const st = await sharingApi.publicUploadStatus(token, it.id!).catch(() => null)
          if (st) offset = st.offset
        }
        if (failures > 8) throw new Error('the upload keeps failing')
        it.sent = offset
        sync()
      }
      it.sent = it.file.size
      it.status = 'done'
      it.id = undefined
    } catch (e) {
      if (ctl.signal.aborted) {
        it.status = 'cancelled'
        drop(it)
      } else {
        it.status = 'failed'
        it.error = errorText(e)
        // Refused for good (too big, no space, link gone): nothing to go on
        // with, and an unfinished upload left open would hold a place.
        if (e instanceof ApiError && e.status !== 503) drop(it)
      }
    } finally {
      aborts.current.delete(it.key)
      sync()
    }
  }

  // Ends an unfinished upload on the server, so it doesn't hold a place.
  const drop = (it: Item) => {
    if (it.id) sharingApi.cancelPublicUpload(token, it.id).catch(() => {})
    it.id = undefined
  }

  const retry = (key: number) => {
    const it = list.current.find((x) => x.key === key)
    if (!it || it.status !== 'failed') return
    Object.assign(it, { status: 'waiting', error: undefined })
    sync()
    pump()
  }

  const dismiss = (key: number) => {
    const it = list.current.find((x) => x.key === key)
    if (!it) return
    drop(it)
    list.current = list.current.filter((x) => x !== it)
    sync()
  }

  // One at a time, in the order chosen.
  const pump = async () => {
    if (busy.current) return
    busy.current = true
    for (;;) {
      const next = list.current.find((i) => i.status === 'waiting')
      if (!next) break
      await uploadOne(next)
    }
    busy.current = false
    qc.invalidateQueries({ queryKey: ['upload-link', token] }) // room left
  }

  const add = (files: File[]) => {
    if (!files.length) return
    try {
      localStorage.setItem(NAME_KEY, nameRef.current.trim())
    } catch {
      /* private mode */
    }
    for (const file of files) {
      // The same file again after it failed: go on with that upload.
      const failed = list.current.find(
        (i) => i.status === 'failed' && i.file.name === file.name && i.file.size === file.size && i.file.lastModified === file.lastModified,
      )
      if (failed) {
        Object.assign(failed, { file, status: 'waiting', error: undefined })
        continue
      }
      const it: Item = { key: nextKey.current++, file, sent: 0, status: 'waiting' }
      if (info.maxFile && file.size > info.maxFile) Object.assign(it, { status: 'failed', error: `files can be at most ${formatBytes(info.maxFile)} here` })
      list.current.push(it)
    }
    sync()
    pump()
  }

  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (list.current.some((i) => i.status === 'uploading' || i.status === 'waiting')) e.preventDefault()
    }
    // Leaving the page ends what can't be finished from here any more.
    const leave = () => {
      for (const i of list.current) {
        if (i.id && i.status !== 'done')
          fetch(sharingApi.publicChunkUrl(token, i.id), { method: 'DELETE', keepalive: true, credentials: 'same-origin', headers: { 'X-Browsy': '1' } }).catch(
            () => {},
          )
      }
    }
    window.addEventListener('beforeunload', warn)
    window.addEventListener('pagehide', leave)
    return () => {
      window.removeEventListener('beforeunload', warn)
      window.removeEventListener('pagehide', leave)
    }
  }, [token])

  const sending = items.some((i) => i.status === 'uploading' || i.status === 'waiting')
  const done = items.filter((i) => i.status === 'done')
  const limits = [
    info.maxFile ? `files up to ${formatBytes(info.maxFile)}` : '',
    info.left !== undefined ? `${formatBytes(info.left)} left for this link` : '',
  ].filter(Boolean)

  return (
    <div className="space-y-4">
      <Field label="Your name (optional)">
        <Input
          value={name}
          onChange={(e) => setName(e.target.value)}
          maxLength={40}
          autoComplete="name"
          placeholder="So they know who sent the files"
          disabled={sending}
        />
      </Field>
      <p className="-mt-2 text-xs text-slate-500">
        {name.trim()
          ? info.nameMode === 'prefix'
            ? `Your files are named like “${name.trim()} - photo.jpg”.`
            : `Your files go into a new folder with your name, “${name.trim()}” (with a number if that name is taken).`
          : 'Without a name, your files are added as they are.'}
      </p>

      <div
        onDragOver={(e) => {
          if (e.dataTransfer.types.includes('Files')) {
            e.preventDefault()
            setDragging(true)
          }
        }}
        onDragLeave={(e) => e.currentTarget === e.target && setDragging(false)}
        onDrop={(e) => {
          e.preventDefault()
          setDragging(false)
          add([...e.dataTransfer.files].filter((f) => f.size > 0 || f.type !== ''))
        }}
        className={cx(
          'flex flex-col items-center justify-center gap-3 rounded-2xl border-2 border-dashed px-4 py-10 text-center transition-colors',
          dragging ? 'border-sky-400 bg-sky-500/10' : 'border-slate-700 bg-slate-900/50',
        )}
      >
        <FileUp className="h-10 w-10 text-sky-400" />
        <p className="text-sm text-slate-300">
          <span className="max-sm:hidden">Drop files here, or </span>
          <span className="sm:hidden">Choose the files to send.</span>
        </p>
        <Button variant="primary" onClick={() => input.current?.click()}>
          <Upload className="h-4 w-4" /> Choose files
        </Button>
        {limits.length > 0 && <p className="text-xs text-slate-500">{limits.join(' · ')}</p>}
        <p className="text-xs text-slate-500">You can’t see what others sent, and nothing you send replaces anything.</p>
        <input ref={input} type="file" multiple hidden onChange={(e) => (add([...(e.target.files ?? [])]), (e.target.value = ''))} />
      </div>

      {items.length > 0 && (
        <section aria-label="Your files">
          <p className="mb-2 text-sm text-slate-300">
            {sending ? 'Sending… keep this page open.' : done.length ? `Sent ${done.length} file${done.length === 1 ? '' : 's'}. Thank you!` : 'Nothing sent.'}
          </p>
          <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900">
            {items.map((i) => (
              <li key={i.key} className="flex items-center gap-3 px-3 py-2">
                {i.status === 'done' ? (
                  <CircleCheck className="h-5 w-5 shrink-0 text-emerald-400" aria-label="Sent" />
                ) : i.status === 'failed' || i.status === 'cancelled' ? (
                  <CircleX className="h-5 w-5 shrink-0 text-red-400" aria-label="Not sent" />
                ) : (
                  <Spinner className={cx('h-5 w-5 shrink-0', i.status === 'waiting' && 'opacity-40')} />
                )}
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm">{i.file.name}</p>
                  {i.status === 'uploading' || i.status === 'waiting' ? (
                    <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-slate-800" role="progressbar" aria-valuenow={Math.round((100 * i.sent) / Math.max(1, i.file.size))}>
                      <div className="h-full bg-sky-500 transition-[width]" style={{ width: `${(100 * i.sent) / Math.max(1, i.file.size)}%` }} />
                    </div>
                  ) : (
                    <p className={cx('text-xs', i.status === 'done' ? 'text-slate-500' : 'text-red-300')}>
                      {i.status === 'done' ? formatBytes(i.file.size) : i.status === 'cancelled' ? 'Cancelled' : i.error}
                    </p>
                  )}
                </div>
                {i.status === 'failed' && (
                  <>
                    {!(info.maxFile && i.file.size > info.maxFile) && (
                      <button aria-label={`Try ${i.file.name} again`} className="rounded-lg p-2 text-slate-400 hover:bg-slate-800" onClick={() => retry(i.key)}>
                        <RotateCw className="h-4 w-4" />
                      </button>
                    )}
                    <button aria-label={`Remove ${i.file.name}`} className="rounded-lg p-2 text-slate-400 hover:bg-slate-800" onClick={() => dismiss(i.key)}>
                      <X className="h-4 w-4" />
                    </button>
                  </>
                )}
                {(i.status === 'uploading' || i.status === 'waiting') && (
                  <button
                    aria-label={`Cancel ${i.file.name}`}
                    className="rounded-lg p-2 text-slate-400 hover:bg-slate-800"
                    onClick={() => {
                      const it = list.current.find((x) => x.key === i.key)
                      if (!it) return
                      if (it.status === 'waiting') {
                        it.status = 'cancelled'
                        sync()
                      } else aborts.current.get(i.key)?.abort()
                    }}
                  >
                    <X className="h-4 w-4" />
                  </button>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}
