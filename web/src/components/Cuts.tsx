import { clearCuts, useCuts, type Cut } from '../lib/cuts'
import { clock } from '../lib/subtitles'
import { Button } from './ui'
import { locale, tr, trn } from '../lib/i18n'

const WEEK = 7 * 86_400_000
const long = (ms: number) => (ms < 60_000 ? tr('{x} s', { x: (ms / 1000).toLocaleString(locale, { maximumFractionDigits: ms < 10_000 ? 1 : 0 }) }) : tr('{x} min', { x: Math.round(ms / 60_000) }))
const why = (c: Cut) => (c.gone ? tr('The connection didn’t come back') : c.lost ? tr('The connection broke off') : tr('The connection was slow'))
const when = new Intl.DateTimeFormat(locale, { dateStyle: 'short', timeStyle: 'short' })

// When what plays had to stop and wait, to see how good the connection is.
export default function Cuts() {
  const cuts = useCuts()
  const week = cuts.filter((c) => c.when > Date.now() - WEEK)
  const lost = week.filter((c) => c.lost).length
  return (
    <details data-cuts>
      <summary className="cursor-pointer font-medium">{tr('Interruptions')}</summary>
      <p className="mt-2 text-faint">{tr('Each time the sound stopped to wait for the connection. If you hear it stutter and nothing is listed, the cause is probably this device.')}</p>
      {!cuts.length ? (
        <p className="mt-2">{tr('None so far.')}</p>
      ) : (
        <>
          <p className="mt-2">
            {week.length ? (
              <>
                {trn(week.length, '1 in the last 7 days', '{n} in the last 7 days')} · {tr('{x} without sound', { x: long(week.reduce((n, c) => n + c.ms, 0)) })}
                {lost > 0 && ` · ${trn(lost, 'the connection broke off once', 'the connection broke off {n} times')}`}
              </>
            ) : (
              tr('None in the last 7 days.')
            )}
          </p>
          <ul className="mt-2 max-h-60 space-y-2 overflow-y-auto">
            {cuts.map((c, i) => (
              <li key={`${c.when} ${i}`} className="flex items-baseline justify-between gap-3">
                <span className="min-w-0">
                  <span className="block truncate">{[c.title, c.artist].filter(Boolean).join(' · ')}</span>
                  <span className="block text-side text-faint">
                    {when.format(c.when)} · {why(c)} · {c.at < 1 ? tr('at the start') : tr('at {time}', { time: clock(c.at) })}
                  </span>
                </span>
                <span className="shrink-0 tabular-nums">{long(c.ms)}</span>
              </li>
            ))}
          </ul>
          <Button className="mt-3" onClick={clearCuts}>
            {tr('Clear the list')}
          </Button>
        </>
      )}
    </details>
  )
}
