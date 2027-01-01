import { lazy, Suspense, useEffect, useState } from 'react'
import { Link, Navigate, Route, Routes, useLocation } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { api, ApiError, type User } from './api'
import { Button, Spinner, Waiting } from './components/ui'
import { EventReminders } from './lib/reminders'
import { ActivityProvider } from './lib/activity'
import { partOf } from './lib/app'
import { pushAgain } from './lib/push'
import Shell from './components/Shell'
import { modulesFor, type WebModule } from './modules'
import { useKept as useFilms } from './modules/movies/device'
import { unreachable, useKept } from './modules/music/device'
import Login from './pages/Login'
import Setup from './pages/Setup'
import Home from './pages/Home'
import Browser from './pages/Browser'
import Files from './pages/Files'
import Trash from './pages/Trash'
import Search from './pages/Search'
import { rich, tr } from './lib/i18n'
const CalendarPage = lazy(() => import('./pages/Calendar'))
const Contacts = lazy(() => import('./pages/Contacts'))
const Tasks = lazy(() => import('./pages/Tasks'))

const Offline = lazy(() => import('./pages/Offline'))
const Admin = lazy(() => import('./pages/Admin'))
const Account = lazy(() => import('./pages/Account'))
const Suggestions = lazy(() => import('./pages/Suggestions'))
const WhatsNew = lazy(() => import('./pages/WhatsNew'))
const About = lazy(() => import('./pages/About'))
const Duplicates = lazy(() => import('./pages/Duplicates'))
const Compare = lazy(() => import('./pages/Compare'))
const SpeedTest = lazy(() => import('./pages/SpeedTest'))
const Shares = lazy(() => import('./pages/Shares'))
const ConnectClient = lazy(() => import('./pages/ConnectClient'))
const ShareInbox = lazy(() => import('./pages/ShareInbox'))
const PublicShare = lazy(() => import('./pages/PublicShare'))
const PublicUpload = lazy(() => import('./pages/PublicUpload')) // upload requests
const AccountLink = lazy(() => import('./pages/AccountLink'))
const DisksOverview = lazy(() => import('./pages/Disks').then((m) => ({ default: m.DisksOverview })))
const DiskDetail = lazy(() => import('./pages/Disks').then((m) => ({ default: m.DiskDetail })))

export default function App() {
  // Share links are public: no login, no app shell.
  // So are invite and password reset links.
  const path = useLocation().pathname
  if (path.startsWith('/s/') || path.startsWith('/u/') || path.startsWith('/join/') || path.startsWith('/reset/'))
    return (
      <Suspense fallback={<FullScreen><Spinner className="h-8 w-8" /></FullScreen>}>
        <Routes>
          <Route path="/s/:token" element={<PublicShare />} />
          <Route path="/u/:token" element={<PublicUpload />} />
          <Route path="/join/:token" element={<AccountLink />} />
          <Route path="/reset/:token" element={<AccountLink />} />
        </Routes>
      </Suspense>
    )
  return <LoggedIn />
}

function LoggedIn() {
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setupNeeded })
  const me = useQuery({
    queryKey: ['me'],
    queryFn: api.me,
    enabled: setup.data?.needed === false,
    // While logged out, a refetch on focus would put the query back into its
    // loading state (it has no data yet) and remount the login form, losing a
    // half-done two-step login when you switch to a password manager and back.
    refetchOnWindowFocus: (q) => q.state.data !== undefined,
    refetchOnReconnect: (q) => q.state.data !== undefined,
  })

  // Without the server there is the music and the films kept here. That stays, playing,
  // until the server has answered.
  const lost = !me.data && [setup, me].some((q) => !q.data && (q.fetchStatus === 'paused' || (q.failureCount > 0 && !navigator.onLine) || (q.isError && unreachable(q.error))))
  const [away, setAway] = useState(false)
  useEffect(() => {
    if (lost) setAway(true)
    else if (me.data) setAway(false)
  }, [lost, me.data])
  const id = me.data?.id
  useEffect(() => {
    if (id) void pushAgain()
  }, [id])
  if ((away || lost) && !me.data && !setup.data?.needed && !(me.isError && !unreachable(me.error)))
    return (
      <Suspense fallback={<FullScreen><Spinner className="h-8 w-8" /></FullScreen>}>
        <Offline busy={setup.isFetching || me.isFetching} retry={() => void (setup.data ? me : setup).refetch()} />
      </Suspense>
    )

  if (setup.isLoading || me.isLoading)
    return (
      <FullScreen>
        <Waiting
          label={setup.isLoading ? tr('Connecting to Browsy…') : tr('Loading your account…')}
          hint={setup.isLoading
            ? (setup.failureCount > 0 ? tr('The server didn’t answer; trying again.') : tr('The server or the connection to it is slow to answer.'))
            : tr('The server is slow to answer; a disk that was asleep can take up to half a minute to wake up.')}
        />
        <Instead onPress={() => setAway(true)} />
      </FullScreen>
    )
  if (setup.isError) return <FullScreen><p className="text-bad">{tr('Cannot reach the Browsy server.')}</p></FullScreen>
  if (setup.data?.needed) return <Setup />
  if (me.error instanceof ApiError && me.error.status === 401) return <Login />
  if (!me.data) return <FullScreen><p className="text-bad">{String(me.error)}</p></FullScreen>
  const part = partOf(me.data)
  const one = part && modulesFor(me.data).find((m) => m.id === part)
  if (one)
    return (
      <ActivityProvider>
        <OnePart user={me.data} part={one} />
      </ActivityProvider>
    )
  if ((me.data.clients === 'apps' || me.data.only) && me.data.role !== 'admin') 
    return (
      <ActivityProvider>
        <AppsOnly user={me.data} />
      </ActivityProvider>
    )

  return (
    <ActivityProvider plays>
      <EventReminders />
      <Shell user={me.data}>
        <Suspense fallback={<Spinner className="m-8" />}>
          <Routes>
            <Route path="/" element={<Home user={me.data} />} />
            <Route path="/files" element={<Files user={me.data} />} />
            <Route path="/files/:disk/*" element={<Browser user={me.data} />} />
            <Route path="/search" element={<Search />} />
            <Route path="/trash" element={<Trash me={me.data} />} />
            <Route path="/calendar" element={<CalendarPage user={me.data} />} />
            <Route path="/contacts" element={<Contacts user={me.data} />} />
            <Route path="/tasks" element={<Tasks user={me.data} />} />
            <Route path="/disks" element={<DisksOverview user={me.data} />} />
            <Route path="/duplicates" element={<Duplicates />} />
            <Route path="/compare" element={<Compare />} />
            <Route path="/speedtest" element={<SpeedTest user={me.data} />} />
            <Route path="/disks/:disk" element={<DiskDetail user={me.data} />} />
            <Route path="/account" element={<Account user={me.data} />} />
            <Route path="/suggestions" element={<Suggestions />} />
            <Route path="/whats-new" element={<WhatsNew />} />
            <Route path="/about" element={<About user={me.data} />} />
            <Route path="/shares" element={<Shares user={me.data} />} />
            <Route path="/share" element={<ShareInbox user={me.data} />} />
            <Route path="/connect/:token" element={<ConnectClient user={me.data} />} />
            {modulesFor(me.data).map((m) => (
              <Route key={m.id} path={`/${m.id}/*`} element={<m.Page user={me.data} />} />
            ))}
            {me.data.role === 'admin' && <Route path="/admin" element={<Admin me={me.data} />} />}
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Suspense>
      </Shell>
    </ActivityProvider>
  )
}

// For people who have one part of Browsy only, or see it in Jellyfin's app:
// it, and their account.
function OnePart({ user, part }: { user: User; part: WebModule }) {
  return (
    <main className="min-h-dvh pb-[env(safe-area-inset-bottom)]">
      <Suspense fallback={null}>{part.Always && <part.Always />}</Suspense>
      <Suspense fallback={<Spinner className="m-8" />}>
        <Routes>
          <Route path={`/${part.id}/*`} element={<part.Page user={user} />} />
          <Route path="/account" element={<Account user={user} />} />
          <Route path="/about" element={<About user={user} />} />
          <Route path="*" element={<Navigate to={`/${part.id}`} replace />} />
        </Routes>
      </Suspense>
    </main>
  )
}

// For people who use the apps only: their account, and approving an app's login.
function AppsOnly({ user }: { user: User }) {
  return (
    <div className="min-h-dvh pt-[env(safe-area-inset-top)]">
      <header className="flex items-center gap-3 border-b border-lift px-4 py-3">
        <Link to="/" className="flex items-center gap-2">
          <img src="/icon.svg" alt="" className="h-8 w-8" />
          <span className="text-lg font-semibold">{tr('Browsy')}</span>
        </Link>
        <span className="flex-1" />
        <Link to="/account" className="text-read text-soft hover:text-ink">
          {user.username}
        </Link>
      </header>
      <Suspense fallback={<Spinner className="m-8" />}>
        <Routes>
          <Route path="/connect/:token" element={<ConnectClient user={user} />} />
          <Route path="/account" element={<Account user={user} />} />
          <Route path="/whats-new" element={<WhatsNew />} />
          <Route path="/about" element={<About user={user} />} />
          <Route
            path="*"
            element={user.only ? <p className="p-8 text-center text-read text-soft">{tr('There is nothing for you here now. Ask an admin.')}</p> :
              <div className="mx-auto max-w-xl space-y-4 p-6 text-read text-soft">
                <h1 className="text-xl font-semibold text-ink">{tr('Use the Nextcloud apps')}</h1>
                <p>
                  {rich('Your account uses the apps only: open your files with the Nextcloud app on your phone or computer. To connect a new one, log in in the app with this address, {origin}, and approve it here when asked.', { origin: <span className="font-mono text-ink">{window.location.origin}</span> })}
                </p>
                <p>
                  {rich('Other apps (a network drive, WebDAV apps) log in with an app password, made in <a>Account</a>.', { a: (x) => <Link to="/account" className="text-accent underline">{x}</Link> })}
                </p>
              </div>
            }
          />
        </Routes>
      </Suspense>
    </div>
  )
}

// While the server takes long: what is kept here.
function Instead({ onPress }: { onPress: () => void }) {
  const [late, setLate] = useState(false)
  const { sets } = useKept()
  const { films } = useFilms()
  useEffect(() => {
    const t = setTimeout(() => setLate(true), 4000)
    return () => clearTimeout(t)
  }, [])
  return late && (sets.length > 0 || films.size > 0) ? <Button onClick={onPress}>{tr('Play what is on this device')}</Button> : null
}

export function FullScreen({ children }: { children: React.ReactNode }) {
  return <div className="flex min-h-dvh flex-col items-center justify-center gap-6 p-4">{children}</div>
}
