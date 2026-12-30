import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import { ApiError } from '../../api'
import { toVTT } from '../../lib/subtitles'
import { WORDS_AT_ONCE, fileUrl, liveUrl, moviesApi, partsUrl, wordsUrl, type Item, type Sound, type Words } from './api'
import { canPlay, cuesOf, ways, type Cue } from './choose'

// Plays a film in a <video>, one way or another (choose.ts). One that is made
// as it is sent begins at `base`: going elsewhere in it may mean asking anew.

export type Trouble = 'format' | 'hours' | 'busy' | 'lost'

export function useFilm(video: RefObject<HTMLVideoElement | null>, item: Item | undefined, sound: Sound | undefined, words: Words | undefined, start: number) {
  const base = useRef(0)
  const way = useRef(0) // of ways(), the one in use
  const parts = useRef('')
  const goal = useRef(start) // where to be, until there
  const turn = useRef(0) // what was asked before counts no more
  const again = useRef(0) // tries since it last went on for a while
  const failed = useRef(0) // where the last one ended
  const played = useRef(false) // the way in use does work
  const coming = useRef(false) // what the player says is still of before
  const [time, setTime] = useState(start)
  const [waiting, setWaiting] = useState(true)
  const [trouble, setTrouble] = useState<Trouble>()
  const [moved, setMoved] = useState(0) // base changed
  const file = item?.file
  const length = item?.seconds ?? 0

  const load = useCallback(
    async (at: number) => {
      const el = video.current
      if (!el || !item || !file) return
      const me = ++turn.current
      const w = ways(file, sound, canPlay)[way.current]
      goal.current = at
      coming.current = true
      setTime(at)
      setWaiting(true)
      if (!w) return setTrouble('format')
      setTrouble(undefined)
      const go = (src: string, from: number) => {
        base.current = from
        setMoved((n) => n + 1)
        coming.current = false
        el.src = src
        el.play().catch(() => {}) // not without a tap, perhaps
      }
      try {
        if (w.how === 'direct') return go(fileUrl(item.id), 0)
        if (w.how === 'live') {
          el.pause()
          const { from } = await moviesApi.from(item.id, at)
          if (me === turn.current) go(liveUrl(item.id, from, sound?.n, w.sound), from)
          return
        }
        const p = await moviesApi.parts(item.id, at, sound?.n, w.sound, parts.current)
        parts.current = p.id
        if (me === turn.current) go(partsUrl(p.list), p.from)
      } catch (e) {
        if (me !== turn.current) return
        const status = e instanceof ApiError ? e.status : 0
        setTrouble(status === 403 ? 'hours' : status === 429 ? 'busy' : 'lost')
      }
    },
    [video, item, file, sound],
  )

  // Another film, or another sound of it: there, or where one is.
  const loaded = useRef('')
  useEffect(() => {
    if (!item) return
    const same = loaded.current === item.id
    way.current = 0
    played.current = false
    const at = same ? goalOr(video.current, base.current, goal.current) : start
    loaded.current = item.id
    void load(at)
    // start counts only for a new film
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [load])

  useEffect(() => {
    const el = video.current
    if (!el || !item || !file) return
    const on = (name: string, fn: () => void) => (el.addEventListener(name, fn), () => el.removeEventListener(name, fn))
    const offs = [
      on('loadedmetadata', () => {
        const to = goal.current - base.current
        const direct = ways(file, sound, canPlay)[way.current]?.how === 'direct'
        // One made as it is sent begins a little before, and stays there.
        if (to > 0.5 && (direct || el.seekable.length > 0)) el.currentTime = to
      }),
      on('timeupdate', () => {
        if (el.readyState >= 2 && !el.seeking && !coming.current) {
          goal.current = base.current + el.currentTime
          setTime(goal.current)
          if (Math.abs(goal.current - failed.current) > 15) again.current = 0
        }
      }),
      on('playing', () => ((played.current = true), setWaiting(false))),
      on('canplay', () => setWaiting(false)),
      on('waiting', () => setWaiting(true)),
      on('seeked', () => setWaiting(false)),
      on('error', () => {
        const all = ways(file, sound, canPlay)
        const at = goal.current
        void (async () => {
          // Not at this hour any more, or the login is over? Else another way.
          const now = await moviesApi.home().catch(() => undefined)
          if (now && !now.open) return setTrouble('hours')
          if (!now) return setTrouble('lost')
          const cut = played.current || el.error?.code === MediaError.MEDIA_ERR_NETWORK
          if (cut) {
            failed.current = at
            if (again.current++ < 3) void load(at)
            else setTrouble('lost')
          } else if (way.current + 1 < all.length) {
            way.current++
            void load(at)
          } else setTrouble('format')
        })()
      }),
    ]
    return () => offs.forEach((off) => off())
  }, [video, item, file, sound, load])

  // The browser ends nothing by itself when the page goes.
  useEffect(() => {
    const el = video.current
    return () => {
      turn.current++
      if (el) {
        el.pause()
        el.removeAttribute('src')
        el.load()
      }
    }
  }, [video])

  const seek = useCallback(
    (to: number) => {
      const el = video.current
      if (!el || !file) return
      to = Math.max(0, length ? Math.min(to, length - 1) : to)
      const direct = ways(file, sound, canPlay)[way.current]?.how === 'direct'
      const x = to - base.current
      const has = (r: TimeRanges) => {
        for (let i = 0; i < r.length; i++) if (x >= r.start(i) && x <= r.end(i) - 0.5) return true
        return false
      }
      setTime(to)
      goal.current = to
      if (direct || (x >= 0 && has(el.seekable) && has(el.buffered))) el.currentTime = x
      else void load(to)
    },
    [video, file, sound, length, load],
  )

  useWords(video, item, words, base, time, moved)
  return { time, waiting, trouble, seek, retry: () => ((again.current = 0), void load(goal.current)), base }
}

const goalOr = (el: HTMLVideoElement | null, base: number, goal: number) => (el && el.currentTime > 0 ? base + el.currentTime : goal)

// The subtitles, as cues of the video: so that they show also where the
// system plays it in its own window (iPhone, picture in picture). Those
// inside the film come some minutes at a time, as one gets there.
function useWords(video: RefObject<HTMLVideoElement | null>, item: Item | undefined, words: Words | undefined, base: RefObject<number>, time: number, moved: number) {
  const track = useRef<TextTrack>(null)
  const cues = useRef(new Map<string, Cue>())
  const n = words ? (words.beside ? 0 : Math.floor(time / WORDS_AT_ONCE)) : -1
  const soon = n >= 0 && !words?.beside && time % WORDS_AT_ONCE > WORDS_AT_ONCE - 60 // and the next ones
  const had = useRef(new Map<number, AbortController>())

  const show = useCallback((list: Iterable<Cue>) => {
    for (const c of list) {
      const to = c.to - base.current
      if (to > 0) track.current?.addCue(new VTTCue(Math.max(0, c.from - base.current), to, c.text))
    }
  }, [base])
  const clear = () => {
    const t = track.current
    while (t?.cues?.length) t.removeCue(t.cues[0])
  }

  useEffect(() => {
    clear()
    show(cues.current.values())
  }, [moved, show])

  // Others: nothing of before.
  useEffect(() => {
    const el = video.current
    if (!el) return
    track.current ??= el.addTextTrack('subtitles')
    track.current.mode = words ? 'showing' : 'disabled'
    const mine = had.current
    return () => {
      mine.forEach((stop) => stop.abort())
      mine.clear()
      cues.current.clear()
      clear()
    }
  }, [video, item, words])

  useEffect(() => {
    if (!item || !words || n < 0) return
    const get = async (n: number) => {
      if (had.current.has(n)) return
      const stop = new AbortController()
      had.current.set(n, stop)
      const from = Math.max(0, n * WORDS_AT_ONCE - 10) // one said across the border
      const add = (list: Cue[]) => {
        if (stop.signal.aborted) return
        const fresh = list.map((c) => ({ ...c, from: c.from + from, to: c.to + from })).filter((c) => !cues.current.has(key(c)))
        fresh.forEach((c) => cues.current.set(key(c), c))
        show(fresh)
      }
      try {
        const res = await fetch(wordsUrl(item.id, words.n, from), { signal: stop.signal, credentials: 'same-origin' })
        if (!res.ok || !res.body) throw new Error(String(res.status))
        const format = res.headers.get('X-Format')
        if (format) return add(cuesOf(toVTT(`x.${format}`, await res.text()), true).cues)
        const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
        for (let rest = ''; ; ) {
          const { done, value } = await reader.read()
          const got = cuesOf(rest + (value ?? ''), done)
          add(got.cues)
          rest = got.rest
          if (done) return
        }
      } catch {
        // Without them, for a while.
        if (!stop.signal.aborted) setTimeout(() => had.current.get(n) === stop && had.current.delete(n), 20_000)
      }
    }
    void get(n)
    if (soon) void get(n + 1)
  }, [item, words, n, soon, show])
}

const key = (c: Cue) => `${Math.round(c.from * 10)} ${c.text}`
