import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import { Button, Field, Input, Spinner, errorText, useToast } from '../../components/ui'
import { booksApi, coverOnline, type BookDetail, type Found } from './api'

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
      else toast(`${f.source} didn’t give the rest of the details`, 'error')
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
    <section aria-label="Find online" className="space-y-3 rounded-lg border border-slate-700 p-3">
      <div className="grid gap-3 sm:grid-cols-3 lg:grid-cols-1">
        {input('title', 'Title to find')}
        {input('author', 'Author to find')}
        {input('isbn', 'or ISBN')}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-slate-400">{names && (names.length ? `Sends only this to ${new Intl.ListFormat('en').format(names)}. With an ISBN, that is used instead of the title${names.includes('Audible') ? ', except on Audible' : ''}.` : 'An admin has turned off every place to look.')}</p>
        <Button type="button" onClick={submit} busy={find.isPending}>
          <Search className="h-4 w-4" /> Search
        </Button>
      </div>
      {find.isPending && <Spinner className="mx-auto" />}
      {find.isError && (
        <p role="alert" className="text-sm text-red-400">
          {errorText(find.error)}
        </p>
      )}
      {find.data?.failed.map((f) => (
        <p key={f.source} role="status" className="text-sm text-amber-300">
          {f.busy ? `${f.source} takes no more questions for now.${f.key ? ' An admin can add a free key under Library folders.' : ''}` : `${f.source} didn’t answer. Try again in a moment.`}
        </p>
      ))}
      {find.data && !find.data.results.length && <p className="text-sm text-slate-400">Nothing found. Try fewer words, or only the title.</p>}
      {!!find.data?.results.length && (
        <ul className="max-h-96 divide-y divide-slate-800 overflow-y-auto">
          {find.data.results.map((f, i) => (
            <li key={i} className="flex gap-3 py-3 text-sm">
              <div className="h-24 w-16 shrink-0 overflow-hidden rounded bg-slate-800">
                {f.cover && <img src={coverOnline(f.cover)} alt="" loading="lazy" className="h-full w-full object-contain" onError={(e) => (e.currentTarget.style.display = 'none')} />}
              </div>
              <div className="min-w-0 flex-1">
                <p className="font-medium break-words">{f.title}</p>
                <p className="text-slate-300">{f.authors.join(', ')}</p>
                {f.narrator && <p className="text-xs text-slate-300">Audiobook, read by {f.narrator}</p>}
                <p className="text-xs text-slate-400">{[f.year, f.publisher, f.language, f.isbn, f.series && `${f.series}${f.seriesIndex ? ` ${f.seriesIndex}` : ''}`].filter(Boolean).join(' · ')}</p>
                {f.description && <p className="mt-1 line-clamp-2 text-xs text-slate-400">{f.description}</p>}
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button type="button" className="min-h-9 py-1" busy={using === i} disabled={using >= 0} onClick={() => use(f, i)}>
                    Compare
                  </Button>
                  <span className="text-xs text-slate-500">{f.source}</span>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
