import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import { Button, Field, Input, Spinner, errorText, useToast } from '../../components/ui'
import { booksApi, coverOnline, type BookDetail, type Found } from './api'
import { listed, tr } from '../../lib/i18n'

// Looking a book up in the catalogues the admins chose. The result chosen
// is set beside the form around it.
export default function FindOnline({ book, start, onChoose }: { book: BookDetail; start: { title: string; author: string; isbn: string }; onChoose: (f: Found) => void }) {
  const [q, setQ] = useState(start)
  const toast = useToast()
  const [using, setUsing] = useState(-1)
  const names = useQuery({ queryKey: ['books', 'lookup-sources'], queryFn: booksApi.lookupSources }).data
  const find = useMutation({ mutationFn: () => booksApi.lookup(book.id, q) })
  const submit = () => find.mutate()

  const use = async (f: Found, i: number) => {
    if (f.more) {
      setUsing(i)
      // Some give the rest apart; without it what is here is still good.
      const more = await booksApi.more(f.more).catch(() => null)
      setUsing(-1)
      if (more) f = { ...f, ...Object.fromEntries(Object.entries(more).filter(([, x]) => (Array.isArray(x) ? x.length : x))) }
      else toast(tr('{source} didn’t give the rest of the details', { source: f.source }), 'error')
    }
    onChoose(f)
  }
  const input = (k: keyof typeof q, label: string) => (
    <Field label={label}>
      <Input
        value={q[k]}
        onChange={(e) => setQ({ ...q, [k]: e.target.value })}
        onKeyDown={(e) => {
          if (e.key !== 'Enter') return
          e.preventDefault() // it is inside the details' form
          submit()
        }}
      />
    </Field>
  )

  return (
    <section aria-label={tr('Find online')} className="space-y-3 rounded-control bg-lift/50 p-3">
      <div className="grid gap-3 sm:grid-cols-3 lg:grid-cols-1">
        {input('title', tr('Title to find'))}
        {input('author', tr('Author to find'))}
        {input('isbn', 'or ISBN')}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-side text-faint">{names && (names.length ? tr('Sends only this to {x}. With an ISBN, that is used instead of the title{x2}.', { x: listed(names), x2: names.includes('Audible') ? tr(', except on Audible') : '' }) : tr('An admin has turned off every place to look.'))}</p>
        <Button type="button" onClick={submit} busy={find.isPending}>
          <Search className="h-4 w-4" /> {tr('Search')}
        </Button>
      </div>
      {find.isPending && <Spinner className="mx-auto" />}
      {find.isError && (
        <p role="alert" className="text-read text-bad">
          {errorText(find.error)}
        </p>
      )}
      {find.data?.failed.map((f) => (
        <p key={f.source} role="status" className="text-read text-warn">
          {f.busy ? tr('{source} takes no more questions for now.{x}', { source: f.source, x: f.key ? tr(' An admin can add a free key under Library folders.') : '' }) : tr('{source} didn’t answer. Try again in a moment.', { source: f.source })}
        </p>
      ))}
      {find.data && !find.data.results.length && <p className="text-read text-faint">{tr('Nothing found. Try fewer words, or only the title.')}</p>}
      {!!find.data?.results.length && (
        <ul className="max-h-96 divide-y divide-lift overflow-y-auto">
          {find.data.results.map((f, i) => (
            <li key={i} className="flex gap-3 py-3 text-read">
              <div className="h-24 w-16 shrink-0 overflow-hidden rounded-mark bg-lift">
                {f.cover && <img src={coverOnline(f.cover)} alt="" loading="lazy" className="h-full w-full object-contain" onError={(e) => (e.currentTarget.style.display = 'none')} />}
              </div>
              <div className="min-w-0 flex-1">
                <p className="font-medium break-words">{f.title}</p>
                <p className="text-soft">{f.authors.join(', ')}</p>
                {f.narrator && <p className="text-side text-soft">{tr('Audiobook, read by {narrator}', { narrator: f.narrator })}</p>}
                <p className="text-side text-faint">{[f.year, f.publisher, f.language, f.isbn, f.series && `${f.series}${f.seriesIndex ? ` ${f.seriesIndex}` : ''}`].filter(Boolean).join(' · ')}</p>
                {f.description && <p className="mt-1 line-clamp-2 text-side text-faint">{f.description}</p>}
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button type="button" small busy={using === i} disabled={using >= 0} onClick={() => use(f, i)}>
                    {tr('Compare')}
                  </Button>
                  <span className="text-side text-faint">{f.source}</span>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
