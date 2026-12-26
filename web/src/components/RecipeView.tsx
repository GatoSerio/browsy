import { Fragment, lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import { copyText } from '../lib/clipboard'
import { createPortal } from 'react-dom'
import { CalendarClock, ChefHat, ChevronLeft, ChevronRight, Clock, Copy, CookingPot, ExternalLink, Link2, Minus, Package, PackagePlus, Percent, Plus, Printer, RotateCcw, Timer, Users, X } from 'lucide-react'
import {
  allItems,
  amount,
  bakers,
  convertTemps,
  cookware,
  formatMinutes,
  formatNumber,
  ingredientList,
  inPantry,
  metaList,
  metaString,
  parseRecipe,
  servingsOf,
  shoppingText,
  source,
  times,
  timerSeconds,
  titleFrom,
  TOKEN_RE,
  type Bakers,
  type Item,
  type ListEntry,
  type MetaValue,
  type Pantry,
  type PantryItem,
  type Recipe,
  type Token,
  type UnitSystem,
} from '../lib/cooklang'
import { openLayer } from '../lib/layers'
import { startTimer, useTimersShown } from '../lib/timers'
import { TimerBar } from './Timers'
import { cx, useToast } from './ui'

const RecipeSchedule = lazy(() => import('./RecipeSchedule'))

// A Cooklang recipe (.cook file) as a recipe: scaled to the servings you
// choose, in the units you read, with a shopping list, timers that ring, a
// kitchen mode with one big step at a time, and a print-out.

const UNITS_KEY = 'browsy.recipe.units'
const BAKERS_KEY = 'browsy.recipe.bakers'
const TICKS_KEY = 'browsy.recipe.ticks:' // what is ticked, until the tab closes

function readTicks(key?: string): { have: string[]; unhave: string[]; done: number[] } {
  let v: Record<string, unknown> = {}
  try {
    v = (key && JSON.parse(sessionStorage.getItem(TICKS_KEY + key) || '{}')) || {}
  } catch {
    /* none */
  }
  const arr = (x: unknown) => (Array.isArray(x) ? x : [])
  return { have: arr(v.have), unhave: arr(v.unhave), done: arr(v.done) }
}
const SYSTEMS: [UnitSystem, string][] = [
  ['original', 'As written'],
  ['metric', 'Metric'],
  ['us', 'US'],
]
// Keys shown in their own place, not under "More details".
const SHOWN = new Set(['title', 'description', 'introduction', 'tags', 'servings', 'serves', 'source', 'source.url', 'url', 'author', 'image', 'images', 'picture'])
const TIME_KEYS = /^(time|duration|tempo|time required|total time|total_time|prep time|prep_time|cook time|cook_time|cooking time|preparation|preparação|cozedura)$/

export interface RecipeImages {
  main?: string // the photo next to the file (Recipe.jpg) or named in `image:`
  steps?: Record<number, string> // Recipe.3.jpg: the photo of step 3
}

// What is at home (pantry.conf), and a way to add to it when the file can be written.
export interface PantryProp {
  items: Pantry | null
  add?: (name: string) => Promise<void>
}

export default function RecipeView({
  text,
  name,
  images,
  resolve,
  pantry,
  scheduleKey,
}: {
  text: string
  name: string
  images?: RecipeImages
  resolve?: (href: string) => string
  pantry?: PantryProp
  scheduleKey?: string // names this recipe's reminders
}) {
  const recipe = useMemo(() => parseRecipe(text), [text])
  const toast = useToast()
  const title = titleFrom(recipe, name)
  const base = servingsOf(recipe)
  // A link can say the servings and units to show (?servings=6&units=metric).
  const linked = useMemo(() => linkedState(), [])
  const [serves, setServes] = useState<number | null>(base ? (linked.servings ?? base.range.lo) : null)
  const [mult, setMult] = useState(base ? 1 : (linked.servings ?? 1))
  // The servings line changed in the editor: start again from what it says.
  const lastBase = useRef(base?.range.lo)
  useEffect(() => {
    if (lastBase.current === base?.range.lo) return
    lastBase.current = base?.range.lo
    setServes(base?.range.lo ?? null)
  }, [base?.range.lo])
  const k = base && serves ? serves / base.range.lo : mult
  const [sys, setSys] = useState<UnitSystem>(() => linked.units ?? ((localStorage.getItem(UNITS_KEY) as UnitSystem) || 'original'))
  const chooseSys = (s: UnitSystem) => {
    setSys(s)
    localStorage.setItem(UNITS_KEY, s)
  }
  const kept = useMemo(() => readTicks(scheduleKey), [scheduleKey])
  const [have, setHave] = useState(() => new Set(kept.have))
  // Ticked by themselves when in the pantry; these were unticked by hand.
  const [unhave, setUnhave] = useState(() => new Set(kept.unhave))
  const [scheduling, setScheduling] = useState(false)
  const [done, setDone] = useState(() => new Set(kept.done))
  const [kitchen, setKitchen] = useState<number | null>(null)
  const [printing, setPrinting] = useState(false)
  // Closing the recipe to look something up doesn't lose where you were.
  useEffect(() => {
    if (!scheduleKey) return
    const some = have.size || unhave.size || done.size
    try {
      if (some) sessionStorage.setItem(TICKS_KEY + scheduleKey, JSON.stringify({ have: [...have], unhave: [...unhave], done: [...done] }))
      else sessionStorage.removeItem(TICKS_KEY + scheduleKey)
    } catch {
      /* kept while it's open */
    }
  }, [scheduleKey, have, unhave, done])
  const startOver = () => {
    setHave(new Set())
    setUnhave(new Set())
    setDone(new Set())
  }
  useTimersShown()

  const items = useMemo(() => allItems(recipe), [recipe])
  const baker = useMemo(() => bakers(items), [items])
  const [showPct, setShowPct] = useState(() => localStorage.getItem(BAKERS_KEY) === '1')
  const togglePct = () => {
    localStorage.setItem(BAKERS_KEY, showPct ? '0' : '1')
    setShowPct(!showPct)
  }
  const pct = baker && showPct ? baker : null
  // Scale so the flour weighs this much.
  const scaleToFlour = (g: number) => {
    if (!baker || !(g > 0)) return
    const f = g / baker.flour
    if (base) setServes(base.range.lo * f)
    else setMult(f)
  }
  const list = useMemo(() => ingredientList(items, k, sys), [items, k, sys])
  const tools = cookware(recipe)
  const t = times(recipe)
  const src = source(recipe)
  const tags = metaList(recipe.meta, 'tags')
  const author = metaString(recipe.meta, 'author')
  const description = metaString(recipe.meta, 'description', 'introduction')
  const metaImage = metaString(recipe.meta, 'image', 'picture')
  const image = images?.main ?? (metaImage && resolve && !/^[a-z]+:/i.test(metaImage) ? resolve(metaImage) : undefined)
  const servingsText = base ? servingsLabel(base.range.lo * k, base.range.hi * k, base.unit || 'servings') : ''
  const extra = Object.entries(recipe.meta).filter(([key]) => !SHOWN.has(key) && !TIME_KEYS.test(key) && !key.startsWith('x-'))
  // Steps numbered through the whole recipe, as kitchen mode walks them.
  const steps = useMemo(() => numberSteps(recipe), [recipe])

  const copyLink = () => {
    const u = new URL(window.location.href)
    u.searchParams.delete('servings')
    u.searchParams.delete('units')
    if (k !== 1) u.searchParams.set('servings', formatPlain(base ? base.range.lo * k : k))
    if (sys !== 'original') u.searchParams.set('units', sys)
    void copyText(u.toString()).then((ok) => (ok ? toast(k !== 1 || sys !== 'original' ? 'Link copied, at these servings and units' : 'Link copied') : toast('Copying was not allowed', 'error')))
  }

  const pantryOf = (e: ListEntry) => inPantry(pantry?.items, e.name)
  const isHad = (e: ListEntry) => (pantryOf(e) ? !unhave.has(e.key) : have.has(e.key))
  const toggleHad = (e: ListEntry) => (pantryOf(e) ? setUnhave((s) => toggle(s, e.key)) : setHave((s) => toggle(s, e.key)))
  const hasTimers = steps.some((st) => st.item.tokens.some((x) => x.t === 'tm' && timerSeconds(x.qty, x.unit) > 0))

  const copyList = () =>
    void copyText(shoppingText(title, list.filter((e) => !isHad(e)), servingsText)).then((ok) => (ok ? toast(list.some(isHad) ? 'Copied what you don’t have yet' : 'Shopping list copied') : toast('Copying was not allowed', 'error')))

  useEffect(() => {
    if (!printing) return
    const end = () => setPrinting(false)
    window.addEventListener('afterprint', end)
    const id = requestAnimationFrame(() => window.print())
    return () => {
      cancelAnimationFrame(id)
      window.removeEventListener('afterprint', end)
    }
  }, [printing])

  const ctx: StepCtx = { k, sys, onTimer: startTimer }
  const empty = !items.length && !Object.keys(recipe.meta).length

  return (
    <div className="recipe text-slate-200">
      {image && <img key={image} src={image} alt="" className="mb-5 max-h-80 w-full rounded-xl object-cover" onError={(e) => (e.currentTarget.style.display = 'none')} />}
      <h1 className="text-2xl font-semibold text-slate-50 sm:text-3xl">{title}</h1>
      {description && <p className="mt-2 whitespace-pre-line text-slate-300">{description}</p>}

      <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1.5 text-sm text-slate-400">
        {t.total !== null && (
          <span className="flex items-center gap-1.5" title={t.fromTimers ? 'The timers in the steps, added up' : undefined}>
            <Clock className="h-4 w-4" />
            {t.prep !== null && t.cook !== null ? `${formatMinutes(t.prep)} prep · ${formatMinutes(t.cook)} cooking` : `${t.fromTimers ? 'Timers: ' : ''}${formatMinutes(t.total)}`}
          </span>
        )}
        {author && <span>By {author}</span>}
        {src &&
          (src.url ? (
            <a href={src.url} target="_blank" rel="noopener noreferrer" className="flex items-center gap-1 text-sky-400 hover:underline">
              {src.label} <ExternalLink className="h-3.5 w-3.5" />
            </a>
          ) : (
            <span>From {src.label}</span>
          ))}
      </div>
      {tags.length > 0 && (
        <div className="mt-3 flex flex-wrap gap-1.5">
          {tags.map((tag) => (
            <span key={tag} className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-300">
              {tag}
            </span>
          ))}
        </div>
      )}

      {empty ? (
        <p className="mt-8 text-slate-400">This recipe is empty. Write steps with @ingredients{'{}'}, #cookware{'{}'} and ~timers{'{}'}.</p>
      ) : (
        <>
          {/* Controls */}
          <div className="sticky top-0 z-10 -mx-4 mt-5 flex flex-wrap items-center gap-2 border-y border-slate-800 bg-slate-950/95 px-4 py-2 backdrop-blur print:hidden">
            {base ? (
              <Stepper
                label="Servings"
                icon={<Users className="h-4 w-4" />}
                value={servingsLabel(base.range.lo * k, base.range.hi * k, base.unit || 'servings')}
                onMinus={() => setServes((s) => Math.max(1, Math.ceil((s ?? 1) - 1)))}
                onPlus={() => setServes((s) => Math.floor((s ?? 0) + 1))}
                minusDisabled={(serves ?? 1) <= 1}
                reset={k !== 1 ? () => setServes(base.range.lo) : undefined}
              />
            ) : (
              <Stepper
                label="Amounts"
                value={`× ${formatNumber(mult)}`}
                onMinus={() => setMult((m) => (m > 1 ? m - 0.5 : m / 2))}
                onPlus={() => setMult((m) => (m >= 1 ? m + 0.5 : m * 2))}
                minusDisabled={mult <= 0.25}
                reset={mult !== 1 ? () => setMult(1) : undefined}
              />
            )}
            <div className="flex rounded-lg border border-slate-700 p-0.5" role="radiogroup" aria-label="Units">
              {SYSTEMS.map(([s, label]) => (
                <button
                  key={s}
                  role="radio"
                  aria-checked={sys === s}
                  onClick={() => chooseSys(s)}
                  className={cx('h-8 rounded-md px-2.5 text-sm', sys === s ? 'bg-slate-700 text-slate-50' : 'text-slate-400 hover:text-slate-200')}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className="ml-auto flex gap-1">
              {(have.size > 0 || unhave.size > 0 || done.size > 0) && <ToolButton label="Untick all" title="Start over: no ingredient or step ticked" onClick={startOver} icon={<RotateCcw className="h-4 w-4" />} />}
              <ToolButton label="Copy list" title="Copy the shopping list (without what you ticked)" onClick={copyList} icon={<Copy className="h-4 w-4" />} />
              <ToolButton label="Link" title="Copy a link that opens the recipe at these servings and units" onClick={copyLink} icon={<Link2 className="h-4 w-4" />} />
              <ToolButton label="Cook" title="One big step at a time, with the screen kept on" onClick={() => setKitchen(0)} icon={<ChefHat className="h-4 w-4" />} disabled={!steps.length} />
              {hasTimers && <ToolButton label="Schedule" title="Work back from when it should be ready: when to start each step" onClick={() => setScheduling(true)} icon={<CalendarClock className="h-4 w-4" />} />}
              <ToolButton label="Print" title="Print at these servings and units" onClick={() => setPrinting(true)} icon={<Printer className="h-4 w-4" />} />
            </div>
          </div>

          <div className="mt-5 grid gap-8 md:grid-cols-[minmax(14rem,18rem)_1fr]">
            <aside className="min-w-0">
              <div className="mb-2 flex items-center gap-2">
                <h2 className="flex-1 text-lg font-semibold text-slate-100">Ingredients</h2>
                {baker && (
                  <button
                    onClick={togglePct}
                    aria-pressed={showPct}
                    title="Baker’s percentages: each ingredient as a share of the flour’s weight"
                    className={cx('flex h-7 items-center gap-1 rounded-md border px-2 text-xs print:hidden', showPct ? 'border-sky-600 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-400 hover:text-slate-200')}
                  >
                    <Percent className="h-3.5 w-3.5" /> Baker’s
                  </button>
                )}
              </div>
              {pct && <BakersBox b={pct} k={k} onFlour={scaleToFlour} />}
              {list.length ? (
                <ul className="space-y-0.5">
                  {list.map((e) => (
                    <IngredientRow
                      key={e.key}
                      e={e}
                      have={isHad(e)}
                      onToggle={() => toggleHad(e)}
                      pct={pct ? pctOf(pct, e.name) : undefined}
                      pantry={pantryOf(e)}
                      onPantry={pantry?.add && !pantryOf(e) ? () => pantry.add!(e.name) : undefined}
                    />
                  ))}
                </ul>
              ) : (
                <p className="text-sm text-slate-500">None marked with @.</p>
              )}
              {sys !== 'original' && <p className="mt-2 text-xs text-slate-500">Weights stay weights and volumes stay volumes. Hover an amount to see it as written.</p>}
              {tools.length > 0 && (
                <>
                  <h2 className="mt-6 mb-2 text-lg font-semibold text-slate-100">Cookware</h2>
                  <ul className="space-y-1 text-sm">
                    {tools.map((c) => (
                      <li key={c.name} className="flex items-center gap-2">
                        <CookingPot className="h-4 w-4 shrink-0 text-sky-400" />
                        <span>
                          {c.name}
                          {c.qty && <span className="text-slate-400"> · {amount(c.qty, c.unit, 1, sys).text}</span>}
                        </span>
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {extra.length > 0 && (
                <details className="mt-6 text-sm">
                  <summary className="cursor-pointer text-slate-400 hover:text-slate-200">More details</summary>
                  <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
                    {extra.map(([key, v]) => (
                      <Fragment key={key}>
                        <dt className="text-slate-500 capitalize">{key}</dt>
                        <dd className="min-w-0 break-words">{metaText(v)}</dd>
                      </Fragment>
                    ))}
                  </dl>
                </details>
              )}
            </aside>

            <section className="min-w-0">
              <h2 className="mb-2 text-lg font-semibold text-slate-100">Steps</h2>
              {recipe.sections.map((sec, si) => (
                <div key={si} className={si ? 'mt-6' : ''}>
                  {sec.name && <h3 className="mb-2 font-semibold text-amber-200">{sec.name}</h3>}
                  <ol className="space-y-3">
                    {sec.items.map((it, ii) => {
                      if (it.type === 'note')
                        return (
                          <li key={ii} className="border-l-2 border-slate-600 pl-3 text-sm text-slate-400 italic">
                            {it.text}
                          </li>
                        )
                      const n = steps.findIndex((s) => s.item === it)
                      const photo = images?.steps?.[n + 1]
                      return (
                        <li key={ii} className={cx('flex gap-3 transition-opacity', done.has(n) && 'opacity-45')}>
                          <button
                            onClick={() => setDone((s) => toggle(s, n))}
                            aria-label={done.has(n) ? `Step ${n + 1}: done` : `Mark step ${n + 1} done`}
                            aria-pressed={done.has(n)}
                            className={cx(
                              'mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-sm font-semibold',
                              done.has(n) ? 'bg-emerald-700 text-white' : 'bg-slate-800 text-slate-300 hover:bg-slate-700',
                            )}
                          >
                            {n + 1}
                          </button>
                          <div className="min-w-0 flex-1 leading-relaxed">
                            <StepText tokens={it.tokens} ctx={ctx} />
                            {photo && <img key={photo} src={photo} alt="" className="mt-2 max-h-56 rounded-lg" onError={(e) => (e.currentTarget.style.display = 'none')} />}
                          </div>
                        </li>
                      )
                    })}
                  </ol>
                </div>
              ))}
            </section>
          </div>
        </>
      )}

      <TimerBar />

      {scheduling && (
        <Suspense fallback={null}>
          <RecipeSchedule title={title} steps={steps.map((st) => st.item)} reminderKey={scheduleKey} onClose={() => setScheduling(false)} />
        </Suspense>
      )}

      {kitchen !== null && steps.length > 0 && (
        <KitchenMode title={title} steps={steps} at={Math.min(kitchen, steps.length - 1)} setAt={setKitchen} ctx={ctx} onClose={() => setKitchen(null)} />
      )}

      {printing &&
        createPortal(
          <PrintSheet recipe={recipe} title={title} image={image} servings={servingsText} list={list} ctx={ctx} description={description} src={src} author={author} />,
          document.body,
        )}
    </div>
  )
}

// ?servings= and ?units= in the page's address.
function linkedState(): { servings: number | null; units: UnitSystem | null } {
  const p = new URLSearchParams(window.location.search)
  const n = Number(p.get('servings'))
  const u = p.get('units')
  return {
    servings: n > 0 && n <= 10000 ? n : null,
    units: u === 'metric' || u === 'us' || u === 'original' ? u : null,
  }
}

const formatPlain = (n: number) => String(Math.round(n * 100) / 100)

const pctFormat = (x: number) => (x >= 10 ? Math.round(x) : Math.round(x * 10) / 10).toLocaleString() + '%'

function pctOf(b: Bakers, name: string): string {
  const g = b.grams.get(name.toLowerCase())
  return g === undefined ? '' : pctFormat((g / b.flour) * 100)
}

function BakersBox({ b, k, onFlour }: { b: Bakers; k: number; onFlour: (g: number) => void }) {
  const flour = Math.round(b.flour * k)
  const [draft, setDraft] = useState<string | null>(null)
  const commit = () => {
    if (draft !== null) onFlour(Number(draft.replace(',', '.')))
    setDraft(null)
  }
  return (
    <div className="mb-3 rounded-lg border border-slate-800 bg-slate-900/60 p-2.5 text-sm print:hidden">
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        <span>
          Flour <b className="text-slate-100">100%</b>
        </span>
        {b.hydration !== null && (
          <span title="The liquids’ weight as a share of the flour’s">
            Hydration <b className="text-slate-100">{pctFormat(b.hydration * 100)}</b>
          </span>
        )}
      </div>
      <label className="mt-2 flex items-center gap-2 text-xs text-slate-400">
        Scale to
        <input
          inputMode="decimal"
          value={draft ?? String(flour)}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => e.key === 'Enter' && commit()}
          aria-label="Grams of flour"
          className="h-7 w-20 rounded border border-slate-700 bg-slate-950 px-2 text-right text-sm text-slate-100 tabular-nums outline-none focus:border-sky-500"
        />
        g of flour
      </label>
    </div>
  )
}

const toggle = <T,>(s: Set<T>, v: T) => {
  const n = new Set(s)
  if (n.has(v)) n.delete(v)
  else n.add(v)
  return n
}

function servingsLabel(lo: number, hi: number, unit: string) {
  const a = formatNumber(lo)
  const b = formatNumber(hi)
  return `${a === b ? a : `${a}–${b}`}${unit ? ' ' + unit : ''}`
}

function metaText(v: MetaValue): string {
  if (typeof v === 'string') return v
  if (Array.isArray(v)) return v.join(', ')
  return Object.entries(v)
    .map(([a, b]) => `${a}: ${b}`)
    .join(', ')
}

interface NumberedStep {
  item: Extract<Item, { type: 'step' }>
  section: string | null
}

function numberSteps(r: Recipe): NumberedStep[] {
  return r.sections.flatMap((s) => s.items.flatMap((it) => (it.type === 'step' ? [{ item: it, section: s.name }] : [])))
}

function Stepper(props: { label: string; icon?: React.ReactNode; value: string; onMinus: () => void; onPlus: () => void; minusDisabled?: boolean; reset?: () => void }) {
  return (
    <div className="flex items-center gap-1" role="group" aria-label={props.label}>
      <button aria-label="Fewer" disabled={props.minusDisabled} onClick={props.onMinus} className="flex h-8 w-8 items-center justify-center rounded-md border border-slate-700 hover:bg-slate-800 disabled:opacity-40">
        <Minus className="h-4 w-4" />
      </button>
      <span className="flex min-w-24 items-center justify-center gap-1.5 px-1 text-sm whitespace-nowrap" aria-live="polite">
        {props.icon}
        {props.value}
      </span>
      <button aria-label="More" onClick={props.onPlus} className="flex h-8 w-8 items-center justify-center rounded-md border border-slate-700 hover:bg-slate-800">
        <Plus className="h-4 w-4" />
      </button>
      {props.reset && (
        <button onClick={props.reset} className="ml-1 text-xs text-sky-400 hover:underline">
          Reset
        </button>
      )}
    </div>
  )
}

function ToolButton({ label, title, icon, onClick, disabled }: { label: string; title: string; icon: React.ReactNode; onClick: () => void; disabled?: boolean }) {
  return (
    <button
      aria-label={label}
      title={title}
      onClick={onClick}
      disabled={disabled}
      className="flex h-8 items-center gap-1.5 rounded-md px-2 text-sm text-slate-300 hover:bg-slate-800 disabled:opacity-40"
    >
      {icon}
      <span className="max-sm:hidden">{label}</span>
    </button>
  )
}

// A line of a shopping list: tick it when you have it. What the pantry has is
// ticked by itself and says so; what it hasn't can be added to it.
export function IngredientRow({
  e,
  have,
  onToggle,
  pct,
  pantry,
  onPantry,
}: {
  e: ListEntry
  have: boolean
  onToggle: () => void
  pct?: string
  pantry?: PantryItem
  onPantry?: () => Promise<void>
}) {
  const [adding, setAdding] = useState(false)
  return (
    <li className="group/row flex items-baseline gap-1">
      <label className={cx('flex min-w-0 flex-1 cursor-pointer items-baseline gap-2 rounded px-1 py-0.5 hover:bg-slate-900', have && 'text-slate-500 line-through')}>
        {pct !== undefined && <span className="order-last ml-auto pl-2 text-xs text-sky-300 tabular-nums">{pct}</span>}
        <input type="checkbox" checked={have} onChange={onToggle} className="translate-y-0.5 accent-emerald-500" />
        <span className="min-w-0">
          {e.amount && (
            <span className={cx('font-medium', !have && 'text-amber-200')} title={e.amount.converted ? `As written: ${e.amount.original}` : undefined}>
              {e.amount.text}{' '}
            </span>
          )}
          {e.name}
          {e.optional && <span className="text-slate-500"> (optional)</span>}
          {e.notes.length > 0 && <span className="text-slate-500">, {e.notes.join(', ')}</span>}
          {pantry && (
            <span className="ml-1.5 inline-flex items-center gap-1 rounded bg-emerald-950/70 px-1.5 text-xs text-emerald-300 no-underline" title={pantry.section ? `In the pantry file, under ${pantry.section}` : undefined}>
              <Package className="h-3 w-3" /> in the pantry
            </span>
          )}
          {e.from && e.from.length > 0 && <span className="block text-xs text-slate-500">{e.from.join(' · ')}</span>}
        </span>
      </label>
      {onPantry && (
        <button
          title={`Add ${e.name} to the pantry`}
          aria-label={`Add ${e.name} to the pantry`}
          disabled={adding}
          onClick={() => {
            setAdding(true)
            onPantry().finally(() => setAdding(false))
          }}
          className="shrink-0 rounded p-1 text-slate-500 opacity-60 hover:bg-slate-800 hover:text-emerald-300 hover:opacity-100 focus:opacity-100 disabled:opacity-30 print:hidden sm:opacity-0 sm:group-hover/row:opacity-100"
        >
          <PackagePlus className="h-4 w-4" />
        </button>
      )}
    </li>
  )
}

interface StepCtx {
  k: number
  sys: UnitSystem
  onTimer: (label: string, seconds: number) => void
}

function StepText({ tokens, ctx, big }: { tokens: Token[]; ctx: StepCtx; big?: boolean }) {
  return (
    <p className={big ? 'text-2xl leading-relaxed sm:text-3xl' : undefined}>
      {tokens.map((t, i) => {
        if (t.t === 'text') return <Fragment key={i}>{convertTemps(t.v, ctx.sys)}</Fragment>
        if (t.t === 'ing') {
          const a = t.qty ? amount(t.qty, t.unit, ctx.k, ctx.sys, t.fixed) : null
          return (
            <span key={i} className="font-medium text-amber-200">
              {t.name}
              {a && (
                <span className="ml-1 rounded bg-amber-950/70 px-1 text-[0.85em] font-normal text-amber-100" title={a.converted ? `As written: ${a.original}` : undefined}>
                  {a.text}
                </span>
              )}
            </span>
          )
        }
        if (t.t === 'cw')
          return (
            <span key={i} className="font-medium text-sky-300">
              {t.name}
              {t.qty && <span className="text-sky-200/80"> ({amount(t.qty, t.unit, 1, ctx.sys).text})</span>}
            </span>
          )
        const secs = timerSeconds(t.qty, t.unit)
        const label = [t.qty, t.unit].filter(Boolean).join(' ')
        return secs ? (
          <button
            key={i}
            onClick={() => ctx.onTimer(t.name || label, secs)}
            title="Start a timer"
            className="inline-flex items-center gap-1 rounded-md bg-violet-950 px-1.5 align-baseline font-medium text-violet-200 hover:bg-violet-900"
          >
            <Timer className="h-[0.9em] w-[0.9em]" />
            {t.name ? `${t.name}, ${label}` : label}
          </button>
        ) : (
          <span key={i} className="font-medium text-violet-200">
            {t.name || label}
          </span>
        )
      })}
    </p>
  )
}

// ---------- Kitchen mode ----------

function KitchenMode({
  title,
  steps,
  at,
  setAt,
  ctx,
  onClose,
}: {
  title: string
  steps: NumberedStep[]
  at: number
  setAt: (n: number) => void
  ctx: StepCtx
  onClose: () => void
}) {
  const step = steps[at]
  const box = useRef<HTMLDivElement>(null)
  // The keys of the file behind (Delete!) wait until cooking mode closes.
  useEffect(() => {
    const was = document.activeElement as HTMLElement | null
    const layer = openLayer()
    box.current?.focus()
    return () => {
      layer.close()
      was?.focus?.()
    }
  }, [])
  // The screen stays on while cooking, where the browser allows it.
  useEffect(() => {
    let lock: WakeLockSentinel | null = null
    let alive = true
    const get = () =>
      navigator.wakeLock
        ?.request('screen')
        .then((l) => {
          if (alive) lock = l
          else void l.release()
        })
        .catch(() => {})
    get()
    const again = () => document.visibilityState === 'visible' && get()
    document.addEventListener('visibilitychange', again)
    return () => {
      alive = false
      document.removeEventListener('visibilitychange', again)
      void lock?.release()
    }
  }, [])
  // Arrows move between steps (not between files) and Escape leaves kitchen mode only.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft' || e.key === 'Escape') {
        e.stopPropagation()
        e.preventDefault()
        if (e.key === 'Escape') onClose()
        else setAt(Math.max(0, Math.min(steps.length - 1, at + (e.key === 'ArrowRight' ? 1 : -1))))
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [at, steps.length, setAt, onClose])

  const used = step.item.tokens.filter((t): t is Extract<Token, { t: 'ing' }> => t.t === 'ing')
  return (
    <div ref={box} tabIndex={-1} role="dialog" aria-modal aria-label={`Cooking ${title}`} className="outline-none fixed inset-0 z-[60] flex flex-col bg-slate-950 text-slate-100">
      <header className="flex items-center gap-2 border-b border-slate-800 px-3 py-2 pt-[calc(0.5rem+env(safe-area-inset-top))]">
        <button aria-label="Leave cooking mode" onClick={onClose} className="flex h-10 w-10 items-center justify-center rounded-full hover:bg-slate-800">
          <X className="h-5 w-5" />
        </button>
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium">{title}</p>
          <p className="text-xs text-slate-400">
            Step {at + 1} of {steps.length}
            {step.section ? ` · ${step.section}` : ''}
          </p>
        </div>
      </header>
      <div className="h-1 bg-slate-800">
        <div className="h-full bg-sky-500 transition-all" style={{ width: `${((at + 1) / steps.length) * 100}%` }} />
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-5 py-8">
        <div className="mx-auto max-w-3xl">
          <StepText tokens={step.item.tokens} ctx={ctx} big />
          {used.length > 0 && (
            <ul className="mt-8 flex flex-wrap gap-2 text-base">
              {used.map((t, i) => (
                <li key={i} className="rounded-lg bg-slate-900 px-3 py-1.5">
                  {t.qty && <span className="font-medium text-amber-200">{amount(t.qty, t.unit, ctx.k, ctx.sys, t.fixed).text} </span>}
                  {t.name}
                </li>
              ))}
            </ul>
          )}
          <div className="mt-8">
            <TimerBar inline />
          </div>
        </div>
      </div>
      <footer className="grid grid-cols-2 gap-3 border-t border-slate-800 p-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
        <button disabled={at === 0} onClick={() => setAt(at - 1)} className="flex h-14 items-center justify-center gap-2 rounded-xl bg-slate-800 text-lg disabled:opacity-40">
          <ChevronLeft className="h-6 w-6" /> Back
        </button>
        {at < steps.length - 1 ? (
          <button onClick={() => setAt(at + 1)} className="flex h-14 items-center justify-center gap-2 rounded-xl bg-sky-600 text-lg text-white">
            Next <ChevronRight className="h-6 w-6" />
          </button>
        ) : (
          <button onClick={onClose} className="flex h-14 items-center justify-center gap-2 rounded-xl bg-emerald-600 text-lg text-white">
            Done
          </button>
        )}
      </footer>
    </div>
  )
}

// ---------- Print ----------

// What is printed: the recipe alone, black on white, at the servings and in
// the units chosen on screen. index.css hides everything else while printing.
function PrintSheet(props: {
  recipe: Recipe
  title: string
  image?: string
  servings: string
  list: ListEntry[]
  ctx: StepCtx
  description: string
  src: ReturnType<typeof source>
  author: string
}) {
  const { recipe, title, image, servings, list, ctx, description, src, author } = props
  const t = times(recipe)
  let n = 0
  return (
    <div id="recipe-print">
      <h1>{title}</h1>
      <p className="meta">
        {[servings, t.total !== null && !t.fromTimers ? formatMinutes(t.total) : '', author && `By ${author}`, src && (src.url ?? src.label)].filter(Boolean).join(' · ')}
      </p>
      {description && <p>{description}</p>}
      {image && <img src={image} alt="" />}
      <h2>Ingredients</h2>
      <ul className="ingredients">
        {list.map((e) => (
          <li key={e.key}>
            {e.amount && <b>{e.amount.text} </b>}
            {e.name}
            {e.optional ? ' (optional)' : ''}
            {e.notes.length ? `, ${e.notes.join(', ')}` : ''}
          </li>
        ))}
      </ul>
      <h2>Steps</h2>
      {recipe.sections.map((sec, si) => (
        <div key={si}>
          {sec.name && <h3>{sec.name}</h3>}
          {sec.items.map((it, ii) =>
            it.type === 'note' ? (
              <p key={ii} className="note">
                {it.text}
              </p>
            ) : (
              <div key={ii} className="step">
                <span className="n">{++n}.</span>
                <StepPlain tokens={it.tokens} ctx={ctx} />
              </div>
            ),
          )}
        </div>
      ))}
    </div>
  )
}

function StepPlain({ tokens, ctx }: { tokens: Token[]; ctx: StepCtx }) {
  return (
    <p>
      {tokens.map((t, i) => {
        if (t.t === 'text') return <Fragment key={i}>{convertTemps(t.v, ctx.sys)}</Fragment>
        if (t.t === 'ing')
          return (
            <Fragment key={i}>
              <b>{t.name}</b>
              {t.qty && ` (${amount(t.qty, t.unit, ctx.k, ctx.sys, t.fixed).text})`}
            </Fragment>
          )
        if (t.t === 'cw') return <Fragment key={i}>{t.name}{t.qty ? ` (${amount(t.qty, t.unit, 1, ctx.sys).text})` : ''}</Fragment>
        return <b key={i}>{[t.name, [t.qty, t.unit].filter(Boolean).join(' ')].filter(Boolean).join(', ')}</b>
      })}
    </p>
  )
}

// ---------- Source with colours ----------

// The file as written, with ingredients, cookware, timers, sections, notes,
// comments and metadata in colour.
export function CookSource({ text, wrap = true }: { text: string; wrap?: boolean }) {
  const lines = useMemo(() => highlightLines(text), [text])
  return (
    <pre className={cx('min-h-0 flex-1 overflow-auto bg-slate-950 p-4 font-mono text-xs leading-relaxed text-slate-200 sm:text-sm', wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre')}>
      {lines.map((parts, i) => (
        <Fragment key={i}>
          {parts.map(([cls, s], j) => (cls ? <span key={j} className={cls}>{s}</span> : <Fragment key={j}>{s}</Fragment>))}
          {'\n'}
        </Fragment>
      ))}
    </pre>
  )
}

type Part = [string, string]
const C = {
  meta: 'text-slate-500',
  key: 'text-sky-300',
  value: 'text-emerald-300',
  comment: 'text-slate-500 italic',
  section: 'text-amber-200 font-semibold',
  note: 'text-slate-400 italic',
  ing: 'text-amber-300',
  cw: 'text-sky-300',
  tm: 'text-violet-300',
}

function highlightLines(text: string): Part[][] {
  const lines = text.replace(/\r/g, '').split('\n')
  const out: Part[][] = []
  let front = lines[0]?.trim() === '---' ? 1 : 0 // 1: inside the frontmatter
  lines.forEach((line, i) => {
    if (front === 1) {
      if (i > 0 && line.trim() === '---') {
        front = 2
        return out.push([[C.meta, line]])
      }
      if (i === 0) return out.push([[C.meta, line]])
      const m = line.match(/^(\s*-?\s*[^:]+:)(.*)$/)
      return out.push(m ? [[C.key, m[1]], [C.value, m[2]]] : [[C.value, line]])
    }
    const tl = line.trim()
    if (tl.startsWith('--')) return out.push([[C.comment, line]])
    if (/^>>/.test(tl)) return out.push([[C.key, line]])
    if (tl.startsWith('>')) return out.push([[C.note, line]])
    if (/^=+/.test(tl)) return out.push([[C.section, line]])
    const parts: Part[] = []
    const re = new RegExp(`${TOKEN_RE.source}|\\[-.*?-\\]|(?:^|\\s)--\\s.*$`, 'gu')
    let last = 0
    let m: RegExpExecArray | null
    while ((m = re.exec(line))) {
      if (m.index > last) parts.push(['', line.slice(last, m.index)])
      const s = m[0]
      parts.push([s.startsWith('@') ? C.ing : s.startsWith('#') ? C.cw : s.startsWith('~') ? C.tm : C.comment, s])
      last = re.lastIndex
      if (!s) re.lastIndex++
    }
    if (last < line.length) parts.push(['', line.slice(last)])
    out.push(parts)
  })
  return out
}
