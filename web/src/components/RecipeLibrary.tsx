import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CalendarDays, ChefHat, Clock, Link2, Package, Search, Users, X } from 'lucide-react'
import { MEAL_PLAN_FILE, isMealPlan, newMealPlan } from '../lib/mealplan'
import { isPantry } from '../lib/cooklang'
import { api, rawUrl, thumbUrl, type Entry } from '../api'
import { allTokens, formatMinutes, isCook, metaList, metaString, parseRecipe, servingsOf, times, titleFrom } from '../lib/cooklang'
import { fold } from '../lib/fold'
import { joinRelative } from '../lib/format'
import { Button, Field, Input, Modal, Spinner, cx, errorText, useToast } from './ui'

// The recipes in a folder and the folders inside it, as cards with their
// photo, time and tags, found by name, tag or ingredient.

export interface Card {
  dir: string // relative to the folder shown
  name: string
  title: string
  tags: string[]
  ingredients: string[]
  minutes: number | null
  servings: string
  serves: number | null // the servings, as a number
  photo: string | null
  words: string // everything searched, folded (no capitals or accents)
}

const MAX_FOLDERS = 40
const MAX_RECIPES = 400
const MAX_SIZE = 512 << 10

const join = (a: string, b: string) => (a ? `${a}/${b}` : b)
const IMG_RE = /^(.*?)\.(jpe?g|png|webp|avif|gif)$/i

// A recipe's `image:` written as a path next to it ("photos/bread.jpg"), as a
// path inside the library folder; null for web addresses, absolute paths and
// paths that leave the library folder.
export function metaPhoto(dir: string, value: string): string | null {
  const v = value.trim()
  if (!v || /^[a-z][a-z0-9+.-]*:/i.test(v) || /^[/\\]/.test(v) || v.includes('\\') || !/\.(jpe?g|png|webp|avif|gif|heic|heif|tiff?)$/i.test(v.split(/[?#]/)[0])) return null
  try {
    const p = joinRelative(dir, v)
    return p ? p : null
  } catch {
    return null // a malformed %-escape
  }
}

export async function load(disk: string, path: string, entries: Entry[], signal: AbortSignal): Promise<Card[]> {
  const folders: { dir: string; entries: Entry[] }[] = [{ dir: '', entries }]
  const subs = entries.filter((e) => e.isDir && !e.name.startsWith('.')).slice(0, MAX_FOLDERS)
  await Promise.all(
    subs.map((d) =>
      api
        .list(disk, join(path, d.name))
        .then((l) => folders.push({ dir: d.name, entries: l.entries }))
        .catch(() => {}),
    ),
  )
  const todo: { dir: string; e: Entry; photo: string | null }[] = []
  for (const f of folders) {
    const photos = new Map<string, string>()
    for (const e of f.entries) {
      const m = !e.isDir && e.name.match(IMG_RE)
      if (m && !/\.\d+$/.test(m[1])) photos.set(m[1].toLowerCase(), e.name)
    }
    for (const e of f.entries) {
      if (e.isDir || !isCook(e.name) || e.size > MAX_SIZE) continue
      const photo = photos.get(e.name.replace(/\.cook$/i, '').toLowerCase())
      todo.push({ dir: f.dir, e, photo: photo ? join(f.dir, photo) : null })
    }
  }
  todo.splice(MAX_RECIPES)
  const out: Card[] = []
  let next = 0
  const worker = async () => {
    while (next < todo.length) {
      const t = todo[next++]
      try {
        const res = await fetch(rawUrl(disk, join(path, join(t.dir, t.e.name))), { signal, credentials: 'same-origin' })
        if (!res.ok) continue
        const r = parseRecipe(await res.text())
        const tags = metaList(r.meta, 'tags')
        const ingredients = [...new Set(allTokens(r).flatMap((x) => (x.t === 'ing' ? [x.name] : [])))]
        const title = titleFrom(r, t.e.name)
        const s = servingsOf(r)
        out.push({
          dir: t.dir,
          name: t.e.name,
          title,
          tags,
          ingredients,
          minutes: times(r).total,
          servings: s ? `${s.range.lo === s.range.hi ? s.range.lo : `${s.range.lo}–${s.range.hi}`}${s.unit ? ' ' + s.unit : ''}` : '',
          serves: s ? s.range.lo : null,
          photo: t.photo ?? metaPhoto(t.dir, metaString(r.meta, 'image', 'picture')),
          words: fold([title, t.dir, ...tags, ...ingredients].join('\n')),
        })
      } catch (e) {
        if (signal.aborted) throw e
      }
    }
  }
  await Promise.all(Array.from({ length: 6 }, worker))
  return out.sort((a, b) => a.title.localeCompare(b.title, undefined, { sensitivity: 'base', numeric: true }))
}

const PANTRY_TEMPLATE = `# What you have at home, by Cooklang's pantry format. Shopping lists tick these off.
# Write a name alone, or with how much: name = "quantity%unit". An amount of 0 means none left.

# For example:
#   salt
#   olive_oil = "1%l"
#   eggs = { quantity = "6", expire = "2027-01-20" }

[pantry]

[fridge]
`

export default function RecipeLibrary(props: {
  disk: string
  path: string
  entries: Entry[]
  canWrite: boolean
  onOpen: (dir: string, name: string) => void
  onImported: (name: string) => void
}) {
  const { disk, path, entries } = props
  // Asked again when the folder's listing changes.
  const sig = entries.map((e) => `${e.name}:${e.mtime}:${e.size}`).join('|')
  const q = useQuery({ queryKey: ['recipes', disk, path, sig], queryFn: ({ signal }) => load(disk, path, entries, signal), staleTime: 60_000 })
  const [text, setText] = useState('')
  const [tag, setTag] = useState<string | null>(null)
  const [importing, setImporting] = useState(false)

  const cards = q.data ?? []
  const toast = useToast()
  const planFile = entries.find((e) => !e.isDir && isMealPlan(e.name))?.name
  const pantryFile = entries.find((e) => !e.isDir && isPantry(e.name))?.name
  // Opens the folder's meal plan or pantry, made first if there is none.
  const openOrMake = async (have: string | undefined, name: string, content: string) => {
    if (have) return props.onOpen('', have)
    try {
      await api.newFile(disk, path, name, content)
      props.onImported(name)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  const tags = useMemo(() => {
    const n = new Map<string, { label: string; count: number }>()
    for (const c of cards)
      for (const t of c.tags) {
        const k = t.toLowerCase()
        const v = n.get(k)
        if (v) v.count++
        else n.set(k, { label: t, count: 1 })
      }
    const all = [...n.entries()].sort((a, b) => b[1].count - a[1].count || a[0].localeCompare(b[0]))
    // With many tags, only those that gather two recipes or more.
    return (all.length > 12 ? all.filter(([, v]) => v.count > 1) : all).slice(0, 24)
  }, [cards])
  const words = fold(text).split(/\s+/).filter(Boolean)
  const shown = cards.filter((c) => (!tag || c.tags.some((t) => t.toLowerCase() === tag)) && words.every((w) => c.words.includes(w)))

  return (
    <div className="p-3">
      <div className="flex flex-wrap items-center gap-2">
        <label className="relative min-w-0 flex-1 basis-full sm:basis-56">
          <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-slate-500" />
          <input
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Find by name, tag or ingredient…"
            aria-label="Find recipes"
            className="h-10 w-full rounded-lg border border-slate-700 bg-slate-900 pr-3 pl-9 text-base outline-none focus:border-sky-500 sm:text-sm"
          />
        </label>
        {(planFile || props.canWrite) && (
          <Button onClick={() => openOrMake(planFile, MEAL_PLAN_FILE, newMealPlan())} title="Choose recipes for the days of the week, with one shopping list">
            <CalendarDays className="h-4 w-4" /> Meal plan
          </Button>
        )}
        {(pantryFile || props.canWrite) && (
          <Button onClick={() => openOrMake(pantryFile, 'pantry.conf', PANTRY_TEMPLATE)} title="What you have at home, ticked off on shopping lists">
            <Package className="h-4 w-4" /> Pantry
          </Button>
        )}
        {props.canWrite && (
          <Button onClick={() => setImporting(true)}>
            <Link2 className="h-4 w-4" /> Import from a link
          </Button>
        )}
      </div>
      {tags.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1.5" role="group" aria-label="Tags">
          {tags.map(([k, v]) => (
            <button
              key={k}
              aria-pressed={tag === k}
              onClick={() => setTag(tag === k ? null : k)}
              className={cx('rounded-full px-2.5 py-0.5 text-xs', tag === k ? 'bg-sky-700 text-white' : 'bg-slate-800 text-slate-300 hover:bg-slate-700')}
            >
              {v.label} <span className="opacity-60">{v.count}</span>
            </button>
          ))}
        </div>
      )}

      {q.isLoading && (
        <div className="flex justify-center p-10">
          <Spinner className="h-7 w-7" />
        </div>
      )}
      {q.isError && <p className="p-6 text-center text-red-400">{errorText(q.error)}</p>}
      {q.data && (
        <p className="mt-3 text-xs text-slate-500">
          {shown.length === cards.length ? `${cards.length} ${cards.length === 1 ? 'recipe' : 'recipes'}` : `${shown.length} of ${cards.length} recipes`}
          {cards.length > 0 && ', here and in the folders inside'}
          {(cards.length >= MAX_RECIPES || entries.filter((e) => e.isDir && !e.name.startsWith('.')).length > MAX_FOLDERS) &&
            `. Only the first ${MAX_RECIPES} recipes and ${MAX_FOLDERS} folders are read; open a folder to see the rest`}
        </p>
      )}
      {q.data && cards.length === 0 && <p className="p-10 text-center text-slate-400">No recipes (.cook files) here yet.</p>}
      <ul className="mt-2 grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-3">
        {shown.map((c) => (
          <li key={`${c.dir}/${c.name}`}>
            <button onClick={() => props.onOpen(c.dir, c.name)} className="group block w-full overflow-hidden rounded-xl border border-slate-800 bg-slate-900 text-left hover:border-slate-600">
              <div className="flex aspect-[4/3] items-center justify-center bg-slate-800">
                {c.photo ? (
                  <img src={thumbUrl(disk, join(path, c.photo))} alt="" loading="lazy" className="h-full w-full object-cover" />
                ) : (
                  <ChefHat className="h-10 w-10 text-slate-600" />
                )}
              </div>
              <div className="p-2.5">
                <p className="line-clamp-2 font-medium text-slate-100 group-hover:text-slate-50">{c.title}</p>
                <p className="mt-1 flex flex-wrap gap-x-3 text-xs text-slate-400">
                  {c.minutes !== null && (
                    <span className="flex items-center gap-1">
                      <Clock className="h-3 w-3" />
                      {formatMinutes(c.minutes)}
                    </span>
                  )}
                  {c.servings && (
                    <span className="flex items-center gap-1">
                      <Users className="h-3 w-3" />
                      {c.servings}
                    </span>
                  )}
                </p>
                {c.dir && <p className="mt-1 truncate text-xs text-slate-500">{c.dir}</p>}
                {c.tags.length > 0 && <p className="mt-1 truncate text-xs text-sky-300/80">{c.tags.slice(0, 4).join(' · ')}</p>}
              </div>
            </button>
          </li>
        ))}
      </ul>
      {importing && (
        <ImportDialog
          disk={disk}
          dir={path}
          onClose={() => setImporting(false)}
          onDone={(name) => {
            setImporting(false)
            props.onImported(name)
          }}
        />
      )}
    </div>
  )
}

export function ImportDialog({ disk, dir, onClose, onDone }: { disk: string; dir: string; onClose: () => void; onDone: (name: string) => void }) {
  const [url, setUrl] = useState('')
  const [photo, setPhoto] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const toast = useToast()
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const r = await api.importRecipe(disk, dir, url.trim(), photo)
      toast(`Saved as ${r.name}${r.photo ? ', with its photo' : ''}`)
      onDone(r.name)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title="Import a recipe" onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <p className="text-sm text-slate-400">Paste the link of a recipe page. Most recipe sites describe their recipes in a way Browsy can read; it saves the recipe here as a .cook file.</p>
        <Field label="Link">
          <Input autoFocus type="url" required placeholder="https://…" value={url} onChange={(e) => setUrl(e.target.value)} />
        </Field>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={photo} onChange={(e) => setPhoto(e.target.checked)} className="accent-sky-500" />
          Save its photo too
        </label>
        {error && (
          <p className="flex items-start gap-2 text-sm text-red-400" role="alert">
            <X className="mt-0.5 h-4 w-4 shrink-0" />
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!url.trim()}>
            Import
          </Button>
        </div>
      </form>
    </Modal>
  )
}
