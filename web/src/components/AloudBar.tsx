import { Pause, Play, SkipBack, SkipForward, X } from 'lucide-react'
import { base, useVoices, type Aloud } from '../lib/aloud'
import { cx } from './ui'

const RATES = [0.7, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2]
const btn = 'press rounded-full p-2 text-slate-200 hover:bg-slate-800'
const pick = 'min-h-9 min-w-0 rounded-md border border-slate-700 bg-slate-950 px-1.5 text-xs text-slate-100'

// What reads the book aloud, at the bottom of the page.
export default function AloudBar({ aloud, language }: { aloud: Aloud; language?: string }) {
  const voices = useVoices()
  const mine = voices.filter((v) => base(v.lang) === base(language))
  const others = voices.filter((v) => !mine.includes(v))
  const option = (v: SpeechSynthesisVoice) => (
    <option key={v.voiceURI} value={v.voiceURI}>
      {v.name}
      {!v.localService && ' (online)'}
    </option>
  )
  return (
    <section aria-label="Reading aloud" className="enter-rise border-t border-slate-700 bg-slate-900 px-2 py-1 text-xs text-slate-300">
      <div className="mx-auto flex max-w-3xl items-center gap-1">
        <button className={btn} aria-label="The sentence before" onClick={() => aloud.step(-1)}>
          <SkipBack className="h-4 w-4" />
        </button>
        <button className={cx(btn, 'bg-sky-600 text-white hover:bg-sky-500')} aria-label={aloud.playing ? 'Pause' : 'Play'} onClick={aloud.toggle}>
          {aloud.playing ? <Pause className="h-5 w-5 fill-current" /> : <Play className="h-5 w-5 fill-current" />}
        </button>
        <button className={btn} aria-label="The next sentence" onClick={() => aloud.step(1)}>
          <SkipForward className="h-4 w-4" />
        </button>
        <span className="flex-1" />
        {voices.length > 0 && (
          <select aria-label="Voice" className={cx(pick, 'w-44 shrink')} value={aloud.voice?.voiceURI ?? ''} onChange={(e) => e.target.value && aloud.setVoice(e.target.value)}>
            {!aloud.voice && <option value="">Choose a voice</option>}
            {mine.length > 0 && others.length > 0 ? (
              <>
                <optgroup label="In the book’s language">{mine.map(option)}</optgroup>
                <optgroup label="Others">{others.map(option)}</optgroup>
              </>
            ) : (
              voices.map(option)
            )}
          </select>
        )}
        <select aria-label="Speed" className={cx(pick, 'shrink-0')} value={aloud.rate} onChange={(e) => aloud.setRate(Number(e.target.value))}>
          {RATES.map((r) => (
            <option key={r} value={r}>
              {r}×
            </option>
          ))}
        </select>
        <button className={btn} aria-label="Stop reading aloud" onClick={aloud.stop}>
          <X className="h-4 w-4" />
        </button>
      </div>
      {(aloud.problem || !aloud.voice || !aloud.voice.localService) && (
        <p role="status" className="mx-auto max-w-3xl px-1 pb-1 text-amber-200">
          {!voices.length
            ? 'This device has no voices for browsers. They are added in its settings, under speech or accessibility.'
            : !aloud.voice
              ? mine.length
                ? 'Only online voices speak this language: they send the text to the company that made them. Choose one, if you want.'
                : 'No voice here speaks the book’s language. Choose another, or add one in the device’s settings.'
              : aloud.problem || 'This voice sends the text to the company that made it, to be read there.'}
        </p>
      )}
    </section>
  )
}
