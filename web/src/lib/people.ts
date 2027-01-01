import type { ContactInfo } from '../api'
import { locale, tr } from './i18n'

const pad = (n: number) => String(n).padStart(2, '0')
const leap = (y: number) => new Date(y, 1, 29).getMonth() === 1

// The days a birthday (1985-04-12, or --04-12) falls on between two days, and
// the age then. Who was born on 29 February has it on the 28th in most years.
export function bornOn(birthday: string | undefined, from: string, to: string): { day: string; age: number }[] {
  const m = /^(\d{4}|-)-(\d\d)-(\d\d)$/.exec(birthday ?? '')
  if (!m) return []
  const born = Number(m[1]) || 0
  const out = []
  for (let y = Number(from.slice(0, 4)); y <= Number(to.slice(0, 4)); y++) {
    const day = `${y}-${m[2]}-${m[2] === '02' && m[3] === '29' && !leap(y) ? '28' : m[3]}`
    if (day >= from && day <= to && y >= born) out.push({ day, age: born ? y - born : 0 })
  }
  return out
}

// "12 April 1985", or without the year.
export function birthdayText(birthday: string): string {
  const [y, m, d] = birthday.replace(/^--/, '0-').split('-').map(Number)
  return new Date(y || 2000, m - 1, d).toLocaleDateString(locale, { day: 'numeric', month: 'long', ...(y ? { year: 'numeric' } : {}) })
}

// The age on a day, where the year is known.
export function ageOn(birthday: string, now = new Date()): number | undefined {
  const m = /^(\d{4})-(\d\d-\d\d)$/.exec(birthday)
  if (!m) return
  return now.getFullYear() - Number(m[1]) - (`${pad(now.getMonth() + 1)}-${pad(now.getDate())}` < m[2] ? 1 : 0)
}

// What a number, address or link is for, as the server names it; else it is
// the person's own words.
export const KINDS: Record<string, string> = { mobile: tr('mobile'), home: tr('home'), work: tr('work'), main: tr('main'), fax: 'fax', pager: 'pager', other: tr('other') }
export const kindText = (t: string) => KINDS[t] ?? t

// What stands below someone's name.
export const roleOf = (i: ContactInfo) => [i.title, i.org !== i.name && i.org].filter(Boolean).join(' · ')
