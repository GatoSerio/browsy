import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { X } from 'lucide-react'
import type { PlaceKeeper } from '../lib/place'
import { IconButton, Spinner, cx, errorText } from './ui'

type Lang = 'en' | 'pt'
const KEY = 'browsy.dictionary'
const short = (l?: string) => (l ?? '').toLowerCase().split(/[-_]/)[0]

// The language words are explained in: the one last chosen for books in this
// language, or the book's own, or the browser's.
function chosen(of: string): Lang {
  try {
    const l = JSON.parse(localStorage.getItem(KEY) || '{}')[of]
    if (l === 'en' || l === 'pt') return l
  } catch {
    /* nothing kept */
  }
  if (of === 'en' || of === 'pt') return of
  return short(navigator.language) === 'pt' ? 'pt' : 'en'
}

export default function WordPanel({ word: asked, language, ask, onClose }: { word: string; language?: string; ask: NonNullable<PlaceKeeper['word']>; onClose: () => void }) {
  const of = short(language)
  const [lang, setLang] = useState<Lang>(() => chosen(of))
  const [word, setWord] = useState(asked)
  const q = useQuery({ queryKey: ['word', word, of, lang], queryFn: () => ask(word, of, lang), staleTime: Infinity, retry: false })
  const pick = (l: Lang) => {
    setLang(l)
    try {
      localStorage.setItem(KEY, JSON.stringify({ ...JSON.parse(localStorage.getItem(KEY) || '{}'), [of]: l }))
    } catch {
      /* not kept */
    }
  }
  return (
    <section
      aria-label={`Meaning of ${word}`}
      className="enter-rise absolute inset-x-0 bottom-0 z-20 flex max-h-[60%] flex-col rounded-t-xl border-t border-slate-700 bg-slate-900 text-sm text-slate-200 shadow-2xl sm:right-4 sm:bottom-4 sm:left-auto sm:w-96 sm:rounded-xl sm:border"
    >
      <div className="flex items-center gap-2 border-b border-slate-800 py-1 pr-1 pl-4">
        <h2 className="min-w-0 flex-1 truncate text-base font-semibold">{q.data?.[0]?.word ?? word}</h2>
        <div className="flex rounded-md border border-slate-700 text-xs" role="group" aria-label="Explain in">
          {(['en', 'pt'] as Lang[]).map((l) => (
            <button key={l} aria-pressed={lang === l} onClick={() => pick(l)} className={cx('rounded-md px-2 py-1', lang === l ? 'bg-slate-700 text-white' : 'text-slate-400')}>
              {l === 'en' ? 'English' : 'Português'}
            </button>
          ))}
        </div>
        <IconButton label="Close" onClick={onClose}>
          <X className="h-5 w-5" />
        </IconButton>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-3" aria-live="polite">
        {q.isLoading && <Spinner />}
        {q.isError && <p className="text-slate-300">{errorText(q.error)}.</p>}
        {q.data?.map((e, i) => (
          <div key={i} className="mb-3">
            {(q.data.length > 1 || of !== lang) && (
              <h3 className="font-medium text-sky-300">
                {e.word !== q.data[0].word && `${e.word} · `}
                {e.language}
              </h3>
            )}
            {e.senses.map((s, j) => (
              <div key={j} className="mb-2">
                {s.kind && <p className="text-xs text-slate-400">{s.kind}</p>}
                <ol className="list-decimal space-y-1 pl-5">
                  {s.meanings.map((m, k) => (
                    <li key={k}>{m}</li>
                  ))}
                </ol>
              </div>
            ))}
            {e.base && e.base !== e.word && (
              <button className="text-sky-400 hover:underline" onClick={() => setWord(e.base!)}>
                Look up “{e.base}”
              </button>
            )}
          </div>
        ))}
        <p className="mt-2 text-xs text-slate-500">
          {q.data?.[0] ? (
            <>
              From{' '}
              <a className="underline" href={q.data[0].page} target="_blank" rel="noopener noreferrer">
                Wiktionary
              </a>
              , CC BY-SA 4.0. Nothing else of the book was sent.
            </>
          ) : (
            'Of the book, only the word is sent to Wiktionary.'
          )}
        </p>
      </div>
    </section>
  )
}
