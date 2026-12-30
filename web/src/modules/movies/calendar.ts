import type { DayEvent } from '..'
import { tr } from '../../lib/i18n'
import { moviesApi } from './api'
import { episodeCode } from './names'

// The episodes someone follows, by the day they come out (pages/Calendar).
export const episodes = async (from: string, to: string): Promise<DayEvent[]> =>
  (await moviesApi.calendar(from, to)).map((e) => ({
    key: `${e.show}/${e.season}/${e.episode}`,
    day: e.day,
    title: `${e.show} ${episodeCode({ id: '', kind: 'Episode', title: '', added: 0, picture: '', wide: false, season: e.season, episode: e.episode })}`,
    more: [e.title, e.seen ? tr('Seen') : e.here ? tr('Here already') : ''].filter(Boolean).join(' · '),
    to: `/movies/i/${e.id}`,
  }))
