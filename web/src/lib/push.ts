import { request } from '../api'
import { mayNotify } from './timers'
import { locale, tr } from './i18n'

// Notices on this device that come also with Browsy closed (internal/push):
// what is new, and the reminders of calendars, tasks and birthdays. They stop
// when this browser logs out.

type What = 'notices' | 'remind'
type State = { key: string; on: boolean; notices: boolean; remind: boolean; devices: number; reminded: number }
type Kept = { notices: boolean; remind: boolean; said?: string } // said: what the server was told with them
const at = '/api/me/push'
const KEPT = 'browsy.push' // turned on here: said again after the next login
export const HIDDEN_KEY = 'browsy.calendars.hidden'

export const pushable = () => 'serviceWorker' in navigator && 'PushManager' in window && typeof Notification !== 'undefined'

const bytes = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))
const text = (b: ArrayBuffer | null) => (b ? btoa(String.fromCharCode(...new Uint8Array(b))).replace(/=+$/, '') : '')

const worker = () => Promise.race([navigator.serviceWorker.ready, new Promise<undefined>((r) => setTimeout(r, 5000))])

export function pushKept(): Kept {
  const none = { notices: false, remind: false }
  try {
    const v = JSON.parse(localStorage.getItem(KEPT) ?? 'null')
    return v === 1 ? { notices: true, remind: false } : { ...none, ...v } // 1: before there were reminders
  } catch {
    return none
  }
}

// The calendars that aren't shown here.
export const hiddenCalendars = (): number[] => {
  try {
    const v = JSON.parse(localStorage.getItem(HIDDEN_KEY) ?? '[]')
    return Array.isArray(v) ? v : []
  } catch {
    return []
  }
}

// Reminders go by this device's clock, language and calendars.
const mine = () => ({ zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', lang: locale, hidden: hiddenCalendars() })

async function subscribe(want: Kept) {
  const { key } = await request<State>('GET', at)
  const reg = await worker()
  if (!reg) throw new Error(tr('This browser can’t show notifications'))
  let sub = await reg.pushManager.getSubscription()
  if (sub && text(sub.options.applicationServerKey) !== text(bytes(key).buffer)) {
    await sub.unsubscribe() // it was made with an older key
    sub = null
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) })
  const me = mine()
  await request('PUT', at, { endpoint: sub.endpoint, keys: sub.toJSON().keys, notices: want.notices, remind: want.remind, ...me })
  localStorage.setItem(KEPT, JSON.stringify({ notices: want.notices, remind: want.remind, said: JSON.stringify(me) }))
}

export async function pushOn(what: What) {
  if (!pushable()) throw new Error(window.isSecureContext ? tr('This browser can’t show notifications') : tr('Notifications need Browsy to be opened over HTTPS'))
  const wrong = await mayNotify()
  if (wrong) throw new Error(wrong)
  await subscribe({ ...pushKept(), [what]: true })
}

export async function pushOff(what: What) {
  const left = { ...pushKept(), [what]: false }
  if (left.notices || left.remind) return subscribe(left)
  localStorage.removeItem(KEPT)
  await request('DELETE', at)
  const sub = await (await worker())?.pushManager.getSubscription()
  await sub?.unsubscribe()
}

export const pushState = () => request<State>('GET', at)

// After a new login the server doesn't know this device any more; and it may
// be in another country, or show other calendars.
export async function pushAgain() {
  const kept = pushKept()
  if (!pushable() || !(kept.notices || kept.remind) || Notification.permission !== 'granted') return
  try {
    const is = await pushState()
    if (is.notices !== kept.notices || is.remind !== kept.remind || (kept.remind && kept.said !== JSON.stringify(mine()))) await subscribe(kept)
  } catch {
    /* the next time */
  }
}
