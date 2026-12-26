// A meal plan: a Markdown file in a folder of recipes (Meal plan.md), meant
// to be read and edited by hand as well as by Browsy's planner:
//
//   # Meal plan
//
//   ## Week of 2026-12-14
//
//   ### Monday
//   - [Pancakes](Pancakes.cook), 4 servings
//   - Dinner: [Lentil soup](Soups/Lentil%20soup.cook), 2 servings
//   - Eating out
//
//   ### Tuesday
//
// `## ` starts a week (the date in it, YYYY-MM-DD, is its Monday; the
// heading may be left out for a single week). `### ` starts a day, named by
// its weekday. Each `- ` line under a day is a meal: a link to a .cook file,
// relative to the plan's folder, then the servings ("4 servings", "× 4", "for
// 4"; left out, the recipe's own are used). Words before the link ending in
// a colon ("Dinner:") name the meal. Anything else is kept as written.
// Pure: no React, no DOM.

export interface PlanMeal {
  kind: 'meal'
  label: string // "Dinner", or ''
  title: string
  path: string // relative to the plan's folder
  servings: number | null
}
export interface PlanText {
  kind: 'text'
  raw: string // the line as written
}
export type PlanItem = PlanMeal | PlanText
export interface PlanDay {
  heading: string // as written ("Monday", "Saturday lunch")
  weekday: number | null // 0 = Monday … 6 = Sunday
  items: PlanItem[]
}
export interface PlanWeek {
  heading: string // '' for the unnamed first week
  start: string | null // its Monday, YYYY-MM-DD
  intro: string[] // lines between the week's heading and its first day
  days: PlanDay[]
}
export interface MealPlan {
  title: string
  head: string[] // lines before the first week or day
  weeks: PlanWeek[]
}

export const WEEKDAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']
const DAY_WORDS: [RegExp, number][] = [
  [/^(mon|seg)/i, 0],
  [/^(tue|ter)/i, 1],
  [/^(wed|qua)/i, 2],
  [/^(thu|qui)/i, 3],
  [/^(fri|sex)/i, 4],
  [/^(sat|s[aá]b)/i, 5],
  [/^(sun|dom)/i, 6],
]
export const isMealPlan = (name: string) => /^meal[ _-]?plan\b.*\.(md|markdown)$/i.test(name)
export const MEAL_PLAN_FILE = 'Meal plan.md'

const ISO_RE = /(\d{4})-(\d{2})-(\d{2})/
const MEAL_RE = /^(?:([^[\]]{1,40}?):\s*)?\[([^\]]*)\]\(\s*(<[^>]*>|(?:[^()]|\([^()]*\))+?)\s*\)\s*(.*)$/

function weekdayOf(heading: string): number | null {
  const w = heading.trim()
  for (const [re, n] of DAY_WORDS) if (re.test(w)) return n
  return null
}

function decodePath(href: string): string {
  let p = href.trim()
  if (p.startsWith('<') && p.endsWith('>')) p = p.slice(1, -1)
  try {
    return decodeURIComponent(p)
  } catch {
    return p
  }
}

// Spaces and brackets escaped, the rest left readable.
export function encodePath(path: string): string {
  return path.replace(/%/g, '%25').replace(/ /g, '%20').replace(/\(/g, '%28').replace(/\)/g, '%29')
}

function parseServings(rest: string): number | null {
  const m = rest.match(/(?:×|\bx|\bfor)?\s*(\d+(?:[.,]\d+)?)/i)
  if (!m) return null
  const n = Number(m[1].replace(',', '.'))
  return n > 0 && n <= 1000 ? n : null
}

export function parseMealPlan(text: string): MealPlan {
  const plan: MealPlan = { title: '', head: [], weeks: [] }
  let week: PlanWeek | null = null
  let day: PlanDay | null = null
  let inComment = false
  const lines = text.replace(/^﻿/, '').replace(/\r/g, '').split('\n')
  for (const line of lines) {
    const t = line.trim()
    // The explanation at the top is written again on each save.
    if (!week && !day && (inComment || t.startsWith('<!--'))) {
      inComment = !t.includes('-->')
      continue
    }
    let m: RegExpMatchArray | null
    if (!plan.title && !week && (m = t.match(/^#\s+(.*)$/))) {
      plan.title = m[1].trim()
      continue
    }
    if ((m = t.match(/^##\s+(.*?)\s*#*$/)) && !t.startsWith('###')) {
      const iso = m[1].match(ISO_RE)
      week = { heading: m[1], start: iso ? iso[0] : null, intro: [], days: [] }
      plan.weeks.push(week)
      day = null
      continue
    }
    if ((m = t.match(/^###\s+(.*?)\s*#*$/))) {
      if (!week) {
        week = { heading: '', start: null, intro: [], days: [] }
        plan.weeks.push(week)
      }
      day = { heading: m[1], weekday: weekdayOf(m[1]), items: [] }
      week.days.push(day)
      continue
    }
    if (!week) {
      plan.head.push(line)
      continue
    }
    if (!day) {
      week.intro.push(line)
      continue
    }
    if (!t) continue
    if ((m = t.match(/^[-*+]\s+(.*)$/))) {
      const mm = m[1].match(MEAL_RE)
      const path = mm ? decodePath(mm[3]) : ''
      // Only recipes in this folder or below: not web addresses or absolute paths.
      if (mm && /\.cook$/i.test(path) && !/^([a-z][a-z0-9+.-]*:|[/\\])/i.test(path)) {
        day.items.push({ kind: 'meal', label: (mm[1] ?? '').trim(), title: mm[2].trim(), path, servings: parseServings(mm[4]) })
        continue
      }
    }
    day.items.push({ kind: 'text', raw: line })
  }
  // Blank lines at the edges are not kept.
  const trim = (a: string[]) => {
    while (a.length && !a[0].trim()) a.shift()
    while (a.length && !a[a.length - 1].trim()) a.pop()
  }
  trim(plan.head)
  for (const w of plan.weeks) trim(w.intro)
  return plan
}

const HELP = `<!--
A meal plan, shown as a planner by Browsy. You can also edit it by hand:
  ## Week of 2026-12-14                      a week, by the date of its Monday
  ### Monday                                 a day
  - [Pancakes](Pancakes.cook), 4 servings    a recipe in this folder or one inside it
  - Dinner: [Soup](Soups/Soup.cook)          a meal's name first; no servings: the recipe's own
  - Eating out                               anything else is kept as written
-->`

function mealLine(m: PlanMeal): string {
  const serv = m.servings ? `, ${fmt(m.servings)} ${m.servings === 1 ? 'serving' : 'servings'}` : ''
  const title = m.title.replace(/[[\]]/g, '')
  return `- ${m.label ? m.label + ': ' : ''}[${title}](${encodePath(m.path)})${serv}`
}
const fmt = (n: number) => String(Math.round(n * 100) / 100)

export function serializeMealPlan(plan: MealPlan): string {
  const out: string[] = [HELP, `# ${plan.title || 'Meal plan'}`, '']
  if (plan.head.length) out.push(...plan.head, '')
  for (const w of plan.weeks) {
    if (w.heading) out.push(`## ${w.heading}`, '')
    if (w.intro.length) out.push(...w.intro, '')
    for (const d of w.days) {
      out.push(`### ${d.heading}`)
      for (const it of d.items) out.push(it.kind === 'meal' ? mealLine(it) : it.raw)
      out.push('')
    }
  }
  return out.join('\n').replace(/\n+$/, '\n')
}

// ---------- Dates ----------

export const isoDate = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

export function mondayOf(d: Date): Date {
  const x = new Date(d.getFullYear(), d.getMonth(), d.getDate())
  x.setDate(x.getDate() - ((x.getDay() + 6) % 7))
  return x
}

export function fromIso(s: string): Date {
  const [y, m, d] = s.split('-').map(Number)
  return new Date(y, m - 1, d)
}

export function addDays(d: Date, n: number): Date {
  const x = new Date(d)
  x.setDate(x.getDate() + n)
  return x
}

// An empty week of seven days, starting on the Monday given.
export function newWeek(monday: Date): PlanWeek {
  return { heading: `Week of ${isoDate(monday)}`, start: isoDate(monday), intro: [], days: WEEKDAYS.map((name, i) => ({ heading: name, weekday: i, items: [] })) }
}

// A new plan file: this week, empty.
export function newMealPlan(today = new Date()): string {
  return serializeMealPlan({ title: 'Meal plan', head: [], weeks: [newWeek(mondayOf(today))] })
}

// The day's date, when its week says when it starts.
export function dayDate(w: PlanWeek, d: PlanDay): Date | null {
  if (!w.start || d.weekday === null) return null
  return addDays(fromIso(w.start), d.weekday)
}

// Every meal in some weeks, for the shopping list.
export const mealsOf = (weeks: PlanWeek[]): PlanMeal[] => weeks.flatMap((w) => w.days.flatMap((d) => d.items.filter((i): i is PlanMeal => i.kind === 'meal')))

// A week with all seven days, in order: days the file leaves out are added,
// days not named by a weekday come last.
export function fullWeek(w: PlanWeek): PlanWeek {
  const days: PlanDay[] = []
  for (let i = 0; i < 7; i++) {
    const have = w.days.filter((d) => d.weekday === i)
    days.push(...(have.length ? have : [{ heading: WEEKDAYS[i], weekday: i, items: [] }]))
  }
  days.push(...w.days.filter((d) => d.weekday === null))
  return { ...w, days }
}
