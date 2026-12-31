// Live activity: background jobs (over Server-Sent Events) and uploads.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, ApiError, request, type Conflict, type Job } from '../api'
import { useToast } from '../components/ui'
import { connected, eventsUrl, obey, type Tell } from './players'
import { tr, trServer } from './i18n'

const CHUNK = 8 * 1024 * 1024
const PARALLEL = 2

export type UploadStatus = 'queued' | 'uploading' | 'done' | 'failed' | 'cancelled' | 'skipped'

export type UploadTask = {
  key: number
  file: File
  disk: string
  dir: string
  name: string // relative path, may include folders
  conflict: Conflict
  sent: number
  batch: number // those added while others were still going share it
  status: UploadStatus
  error?: string
  serverId?: string
}

type Activity = {
  jobs: Job[]
  uploads: UploadTask[]
  cancelUpload: (key: number) => void
  retryUpload: (key: number) => void
  clearFinished: () => void
  busy: number
}
type Enqueue = (disk: string, dir: string, files: { file: File; name: string }[], conflict: Conflict) => void

const Ctx = createContext<Activity>(null!)
export const useActivity = () => useContext(Ctx)

// Starting uploads, apart from their progress: a page that only starts them
// (the file list) isn't drawn again several times a second while they run.
const EnqueueCtx = createContext<Enqueue>(null!)
export const useEnqueue = () => useContext(EnqueueCtx)

const FS_DELAY = 300 // ms: folder changes come in bursts, handled together
const unfinished = (t: UploadTask) => t.status === 'queued' || t.status === 'uploading'
const folderKey = (t: UploadTask) => `${t.disk}\0${t.dir}`

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

// plays: these pages have the player, so other devices can play here.
export function ActivityProvider({ plays, children }: { plays?: boolean; children: ReactNode }) {
  const qc = useQueryClient()
  const toast = useToast()
  const jobs = useQuery({ queryKey: ['jobs'], queryFn: api.jobs })

  // ---- Server events ----
  useEffect(() => {
    let es: EventSource | null = null
    let stopped = false
    let retry: ReturnType<typeof setTimeout>
    let wait = 3000
    let missed = false // disconnected since: changes may have gone unseen
    let flushing: ReturnType<typeof setTimeout> | undefined
    let changed = new Map<string, [disk?: string, dir?: string]>()
    const flush = () => {
      flushing = undefined
      const folders = [...changed.values()]
      changed = new Map()
      for (const [disk, dir] of folders) qc.invalidateQueries({ queryKey: ['list', disk, dir] })
      for (const disk of new Set(folders.map(([d]) => d))) qc.invalidateQueries({ queryKey: ['usage', disk] })
      for (const key of ['disks', 'trash', 'search', 'compare']) qc.invalidateQueries({ queryKey: [key] })
    }
    const connect = () => {
      es = new EventSource(plays ? eventsUrl : '/api/events')
      es.onopen = () => {
        wait = 3000
        if (plays) connected()
        qc.invalidateQueries({ queryKey: ['jobs'] })
        if (missed) for (const key of ['list', 'disks', 'trash', 'suggestions']) qc.invalidateQueries({ queryKey: [key] })
        missed = false
      }
      es.onmessage = (m) => {
        const ev = JSON.parse(m.data) as { type: string; job?: Job; disk?: string; dir?: string; tab?: string; id?: number; play?: Tell }
        if (ev.type === 'job' && ev.job) {
          const job = ev.job
          qc.setQueryData<Job[]>(['jobs'], (old = []) => {
            const prev = old.find((j) => j.id === job.id)
            if (prev && prev.status !== job.status) {
              if (job.status === 'done') toast(tr('Done: {title}', { title: trServer(job.title) }))
              if (job.status === 'failed') toast(tr('Failed: {title} — {error}', { title: trServer(job.title), error: trServer(job.error) }), 'error')
            }
            return prev ? old.map((j) => (j.id === job.id ? job : j)) : [job, ...old]
          })
          if (job.status === 'done' && job.type === 'purge') qc.invalidateQueries({ queryKey: ['trash'] })
          if (job.status !== 'running' && job.status !== 'queued' && (job.type === 'verify' || job.type === 'dupes')) {
            qc.invalidateQueries({ queryKey: ['compare'] })
            qc.invalidateQueries({ queryKey: ['dupes'] })
          }
          // What a module does in the background: "m:<module>:<kind>", or "m:files:<kind>".
          if (job.status !== 'running' && job.status !== 'queued' && job.type.startsWith('m:')) {
            const [, of, kind] = job.type.split(':')
            qc.invalidateQueries({ queryKey: [of] })
            if (of === 'files') qc.invalidateQueries({ queryKey: [kind.split('-')[0]] })
          }
          if (job.type === 'similar') qc.invalidateQueries({ queryKey: ['similar'] }) // progress and results
        } else if (ev.type === 'suggestions') {
          qc.invalidateQueries({ queryKey: ['suggestions'] })
        } else if (ev.type === 'players') {
          qc.invalidateQueries({ queryKey: ['players'] })
        } else if (ev.type === 'play') {
          void obey(ev)
        } else if (ev.type === 'fs') {
          changed.set(`${ev.disk}\0${ev.dir}`, [ev.disk, ev.dir ?? '']) // the top folder's name is left out of the event
          flushing ??= setTimeout(flush, FS_DELAY)
        }
      }
      es.onerror = () => {
        es?.close()
        if (stopped) return
        // The server ends the stream when the login ends: this shows the login page.
        if (!missed) qc.invalidateQueries({ queryKey: ['me'] })
        missed = true
        retry = setTimeout(connect, wait)
        wait = Math.min(wait * 2, 60_000)
      }
    }
    // Back on the page, or online again: don't sit out a long wait.
    const now = () => {
      if (!missed || es?.readyState !== EventSource.CLOSED || document.hidden) return
      clearTimeout(retry)
      connect()
    }
    document.addEventListener('visibilitychange', now)
    window.addEventListener('online', now)
    connect()
    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', now)
      window.removeEventListener('online', now)
      clearTimeout(flushing)
      clearTimeout(retry)
      es?.close()
    }
  }, [qc, toast, plays])

  // ---- Uploads ----
  const [uploads, setUploads] = useState<UploadTask[]>([])
  const tasks = useRef<UploadTask[]>([])
  const controllers = useRef(new Map<number, AbortController>())
  const nextKey = useRef(1)
  const batch = useRef(0)
  const running = useRef(0)
  const queue = useRef<UploadTask[]>([]) // waiting, from head on
  const head = useRef(0)
  const left = useRef(new Map<string, number>()) // folder → its unfinished uploads
  const syncing = useRef<ReturnType<typeof setTimeout>>(undefined)

  // Shows the tasks' progress, at most a few times a second: with thousands
  // of small files, once per step of each would be most of the work.
  const sync = useCallback(() => {
    syncing.current ??= setTimeout(
      () => {
        syncing.current = undefined
        setUploads(tasks.current.map((t) => ({ ...t })))
      },
      tasks.current.length > 500 ? 500 : 100,
    )
  }, [])
  useEffect(() => () => clearTimeout(syncing.current), [])

  const add = (t: UploadTask) => {
    t.status = 'queued'
    queue.current.push(t)
    left.current.set(folderKey(t), (left.current.get(folderKey(t)) ?? 0) + 1)
  }

  const runOne = useCallback(
    async (t: UploadTask) => {
      const ctl = new AbortController()
      controllers.current.set(t.key, ctl)
      t.status = 'uploading'
      sync()
      try {
        type Created = { id?: string; offset?: number; skipped?: boolean; done?: boolean }
        // Tried again: carry on where it stopped, if the server still has it.
        const kept = t.serverId ? await request<Created>('GET', `/api/uploads/${t.serverId}`).catch(() => null) : null
        const created =
          kept && kept.offset !== undefined && kept.offset < t.file.size
            ? { ...kept, id: t.serverId }
            : await request<Created>('POST', '/api/uploads', { disk: t.disk, dir: t.dir, name: t.name, size: t.file.size, conflict: t.conflict })
        if (created.skipped) {
          t.status = 'skipped'
          return
        }
        t.serverId = created.id
        let offset = created.offset ?? 0
        let failures = 0
        while (!created.done && offset < t.file.size) {
          if (ctl.signal.aborted) throw new DOMException('cancelled', 'AbortError')
          const chunk = t.file.slice(offset, offset + CHUNK)
          try {
            const res = await fetch(`/api/uploads/${t.serverId}`, {
              method: 'PATCH',
              body: chunk,
              credentials: 'same-origin',
              signal: ctl.signal,
              headers: { 'X-Browsy': '1', 'Upload-Offset': String(offset), 'Content-Type': 'application/octet-stream' },
            })
            const data = await res.json().catch(() => ({}))
            if (typeof data.offset === 'number') offset = data.offset
            if (res.status === 409 || res.status === 400) {
              failures++ // offset mismatch or interrupted chunk: resume from the server's offset
            } else if (!res.ok) {
              throw new ApiError(res.status, data)
            } else {
              failures = 0
              if (data.done) offset = t.file.size
            }
          } catch (e) {
            if (ctl.signal.aborted || (e instanceof ApiError && e.status !== 503)) throw e
            failures++
            // Network trouble (phone changed networks, NUC restarting): ask where we are and retry.
            await sleep(Math.min(30000, 1000 * 2 ** failures))
            const st = await request<{ offset: number }>('GET', `/api/uploads/${t.serverId}`).catch(() => null)
            if (st) offset = st.offset
          }
          if (failures > 8) throw new Error(tr('upload keeps failing, giving up'))
          t.sent = offset
          sync()
        }
        t.sent = t.file.size
        t.status = 'done'
      } catch (e) {
        if (ctl.signal.aborted) {
          t.status = 'cancelled'
          if (t.serverId) request('DELETE', `/api/uploads/${t.serverId}`).catch(() => {})
        } else {
          t.status = 'failed'
          t.error = e instanceof Error ? e.message : String(e)
          toast(tr('Upload failed: {name} — {error}', { name: t.name, error: t.error }), 'error')
        }
      } finally {
        controllers.current.delete(t.key)
        sync()
      }
    },
    [toast, sync],
  )

  // Counts an upload as finished, and refreshes its folder after the last one there.
  const settle = useCallback(
    (t: UploadTask) => {
      const n = (left.current.get(folderKey(t)) ?? 1) - 1
      if (n > 0) return void left.current.set(folderKey(t), n)
      left.current.delete(folderKey(t))
      qc.invalidateQueries({ queryKey: ['list', t.disk] })
      qc.invalidateQueries({ queryKey: ['disks'] })
    },
    [qc],
  )

  const pump = useCallback(() => {
    while (running.current < PARALLEL) {
      const next = queue.current[head.current]
      if (!next) {
        queue.current = []
        head.current = 0
        break
      }
      head.current++
      if (next.status !== 'queued') continue // cancelled while it waited
      running.current++
      next.status = 'uploading'
      runOne(next).finally(() => {
        running.current--
        settle(next)
        pump()
      })
    }
  }, [runOne, settle])

  const enqueue = useCallback<Enqueue>(
    (disk, dir, files, conflict) => {
      if (!tasks.current.some(unfinished)) batch.current++
      for (const f of files) {
        const t: UploadTask = { key: nextKey.current++, file: f.file, disk, dir, name: f.name, conflict, sent: 0, batch: batch.current, status: 'queued' }
        tasks.current.push(t)
        add(t)
      }
      sync()
      pump()
    },
    [pump, sync],
  )

  const cancelUpload = useCallback(
    (key: number) => {
      const t = tasks.current.find((x) => x.key === key)
      if (!t) return
      if (t.status === 'queued') {
        t.status = 'cancelled'
        settle(t)
        sync()
      }
      controllers.current.get(key)?.abort()
    },
    [settle, sync],
  )

  // Tries a failed upload again; the browser still has the file.
  const retryUpload = useCallback(
    (key: number) => {
      const t = tasks.current.find((x) => x.key === key)
      if (t?.status !== 'failed') return
      t.error = undefined
      if (!tasks.current.some(unfinished)) t.batch = ++batch.current
      add(t)
      sync()
      pump()
    },
    [pump, sync],
  )

  const clearFinished = useCallback(() => {
    tasks.current = tasks.current.filter(unfinished)
    sync()
    qc.setQueryData<Job[]>(['jobs'], (old = []) => old.filter((j) => j.status === 'queued' || j.status === 'running'))
  }, [qc, sync])

  // Warn before closing the tab while uploads are running.
  const uploading = uploads.some(unfinished)
  useEffect(() => {
    if (!uploading) return
    const h = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', h)
    return () => window.removeEventListener('beforeunload', h)
  }, [uploading])

  const activity = useMemo<Activity>(() => {
    const list = jobs.data ?? []
    const busy = uploads.filter(unfinished).length + list.filter((j) => j.status === 'queued' || j.status === 'running').length
    return { jobs: list, uploads, cancelUpload, retryUpload, clearFinished, busy }
  }, [jobs.data, uploads, cancelUpload, retryUpload, clearFinished])

  return (
    <EnqueueCtx.Provider value={enqueue}>
      <Ctx.Provider value={activity}>{children}</Ctx.Provider>
    </EnqueueCtx.Provider>
  )
}
