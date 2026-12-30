import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Trash2, Upload } from 'lucide-react'
import { Button, IconButton, LoadError, Modal, Spinner, errorText, useDialogs } from '../../components/ui'
import { locale, tr, trn } from '../../lib/i18n'
import { moviesApi, type Found, type Item } from './api'
import { first, lang, titleOf, wordsName } from './names'

const TONGUES = ['pt-PT', 'pt-BR', 'en', 'es', 'fr', 'de', 'it', 'nl']
const KEY = 'browsy.movies.wordsLang'
const mine = () => localStorage.getItem(KEY) ?? TONGUES.find((t) => t === locale) ?? TONGUES.find((t) => t.startsWith(locale.slice(0, 2))) ?? 'en'

// The subtitles of a film: those beside it, from a file, or from OpenSubtitles.
export default function WordsDialog({ item, admin, onClose }: { item: Item; admin: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  const { confirm } = useDialogs()
  const [tongue, setTongue] = useState(mine)
  const [forced, setForced] = useState(false)
  const [deaf, setDeaf] = useState(false)
  const [busy, setBusy] = useState<number>() // of which one; 0 for a file
  const [error, setError] = useState('')
  const [said, setSaid] = useState('')
  const file = useRef<HTMLInputElement>(null)
  const q = useQuery({ queryKey: ['movies', 'words', item.id, tongue], queryFn: () => moviesApi.findWords(item.id, [tongue]), staleTime: 60_000, retry: false })
  const run = async (n: number, f: () => Promise<string>) => {
    setBusy(n)
    setError('')
    setSaid('')
    try {
      setSaid(await f())
      await qc.invalidateQueries({ queryKey: ['movies', 'item', item.id] })
    } catch (e) {
      setError(errorText(e))
    }
    setBusy(undefined)
  }
  const beside = item.file!.subtitles.filter((w) => w.beside)
  return (
    <Modal title={tr('Subtitles of {title}', { title: titleOf(item) })} onClose={onClose} wide>
      <div className="space-y-5 text-read">
        {beside.length > 0 && (
          <section aria-label={tr('Beside the film')}>
            <h3 className="mb-1 font-semibold">{tr('Beside the film')}</h3>
            <ul>
              {beside.map((w) => (
                <li key={w.n} className="flex min-h-11 items-center gap-2 border-b border-lift">
                  <span className="min-w-0 flex-1 break-words">{wordsName(w)}</span>
                  {q.data?.may && (
                    <IconButton
                      label={tr('Move {name} to the trash', { name: wordsName(w) })}
                      disabled={busy !== undefined}
                      onClick={async () => {
                        if (await confirm({ title: tr('Move these subtitles to the trash?'), message: wordsName(w), confirm: tr('Move to the trash'), danger: true })) await run(0, () => moviesApi.dropWords(item.id, w.n).then(() => tr('Moved to the trash')))
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </IconButton>
                  )}
                </li>
              ))}
            </ul>
          </section>
        )}
        <label className="block">
          <span className="mb-1 block text-faint">{tr('Language')}</span>
          <select className="field w-full" value={tongue} onChange={(e) => (setTongue(e.target.value), localStorage.setItem(KEY, e.target.value))}>
            {[...new Set([...TONGUES, tongue])].map((t) => (
              <option key={t} value={t}>
                {first(lang(t))}
              </option>
            ))}
          </select>
        </label>
        {q.isLoading ? (
          <Spinner className="m-3" />
        ) : !q.data ? (
          <LoadError query={q} />
        ) : !q.data.may ? (
          <p className="text-faint">{tr('You can’t change the folder this film is in, so you can’t add subtitles to it.')}</p>
        ) : null}
        {q.data?.may && (
          <>
            <section aria-label={tr('From a file')}>
              <h3 className="mb-2 font-semibold">{tr('From a file')}</h3>
              <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
                <input
                  ref={file}
                  type="file"
                  accept=".srt,.vtt,.ass,.ssa"
                  hidden
                  onChange={(e) => {
                    const f = e.target.files?.[0]
                    e.target.value = ''
                    if (f) void run(0, () => moviesApi.putWords(item.id, f, tongue, forced, deaf).then(() => tr('Added')))
                  }}
                />
                <Button busy={busy === 0} disabled={busy !== undefined} onClick={() => file.current?.click()}>
                  <Upload className="h-4 w-4" /> {tr('Choose a file')}
                </Button>
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={forced} onChange={(e) => setForced(e.target.checked)} /> {tr('Only what is said in another language')}
                </label>
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={deaf} onChange={(e) => setDeaf(e.target.checked)} /> {tr('For the deaf (SDH)')}
                </label>
              </div>
            </section>
            <section aria-label="OpenSubtitles">
              <h3 className="mb-1 font-semibold">OpenSubtitles</h3>
              {!q.data.on ? (
                <p className="text-faint">{admin ? tr('To look for subtitles here, put a key for OpenSubtitles.com in the settings of Movies, under Services.') : tr('An admin can turn on looking for subtitles at OpenSubtitles.com.')}</p>
              ) : !q.data.found.length ? (
                <p className="text-faint">{tr('Nothing found in this language.')}</p>
              ) : (
                <ul className="divide-y divide-lift">{q.data.found.map((f) => <Row key={f.file} f={f} busy={busy === f.file} off={busy !== undefined} onTake={() => run(f.file, () => moviesApi.takeWords(item.id, f).then((r) => trn(r.left, 'Added. {n} more can be taken today.', 'Added. {n} more can be taken today.')))} />)}</ul>
              )}
            </section>
          </>
        )}
        {said && (
          <p role="status" className="text-good">
            {said}
          </p>
        )}
        {error && (
          <p role="alert" className="text-bad">
            {error}
          </p>
        )}
      </div>
      <div className="mt-6 flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}

function Row({ f, busy, off, onTake }: { f: Found; busy: boolean; off: boolean; onTake: () => void }) {
  const about = [f.same && tr('made for this very file'), f.forced && tr('forced'), f.deaf && 'SDH', f.machine && tr('translated by a machine'), f.taken > 0 && tr('taken {n} times', { n: f.taken.toLocaleString(locale) }), f.by].filter(Boolean)
  return (
    <li className="flex items-center gap-3 py-2">
      <span className="min-w-0 flex-1">
        <span className="block break-words">{f.name || first(lang(f.lang))}</span>
        <span className={f.same ? 'block text-side text-good' : 'block text-side text-faint'}>{about.join(' · ')}</span>
      </span>
      <Button small busy={busy} disabled={off} aria-label={tr('Add {name}', { name: f.name })} onClick={onTake}>
        <Download className="h-4 w-4" /> {tr('Add')}
      </Button>
    </li>
  )
}
