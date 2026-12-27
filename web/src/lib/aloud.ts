import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { ChapterText } from './bookFind'
import { pause as pauseMusic } from './player'
import { tr } from './i18n'

// Reading a book aloud, sentence by sentence, with the voices of the device.

export type Sentence = { text: string; from: number; to: number } // offsets, as BookText counts them

const LONG = 220 // some voices fall silent in longer ones

function split(text: string, language?: string): string[] {
  try {
    return Array.from(new Intl.Segmenter(language, { granularity: 'sentence' }).segment(text), (s) => s.segment)
  } catch {
    return text.match(/[^.!?…]*[.!?…]+["'”’»)]*\s*|[^.!?…]+$/g) ?? [text]
  }
}

export function sentences(c: ChapterText, language?: string): Sentence[] {
  const out: Sentence[] = []
  const add = (from: number, text: string) => {
    if (!/[\p{L}\p{N}]/u.test(text)) return
    const lead = text.length - text.trimStart().length
    const end = from + text.trimEnd().length
    out.push({ text: text.trim(), from: c.at[from + lead], to: c.at[end - 1] + 1 })
  }
  c.blocks.forEach((start, i) => {
    let at = start
    for (const s of split(c.text.slice(start, c.blocks[i + 1] ?? c.text.length), language)) {
      let rest = s
      while (rest.length > LONG) {
        // At the last pause that fits, or the last space.
        const part = rest.slice(0, LONG)
        const cut = Math.max(...[...part.matchAll(/[,;:–—]\s/g)].map((m) => m.index + 2), 0)
        const n = cut > 40 ? cut : part.lastIndexOf(' ') + 1 || LONG
        add(at, rest.slice(0, n))
        at += n
        rest = rest.slice(n)
      }
      add(at, rest)
      at += rest.length
    }
  })
  return out
}

// ---- voices ----

const synth = typeof window !== 'undefined' && 'speechSynthesis' in window && 'SpeechSynthesisUtterance' in window ? window.speechSynthesis : null
export const canSpeak = !!synth
let voices: SpeechSynthesisVoice[] = []
const heard = new Set<() => void>()
const look = () => {
  voices = synth!.getVoices()
  heard.forEach((f) => f())
}
if (synth) {
  voices = synth.getVoices()
  synth.addEventListener?.('voiceschanged', look)
}
export const useVoices = () =>
  useSyncExternalStore(
    (f) => (heard.add(f), () => void heard.delete(f)),
    () => voices,
  )
export const base = (l?: string) => (l ?? '').toLowerCase().split(/[-_]/)[0]

const KEY = 'browsy.voices' // by language: which voice, and how fast
type Prefs = { rate?: number; by?: Record<string, string> }
const load = (): Prefs => {
  try {
    return JSON.parse(localStorage.getItem(KEY) || '{}')
  } catch {
    return {}
  }
}

// The one chosen for the language, or one of the device before those that
// send the text to a company to be read.
export function voiceFor(all: SpeechSynthesisVoice[], language: string | undefined): SpeechSynthesisVoice | undefined {
  const lang = base(language)
  const chosen = all.find((v) => v.voiceURI === load().by?.[lang])
  if (chosen) return chosen
  const good = lang ? all.filter((v) => base(v.lang) === lang) : all
  const exact = good.filter((v) => v.lang.replace('_', '-').toLowerCase() === language?.toLowerCase())
  for (const list of [exact, good]) {
    const local = list.filter((v) => v.localService)
    if (local.length) return local.find((v) => v.default) ?? local[0]
  }
  return undefined
}

export type Aloud = ReturnType<typeof useAloud>

export function useAloud({ chapters, sentencesOf, language }: { chapters: number; sentencesOf: (chapter: number) => Sentence[]; language?: string }) {
  const [now, setNow] = useState<{ chapter: number; n: number } | null>(null)
  const [playing, setPlaying] = useState(false)
  const [problem, setProblem] = useState('')
  const [rate, setRateNow] = useState(() => load().rate ?? 1)
  const [voice, setVoiceNow] = useState<string | undefined>() // chosen in this book
  const all = useVoices()
  const turn = useRef(0) // of the voice: what an earlier one says no longer counts
  const speaking = useRef<SpeechSynthesisUtterance | null>(null) // kept, or Chrome may forget to say it ended
  const at = useRef(now)
  at.current = now

  const hush = () => {
    turn.current++
    synth?.cancel()
  }
  const say = useRef<(chapter: number, n: number) => void>(() => {})
  say.current = (chapter, n) => {
    if (!synth) return
    hush()
    // Pictures and empty pages have nothing to say.
    let list: Sentence[] = []
    while (chapter < chapters && n >= (list = sentencesOf(chapter)).length) {
      chapter++
      n = 0
    }
    if (chapter >= chapters) {
      setPlaying(false)
      return setNow(null)
    }
    setNow({ chapter, n })
    const v = voiceFor(synth.getVoices(), language)
    if (!v) {
      setPlaying(false)
      return
    }
    const mine = turn.current
    const u = new SpeechSynthesisUtterance(list[n].text)
    u.voice = v
    u.lang = v.lang
    u.rate = load().rate ?? 1
    u.onend = () => mine === turn.current && say.current(chapter, n + 1)
    u.onerror = (e) => {
      if (mine !== turn.current || e.error === 'interrupted' || e.error === 'canceled') return
      setPlaying(false)
      setProblem(e.error === 'not-allowed' ? tr('Press play to go on.') : tr('This voice stopped. Try another.'))
    }
    speaking.current = u
    setProblem('')
    setPlaying(true)
    synth.speak(u)
  }

  const start = useCallback((chapter: number, n: number) => {
    pauseMusic()
    say.current(chapter, n)
  }, [])
  const pause = () => {
    // The voice's own pause doesn't work everywhere: the sentence starts again.
    hush()
    setPlaying(false)
  }
  const stop = () => {
    hush()
    setPlaying(false)
    setNow(null)
  }
  useEffect(() => {
    window.addEventListener('pagehide', hush)
    return () => {
      window.removeEventListener('pagehide', hush)
      hush()
    }
  }, [])
  // The screen stays on: on a phone the voice stops with it.
  useEffect(() => {
    if (!playing || !('wakeLock' in navigator)) return
    let lock: WakeLockSentinel | undefined
    let gone = false
    const ask = () =>
      document.visibilityState === 'visible' &&
      navigator.wakeLock.request('screen').then(
        (l) => (gone ? void l.release() : void (lock = l)),
        () => {},
      )
    ask()
    document.addEventListener('visibilitychange', ask)
    return () => {
      gone = true
      document.removeEventListener('visibilitychange', ask)
      lock?.release()
    }
  }, [playing])

  const again = () => playing && at.current && say.current(at.current.chapter, at.current.n)
  return {
    now,
    playing,
    problem,
    rate,
    voice: all.find((v) => v.voiceURI === voice) ?? voiceFor(all, language),
    start,
    pause,
    stop,
    toggle: () => (playing ? pause() : at.current && start(at.current.chapter, at.current.n)),
    step: (by: number) => {
      if (!at.current) return
      let { chapter, n } = at.current
      n += by
      while (n < 0 && chapter > 0) n += sentencesOf(--chapter).length
      n = Math.max(0, n)
      if (playing) say.current(chapter, n)
      else if (n < sentencesOf(chapter).length) setNow({ chapter, n })
    },
    setRate: (r: number) => {
      localStorage.setItem(KEY, JSON.stringify({ ...load(), rate: r }))
      setRateNow(r)
      again()
    },
    setVoice: (uri: string) => {
      const p = load()
      localStorage.setItem(KEY, JSON.stringify({ ...p, by: { ...p.by, [base(language)]: uri } }))
      setVoiceNow(uri)
      if (at.current) start(at.current.chapter, at.current.n)
    },
  }
}
