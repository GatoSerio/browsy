import type { User } from '../api'

// Jellyfin's app for Android phones and tablets can show Browsy in its window
// (internal/modules/movies/jellyfin.go). This is what it wants of a page, and
// what it can do for one.
type App = { enableFullscreen: () => boolean; disableFullscreen: () => boolean; exitApp: () => void }
const app = (window as { NativeInterface?: App }).NativeInterface

// In that app, and in Jellyfin's for iPhone and iPad, Browsy is its films only.
export const inJellyfin = !!app || 'ExpoAppInfo' in window

// Whether the person sees one part of Browsy, and which.
export const partOf = (user: User) => (user.role !== 'admin' && user.only) || (inJellyfin && (user.role === 'admin' || user.clients !== 'apps') ? 'movies' : '')

export function greetApp() {
  // The one for Windows, Mac and Linux opens the address it was given.
  if ('jmpInfo' in window && location.pathname === '/') history.replaceState(null, '', '/movies')
  if (!app) return
  // Its back button asks the page.
  Object.assign(window, { NavigationHelper: { goBack: () => (window.history.state?.idx > 0 ? window.history.back() : app.exitApp()) } })
  // Until this is asked for, it takes the server for lost.
  fetch('/jellyfin/web/main.browsy.bundle.js').catch(() => {})
}

// Whole screen, without the system's bars. Not something a page can do there.
export const appFullscreen = app && ((on: boolean) => void (on ? app.enableFullscreen() : app.disableFullscreen()))
