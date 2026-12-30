import { request } from '../api'
import { mayNotify } from './timers'
import { tr } from './i18n'

// Notices on this device that come also with Browsy closed (internal/push).
// They stop when this browser logs out.

type State = { key: string; on: boolean; devices: number }
const at = '/api/me/push'
const KEPT = 'browsy.push' // turned on here: said again after the next login

export const pushable = () => 'serviceWorker' in navigator && 'PushManager' in window && typeof Notification !== 'undefined'

const bytes = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))
const text = (b: ArrayBuffer | null) => (b ? btoa(String.fromCharCode(...new Uint8Array(b))).replace(/=+$/, '') : '')

const worker = () => Promise.race([navigator.serviceWorker.ready, new Promise<undefined>((r) => setTimeout(r, 5000))])

async function subscribe() {
  const { key } = await request<State>('GET', at)
  const reg = await worker()
  if (!reg) throw new Error(tr('This browser can’t show notifications'))
  let sub = await reg.pushManager.getSubscription()
  if (sub && text(sub.options.applicationServerKey) !== text(bytes(key).buffer)) {
    await sub.unsubscribe() // it was made with an older key
    sub = null
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) })
  await request('PUT', at, { endpoint: sub.endpoint, keys: sub.toJSON().keys })
}

export async function pushOn() {
  if (!pushable()) throw new Error(window.isSecureContext ? tr('This browser can’t show notifications') : tr('Notifications need Browsy to be opened over HTTPS'))
  const wrong = await mayNotify()
  if (wrong) throw new Error(wrong)
  await subscribe()
  localStorage.setItem(KEPT, '1')
}

export async function pushOff() {
  localStorage.removeItem(KEPT)
  await request('DELETE', at)
  const sub = await (await worker())?.pushManager.getSubscription()
  await sub?.unsubscribe()
}

export const pushState = () => request<State>('GET', at)

// After a new login the server doesn't know this device any more.
export async function pushAgain() {
  if (!pushable() || !localStorage.getItem(KEPT) || Notification.permission !== 'granted') return
  try {
    if (!(await pushState()).on) await subscribe()
  } catch {
    /* the next time */
  }
}
