import { locale, tr } from './i18n'

// Cooklang recipes (.cook files): parsing, scaling, unit conversion and the
// shopping list. The parsing and quantity rules are Cooky's
// (its src/lib/cooklang), so both apps read a file the
// same way; the unit conversion is Browsy's own. Pure: no React, no DOM.

export type Token =
  | { t: 'text'; v: string }
  | { t: 'ing'; name: string; qty: string; unit: string; fixed: boolean; opt: boolean; note: string }
  // Cookware, with what it is set to when the recipe says (`#oven{250%°C}`).
  | { t: 'cw'; name: string; qty: string; unit: string }
  | { t: 'tm'; name: string; qty: string; unit: string }

export type Ingredient = Extract<Token, { t: 'ing' }>
export type Item = { type: 'step'; tokens: Token[] } | { type: 'note'; text: string }
export interface Section {
  name: string | null
  items: Item[]
}
export type MetaValue = string | string[] | Record<string, string>
export type Meta = Record<string, MetaValue>
export interface Recipe {
  meta: Meta
  sections: Section[]
}

export const isCook = (name: string) => /\.cook$/i.test(name)

// ---------- Parsing ----------

function cleanValue(v: string): string {
  v = v.trim()
  // A double-quoted value, with the escapes a writer of YAML (or JSON) makes.
  if (/^".*"$/.test(v)) v = v.slice(1, -1).replace(/\\(r\\n|.)/g, (_, c: string) => (c === 'n' || c === 'r\\n' ? '\n' : c === 'r' ? '' : c === '"' || c === '\\' ? c : '\\' + c))
  else if (/^'.*'$/.test(v)) v = v.slice(1, -1)
  return v.replace(/&amp;(amp;)?/g, '&')
}

// A forgiving subset of YAML: `key: value`, `- item` lists and one level of nesting.
export function parseFrontmatter(text: string): Meta {
  const out: Meta = {}
  let last: string | null = null
  for (const raw of text.split('\n')) {
    if (!raw.trim() || raw.trim().startsWith('#')) continue
    let m: RegExpMatchArray | null
    if ((m = raw.match(/^\s+-\s+(.*)$/)) && last) {
      const cur = out[last]
      out[last] = [...(Array.isArray(cur) ? cur : []), cleanValue(m[1])]
      continue
    }
    if ((m = raw.match(/^\s+([^:]+):\s*(.*)$/)) && last) {
      const cur = out[last]
      const obj = typeof cur === 'object' && !Array.isArray(cur) ? cur : {}
      obj[m[1].trim()] = cleanValue(m[2])
      out[last] = obj
      continue
    }
    if ((m = raw.match(/^([^:]+):\s*(.*)$/))) {
      last = m[1].trim().toLowerCase()
      if (last === '__proto__') {
        last = null
        continue
      }
      out[last] = cleanValue(m[2])
    }
  }
  return out
}

export function metaString(meta: Meta, ...keys: string[]): string {
  for (const k of keys) {
    const v = meta[k]
    if (typeof v === 'string' && v.trim()) return v.trim()
  }
  return ''
}

function splitList(s: string): string[] {
  const out: string[] = []
  const re = /\s*(?:"((?:[^"\\]|\\.)*)"|'([^']*)'|([^,]*))\s*(?:,|$)/g
  let m: RegExpExecArray | null
  while (re.lastIndex < s.length && (m = re.exec(s))) {
    if (m[0] === '') break
    out.push(m[1] !== undefined ? cleanValue(`"${m[1]}"`) : m[2] !== undefined ? m[2] : m[3].trim().replace(/^["']|["']$/g, ''))
  }
  return out.map((x) => x.trim()).filter(Boolean)
}

// Tags written as a YAML list, an inline `[a, b]` list or a comma-separated string.
export function metaList(meta: Meta, key: string): string[] {
  const v = meta[key]
  if (Array.isArray(v)) return v.filter(Boolean)
  if (typeof v === 'string' && v.trim()) return splitList(v.trim().replace(/^\[|\]$/g, ''))
  return []
}

// One alternation for every inline element. Multi-word names need braces;
// single words end at whitespace or punctuation. What braces hold is bounded,
// so a file of unclosed `@a{` is not read in quadratic time.
export const TOKEN_RE =
  /@(\?)?([^@#~{}\n]{1,60}?)\{([^}]{0,300})\}(?:\(([^)]{0,300})\))?|@(\?)?([\p{L}\p{N}_-]+)(?:\(([^)]{0,300})\))?|#([^@#~{}\n]{1,40}?)\{([^}]{0,300})\}|#([\p{L}\p{N}_-]+)|~([^@#~{}\n]{0,30}?)\{([^}]{0,300})\}/gu

const UNIT_ALIASES: Record<string, string> = { gr: 'g', grs: 'g', gramas: 'g', grams: 'g', gram: 'g' }
const normUnit = (u: string) => UNIT_ALIASES[u.toLowerCase()] ?? u

export function splitQuantity(q: string | undefined): { qty: string; unit: string; fixed: boolean } {
  const s = (q ?? '').trim()
  const i = s.indexOf('%')
  let qty = i < 0 ? s : s.slice(0, i).trim()
  const unit = i < 0 ? '' : s.slice(i + 1).trim()
  let fixed = false
  if (qty.startsWith('=')) {
    fixed = true
    qty = qty.slice(1).trim()
  }
  return { qty, unit: normUnit(unit), fixed }
}

// A line without its block comments `[- … -]`.
function stripBlocks(line: string): string {
  let out = ''
  let at = 0
  for (;;) {
    const open = line.indexOf('[-', at)
    const close = open < 0 ? -1 : line.indexOf('-]', open + 2)
    if (close < 0) return out + line.slice(at)
    out += line.slice(at, open)
    at = close + 2
  }
}

export function tokenize(text: string): Token[] {
  const out: Token[] = []
  const re = new RegExp(TOKEN_RE.source, TOKEN_RE.flags)
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(text))) {
    if (m.index > last) out.push({ t: 'text', v: text.slice(last, m.index) })
    if (m[2] !== undefined) out.push({ t: 'ing', name: m[2].trim(), opt: !!m[1], note: m[4] ?? '', ...splitQuantity(m[3]) })
    else if (m[6] !== undefined) out.push({ t: 'ing', name: m[6], opt: !!m[5], note: m[7] ?? '', qty: '', unit: '', fixed: false })
    else if (m[8] !== undefined) {
      const { qty, unit } = splitQuantity(m[9])
      out.push({ t: 'cw', name: m[8].trim(), qty, unit })
    } else if (m[10] !== undefined) out.push({ t: 'cw', name: m[10], qty: '', unit: '' })
    else {
      const { qty, unit } = splitQuantity(m[12])
      out.push({ t: 'tm', name: (m[11] ?? '').trim(), qty, unit })
    }
    last = re.lastIndex
  }
  if (last < text.length) out.push({ t: 'text', v: text.slice(last) })
  return out
}

const FRONTMATTER_RE = /^---\n([\s\S]*?)\n---\n?/
const clean = (src: string) => src.replace(/^﻿/, '').replace(/\r/g, '')

export function splitSource(src: string): { front: string | null; body: string } {
  const s = clean(src)
  const fm = s.match(FRONTMATTER_RE)
  return fm ? { front: fm[1], body: s.slice(fm[0].length) } : { front: null, body: s }
}

export function parseRecipe(src: string): Recipe {
  const { front, body } = splitSource(src)
  const meta = front === null ? {} : parseFrontmatter(front)
  const sections: Section[] = [{ name: null, items: [] }]
  let cur = sections[0]
  for (const para of body.split(/\n\s*\n/)) {
    let buf: string[] = []
    const flush = () => {
      if (buf.length) cur.items.push({ type: 'step', tokens: tokenize(buf.join(' ')) })
      buf = []
    }
    for (let line of para.split('\n')) {
      line = line.trim()
      if (!line || line.startsWith('--')) continue
      line = stripBlocks(line).replace(/\s--\s.*$/, '').trim()
      if (!line) continue
      // The older way of writing metadata, one `>> key: value` line each.
      const old = line.match(/^>>\s*([^:]+):\s*(.*)$/)
      if (old) {
        const k = old[1].trim().toLowerCase()
        if (k !== '__proto__') meta[k] = cleanValue(old[2])
        continue
      }
      const sh = line.match(/^=+\s*(.*?)\s*=*$/)
      if (sh) {
        flush()
        cur = { name: sh[1], items: [] }
        sections.push(cur)
        continue
      }
      if (line.startsWith('>')) {
        flush()
        cur.items.push({ type: 'note', text: line.replace(/^>\s*/, '') })
        continue
      }
      buf.push(line)
    }
    flush()
  }
  return { meta, sections: sections.filter((s) => s.items.length || s.name) }
}

export const allItems = (r: Recipe): Item[] => r.sections.flatMap((s) => s.items)
export const allTokens = (r: Recipe): Token[] => allItems(r).flatMap((i) => (i.type === 'step' ? i.tokens : []))

export function cookware(r: Recipe): Extract<Token, { t: 'cw' }>[] {
  const seen = new Map<string, Extract<Token, { t: 'cw' }>>()
  for (const t of allTokens(r)) if (t.t === 'cw' && !seen.has(t.name.toLowerCase())) seen.set(t.name.toLowerCase(), t)
  return [...seen.values()]
}

export function titleFrom(r: Recipe, file: string): string {
  return metaString(r.meta, 'title') || file.replace(/\.cook$/i, '').replace(/[_]+/g, ' ').replace(/\s+/g, ' ').trim()
}

export function cleanUrl(u: string): string {
  try {
    const x = new URL(u)
    if (/(^|\.)instagram\.com$/.test(x.hostname)) x.search = ''
    for (const k of [...x.searchParams.keys()]) if (/^(utm_|fbclid|igshid|igsh$|si$|mibextid)/.test(k)) x.searchParams.delete(k)
    return x.toString().replace(/\?$/, '')
  } catch {
    return u
  }
}

// The recipe's source: a web address (cleaned of tracking parameters) or a name.
export function source(r: Recipe): { url: string | null; label: string } | null {
  const v = r.meta.source
  let s = metaString(r.meta, 'source', 'source.url', 'url')
  let name = ''
  if (v && typeof v === 'object' && !Array.isArray(v)) {
    s = v.url ?? ''
    name = v.name ?? ''
  }
  if (!s && !name) return null
  if (/^https?:\/\//.test(s)) {
    const url = cleanUrl(s)
    let host = url
    try {
      host = new URL(url).hostname.replace(/^www\./, '')
    } catch {
      /* as written */
    }
    return { url, label: name || host }
  }
  return { url: null, label: name || s }
}

// ---------- Quantities ----------

export interface Range {
  lo: number
  hi: number
}

const VULGAR: Record<string, string> = { '½': '1/2', '¼': '1/4', '¾': '3/4', '⅓': '1/3', '⅔': '2/3', '⅛': '1/8' }

function parseOne(x: string): number | null {
  x = x.trim().replace(/(\d)?\s*([½¼¾⅓⅔⅛])/g, (_, d: string | undefined, f: string) => (d ? `${d} ${VULGAR[f]}` : VULGAR[f]))
  let m: RegExpMatchArray | null
  if ((m = x.match(/^(\d+)\s+(\d+)\/(\d+)$/))) return +m[1] + +m[2] / +m[3]
  if ((m = x.match(/^(\d+)\/(\d+)$/))) return +m[2] ? +m[1] / +m[2] : null
  if (/^\d+(\.\d+)?$/.test(x)) return +x
  return null
}

export function parseNumber(s: string | undefined | null): Range | null {
  if (!s) return null
  const v = String(s)
    .trim()
    .replace(/^(about|approx\.?|cerca de|~)\s*/i, '')
    .replace(',', '.')
  const r = v.match(/^(.+?)\s*[-–]\s*(.+)$/)
  if (r) {
    const a = parseOne(r[1])
    const b = parseOne(r[2])
    if (a !== null && b !== null) return { lo: a, hi: b }
  }
  const n = parseOne(v)
  return n === null ? null : { lo: n, hi: n }
}

// How many the recipe makes, as `servings:` says it ("4", "4-6", "4 bolas").
export function parseServings(s: string | undefined | null): { range: Range; unit: string } | null {
  if (!s) return null
  const v = String(s)
    .trim()
    .replace(/^(about|approx\.?|cerca de|~)\s*/i, '')
  const m = v.match(/^([\d.,/½¼¾⅓⅔]+(?:\s+[\d/½¼¾⅓⅔]+)?(?:\s*[-–]\s*[\d.,/½¼¾⅓⅔]+)?)\s*(.*)$/)
  if (!m) return null
  const range = parseNumber(m[1].replace('–', '-'))
  if (!range || !(range.lo > 0)) return null
  return { range, unit: m[2].trim() }
}

export function servingsOf(r: Recipe) {
  return parseServings(metaString(r.meta, 'servings', 'serves', 'yield', 'porções', 'doses'))
}

const METRIC = /^(g|kg|mg|ml|l|cl|dl)$/i
const FRACTIONS: [number, string][] = [
  [0.125, '⅛'],
  [0.25, '¼'],
  [0.5, '½'],
  [0.75, '¾'],
  [1 / 3, '⅓'],
  [2 / 3, '⅔'],
]

// The decimal separator of the reader's language.
export const DECIMAL = (1.5).toLocaleString(locale).replace(/\d/g, '').charAt(0) || '.'

// Metric amounts get decimals; cups, spoons and counts get kitchen fractions.
export function formatNumber(n: number, unit = ''): string {
  const dec = (x: number, p = 10) => String(Math.round(x * p) / p).replace('.', DECIMAL)
  if (METRIC.test(unit)) return n >= 10 ? String(Math.round(n)) : dec(n)
  if (n >= 20) return String(Math.round(n))
  const whole = Math.floor(n)
  const frac = n - whole
  if (frac < 0.04) return String(whole || dec(n, 100))
  if (frac > 0.96) return String(whole + 1)
  const f = FRACTIONS.find(([v]) => Math.abs(frac - v) < 0.04)
  if (f) return (whole ? String(whole) : '') + f[1]
  return dec(n)
}

export function formatRange(r: Range, unit = ''): string {
  const lo = formatNumber(r.lo, unit)
  const hi = formatNumber(r.hi, unit)
  return (lo === hi ? lo : `${lo}–${hi}`) + (unit ? ` ${unit}` : '')
}

export function timerSeconds(qty: string, unit: string): number {
  const r = parseNumber(qty)
  if (!r) return 0
  const u = unit.toLowerCase()
  const mult = /^(h|hora|hour|stund|heure|ore)/.test(u) ? 3600 : /^(s|seg|sec)/.test(u) ? 1 : /^(d|dia|day|jour|tag)/.test(u) ? 86400 : 60
  return Math.round(r.lo * mult)
}

const HOUR_WORDS = 'hours?|horas?|hrs?|heures?|stunden?|std|ore|ora|h'
const MINUTE_WORDS = 'minutes?|minutos?|minuten?|minuti|mins?|m'
const DURATION_RE = new RegExp(`(\\d+(?:[.,]\\d+)?)\\s*(${HOUR_WORDS}|${MINUTE_WORDS})(?![a-zà-ÿ])\\.?(?:\\s*(\\d{1,2})(?![\\d.,]*\\s*[a-zà-ÿ]))?`, 'gi')

// Minutes in free text like "1 hour 55 minutes", "4 horas", "1h30"; null when none.
export function parseDuration(s: unknown): number | null {
  if (typeof s !== 'string' || !s) return null
  if (/^\d+$/.test(s.trim())) return +s.trim() // a bare number is minutes
  let minutes = 0
  let hit = false
  s.replace(DURATION_RE, (_, n: string, u: string, rest: string | undefined) => {
    hit = true
    const v = +n.replace(',', '.')
    const hours = /^(h|st|or)/i.test(u)
    minutes += hours ? v * 60 : v
    if (hours && rest) minutes += +rest
    return ''
  })
  return hit ? minutes : null
}

export function formatMinutes(m: number): string {
  if (m < 60) return `${Math.round(m)} min`
  const h = Math.floor(m / 60)
  const rest = Math.round(m % 60)
  return rest ? `${h} h ${rest} min` : `${h} h`
}

export interface Times {
  prep: number | null
  cook: number | null
  total: number | null
  fromTimers: boolean
}

// Prep, cook and total time from the metadata; the timers add up to a total when it says none.
export function times(r: Recipe): Times {
  const m = r.meta
  const get = (...keys: string[]) => {
    for (const k of keys) {
      const d = parseDuration(m[k])
      if (d !== null && d >= 3) return d // "1 minute" is an importer's placeholder
    }
    return null
  }
  const prep = get('prep time', 'prep_time', 'preparation', 'preparação')
  const cook = get('cook time', 'cook_time', 'cooking time', 'cozedura')
  let total = get('time required', 'total time', 'total_time', 'time', 'duration', 'tempo')
  let fromTimers = false
  if (total === null && (prep !== null || cook !== null)) total = (prep ?? 0) + (cook ?? 0)
  if (total === null) {
    const secs = allTokens(r).reduce((a, t) => a + (t.t === 'tm' ? timerSeconds(t.qty, t.unit) : 0), 0)
    if (secs) {
      total = secs / 60
      fromTimers = true
    }
  }
  return { prep, cook, total, fromTimers }
}

// ---------- Units ----------

export type UnitSystem = 'original' | 'metric' | 'us'

type Dim = 'mass' | 'volume'
interface UnitDef {
  dim: Dim
  ml: number // grams for mass, millilitres for volume
  us: boolean // a US customary unit (converted to metric)
  spoon?: boolean // left as written in metric: metric kitchens use spoons too
}

const UNIT_DEFS: Record<string, UnitDef> = {}
const def = (names: string, d: UnitDef) => names.split('|').forEach((n) => (UNIT_DEFS[n] = d))
def('mg|milligram|milligrams|miligrama|miligramas', { dim: 'mass', ml: 0.001, us: false })
def('g|gram|grams|gramme|grammes|grama|gramas|gr|grs', { dim: 'mass', ml: 1, us: false })
def('kg|kgs|kilo|kilos|kilogram|kilograms|quilo|quilos|quilograma|quilogramas', { dim: 'mass', ml: 1000, us: false })
def('oz|ounce|ounces|onça|onças', { dim: 'mass', ml: 28.3495, us: true })
def('lb|lbs|pound|pounds|libra|libras', { dim: 'mass', ml: 453.592, us: true })
def('ml|millilitre|millilitres|milliliter|milliliters|mililitro|mililitros', { dim: 'volume', ml: 1, us: false })
def('cl|centilitre|centilitres|centiliter|centiliters', { dim: 'volume', ml: 10, us: false })
def('dl|decilitre|decilitres|deciliter|deciliters', { dim: 'volume', ml: 100, us: false })
def('l|lt|litre|litres|liter|liters|litro|litros', { dim: 'volume', ml: 1000, us: false })
def('tsp|tsps|teaspoon|teaspoons|colher de chá|colheres de chá|c. chá', { dim: 'volume', ml: 4.92892, us: true, spoon: true })
def('tbsp|tbsps|tbs|tablespoon|tablespoons|colher de sopa|colheres de sopa|c. sopa', { dim: 'volume', ml: 14.7868, us: true, spoon: true })
def('cup|cups|chávena|chávenas|xícara|xícaras', { dim: 'volume', ml: 236.588, us: true })
def('fl oz|fl. oz|floz|fluid ounce|fluid ounces', { dim: 'volume', ml: 29.5735, us: true })
def('pint|pints', { dim: 'volume', ml: 473.176, us: true })
def('quart|quarts|qt', { dim: 'volume', ml: 946.353, us: true })
def('gallon|gallons|gal', { dim: 'volume', ml: 3785.41, us: true })

const unitDef = (u: string): UnitDef | undefined => UNIT_DEFS[u.trim().toLowerCase().replace(/\s+/g, ' ')]

// A recipe's amounts in a measuring system. A weight stays a weight and a
// volume a volume: turning grams of flour into cups needs the flour's density.
function toSystem(r: Range, unit: string, sys: UnitSystem): { r: Range; unit: string } | null {
  const d = unitDef(unit)
  if (!d || sys === 'original') return null
  if (sys === 'metric') {
    if (!d.us || d.spoon) return null
    const lo = r.lo * d.ml
    const hi = r.hi * d.ml
    if (d.dim === 'mass') return lo >= 1000 ? { r: { lo: lo / 1000, hi: hi / 1000 }, unit: 'kg' } : { r: { lo, hi }, unit: 'g' }
    return lo >= 1000 ? { r: { lo: lo / 1000, hi: hi / 1000 }, unit: 'l' } : { r: { lo, hi }, unit: 'ml' }
  }
  if (d.us) return null
  const lo = r.lo * d.ml
  const hi = r.hi * d.ml
  if (d.dim === 'mass') {
    const oz = { lo: lo / 28.3495, hi: hi / 28.3495 }
    return oz.lo >= 16 ? { r: { lo: oz.lo / 16, hi: oz.hi / 16 }, unit: 'lb' } : { r: roundQuarter(oz), unit: 'oz' }
  }
  if (lo < 14) return { r: roundQuarter({ lo: lo / 4.92892, hi: hi / 4.92892 }), unit: 'tsp' }
  if (lo < 59) return { r: roundQuarter({ lo: lo / 14.7868, hi: hi / 14.7868 }), unit: 'tbsp' }
  const cups = { lo: lo / 236.588, hi: hi / 236.588 }
  return { r: roundQuarter(cups), unit: cups.hi > 1.04 ? 'cups' : 'cup' }
}

const roundQuarter = (r: Range): Range => {
  const q = (x: number) => (x >= 10 ? Math.round(x) : Math.max(Math.round(x * 4) / 4, 0.25))
  return { lo: q(r.lo), hi: q(r.hi) }
}

const DEG = /^°?\s*([cf])$|^º\s*([cf])$|^(celsius|fahrenheit)$/i

function tempTo(r: Range, unit: string, sys: UnitSystem): { r: Range; unit: string } | null {
  const m = unit.trim().match(DEG)
  if (!m || sys === 'original') return null
  const from = (m[1] || m[2] || m[3]).toLowerCase().startsWith('f') ? 'f' : 'c'
  const to = sys === 'us' ? 'f' : 'c'
  if (from === to) return null
  const conv = (n: number) => (to === 'f' ? Math.round(((n * 9) / 5 + 32) / 5) * 5 : Math.round((((n - 32) * 5) / 9) / 5) * 5)
  return { r: { lo: conv(r.lo), hi: conv(r.hi) }, unit: to === 'f' ? '°F' : '°C' }
}

export interface Amount {
  text: string // as shown ("1½ cups", "a pinch")
  converted: boolean // in another unit than the file's
  original: string // as the file writes it, at this scale
}

// An amount, scaled by k (unless written as fixed, `{=1%tsp}`) and shown in a measuring system.
export function amount(qty: string, unit: string, k: number, sys: UnitSystem, fixed = false): Amount {
  const r0 = parseNumber(qty)
  if (!r0) {
    const text = [qty, unit].filter(Boolean).join(' ')
    return { text, converted: false, original: text }
  }
  const f = fixed ? 1 : k
  return rangeAmount({ lo: r0.lo * f, hi: r0.hi * f }, unit, sys)
}

function rangeAmount(r: Range, unit: string, sys: UnitSystem): Amount {
  const original = formatWritten(r, unit)
  const c = tempTo(r, unit, sys) ?? toSystem(r, unit, sys)
  if (!c) return { text: original, converted: false, original }
  return { text: formatRange(c.r, c.unit), converted: true, original }
}

// In the file's unit; grams and millilitres that scaling took past a thousand read as kg and l.
function formatWritten(r: Range, unit: string): string {
  const u = unit.toLowerCase()
  if ((u === 'g' || u === 'ml') && r.lo >= 1000) return formatRange({ lo: r.lo / 1000, hi: r.hi / 1000 }, u === 'g' ? 'kg' : 'l')
  return formatRange(r, unit)
}

// Temperatures written in a step's text ("180 °C", "350ºF"), in the chosen system.
const TEMP_RE = /(\d{2,3}(?:[.,]\d)?)(\s?)[°º]\s?([CF])\b/gi
export function convertTemps(text: string, sys: UnitSystem): string {
  if (sys === 'original') return text
  return text.replace(TEMP_RE, (whole, num: string, space: string, letter: string) => {
    const c = tempTo({ lo: +num.replace(',', '.'), hi: +num.replace(',', '.') }, letter, sys)
    return c ? `${c.r.lo}${space || ' '}${c.unit}` : whole
  })
}

// ---------- Ingredient list ----------

export interface ListEntry {
  key: string
  name: string
  amount: Amount | null
  notes: string[]
  optional: boolean
  from?: string[] // in a meal plan's list: the recipes that use it
}

// Each ingredient once, its amounts added up where they can be: by name and
// unit, after conversion (so "1 cup" and "100 ml" of milk add up in metric).
// The same amount written three or more times is taken as one total repeated.
export function ingredientList(items: Item[], k: number, sys: UnitSystem): ListEntry[] {
  return mergeRows(recipeRows(items, k, sys), sys)
}

// A row of the list before conversion: summed in the file's unit when it can be.
type Row = ListEntry & { sum: Range | null; unit: string }

// One recipe's ingredients, grouped by name and unit, scaled by k.
function recipeRows(items: Item[], k: number, sys: UnitSystem): Row[] {
  type Group = { name: string; occ: Ingredient[] }
  const groups = new Map<string, Group>()
  for (const it of items) {
    if (it.type !== 'step') continue
    for (const t of it.tokens) {
      if (t.t !== 'ing') continue
      const key = `${t.name.toLowerCase()}|${t.unit.toLowerCase()}`
      const g = groups.get(key)
      if (g) g.occ.push(t)
      else groups.set(key, { name: t.name, occ: [t] })
    }
  }
  const rows: Row[] = []
  for (const [key, g] of groups) {
    const occ = g.occ
    const base = {
      key,
      name: g.name,
      notes: [...new Set(occ.map((o) => o.note).filter(Boolean))],
      optional: occ.every((o) => o.opt),
    }
    const qs = occ.map((o) => o.qty).filter(Boolean)
    const unit = occ[0].unit
    if (!qs.length) {
      rows.push({ ...base, amount: unit ? { text: unit, converted: false, original: unit } : null, sum: null, unit })
      continue
    }
    const repeated = qs.length >= 3 && qs.every((q) => q === qs[0])
    const nums = (repeated ? [qs[0]] : qs).map(parseNumber)
    const scaled = occ.filter((o) => o.qty)
    if (nums.every((n): n is Range => n !== null)) {
      const f = scaled.every((o) => o.fixed) ? 1 : k
      const sum = nums.reduce((a, b) => ({ lo: a.lo + b.lo, hi: a.hi + b.hi }))
      rows.push({ ...base, amount: null, sum: { lo: sum.lo * f, hi: sum.hi * f }, unit })
    } else {
      const text = qs.map((q, i) => amount(q, unit, k, sys, scaled[i]?.fixed).text).join(' + ')
      rows.push({ ...base, amount: { text, converted: false, original: text }, sum: null, unit })
    }
  }
  return rows
}

// Convert, then add up the rows of one ingredient that now share a unit.
function mergeRows(rows: Row[], sys: UnitSystem): ListEntry[] {
  const out: ListEntry[] = []
  const byName = new Map<string, { entry: ListEntry; base: Range; dim: Dim; originals: string[] }>()
  for (const row of rows) {
    const { sum, unit, ...rest } = row
    if (!sum) {
      out.push(rest)
      continue
    }
    const d = unitDef(unit)
    const mergeable = d && sys !== 'original' && !(sys === 'metric' && d.spoon)
    const mergeKey = mergeable ? `${row.name.toLowerCase()}|${d.dim}` : ''
    const prev = mergeKey ? byName.get(mergeKey) : undefined
    if (prev && d) {
      const base = { lo: prev.base.lo + sum.lo * d.ml, hi: prev.base.hi + sum.hi * d.ml }
      prev.base = base
      prev.originals.push(formatWritten(sum, unit))
      prev.entry.amount = { ...rangeAmount(base, prev.dim === 'mass' ? 'g' : 'ml', sys), converted: true, original: prev.originals.join(' + ') }
      prev.entry.notes = [...new Set([...prev.entry.notes, ...row.notes])]
      prev.entry.optional = prev.entry.optional && row.optional
      if (row.from) prev.entry.from = [...new Set([...(prev.entry.from ?? []), ...row.from])]
      continue
    }
    const entry: ListEntry = { ...rest, amount: rangeAmount(sum, unit, sys) }
    out.push(entry)
    if (mergeKey && d) byName.set(mergeKey, { entry, base: { lo: sum.lo * d.ml, hi: sum.hi * d.ml }, dim: d.dim, originals: [entry.amount!.original] })
  }
  return out
}

// One shopping list for several recipes, each at its own scale (a meal plan):
// the same ingredient in the same unit is added up across recipes, then
// converted and merged as in ingredientList. Each entry says which recipes use it.
export function combinedList(recipes: { title: string; items: Item[]; k: number }[], sys: UnitSystem): ListEntry[] {
  const rows = new Map<string, Row>()
  for (const r of recipes) {
    for (const row of recipeRows(r.items, r.k, sys)) {
      const prev = rows.get(row.key)
      if (!prev) {
        rows.set(row.key, { ...row, from: [r.title] })
        continue
      }
      prev.from = [...new Set([...(prev.from ?? []), r.title])]
      prev.notes = [...new Set([...prev.notes, ...row.notes])]
      prev.optional = prev.optional && row.optional
      if (prev.sum && row.sum) prev.sum = { lo: prev.sum.lo + row.sum.lo, hi: prev.sum.hi + row.sum.hi }
      else if (prev.sum || row.sum || prev.amount || row.amount) {
        // Something that doesn't add up ("a pinch" and 2 g): shown side by side.
        const text = (x: Row) => (x.sum ? formatWritten(x.sum, x.unit) : x.amount?.text ?? '')
        const joined = [text(prev), text(row)].filter(Boolean).join(' + ')
        prev.sum = null
        prev.amount = joined ? { text: joined, converted: false, original: joined } : null
      }
    }
  }
  return mergeRows([...rows.values()], sys).sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }))
}

// The ingredients as plain text, one per line, for a shopping list.
export const shoppingLine = (e: ListEntry) => `${e.amount ? e.amount.text + ' ' : ''}${e.name}${e.optional ? tr(' (optional)') : ''}`

export function shoppingText(title: string, list: ListEntry[], servings: string): string {
  return `${title}${servings ? ` (${servings})` : ''}\n${list.map((e) => `- ${shoppingLine(e)}`).join('\n')}\n`
}

// A new recipe's first text.
export function recipeTemplate(name: string): string {
  const title = name.replace(/\.cook$/i, '')
  return `---
title: ${title}
servings: 4
tags: []
---

-- Ingredients start with @, cookware with #, timers with ~.
-- Write each step as a paragraph; leave a blank line between steps.

Bring @water{2%l} to the boil in a #large pot{} with @salt{1%tbsp}.

Add @pasta{400%g} and cook for ~{10%minutes}.
`
}

// ---------- Baker's percentages ----------

const FLOUR_RE = /flour|farinha|harina|farine|mehl|semolina|s[eê]mola|farro|rye meal/i
const LIQUID_RE = /water|[aá]gua|agua|milk|leite|eau|wasser|latte|buttermilk|soro|kefir|beer|cerveja|juice|sumo/i
const NOT_FLOUR_RE = /dust|for (the )?(surface|work|shaping)|polvilhar|tender/i

export interface Bakers {
  flour: number // grams of flour, as written (at a scale of 1)
  grams: Map<string, number> // each ingredient's grams, by lower-case name
  hydration: number | null // liquids ÷ flour
}

// Each ingredient as a share of the flour's weight, as bakers write recipes.
// Weights count; volumes count only for watery liquids (1 ml ≈ 1 g); flour
// marked for dusting is left out.
export function bakers(items: Item[]): Bakers | null {
  const grams = new Map<string, number>()
  let flour = 0
  let liquid = 0
  let liquids = 0
  for (const it of items) {
    if (it.type !== 'step') continue
    for (const t of it.tokens) {
      if (t.t !== 'ing' || !t.qty) continue
      const r = parseNumber(t.qty)
      const d = unitDef(t.unit)
      if (!r || !d) continue
      const isLiquid = LIQUID_RE.test(t.name)
      if (d.dim === 'volume' && !isLiquid) continue
      const g = ((r.lo + r.hi) / 2) * d.ml
      const key = t.name.toLowerCase()
      grams.set(key, (grams.get(key) ?? 0) + g)
      if (FLOUR_RE.test(t.name) && !NOT_FLOUR_RE.test(`${t.name} ${t.note}`)) flour += g
      if (isLiquid) {
        liquid += g
        liquids++
      }
    }
  }
  if (flour <= 0) return null
  return { flour, grams, hydration: liquids ? liquid / flour : null }
}

export const isFlour = (name: string) => FLOUR_RE.test(name)

// ---------- Pantry ----------

// pantry.conf, as Cooklang writes it: TOML-like sections of what is at home.
//
//   [fridge]
//   milk = "1%l"
//   cheese = { quantity = "200%g", expire = "2027-01-10" }
//
//   [pantry]
//   "olive oil" = "1%l"
//   salt
//
// Read forgivingly: quoted or bare names, a quantity string, an inline table
// with quantity, expire and low, or a name alone. An amount of 0 means none left.
export interface PantryItem {
  name: string
  section: string
  quantity: string // as written, "qty%unit"
  expire: string
  low: string
}

function unquote(s: string): string {
  s = s.trim()
  if (/^".*"$/.test(s)) return s.slice(1, -1).replace(/\\(["\\])/g, '$1')
  if (/^'.*'$/.test(s)) return s.slice(1, -1)
  return s
}

// The line without a # comment (outside quotes).
function stripComment(line: string): string {
  let q = ''
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (q) {
      if (c === '\\' && q === '"') i++
      else if (c === q) q = ''
    } else if (c === '"' || c === "'") q = c
    else if (c === '#') return line.slice(0, i)
  }
  return line
}

export function parsePantry(text: string): PantryItem[] {
  const out: PantryItem[] = []
  let section = ''
  for (const raw of clean(text).split('\n')) {
    const line = stripComment(raw).trim()
    if (!line) continue
    let m: RegExpMatchArray | null
    if ((m = line.match(/^\[+\s*(.*?)\s*\]+$/))) {
      section = unquote(m[1])
      continue
    }
    const item: PantryItem = { name: '', section, quantity: '', expire: '', low: '' }
    if ((m = line.match(/^("(?:[^"\\]|\\.)*"|'[^']*'|[^=]+?)\s*=\s*(.*)$/))) {
      item.name = unquote(m[1])
      const v = m[2].trim()
      if (v.startsWith('{')) {
        for (const kv of v.replace(/^\{|\}$/g, '').matchAll(/([\w-]+)\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*'|[^,}]+)/g)) {
          const k = kv[1].toLowerCase()
          const val = unquote(kv[2])
          if (k === 'quantity' || k === 'qty' || k === 'amount') item.quantity = val
          else if (k === 'expire' || k === 'expires' || k === 'expiry') item.expire = val
          else if (k === 'low') item.low = val
        }
      } else item.quantity = unquote(v)
    } else item.name = unquote(line.replace(/^[-*]\s+/, ''))
    item.name = item.name.trim()
    if (item.name) out.push(item)
  }
  return out
}

// How a name is compared: case, underscores, spaces and a plural ending don't count.
function pantryKeys(name: string): string[] {
  const n = name.toLowerCase().replace(/[_\s]+/g, ' ').trim()
  return [...new Set([n, n.replace(/s$/, ''), n.replace(/es$/, '')])]
}

export type Pantry = Map<string, PantryItem>

// What is at home; items written with an amount of 0 are not.
export function pantrySet(items: PantryItem[]): Pantry {
  const m: Pantry = new Map()
  for (const it of items) {
    const n = parseNumber(splitQuantity(it.quantity).qty)
    if (n && n.hi <= 0) continue
    for (const k of pantryKeys(it.name)) if (!m.has(k)) m.set(k, it)
  }
  return m
}

export function inPantry(p: Pantry | null | undefined, name: string): PantryItem | undefined {
  if (!p) return undefined
  for (const k of pantryKeys(name)) {
    const it = p.get(k)
    if (it) return it
  }
  return undefined
}

// A pantry quantity as shown: "1%l" reads "1 l".
export const pantryAmount = (q: string) => {
  const { qty, unit } = splitQuantity(q)
  return [qty, unit].filter(Boolean).join(' ')
}

// The pantry file with one more item, in its [pantry] section (made if missing).
export function addToPantry(text: string, name: string): string {
  const key = /^[A-Za-z0-9_-]+$/.test(name) ? name : JSON.stringify(name)
  const line = `${key} = ""`
  const lines = clean(text).replace(/\n+$/, '').split('\n')
  if (lines.length === 1 && !lines[0].trim()) return `[pantry]\n${line}\n`
  const start = lines.findIndex((l) => /^\[\s*pantry\s*\]$/i.test(stripComment(l).trim()))
  const anySection = lines.some((l) => /^\[.*\]$/.test(stripComment(l).trim()))
  if (start < 0) return anySection ? `${lines.join('\n')}\n\n[pantry]\n${line}\n` : `${lines.join('\n')}\n${line}\n`
  let end = start + 1
  while (end < lines.length && !/^\[.*\]$/.test(stripComment(lines[end]).trim())) end++
  let at = end
  while (at > start + 1 && !lines[at - 1].trim()) at--
  lines.splice(at, 0, line)
  return lines.join('\n') + '\n'
}

export const isPantry = (name: string) => /^pantry\.conf$/i.test(name)

// ---------- Schedule ----------

// How long a step takes by its timers, in seconds (0 when it has none).
export function stepSeconds(item: Item): number {
  if (item.type !== 'step') return 0
  return item.tokens.reduce((a, t) => a + (t.t === 'tm' ? timerSeconds(t.qty, t.unit) : 0), 0)
}

// Working back from when it must be ready: when each step starts and ends
// (milliseconds), steps one after another.
export function backSchedule(seconds: number[], ready: number): { start: number; end: number }[] {
  const out: { start: number; end: number }[] = new Array(seconds.length)
  let end = ready
  for (let i = seconds.length - 1; i >= 0; i--) {
    const start = end - seconds[i] * 1000
    out[i] = { start, end }
    end = start
  }
  return out
}
