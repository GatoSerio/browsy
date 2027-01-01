import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { copyText } from '../lib/clipboard'
import AddToTasks from './AddToTasks'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarPlus, ChefHat, Copy, ListPlus, Minus, Package, Plus, Search, Trash2, X } from 'lucide-react'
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
  shoppingLine,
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
  WEEKDAYS,
  type PlanDay,
} from '../lib/mealplan'
import RecipeView, { IngredientRow, type PantryProp, type RecipeImages } from './RecipeView'
import { load as loadRecipes, type Card } from './RecipeLibrary'
import { fold } from '../lib/fold'
import { Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'
import Choice from './Choice'
import { locale, tr, trc, trn } from '../lib/i18n'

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
        toast(tr('Added {name} to the pantry', { name }))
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
  return <RecipeView key={key ?? props.name} text={props.text} name={props.name} images={props.images} resolve={props.resolve} pantry={pantry} scheduleKey={key} toTasks={!!props.kitchen} />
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
    <div className="h-full overflow-auto bg-ground px-4 pb-[calc(1rem+env(safe-area-inset-bottom))] text-soft">
      <div className="mx-auto max-w-3xl pt-4">
        <h1 className="flex items-center gap-2 text-2xl font-semibold text-ink">
          <Package className="h-6 w-6 text-good" /> {tr('Pantry')}
        </h1>
        <p className="mt-1 text-read text-faint">{tr('What’s at home. Shopping lists of the recipes in this folder tick these off. Edit the file to change it.')}</p>
        {!items.length && <p className="mt-8 text-faint">{tr('Nothing in the pantry yet. Add things from a recipe’s shopping list, or write them in the file.')}</p>}
        {sections.map(([sec, list]) => (
          <section key={sec} className="mt-5">
            <h2 className="mb-2 text-lg font-semibold text-warn first-letter:uppercase">{sec || tr('Pantry')}</h2>
            <ul className="grid gap-1 sm:grid-cols-2">
              {list.map((it, i) => {
                const none = /^0+([.,]0*)?$/.test(it.quantity.split('%')[0].trim())
                const expired = !!it.expire && /^\d{4}-\d{2}-\d{2}$/.test(it.expire) && it.expire < today
                return (
                  <li key={i} className="flex items-baseline gap-2 rounded-control bg-raised px-3 py-2">
                    <span className={cx('min-w-0 flex-1', none && 'text-faint line-through')}>{it.name.replace(/_/g, ' ')}</span>
                    {it.quantity && <span className="text-read text-warn tabular-nums">{pantryAmount(it.quantity)}</span>}
                    {it.expire && <span className={cx('text-side', expired ? 'text-bad' : 'text-faint')}>{expired ? tr('expired ') : tr('until ')}{it.expire}</span>}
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

const shortDate = (d: Date) => d.toLocaleDateString(locale, { day: 'numeric', month: 'short' })
// The file names its days in English; people read theirs.
const dayLabel = (d?: PlanDay) => (d && WEEKDAYS[d.weekday ?? -1] === d.heading ? new Date(2024, 0, 1 + d.weekday!).toLocaleDateString(locale, { weekday: 'long' }).replace(/^./, (c) => c.toLocaleUpperCase(locale)) : (d?.heading ?? ''))
const weekLabel = (w: PlanWeek) => (w.start ? tr('Week of {start}', { start: fromIso(w.start).toLocaleDateString(locale, { day: 'numeric', month: 'long', year: 'numeric' }) }) : w.heading || tr('This week'))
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
  const listLabel = listFor === 'all' ? tr('All weeks') : weekLabel(chosen[0])
  const copyList = () =>
    void copyText(shoppingText(tr('Shopping list'), list.filter((e) => !had(e)), listLabel)).then((ok) => (ok ? toast(list.some(had) ? tr('Copied what you don’t have yet') : tr('Shopping list copied')) : toast(tr('Copying was not allowed'), 'error')))

  const [adding, setAdding] = useState<{ w: number; d: number } | null>(null)
  const [shopping, setShopping] = useState(false)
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
    <div className="h-full overflow-auto bg-ground px-4 pb-[calc(1rem+env(safe-area-inset-bottom))] text-soft">
      <div className="mx-auto max-w-6xl pt-4">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="flex-1 text-2xl font-semibold text-ink">{!plan.title || plan.title === 'Meal plan' ? tr('Meal plan') : plan.title}</h1>
          {saving && <Spinner className="h-4 w-4" />}
          {kitchen && !canWrite && <span className="text-side text-faint">{tr('Read only')}</span>}
        </div>
        {plan.head.length > 0 && <p className="mt-1 text-read whitespace-pre-line text-faint">{plan.head.join('\n')}</p>}

        {plan.weeks.map((w, wi) => {
          const monday = w.start ? fromIso(w.start) : null
          const hasMeals = w.days.some((d) => d.items.length)
          return (
            <section key={wi} ref={wi === defaultWeek ? current : undefined} className="mt-5 scroll-mt-4" aria-label={weekLabel(w)}>
              <div className="mb-2 flex items-center gap-2">
                <h2 className="flex-1 text-lg font-semibold text-ink">{weekLabel(w)}</h2>
                {canWrite && plan.weeks.length > 1 && (
                  <button
                    title={tr('Remove this week from the plan')}
                    aria-label={tr('Remove {x}', { x: weekLabel(w) })}
                    onClick={async () => {
                      if (hasMeals && !(await dialogs.confirm({ title: tr('Remove this week?'), message: tr('{x} and its meals leave the plan.', { x: weekLabel(w) }), confirm: tr('Remove'), danger: true }))) return
                      change((p) => ({ ...p, weeks: p.weeks.filter((_, i) => i !== wi) }))
                    }}
                    className="rounded-mark p-1.5 text-faint hover:bg-lift hover:text-soft"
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
                    <div key={di} className={cx('flex min-w-0 flex-col rounded-card border bg-raised p-2', today ? 'border-accent' : 'border-lift')}>
                      <p className="mb-1 flex items-baseline gap-1.5 px-1 text-read">
                        <span className={cx('font-semibold', today ? 'text-accent' : 'text-soft')}>{dayLabel(d)}</span>
                        {date && <span className="text-side text-faint">{shortDate(date)}</span>}
                      </p>
                      <ul className="flex-1 space-y-1">
                        {d.items.map((it, ii) =>
                          it.kind === 'text' ? (
                            <li key={ii} className="px-1 text-read text-faint">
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
                          aria-label={tr('Add a recipe on {heading}', { heading: dayLabel(d) })}
                          className="mt-1 flex items-center justify-center gap-1 rounded-control border border-dashed border-edge py-1 text-side text-faint hover:border-faint hover:text-soft"
                        >
                          <Plus className="h-3.5 w-3.5" /> {tr('Add')}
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
                    ? [{ label: tr('Plan this week'), at: fromIso(thisMonday) }]
                    : [{ label: isoDate(addDays(monday, 7)) === thisMonday ? tr('Plan this week') : tr('Plan the next week'), at: addDays(monday, 7) }]
                  ).map(({ label, at }) => (
                    <button key={label} onClick={() => change((p) => ({ ...p, weeks: [...p.weeks, newWeek(at)] }))} className="flex items-center gap-1.5 text-read text-accent hover:underline">
                      <CalendarPlus className="h-4 w-4" /> {label}
                    </button>
                  ))}
                </div>
              )}
            </section>
          )
        })}

        <section className="mt-8 max-w-2xl" aria-label={tr('Shopping list')}>
          <div className="mb-2 flex flex-wrap items-center gap-2">
            <h2 className="flex-1 text-lg font-semibold text-ink">{tr('Shopping list')}</h2>
            {plan.weeks.length > 1 && (
              <select
                value={listFor === null ? String(defaultWeek) : String(listFor)}
                onChange={(e) => setListFor(e.target.value === 'all' ? 'all' : Number(e.target.value))}
                aria-label={tr('Shopping list for')}
                className="field"
              >
                {plan.weeks.map((w, i) => (
                  <option key={i} value={i}>
                    {weekLabel(w)}
                  </option>
                ))}
                <option value="all">{tr('All weeks')}</option>
              </select>
            )}
            <Choice small label={tr('Units')} value={sys} onChange={chooseSys} options={[['original', tr('As written')], ['metric', tr('Metric')], ['us', trc('units', 'US')]]} />
            <button onClick={copyList} disabled={!list.length} title={tr('Copy the shopping list (without what you ticked)')} className="flex h-8 items-center gap-1.5 rounded-mark px-2 text-read text-soft hover:bg-lift disabled:opacity-40">
              <Copy className="h-4 w-4" /> {tr('Copy list')}
            </button>
            {kitchen && (
              <button onClick={() => setShopping(true)} disabled={list.every(had)} title={tr('Put what you don’t have into a list of tasks, to tick off in the shop')} className="flex h-8 items-center gap-1.5 rounded-mark px-2 text-read text-soft hover:bg-lift disabled:opacity-40">
                <ListPlus className="h-4 w-4" /> {tr('To a list')}
              </button>
            )}
          </div>
          {meals.length === 0 ? (
            <p className="text-read text-faint">{tr('Add recipes to the days above, and what they need adds up here.')}</p>
          ) : (
            <>
              <p className="mb-2 text-side text-faint">
                {trn(meals.length, '{n} meal, at their servings.', '{n} meals, at their servings.')} {pantry.items ? tr('What’s in the pantry is ticked already.') : ''}
              </p>
              <ul className="space-y-0.5">
                {list.map((e) => (
                  <IngredientRow key={e.key} e={e} have={had(e)} onToggle={() => flip(e)} pantry={pantryOf(e)} onPantry={pantry.add && !pantryOf(e) ? () => pantry.add!(e.name) : undefined} />
                ))}
              </ul>
              {missing.length > 0 && <p className="mt-2 text-side text-bad">{tr('Not found, so not on the list: {x}', { x: [...new Set(missing.map((m) => m.title || m.path))].join(', ') })}</p>}
            </>
          )}
        </section>
      </div>

      {shopping && <AddToTasks items={list.filter((e) => !had(e)).map(shoppingLine)} onClose={() => setShopping(false)} />}
      {adding && kitchen && (
        <RecipePicker
          disk={kitchen.disk}
          dir={folder.dir}
          day={dayLabel(plan.weeks[adding.w]?.days[adding.d])}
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
    <li className="rounded-control bg-lift/70 px-2 py-1.5 text-read">
      {meal.label && <p className="text-tiny text-faint">{meal.label}</p>}
      <button onClick={onOpen} className="block w-full text-left font-medium text-ink hover:text-accent hover:underline">
        {meal.title || loaded?.title || meal.path}
      </button>
      {loaded === null && <p className="text-side text-bad">{tr('Recipe not found: {path}', { path: meal.path })}</p>}
      <div className="mt-1 flex items-center gap-1 text-side text-faint">
        {canWrite && n !== null ? (
          <>
            <button aria-label={tr('Fewer servings')} disabled={n <= 1} onClick={() => onServings(Math.max(1, Math.ceil(n - 1)))} className="flex h-6 w-6 items-center justify-center rounded-mark border border-edge hover:bg-edge disabled:opacity-40">
              <Minus className="h-3 w-3" />
            </button>
            <span className="min-w-[4.5rem] text-center tabular-nums">
              {n} {base?.unit || (trn(n, 'serving', 'servings'))}
            </span>
            <button aria-label={tr('More servings')} onClick={() => onServings(Math.floor(n + 1))} className="flex h-6 w-6 items-center justify-center rounded-mark border border-edge hover:bg-edge">
              <Plus className="h-3 w-3" />
            </button>
          </>
        ) : (
          n !== null && (
            <span>
              {n} {base?.unit || (trn(n, 'serving', 'servings'))}
            </span>
          )
        )}
        {canWrite && (
          <button aria-label={tr('Remove {title}', { title: meal.title || meal.path })} onClick={onRemove} className="ml-auto rounded-mark p-1 text-faint hover:bg-edge hover:text-soft">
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
    <Modal title={day ? tr('Add a recipe on {day}', { day }) : tr('Add a recipe')} onClose={onClose}>
      <label className="relative block">
        <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-faint" />
        <input
          autoFocus
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder={tr('Find by name, tag or ingredient…')}
          aria-label={tr('Find recipes')}
          className="field w-full pr-3 pl-9"
        />
      </label>
      {q.isLoading && <Spinner className="mx-auto mt-6 h-6 w-6" />}
      {q.isError && <p className="mt-4 text-read text-bad">{errorText(q.error)}</p>}
      {q.data && !shown.length && <p className="mt-4 text-read text-faint">{q.data.length ? tr('No recipe matches.') : tr('No recipes (.cook files) in this folder or the folders inside it.')}</p>}
      <ul className="mt-3 max-h-[55dvh] space-y-1 overflow-y-auto">
        {shown.map((c) => (
          <li key={`${c.dir}/${c.name}`}>
            <button onClick={() => onPick(c)} className="flex w-full items-center gap-3 rounded-control px-2 py-2 text-left hover:bg-lift">
              <ChefHat className="h-5 w-5 shrink-0 text-faint" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-ink">{c.title}</span>
                <span className="block truncate text-side text-faint">{[c.dir, c.servings].filter(Boolean).join(' · ')}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </Modal>
  )
}
