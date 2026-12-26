import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { copyText } from '../lib/clipboard'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarPlus, ChefHat, Copy, Minus, Package, Plus, Search, Trash2, X } from 'lucide-react'
import { api, ApiError, type Entry, type FileSource } from '../api'
import {
  addToPantry,
  allItems,
  combinedList,
  inPantry,
  isPantry,
  pantryAmount,
  parsePantry,
  parseRecipe,
  pantrySet,
  servingsOf,
  shoppingText,
  titleFrom,
  type ListEntry,
  type Pantry,
  type Recipe,
  type UnitSystem,
} from '../lib/cooklang'
import { joinPath, joinRelative } from '../lib/format'
import {
  addDays,
  dayDate,
  fromIso,
  fullWeek,
  isoDate,
  mealsOf,
  mondayOf,
  newWeek,
  parseMealPlan,
  serializeMealPlan,
  type MealPlan,
  type PlanMeal,
  type PlanWeek,
} from '../lib/mealplan'
import RecipeView, { IngredientRow, type PantryProp, type RecipeImages } from './RecipeView'
import { load as loadRecipes, type Card } from './RecipeLibrary'
import { fold } from '../lib/fold'
import { Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'

// Recipes with what's around them in the folder: the pantry (pantry.conf),
// which ticks off shopping lists, and the meal plan (Meal plan.md), a week of
// recipes with one shopping list.

// Where the files are, and what can be done with them: given for a disk's
// folder when signed in; left out on share links (read only).
export interface KitchenCtx {
  disk: string
  canWrite: boolean
  onChanged: () => void // the folder's files changed
  open: (dir: string, name: string) => void // open a file in a folder inside this one
}

export interface Folder {
  source: FileSource
  dir: string
  files: Entry[]
  onNavigate: (name: string) => void
}

const UNITS_KEY = 'browsy.recipe.units'
const PANTRY = 'pantry.conf'
const parentOf = (dir: string) => (dir.includes('/') ? dir.slice(0, dir.lastIndexOf('/')) : '')
const readUnits = (): UnitSystem => {
  try {
    const v = localStorage.getItem(UNITS_KEY)
    return v === 'metric' || v === 'us' ? v : 'original'
  } catch {
    return 'original'
  }
}

// ---------- Pantry ----------

// The nearest pantry.conf: in this folder, or (signed in) up to three folders up.
async function findPantry(folder: Folder, kitchen?: KitchenCtx): Promise<string | null> {
  const here = folder.files.find((f) => isPantry(f.name))
  if (here) return joinPath(folder.dir, here.name)
  if (!kitchen) return null
  let dir = folder.dir
  for (let i = 0; i < 3 && dir; i++) {
    dir = parentOf(dir)
    try {
      const l = await api.list(kitchen.disk, dir)
      const f = l.entries.find((e) => !e.isDir && isPantry(e.name))
      if (f) return joinPath(dir, f.name)
    } catch {
      return null
    }
  }
  return null
}

export function usePantry(folder: Folder, kitchen?: KitchenCtx): PantryProp & { path: string | null } {
  const qc = useQueryClient()
  const toast = useToast()
  const scope = kitchen?.disk ?? 'link'
  const hasHere = folder.files.some((f) => isPantry(f.name))
  const where = useQuery({ queryKey: ['pantry-path', scope, folder.dir, hasHere], queryFn: () => findPantry(folder, kitchen), staleTime: 60_000 })
  const path = where.data ?? null
  const content = useQuery({
    queryKey: ['pantry', scope, path],
    enabled: !!path,
    staleTime: 10_000,
    queryFn: async ({ signal }) => {
      const r = await fetch(folder.source.raw(path!), { signal, credentials: 'same-origin' })
      return r.ok ? r.text() : ''
    },
  })
  const items: Pantry | null = useMemo(() => (content.data ? pantrySet(parsePantry(content.data)) : null), [content.data])

  const add = useCallback(
    async (name: string) => {
      if (!kitchen) return
      const file = path ?? joinPath(folder.dir, PANTRY)
      const dir = parentOf(file)
      try {
        // Read, add, save; if someone saved in between, again on what they saved.
        for (let attempt = 0; ; attempt++) {
          let doc: { content: string; etag: string } | null = null
          try {
            doc = await api.textGet(kitchen.disk, file)
          } catch (e) {
            if (!(e instanceof ApiError && e.status === 404)) throw e
          }
          try {
            if (doc) await api.textSave(kitchen.disk, file, addToPantry(doc.content, name), doc.etag)
            else await api.newFile(kitchen.disk, dir, PANTRY, addToPantry('', name))
            break
          } catch (e) {
            if (!(e instanceof ApiError && e.status === 409) || attempt >= 2) throw e
          }
        }
        toast(`Added ${name} to the pantry`)
        await qc.invalidateQueries({ queryKey: ['pantry-path', scope] })
        await qc.invalidateQueries({ queryKey: ['pantry', scope] })
        kitchen.onChanged()
      } catch (e) {
        toast(errorText(e), 'error')
      }
    },
    [kitchen, path, folder.dir, qc, scope, toast],
  )
  return { items, add: kitchen?.canWrite ? add : undefined, path }
}

// A recipe, with its folder's pantry ticking off the shopping list.
export function RecipeWithPantry(props: { text: string; name: string; images?: RecipeImages; resolve?: (href: string) => string; folder: Folder; kitchen?: KitchenCtx }) {
  const pantry = usePantry(props.folder, props.kitchen)
  const key = props.kitchen ? `${props.kitchen.disk}/${joinPath(props.folder.dir, props.name)}` : undefined
  return <RecipeView key={key ?? props.name} text={props.text} name={props.name} images={props.images} resolve={props.resolve} pantry={pantry} scheduleKey={key} />
}

// pantry.conf as a list, section by section.
export function PantryView({ text }: { text: string }) {
  const items = useMemo(() => parsePantry(text), [text])
  const sections = useMemo(() => {
    const m = new Map<string, typeof items>()
    for (const it of items) m.set(it.section, [...(m.get(it.section) ?? []), it])
    return [...m.entries()]
  }, [items])
  const today = isoDate(new Date())
  return (
    <div className="h-full overflow-auto bg-slate-950 px-4 pb-[calc(1rem+env(safe-area-inset-bottom))] text-slate-200">
      <div className="mx-auto max-w-3xl pt-4">
        <h1 className="flex items-center gap-2 text-2xl font-semibold text-slate-50">
          <Package className="h-6 w-6 text-emerald-400" /> Pantry
        </h1>
        <p className="mt-1 text-sm text-slate-400">What’s at home. Shopping lists of the recipes in this folder tick these off. Edit the file to change it.</p>
        {!items.length && <p className="mt-8 text-slate-400">Nothing in the pantry yet. Add things from a recipe’s shopping list, or write them in the file.</p>}
        {sections.map(([sec, list]) => (
          <section key={sec} className="mt-5">
            <h2 className="mb-2 text-lg font-semibold text-amber-200 capitalize">{sec || 'Pantry'}</h2>
            <ul className="grid gap-1 sm:grid-cols-2">
              {list.map((it, i) => {
                const none = /^0+([.,]0*)?$/.test(it.quantity.split('%')[0].trim())
                const expired = !!it.expire && /^\d{4}-\d{2}-\d{2}$/.test(it.expire) && it.expire < today
                return (
                  <li key={i} className="flex items-baseline gap-2 rounded-lg bg-slate-900 px-3 py-2">
                    <span className={cx('min-w-0 flex-1', none && 'text-slate-500 line-through')}>{it.name.replace(/_/g, ' ')}</span>
                    {it.quantity && <span className="text-sm text-amber-200 tabular-nums">{pantryAmount(it.quantity)}</span>}
                    {it.expire && <span className={cx('text-xs', expired ? 'text-red-400' : 'text-slate-500')}>{expired ? 'expired ' : 'until '}{it.expire}</span>}
                  </li>
                )
              })}
            </ul>
          </section>
        ))}
      </div>
    </div>
  )
}

// ---------- Meal plan ----------

const ticksKey = (k: string) => `browsy.mealplan.ticks:${k}`
function readTicks(k: string): { have: string[]; unhave: string[] } {
  try {
    const v = JSON.parse(localStorage.getItem(ticksKey(k)) || '{}')
    return { have: Array.isArray(v.have) ? v.have : [], unhave: Array.isArray(v.unhave) ? v.unhave : [] }
  } catch {
    return { have: [], unhave: [] }
  }
}

const shortDate = (d: Date) => d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
const weekLabel = (w: PlanWeek) => (w.start ? `Week of ${fromIso(w.start).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' })}` : w.heading || 'This week')
const normalize = (p: MealPlan): MealPlan => ({ ...p, weeks: (p.weeks.length ? p.weeks : [newWeek(mondayOf(new Date()))]).map(fullWeek) })

function currentWeek(weeks: PlanWeek[], monday: string): number {
  let best = -1
  weeks.forEach((w, i) => {
    if (w.start && w.start >= monday && (best < 0 || w.start < weeks[best].start!)) best = i
  })
  return best >= 0 ? best : weeks.length - 1
}

type Loaded = { recipe: Recipe; title: string } | null | undefined // null: not found

export function MealPlanView({ text, name, folder, kitchen, onSaved }: { text: string; name: string; folder: Folder; kitchen?: KitchenCtx; onSaved?: (text: string) => void }) {
  const toast = useToast()
  const dialogs = useDialogs()
  const path = joinPath(folder.dir, name)
  // Signed in, the file is read with its version, so a save can't overwrite someone else's.
  const docQ = useQuery({ queryKey: ['mealplan', kitchen?.disk, path], enabled: !!kitchen, queryFn: () => api.textGet(kitchen!.disk, path), staleTime: Infinity, gcTime: 0 })
  const [doc, setDoc] = useState<{ content: string; etag: string } | null>(null)
  useEffect(() => {
    if (docQ.data) setDoc({ content: docQ.data.content, etag: docQ.data.etag })
  }, [docQ.data])
  const content = doc?.content ?? text
  const canWrite = !!kitchen?.canWrite && !!doc && docQ.data?.canWrite !== false
  const plan = useMemo(() => normalize(parseMealPlan(content)), [content])
  const [saving, setSaving] = useState(false)

  const change = async (op: (p: MealPlan) => MealPlan) => {
    if (!kitchen || !doc) return
    setSaving(true)
    let cur = doc
    try {
      for (let attempt = 0; ; attempt++) {
        const next = serializeMealPlan(op(normalize(parseMealPlan(cur.content))))
        setDoc({ ...cur, content: next })
        try {
          const r = await api.textSave(kitchen.disk, path, next, cur.etag)
          setDoc({ content: next, etag: r.etag })
          onSaved?.(next)
          break
        } catch (e) {
          if (!(e instanceof ApiError && e.status === 409) || attempt >= 2) throw e
          // Changed elsewhere meanwhile: the change again, on what is there now.
          const fresh = await api.textGet(kitchen.disk, path)
          cur = { content: fresh.content, etag: fresh.etag }
        }
      }
      kitchen.onChanged()
    } catch (e) {
      toast(errorText(e), 'error')
      setDoc(cur)
    } finally {
      setSaving(false)
    }
  }

  // The recipes the plan names, read once each.
  const paths = useMemo(() => [...new Set(mealsOf(plan.weeks).map((m) => m.path))], [plan])
  const results = useQueries({
    queries: paths.map((p) => ({
      queryKey: ['mealplan-recipe', kitchen?.disk ?? 'link', folder.dir, p],
      staleTime: 30_000,
      queryFn: async ({ signal }: { signal: AbortSignal }): Promise<Loaded> => {
        let rel: string | null = null
        try {
          rel = joinRelative(folder.dir, p)
        } catch {
          return null
        }
        if (rel === null) return null
        const r = await fetch(folder.source.raw(rel), { signal, credentials: 'same-origin' })
        if (!r.ok) return null
        const recipe = parseRecipe(await r.text())
        return { recipe, title: titleFrom(recipe, p.split('/').pop() || p) }
      },
    })),
  })
  const recipes = new Map<string, Loaded>(paths.map((p, i) => [p, results[i]?.data]))

  // Which weeks the shopping list is for at first: this week's, or the next
  // one planned, or the last when all are past.
  const thisMonday = isoDate(mondayOf(new Date()))
  const [listFor, setListFor] = useState<number | 'all' | null>(null)
  const defaultWeek = currentWeek(plan.weeks, thisMonday)
  const chosen = listFor === 'all' ? plan.weeks : [plan.weeks[Math.min(listFor ?? defaultWeek, plan.weeks.length - 1)]]
  const [sys, setSys] = useState<UnitSystem>(readUnits)
  const chooseSys = (s: UnitSystem) => {
    setSys(s)
    try {
      localStorage.setItem(UNITS_KEY, s)
    } catch {
      /* fine */
    }
  }
  const pantry = usePantry(folder, kitchen)
  const meals = mealsOf(chosen)
  const list = useMemo(() => {
    const parts = meals.flatMap((m) => {
      const r = recipes.get(m.path)
      if (!r) return []
      const base = servingsOf(r.recipe)
      const k = base && m.servings ? m.servings / base.range.lo : 1
      return [{ title: r.title, items: allItems(r.recipe), k }]
    })
    return combinedList(parts, sys)
  }, [JSON.stringify(meals), results.map((r) => r.dataUpdatedAt).join(), sys])
  const missing = meals.filter((m) => recipes.get(m.path) === null)

  // By the week's date: weeks move up when an old one is removed.
  const tickScope = `${kitchen?.disk ?? 'link'}:${path}:${listFor === 'all' ? 'all' : (chosen[0].start ?? listFor ?? defaultWeek)}`
  const [ticks, setTicks] = useState(() => readTicks(tickScope))
  useEffect(() => setTicks(readTicks(tickScope)), [tickScope])
  const saveTicks = (t: { have: string[]; unhave: string[] }) => {
    setTicks(t)
    try {
      localStorage.setItem(ticksKey(tickScope), JSON.stringify(t))
    } catch {
      /* kept for now */
    }
  }
  const pantryOf = (e: ListEntry) => inPantry(pantry.items, e.name)
  const had = (e: ListEntry) => (pantryOf(e) ? !ticks.unhave.includes(e.key) : ticks.have.includes(e.key))
  const flip = (e: ListEntry) => {
    const k = pantryOf(e) ? 'unhave' : 'have'
    const arr = ticks[k].includes(e.key) ? ticks[k].filter((x) => x !== e.key) : [...ticks[k], e.key]
    saveTicks({ ...ticks, [k]: arr })
  }
  const listLabel = listFor === 'all' ? 'All weeks' : weekLabel(chosen[0])
  const copyList = () =>
    void copyText(shoppingText('Shopping list', list.filter((e) => !had(e)), listLabel)).then((ok) => (ok ? toast(list.some(had) ? 'Copied what you don’t have yet' : 'Shopping list copied') : toast('Copying was not allowed', 'error')))

  const [adding, setAdding] = useState<{ w: number; d: number } | null>(null)
  const openRecipe = (p: string) => {
    let rel: string | null = null
    try {
      rel = joinRelative('', p)
    } catch {
      return
    }
    if (rel === null) return
    const i = rel.lastIndexOf('/')
    if (i < 0) folder.onNavigate(rel)
    else kitchen?.open(rel.slice(0, i), rel.slice(i + 1))
  }
  const todayIso = isoDate(new Date())
  // A plan of many weeks opens at the current one.
  const current = useRef<HTMLElement>(null)
  const ready = !kitchen || !!doc
  useEffect(() => {
    if (ready && defaultWeek > 0) current.current?.scrollIntoView({ block: 'start' })
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when it opens
  }, [ready])

  if (kitchen && docQ.isLoading) return <Spinner className="m-10 h-8 w-8" />

  return (
    <div className="h-full overflow-auto bg-slate-950 px-4 pb-[calc(1rem+env(safe-area-inset-bottom))] text-slate-200">
      <div className="mx-auto max-w-6xl pt-4">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="flex-1 text-2xl font-semibold text-slate-50">{plan.title || 'Meal plan'}</h1>
          {saving && <Spinner className="h-4 w-4" />}
          {kitchen && !canWrite && <span className="text-xs text-slate-500">Read only</span>}
        </div>
        {plan.head.length > 0 && <p className="mt-1 text-sm whitespace-pre-line text-slate-400">{plan.head.join('\n')}</p>}

        {plan.weeks.map((w, wi) => {
          const monday = w.start ? fromIso(w.start) : null
          const hasMeals = w.days.some((d) => d.items.length)
          return (
            <section key={wi} ref={wi === defaultWeek ? current : undefined} className="mt-5 scroll-mt-4" aria-label={weekLabel(w)}>
              <div className="mb-2 flex items-center gap-2">
                <h2 className="flex-1 text-lg font-semibold text-slate-100">{weekLabel(w)}</h2>
                {canWrite && plan.weeks.length > 1 && (
                  <button
                    title="Remove this week from the plan"
                    aria-label={`Remove ${weekLabel(w)}`}
                    onClick={async () => {
                      if (hasMeals && !(await dialogs.confirm({ title: 'Remove this week?', message: `${weekLabel(w)} and its meals leave the plan.`, confirm: 'Remove', danger: true }))) return
                      change((p) => ({ ...p, weeks: p.weeks.filter((_, i) => i !== wi) }))
                    }}
                    className="rounded p-1.5 text-slate-500 hover:bg-slate-800 hover:text-slate-200"
                  >
                    <Trash2 className="h-4 w-4" />
                  </button>
                )}
              </div>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4 xl:grid-cols-7">
                {w.days.map((d, di) => {
                  const date = dayDate(w, d)
                  const today = date && isoDate(date) === todayIso
                  return (
                    <div key={di} className={cx('flex min-w-0 flex-col rounded-xl border bg-slate-900 p-2', today ? 'border-sky-600' : 'border-slate-800')}>
                      <p className="mb-1 flex items-baseline gap-1.5 px-1 text-sm">
                        <span className={cx('font-semibold', today ? 'text-sky-300' : 'text-slate-200')}>{d.heading}</span>
                        {date && <span className="text-xs text-slate-500">{shortDate(date)}</span>}
                      </p>
                      <ul className="flex-1 space-y-1">
                        {d.items.map((it, ii) =>
                          it.kind === 'text' ? (
                            <li key={ii} className="px-1 text-sm text-slate-400">
                              {it.raw.replace(/^\s*[-*+]\s+/, '')}
                            </li>
                          ) : (
                            <MealRow
                              key={ii}
                              meal={it}
                              loaded={recipes.get(it.path)}
                              canWrite={canWrite}
                              onOpen={() => openRecipe(it.path)}
                              onServings={(n) =>
                                change((p) => {
                                  const m = p.weeks[wi]?.days[di]?.items[ii]
                                  if (m?.kind === 'meal' && m.path === it.path) m.servings = n
                                  return p
                                })
                              }
                              onRemove={() =>
                                change((p) => {
                                  const items = p.weeks[wi]?.days[di]?.items
                                  if (items?.[ii]?.kind === 'meal' && (items[ii] as PlanMeal).path === it.path) items.splice(ii, 1)
                                  return p
                                })
                              }
                            />
                          ),
                        )}
                      </ul>
                      {canWrite && (
                        <button
                          onClick={() => setAdding({ w: wi, d: di })}
                          aria-label={`Add a recipe on ${d.heading}`}
                          className="mt-1 flex items-center justify-center gap-1 rounded-lg border border-dashed border-slate-700 py-1 text-xs text-slate-400 hover:border-slate-500 hover:text-slate-200"
                        >
                          <Plus className="h-3.5 w-3.5" /> Add
                        </button>
                      )}
                    </div>
                  )
                })}
              </div>
              {monday && wi === plan.weeks.length - 1 && canWrite && (
                <div className="mt-2 flex flex-wrap gap-x-5 gap-y-1">
                  {/* After a break, this week rather than one long gone. */}
                  {(isoDate(addDays(monday, 7)) < thisMonday
                    ? [{ label: 'Plan this week', at: fromIso(thisMonday) }]
                    : [{ label: isoDate(addDays(monday, 7)) === thisMonday ? 'Plan this week' : 'Plan the next week', at: addDays(monday, 7) }]
                  ).map(({ label, at }) => (
                    <button key={label} onClick={() => change((p) => ({ ...p, weeks: [...p.weeks, newWeek(at)] }))} className="flex items-center gap-1.5 text-sm text-sky-400 hover:underline">
                      <CalendarPlus className="h-4 w-4" /> {label}
                    </button>
                  ))}
                </div>
              )}
            </section>
          )
        })}

        <section className="mt-8 max-w-2xl" aria-label="Shopping list">
          <div className="mb-2 flex flex-wrap items-center gap-2">
            <h2 className="flex-1 text-lg font-semibold text-slate-100">Shopping list</h2>
            {plan.weeks.length > 1 && (
              <select
                value={listFor === null ? String(defaultWeek) : String(listFor)}
                onChange={(e) => setListFor(e.target.value === 'all' ? 'all' : Number(e.target.value))}
                aria-label="Shopping list for"
                className="h-8 rounded-md border border-slate-700 bg-slate-900 px-2 text-sm"
              >
                {plan.weeks.map((w, i) => (
                  <option key={i} value={i}>
                    {weekLabel(w)}
                  </option>
                ))}
                <option value="all">All weeks</option>
              </select>
            )}
            <div className="flex rounded-lg border border-slate-700 p-0.5" role="radiogroup" aria-label="Units">
              {(
                [
                  ['original', 'As written'],
                  ['metric', 'Metric'],
                  ['us', 'US'],
                ] as [UnitSystem, string][]
              ).map(([s, label]) => (
                <button key={s} role="radio" aria-checked={sys === s} onClick={() => chooseSys(s)} className={cx('h-7 rounded-md px-2 text-xs', sys === s ? 'bg-slate-700 text-slate-50' : 'text-slate-400 hover:text-slate-200')}>
                  {label}
                </button>
              ))}
            </div>
            <button onClick={copyList} disabled={!list.length} title="Copy the shopping list (without what you ticked)" className="flex h-8 items-center gap-1.5 rounded-md px-2 text-sm text-slate-300 hover:bg-slate-800 disabled:opacity-40">
              <Copy className="h-4 w-4" /> Copy list
            </button>
          </div>
          {meals.length === 0 ? (
            <p className="text-sm text-slate-500">Add recipes to the days above, and what they need adds up here.</p>
          ) : (
            <>
              <p className="mb-2 text-xs text-slate-500">
                {meals.length} {meals.length === 1 ? 'meal' : 'meals'}, at their servings. {pantry.items ? 'What’s in the pantry is ticked already.' : ''}
              </p>
              <ul className="space-y-0.5">
                {list.map((e) => (
                  <IngredientRow key={e.key} e={e} have={had(e)} onToggle={() => flip(e)} pantry={pantryOf(e)} onPantry={pantry.add && !pantryOf(e) ? () => pantry.add!(e.name) : undefined} />
                ))}
              </ul>
              {missing.length > 0 && <p className="mt-2 text-xs text-red-400">Not found, so not on the list: {[...new Set(missing.map((m) => m.title || m.path))].join(', ')}</p>}
            </>
          )}
        </section>
      </div>

      {adding && kitchen && (
        <RecipePicker
          disk={kitchen.disk}
          dir={folder.dir}
          day={plan.weeks[adding.w]?.days[adding.d]?.heading ?? ''}
          onClose={() => setAdding(null)}
          onPick={(c) => {
            const at = adding
            setAdding(null)
            change((p) => {
              p.weeks[at.w]?.days[at.d]?.items.push({ kind: 'meal', label: '', title: c.title, path: c.dir ? `${c.dir}/${c.name}` : c.name, servings: c.serves })
              return p
            })
          }}
        />
      )}
    </div>
  )
}

function MealRow({ meal, loaded, canWrite, onOpen, onServings, onRemove }: { meal: PlanMeal; loaded: Loaded; canWrite: boolean; onOpen: () => void; onServings: (n: number) => void; onRemove: () => void }) {
  const base = loaded ? servingsOf(loaded.recipe) : null
  const n = meal.servings ?? base?.range.lo ?? null
  return (
    <li className="rounded-lg bg-slate-800/70 px-2 py-1.5 text-sm">
      {meal.label && <p className="text-[11px] tracking-wide text-slate-500 uppercase">{meal.label}</p>}
      <button onClick={onOpen} className="block w-full text-left font-medium text-slate-100 hover:text-sky-300 hover:underline">
        {meal.title || loaded?.title || meal.path}
      </button>
      {loaded === null && <p className="text-xs text-red-400">Recipe not found: {meal.path}</p>}
      <div className="mt-1 flex items-center gap-1 text-xs text-slate-400">
        {canWrite && n !== null ? (
          <>
            <button aria-label="Fewer servings" disabled={n <= 1} onClick={() => onServings(Math.max(1, Math.ceil(n - 1)))} className="flex h-6 w-6 items-center justify-center rounded border border-slate-700 hover:bg-slate-700 disabled:opacity-40">
              <Minus className="h-3 w-3" />
            </button>
            <span className="min-w-[4.5rem] text-center tabular-nums">
              {n} {base?.unit || (n === 1 ? 'serving' : 'servings')}
            </span>
            <button aria-label="More servings" onClick={() => onServings(Math.floor(n + 1))} className="flex h-6 w-6 items-center justify-center rounded border border-slate-700 hover:bg-slate-700">
              <Plus className="h-3 w-3" />
            </button>
          </>
        ) : (
          n !== null && (
            <span>
              {n} {base?.unit || (n === 1 ? 'serving' : 'servings')}
            </span>
          )
        )}
        {canWrite && (
          <button aria-label={`Remove ${meal.title || meal.path}`} onClick={onRemove} className="ml-auto rounded p-1 text-slate-500 hover:bg-slate-700 hover:text-slate-200">
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>
    </li>
  )
}

function RecipePicker({ disk, dir, day, onClose, onPick }: { disk: string; dir: string; day: string; onClose: () => void; onPick: (c: Card) => void }) {
  const q = useQuery({
    queryKey: ['mealplan-picker', disk, dir],
    staleTime: 60_000,
    queryFn: async ({ signal }) => loadRecipes(disk, dir, (await api.list(disk, dir)).entries, signal),
  })
  const [text, setText] = useState('')
  const words = fold(text).split(/\s+/).filter(Boolean)
  const shown = (q.data ?? []).filter((c) => words.every((w) => c.words.includes(w)))
  return (
    <Modal title={day ? `Add a recipe on ${day}` : 'Add a recipe'} onClose={onClose}>
      <label className="relative block">
        <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-slate-500" />
        <input
          autoFocus
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="Find by name, tag or ingredient…"
          aria-label="Find recipes"
          className="h-10 w-full rounded-lg border border-slate-700 bg-slate-950 pr-3 pl-9 text-base outline-none focus:border-sky-500 sm:text-sm"
        />
      </label>
      {q.isLoading && <Spinner className="mx-auto mt-6 h-6 w-6" />}
      {q.isError && <p className="mt-4 text-sm text-red-400">{errorText(q.error)}</p>}
      {q.data && !shown.length && <p className="mt-4 text-sm text-slate-400">{q.data.length ? 'No recipe matches.' : 'No recipes (.cook files) in this folder or the folders inside it.'}</p>}
      <ul className="mt-3 max-h-[55dvh] space-y-1 overflow-y-auto">
        {shown.map((c) => (
          <li key={`${c.dir}/${c.name}`}>
            <button onClick={() => onPick(c)} className="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left hover:bg-slate-800">
              <ChefHat className="h-5 w-5 shrink-0 text-slate-500" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-slate-100">{c.title}</span>
                <span className="block truncate text-xs text-slate-500">{[c.dir, c.servings].filter(Boolean).join(' · ')}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </Modal>
  )
}
