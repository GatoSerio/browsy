import { Fragment, createElement, type ReactNode } from 'react'

// The words Browsy shows, in the language someone reads.
//
// The English text is written where it is used, and is also its name in a
// language's list (src/languages): what a list doesn't have yet is shown in
// English. The list is loaded before the rest of the app (main.tsx), so text
// can be looked up anywhere, also outside components; choosing another
// language loads the page again.

type Counted = { [form in Intl.LDMLPluralRule]?: string }
export type Words = Record<string, string | Counted>

// Each language in its own words. `locale` is for its dates and numbers when
// the browser is set to another language.
export const LANGUAGES = {
  en: { name: 'English', locale: 'en-GB' },
  pt: { name: 'Português', locale: 'pt-PT' },
} as const
export type Language = keyof typeof LANGUAGES

const lists: { [l in Language]?: () => Promise<{ default: Words }> } = {
  pt: () => import('../languages/pt.json'),
}

const KEY = 'browsy.language'
const base = (l: string) => l.toLowerCase().split('-')[0]
const known = (l: string | null): l is Language => !!l && Object.hasOwn(LANGUAGES, l)

// The one chosen on this device; null follows the browser.
export function chosenLanguage(): Language | null {
  try {
    const l = localStorage.getItem(KEY)
    return known(l) ? l : null
  } catch {
    return null
  }
}

export function chooseLanguage(l: Language | null) {
  if (l) localStorage.setItem(KEY, l)
  else localStorage.removeItem(KEY)
  location.reload()
}

const wanted = navigator.languages?.length ? navigator.languages : [navigator.language || 'en']
export const browserLanguage: Language = wanted.map(base).find(known) ?? 'en'
export const language: Language = chosenLanguage() ?? browserLanguage

// For dates, numbers and sorting: the browser's own way of writing the
// language, if it has one ("en-US"), so days and months stay in their order.
export const locale: string = wanted.find((l) => base(l) === language) ?? LANGUAGES[language].locale

const forms = new Intl.PluralRules(locale)
let words: Words = {}
let shapes: [RegExp, string[], string][] | undefined

export async function loadLanguage() {
  document.documentElement.lang = locale
  const load = lists[language]
  if (!load) return
  try {
    words = (await load()).default
  } catch (e) {
    // Offline before it was ever fetched, say: English is better than nothing.
    console.warn('language not loaded', e)
  }
}

type Value = string | number | boolean | null | undefined
export type Vars = Record<string, Value>

// {n} counts something, and is written as such ("1,200"); another number may
// be a year or an address, and stays as it is.
const show = (k: string, v: Value) => (v === null || v === undefined || typeof v === 'boolean' ? '' : k === 'n' && typeof v === 'number' ? v.toLocaleString(locale) : String(v))
const fill = (text: string, vars?: Vars) => (vars ? text.replace(/\{(\w+)\}/g, (all, k: string) => (k in vars ? show(k, vars[k]) : all)) : text)
const find = (text: string) => {
  const w = words[text]
  return typeof w === 'string' ? w : text
}

// tr('Move to trash'), tr('Moved to {folder}', { folder })
export const tr = (text: string, vars?: Vars) => fill(find(text), vars)

// The same English word can need another word elsewhere: trc('a list', 'Order').
export const trc = (where: string, text: string) => {
  const w = words[`${where}|${text}`]
  return typeof w === 'string' ? w : text
}

function counted(n: number, one: string, other: string) {
  const w = words[other]
  if (typeof w === 'object') return w[forms.select(n)] ?? w.other ?? other
  return n === 1 ? one : other
}

// trn(3, '{n} file', '{n} files'): a language can have more forms than two.
export const trn = (n: number, one: string, other: string, vars?: Vars) => fill(counted(n, one, other), { n, ...vars })

// Text with things in it: rich('Ask <b>{name}</b> about it', { b: (x) => <b>{x}</b>, name }).
type Part = ReactNode | ((inside: ReactNode) => ReactNode)

export function rich(text: string, parts: Record<string, Part>): ReactNode {
  return dress(find(text), parts)
}

export const richn = (n: number, one: string, other: string, parts: Record<string, Part>): ReactNode => dress(counted(n, one, other), { n, ...parts })

function dress(text: string, parts: Record<string, Part>): ReactNode {
  const out: ReactNode[] = []
  let at = 0
  for (const m of text.matchAll(/<(\w+)>(.*?)<\/\1>|\{(\w+)\}/gs)) {
    const part = parts[m[1] ?? m[3]]
    if (part === undefined && !((m[1] ?? m[3]) in parts)) continue
    if (m.index > at) out.push(text.slice(at, m.index))
    if (m[1]) out.push(typeof part === 'function' ? part(dress(m[2], parts)) : m[2])
    else out.push(typeof part === 'function' ? null : typeof part === 'number' ? show(m[3], part) : part)
    at = m.index + m[0].length
  }
  if (at < text.length) out.push(text.slice(at))
  return createElement(Fragment, null, ...out)
}

// What the server says comes in English (languages/server.json lists it all).
// A message with something in it, such as a name, is found by its shape:
// "{a} already exists". What an {error} holds is another message.
export function trServer(text: string | undefined): string {
  if (!text || language === 'en') return text ?? ''
  const w = words[`server|${text}`]
  if (typeof w === 'string') return w
  shapes ??= Object.entries(words).flatMap(([k, v]) => {
    if (typeof v !== 'string' || !k.startsWith('server|') || !k.includes('{')) return []
    const names: string[] = []
    const shape = k.slice(7).replace(/[.*+?^$()|[\]\\]/g, '\\$&').replace(/\{(\w+)\}/g, (_, n: string) => (names.push(n), '(.+)'))
    return [[new RegExp(`^${shape}$`, 's'), names, v] as [RegExp, string[], string]]
  })
  // The shape that says the most first: "{a} answered {b}" fits a lot.
  shapes.sort((a, b) => b[0].source.length - a[0].source.length)
  for (const [shape, names, v] of shapes) {
    const m = shape.exec(text)
    if (m) return fill(v, Object.fromEntries(names.map((n, i) => [n, n === 'error' ? trServer(m[i + 1]) : m[i + 1]])))
  }
  // "Photos/a.jpg: not found"
  const at = text.lastIndexOf(': ') + 2
  const end = at > 1 && words[`server|${text.slice(at)}`]
  return typeof end === 'string' ? text.slice(0, at) + end : text
}

// 1.5 as people write it here: "1,5". At least `least` decimals, at most `most`.
export const digits = (n: number, most: number, least = most) => n.toLocaleString(locale, { maximumFractionDigits: most, minimumFractionDigits: least })

// "a, b and c"
export const listed = (names: string[], type: 'conjunction' | 'disjunction' = 'conjunction') => new Intl.ListFormat(locale, { type }).format(names)
