import { useTitle } from '../lib/useTitle'
import { lazy, Suspense, useMemo, useState } from 'react'
import { useParams, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, Download, FolderArchive, Lock, Pencil } from 'lucide-react'
import { api, ApiError, shareSource, shareZipUrl, type Entry } from '../api'
import { formatBytes, formatDate, formatShortDate, hasThumb, joinPath, kindOf } from '../lib/format'
import FileIcon from '../components/FileIcon'
import Preview from '../components/Preview'
import { Button, Field, Input, Modal, Spinner, errorText } from '../components/ui'
import { MODULES } from '../modules'
import { tr } from '../lib/i18n'

const TextEditor = lazy(() => import('../components/TextEditor'))

// What someone with a share link sees: no login, read-only. An edit link to
// a text file also lets them edit it, live, under a name they give.
export default function PublicShare() {
  const { token = '' } = useParams()
  const info = useQuery({ queryKey: ['share', token], queryFn: () => api.publicShare(token), retry: false })

  useTitle(info.data?.unlocked ? info.data.name : undefined)
  let body: React.ReactNode
  if (info.isLoading) body = <Spinner className="m-12 h-8 w-8" />
  else if (info.isError)
    body = (
      <Message title={info.error instanceof ApiError && info.error.status === 404 ? tr('Link not available') : tr('Something went wrong')}>
        {errorText(info.error)}
      </Message>
    )
  else if (info.data && !info.data.unlocked) body = <Unlock token={token} />
  else if (info.data?.module) {
    const Page = MODULES.find((m) => m.id === info.data.module)?.Link
    body = Page && (
      <Suspense fallback={<Spinner className="m-12 h-8 w-8" />}>
        <Page token={token} />
      </Suspense>
    )
  } else if (info.data?.isDir) body = <SharedFolder token={token} name={info.data.name} />
  else if (info.data) body = <SharedFile token={token} info={info.data} />

  return (
    <div className="min-h-dvh">
      <header className="flex items-center gap-3 border-b border-lift px-4 py-3 pt-[calc(0.75rem+env(safe-area-inset-top))]">
        <img src="/icon.svg" alt="" className="h-7 w-7" />
        <div className="min-w-0 flex-1">
          <h1 className="truncate font-semibold">{info.data?.unlocked ? info.data.name : 'Browsy'}</h1>
          {info.data?.owner && (
            <p className="truncate text-side text-faint">
              {tr('Shared by {owner}', { owner: info.data.owner })}
              {info.data.expiresAt && tr(' · link works until {date}', { date: formatDate(info.data.expiresAt) })}
            </p>
          )}
        </div>
      </header>
      <main className="mx-auto max-w-4xl xl:max-w-none xl:px-2">{body}</main>
    </div>
  )
}

function Message({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="mx-auto mt-16 max-w-sm p-6 text-center">
      <h2 className="mb-2 text-lg font-semibold">{title}</h2>
      <p className="text-read text-faint">{children}</p>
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
      className="mx-auto mt-16 w-full max-w-sm space-y-4 rounded-window bg-raised p-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setBusy(true)
        setError('')
        try {
          await api.unlockShare(token, password)
          await qc.invalidateQueries({ queryKey: ['share', token] })
        } catch (err) {
          setError(errorText(err))
        } finally {
          setBusy(false)
        }
      }}
    >
      <div className="flex items-center gap-2 text-soft">
        <Lock className="h-5 w-5" /> {tr('This link is protected with a password.')}
      </div>
      <Field label={tr('Password')}>
        <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoFocus required autoComplete="off" />
      </Field>
      {error && <p className="text-read text-bad">{error}</p>}
      <Button type="submit" variant="primary" busy={busy} className="w-full">
        {tr('Open')}
      </Button>
    </form>
  )
}

function download(url: string) {
  const a = document.createElement('a')
  a.href = url
  a.download = ''
  document.body.appendChild(a)
  a.click()
  a.remove()
}

const GUEST_NAME = 'browsy-guest-name' // remembered on this device for the next edit link

function SharedFile({ token, info }: { token: string; info: { name: string; size?: number; mtime?: string; canEdit?: boolean } }) {
  const source = shareSource(token, false)
  const [viewing, setViewing] = useState(false)
  const [asking, setAsking] = useState(false) // for the guest's name
  const [guest, setGuest] = useState(() => localStorage.getItem(GUEST_NAME) ?? '')
  const [editing, setEditing] = useState(false)
  const link = useMemo(() => ({ token, guest }), [token, guest])
  const entry: Entry = { name: info.name, isDir: false, size: info.size ?? 0, mtime: info.mtime ?? new Date().toISOString() }
  const kind = kindOf(info.name)
  return (
    <div className="mx-auto mt-10 flex max-w-md flex-col items-center gap-4 p-6 text-center">
      {hasThumb(kind, info.name) ? (
        <button onClick={() => setViewing(true)} className="overflow-hidden rounded-card" aria-label={tr('Preview {name}', { name: info.name })}>
          <img src={source.thumb('', 1600)} alt="" className="max-h-80 rounded-card object-contain" onError={(e) => (e.currentTarget.style.display = 'none')} />
        </button>
      ) : (
        <FileIcon kind={kind} className="h-20 w-20" />
      )}
      <div>
        <p className="font-medium break-all">{info.name}</p>
        <p className="text-read text-faint">
          {formatBytes(entry.size)}
          {info.mtime && ` · ${formatShortDate(info.mtime)}`}
        </p>
      </div>
      <div className="flex flex-wrap justify-center gap-2">
        {info.canEdit && (
          <Button variant="primary" onClick={() => setAsking(true)}>
            <Pencil className="h-4 w-4" /> {tr('Edit')}
          </Button>
        )}
        <Button onClick={() => setViewing(true)}>{tr('Preview')}</Button>
        <Button variant={info.canEdit ? 'default' : 'primary'} onClick={() => download(source.raw('', true))}>
          <Download className="h-4 w-4" /> {tr('Download')}
        </Button>
      </div>
      {info.canEdit && <p className="text-side text-faint">{tr('Anyone with this link can edit this file. Others editing it see your changes as you type.')}</p>}
      {asking && (
        <Modal title={tr('Your name')} onClose={() => setAsking(false)}>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              localStorage.setItem(GUEST_NAME, guest.trim())
              setAsking(false)
              setEditing(true)
            }}
          >
            <p className="text-read text-soft">{tr('Others in the file see it next to your cursor.')}</p>
            <Field label={tr('Name')}>
              <Input value={guest} onChange={(e) => setGuest(e.target.value)} maxLength={40} autoFocus required placeholder={tr('e.g. Maria')} autoComplete="name" />
            </Field>
            <div className="flex justify-end">
              <Button type="submit" variant="primary">
                {tr('Start editing')}
              </Button>
            </div>
          </form>
        </Modal>
      )}
      {editing && (
        <Suspense fallback={<Spinner className="h-6 w-6" />}>
          <TextEditor disk="" dir="" name={info.name} link={link} onClose={() => setEditing(false)} />
        </Suspense>
      )}
      {viewing && (
        <Preview
          source={source}
          location={info.name}
          dir=""
          files={[entry]}
          name={info.name}
          onNavigate={() => {}}
          onClose={() => setViewing(false)}
          onDownload={() => download(source.raw('', true))}
        />
      )}
    </div>
  )
}

function SharedFolder({ token, name }: { token: string; name: string }) {
  const [params, setParams] = useSearchParams()
  const path = params.get('path') ?? ''
  const viewing = params.get('view')
  const source = shareSource(token, true)
  const list = useQuery({ queryKey: ['share-list', token, path], queryFn: () => api.shareList(token, path) })
  const entries = [...(list.data?.entries ?? [])].sort((a, b) => (a.isDir === b.isDir ? a.name.localeCompare(b.name, undefined, { numeric: true }) : a.isDir ? -1 : 1))
  const files = entries.filter((e) => !e.isDir)
  const go = (p: string) => setParams(p ? { path: p } : {})
  const crumbs = path.split('/').filter(Boolean)

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2 border-b border-raised px-3 py-2">
        <nav aria-label={tr('Folder')} className="flex min-w-0 flex-1 flex-wrap items-center text-read">
          <button onClick={() => go('')} className="rounded-mark px-2 py-1 hover:bg-lift">
            {name}
          </button>
          {crumbs.map((c, i) => (
            <span key={i} className="flex items-center">
              <ChevronRight className="h-4 w-4 text-faint" />
              <button onClick={() => go(crumbs.slice(0, i + 1).join('/'))} className="rounded-mark px-2 py-1 hover:bg-lift">
                {c}
              </button>
            </span>
          ))}
        </nav>
        <Button onClick={() => download(shareZipUrl(token, path))}>
          <FolderArchive className="h-4 w-4" /> {tr('Download all')}
        </Button>
      </div>
      {list.isLoading ? (
        <Spinner className="m-8" />
      ) : list.isError ? (
        <p className="p-6 text-bad">{errorText(list.error)}</p>
      ) : entries.length === 0 ? (
        <p className="p-6 text-center text-faint">{tr('This folder is empty.')}</p>
      ) : (
        <ul>
          {entries.map((e) => {
            const kind = kindOf(e.name, e.isDir)
            const p = joinPath(path, e.name)
            return (
              <li key={e.name} className="flex items-center border-b border-raised">
                <button
                  onClick={() => (e.isDir ? go(p) : setParams({ ...(path ? { path } : {}), view: e.name }))}
                  className="flex min-w-0 flex-1 items-center gap-3 px-3 py-2 text-left hover:bg-raised"
                >
                  <span className="flex h-10 w-10 shrink-0 items-center justify-center">
                    {hasThumb(kind, e.name) ? <ShareThumb src={source.thumb(p)} kind={kind} /> : <FileIcon kind={kind} />}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-read">{e.name}</span>
                    <span className="block text-side text-faint">
                      {formatShortDate(e.mtime)}
                      {!e.isDir && ` · ${formatBytes(e.size)}`}
                    </span>
                  </span>
                </button>
                <button
                  aria-label={tr('Download {name}', { name: e.name })}
                  onClick={() => download(e.isDir ? shareZipUrl(token, p) : source.raw(p, true))}
                  className="p-3 text-faint hover:text-ink"
                >
                  <Download className="h-5 w-5" />
                </button>
              </li>
            )
          })}
        </ul>
      )}
      {viewing && list.data && (
        <Preview
          source={source}
          location={joinPath(name, path)}
          dir={path}
          files={files}
          name={viewing}
          onNavigate={(n) => setParams({ ...(path ? { path } : {}), view: n }, { replace: true })}
          onClose={() => setParams(path ? { path } : {})}
          onDownload={(n) => download(source.raw(joinPath(path, n), true))}
        />
      )}
    </div>
  )
}

function ShareThumb({ src, kind }: { src: string; kind: ReturnType<typeof kindOf> }) {
  const [failed, setFailed] = useState(false)
  if (failed) return <FileIcon kind={kind} />
  return <img src={src} alt="" loading="lazy" onError={() => setFailed(true)} className="h-10 w-10 rounded-mark object-cover" />
}
