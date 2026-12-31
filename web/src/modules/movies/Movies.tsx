import { useState, type ReactNode } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router'
import { useQuery, type UseQueryResult } from '@tanstack/react-query'
import { Bell, CalendarSync, ChartColumn, Dices, Ellipsis, Import, ListChecks, Settings2, Smartphone, Tv } from 'lucide-react'
import type { User } from '../../api'
import PageHeader from '../../components/PageHeader'
import Choice from '../../components/Choice'
import { Heading } from '../../components/Listing'
import { Button, IconButton, LoadError, Menu, MenuItem, Spinner, cx } from '../../components/ui'
import { locale, tr, trc } from '../../lib/i18n'
import { TvDialog } from './Dialogs'
import BringDialog from './BringDialog'
import SettingsDialog from './Settings'
import ItemPage from './ItemPage'
import Library from './Library'
import Watch from './Watch'
import { moviesApi, type All, type Card, type Home } from './api'
import { Credit, HoursNote, Picture, Row, itemLink } from './parts'
import { dayOf, episodeCode } from './names'
import NoticesDialog from './NoticesDialog'
import PersonPage from './PersonPage'
import Sets from './Sets'
import Spotlight, { spotlit } from './Spotlight'
import Tidy from './Tidy'
import Tonight from './Tonight'
import YearPage from './Year'
import OnDevice from './OnDevice'
import Services from './Services'
import { useKept } from './device'

export default function Movies({ user }: { user: User }) {
  return (
    <Routes>
      <Route path="i/:id" element={<ItemPage user={user} />} />
      <Route path="p/:id" element={<PersonPage />} />
      <Route path="watch/:id" element={<Watch />} />
      <Route path="*" element={<Lists user={user} />} />
    </Routes>
  )
}

const PAGES = { '/movies': 'home', '/movies/films': 'films', '/movies/series': 'series', '/movies/sets': 'sets', '/movies/tidy': 'tidy', '/movies/tonight': 'tonight', '/movies/year': 'year', '/movies/device': 'device' } as const

function Lists({ user }: { user: User }) {
  const [settings, setSettings] = useState(false)
  const [tv, setTv] = useState(false)
  const [bring, setBring] = useState(false)
  const [bell, setBell] = useState(false)
  const [services, setServices] = useState(false)
  const at = PAGES[useLocation().pathname.replace(/\/$/, '') as keyof typeof PAGES] ?? 'home'
  const kept = useKept().films.size
  const navigate = useNavigate()
  const list = useQuery({ queryKey: ['movies', 'all'], queryFn: moviesApi.all, refetchInterval: (q) => (q.state.data?.todo ? 3000 : 60_000) })
  const admin = user.role === 'admin'
  const own = !['home', 'films', 'series'].includes(at) // pages with a heading of their own
  const forYou = useQuery({ queryKey: ['movies', 'home'], queryFn: moviesApi.home, refetchInterval: 60_000, enabled: at === 'home' && !!list.data?.setUp })
  const top = at === 'home' && forYou.data?.open ? spotlit(forYou.data) : []
  const tabs = [['/movies', tr('For you'), 'home'], ['/movies/films', tr('Films'), 'films'], ['/movies/series', trc('many', 'Series'), 'series']] as const
  // On a phone all of this is behind one button.
  const actions: [string, typeof Tv, () => void][] = [
    [tr('What to watch'), Dices, () => navigate('/movies/tonight')],
    [tr('My year'), ChartColumn, () => navigate('/movies/year')],
    ...(kept > 0 ? [[tr('On this device'), Smartphone, () => navigate('/movies/device')] as [string, typeof Tv, () => void]] : []),
    [tr('Tell me what is new'), Bell, () => setBell(true)],
    [tr('Connect a TV'), Tv, () => setTv(true)],
    [tr('Bring what you have seen from Jellyfin'), Import, () => setBring(true)],
    [tr('Trakt and Letterboxd'), CalendarSync, () => setServices(true)],
    ...(admin ? ([[tr('Tidy up'), ListChecks, () => navigate('/movies/tidy')], [tr('Settings'), Settings2, () => setSettings(true)]] as [string, typeof Tv, () => void][]) : []),
  ]
  return (
    <div>
      <PageHeader
        title={tr('Movies')}
        over={top.length > 0}
        tabs={
          <nav aria-label={tr('Movies')} className="flex overflow-x-auto [scrollbar-width:none]">
            {tabs.map(([to, label, which]) => (
              <Link key={to} to={to} onClick={() => window.scrollTo(0, 0)} aria-current={at === which ? 'page' : undefined} className={cx('relative flex min-h-11 shrink-0 items-center px-3 text-read font-semibold', at === which ? 'text-ink' : 'text-soft')}>
                {label}
                {at === which && <span aria-hidden className="absolute inset-x-3 bottom-1 h-0.5 rounded-full bg-accent" />}
              </Link>
            ))}
          </nav>
        }
      >
        <div className="flex items-center gap-1 max-sm:hidden">
          <Button onClick={() => setTv(true)}>
            <Tv className="h-4 w-4" /> {tr('Connect a TV')}
          </Button>
          <IconButton label={tr('Tell me what is new')} onClick={() => setBell(true)}>
            <Bell className="h-5 w-5" />
          </IconButton>
          {admin && (
            <IconButton label={tr('Tidy up')} onClick={() => navigate('/movies/tidy')}>
              <ListChecks className="h-5 w-5" />
            </IconButton>
          )}
          {admin && (
            <IconButton label={tr('Settings')} onClick={() => setSettings(true)}>
              <Settings2 className="h-5 w-5" />
            </IconButton>
          )}
        </div>
        <More>
          {(close) =>
            actions.map(([label, Icon, run]) => (
              <MenuItem key={label} icon={<Icon className="h-5 w-5 shrink-0" />} onClick={() => (close(), run())}>
                {label}
              </MenuItem>
            ))
          }
        </More>
      </PageHeader>
      <div className="p-4 xl:px-6">
        {list.isLoading ? (
          <Spinner className="m-3" />
        ) : !list.data ? (
          <LoadError query={list} />
        ) : !list.data.setUp ? (
          <Empty admin={admin} onChoose={() => setSettings(true)} />
        ) : own ? (
          at === 'sets' ? (
            <Sets />
          ) : at === 'tonight' ? (
            <Tonight all={list.data} />
          ) : at === 'year' ? (
            <YearPage />
          ) : at === 'device' ? (
            <Device />
          ) : admin ? (
            <Tidy />
          ) : (
            <Navigate to="/movies" replace />
          )
        ) : (
          <>
            {/* With what stands at the top, this comes under it. */}
            {top.length > 0 && <Spotlight all={top} />}
            <div className="mb-4 flex flex-wrap items-center gap-3 max-sm:hidden">
              <Choice label={tr('What to show')} value={at === 'films' || at === 'series' ? at : 'home'} onChange={(v) => navigate(v === 'home' ? '/movies' : `/movies/${v}`)} options={[['home', tr('For you')], ['films', tr('Films')], ['series', trc('many', 'Series')]]} />
              {at === 'home' && (
                <>
                  <Button onClick={() => navigate('/movies/tonight')}>
                    <Dices className="h-4 w-4" /> {tr('What to watch')}
                  </Button>
                  <Button onClick={() => navigate('/movies/year')}>
                    <ChartColumn className="h-4 w-4" /> {tr('My year')}
                  </Button>
                  {kept > 0 && (
                    <Button onClick={() => navigate('/movies/device')}>
                      <Smartphone className="h-4 w-4" /> {tr('On this device')}
                    </Button>
                  )}
                </>
              )}
            </div>
            {list.data.todo > 0 && (
              <p role="status" className="mb-4 flex items-center gap-2 text-read text-faint">
                <Spinner className="h-4 w-4" /> {tr('Reading movies, {left} to go', { left: list.data.todo.toLocaleString(locale) })}
              </p>
            )}
            {!admin && !list.data.films.length && !list.data.shows.length ? (
              <p className="py-16 text-center text-read text-faint">{tr('There are no films or series you can see. An admin can give you access to their folders.')}</p>
            ) : at === 'home' ? <ForYou all={list.data} q={forYou} lit={top} /> : <Library key={at} all={at === 'films' ? list.data.films : list.data.shows} series={at === 'series'} sets={at === 'films' && list.data.online} />}
            {at === 'home' && (
              <p className="mt-6 flex flex-wrap gap-x-6 gap-y-2 text-read text-accent max-sm:hidden">
                <button type="button" onClick={() => setBring(true)} className="hover:underline">
                  {tr('Bring what you have seen from Jellyfin')}
                </button>
                <button type="button" onClick={() => setServices(true)} className="hover:underline">
                  {tr('Trakt and Letterboxd')}
                </button>
              </p>
            )}
            {list.data.online && <Credit />}
          </>
        )}
      </div>
      {settings && <SettingsDialog onClose={() => setSettings(false)} />}
      {bell && <NoticesDialog onClose={() => setBell(false)} />}
      {bring && <BringDialog admin={admin} onClose={() => setBring(false)} />}
      {services && <Services admin={admin} onClose={() => setServices(false)} />}
      {tv && <TvDialog user={user} onClose={() => setTv(false)} />}
    </div>
  )
}

// The menu of a phone.
function More({ children }: { children: (close: () => void) => ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="relative sm:hidden">
      <IconButton label={tr('More')} aria-expanded={open} onClick={() => setOpen(!open)}>
        <Ellipsis className="h-5 w-5" />
      </IconButton>
      {open && (
        <Menu label={tr('More')} onClose={() => setOpen(false)} className="top-12 right-0 w-72">
          {children(() => setOpen(false))}
        </Menu>
      )}
    </div>
  )
}

function Device() {
  const navigate = useNavigate()
  return (
    <>
      <div className="mb-4">
        <Heading back="/movies">{tr('On this device')}</Heading>
      </div>
      <OnDevice onPlay={(id) => navigate(`/movies/watch/${id}`)} />
    </>
  )
}

function Empty({ admin, onChoose }: { admin: boolean; onChoose: () => void }) {
  return (
    <div className="mx-auto max-w-md py-16 text-center">
      <p className="mb-2 font-medium">{tr('No library yet')}</p>
      {admin ? (
        <>
          <p className="mb-4 text-read text-faint">{tr('Choose the folders with your films and series. They show here and in the Jellyfin app on your TV; the files stay where they are.')}</p>
          <Button variant="primary" onClick={onChoose}>
            {tr('Choose folders')}
          </Button>
        </>
      ) : (
        <p className="text-read text-faint">{tr('An admin still has to choose the folders with the movies.')}</p>
      )}
    </div>
  )
}

// lit: what already stands at the top.
function ForYou({ all, q, lit }: { all: All; q: UseQueryResult<Home>; lit: Card[] }) {
  const because = useQuery({ queryKey: ['movies', 'because'], queryFn: moviesApi.because, staleTime: 300_000 })
  if (q.isLoading) return <Spinner className="m-3" />
  if (!q.data) return <LoadError query={q} />
  const { goOn, next, want, soon, films, shows, open, until } = q.data
  const every = (to: string, label: string) => (
    <Link to={to} className="shrink-0 text-read text-accent hover:underline">
      {label}
    </Link>
  )
  return (
    <>
      <HoursNote open={open} until={until} />
      {/* One alone is at the top already. */}
      {(goOn.length > 1 || !lit.includes(goOn[0])) && <Row wide title={tr('Go on watching')} all={goOn} />}
      {(next.length > 1 || !lit.includes(next[0])) && <Row wide title={tr('Next episodes')} all={next} />}
      <Row title={tr('To watch')} all={want} />
      <Soon all={soon} />
      {because.data?.map((b) => <Row key={b.of.id} title={tr('Because you watched {title}', { title: b.of.title })} all={b.films} />)}
      <Row title={tr('New films')} all={films} more={every('/movies/films?sort=new', tr('All films'))} />
      <Row title={tr('New series')} all={shows} more={every('/movies/series?sort=new', tr('All series'))} />
      {!goOn.length && !next.length && !films.length && !shows.length && (
        <p className="py-16 text-center text-read text-faint">{all.films.length || all.shows.length ? tr('You have seen everything here.') : tr('No movies here yet. New ones show some seconds after they arrive.')}</p>
      )}
    </>
  )
}

// Episodes still to be shown, of the series they follow.
function Soon({ all }: { all: Home['soon'] }) {
  if (!all.length) return null
  return (
    <section aria-label={tr('Coming soon')} className="mb-6">
      <h2 className="mb-3 text-base font-semibold text-ink">{tr('Coming soon')}</h2>
      <ul className="grid gap-x-6 sm:grid-cols-2 xl:grid-cols-3">
        {all.map((c) => (
          <li key={c.id}>
            <Link to={itemLink(c.id)} className="flex items-center gap-3 rounded-control p-2 hover:bg-raised">
              <Picture c={c} small className="aspect-[2/3] w-10 shrink-0" />
              <span className="min-w-0 text-read">
                <span className="block truncate text-ink">{c.title}</span>
                <span className="block truncate text-side text-faint">
                  {episodeCode({ ...c, ...c.coming, title: '' })} · {dayOf(c.coming.aired)}
                </span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  )
}
