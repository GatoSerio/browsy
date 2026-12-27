package music

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"time"
)

// A year of listening, told in a page.

type yearTop struct {
	ID      string  `json:"id,omitempty"`
	Name    string  `json:"name"`
	Artist  string  `json:"artist,omitempty"`
	Cover   string  `json:"cover,omitempty"`
	Plays   int     `json:"plays"`
	Seconds float64 `json:"seconds"`
	song    int64
	last    int64
}

type yearTold struct {
	Year    int        `json:"year"`
	Years   []int      `json:"years"` // that have something
	Plays   int        `json:"plays"`
	Seconds float64    `json:"seconds"`
	Songs   int        `json:"songs"` // different ones
	Artists int        `json:"artists"`
	Albums  int        `json:"albums"`
	Months  [12]int    `json:"months"` // seconds
	Hours   [24]int    `json:"hours"`
	Days    int        `json:"days"`   // with music
	Streak  int        `json:"streak"` // most days in a row
	Best    *yearDay   `json:"best"`
	New     []*yearTop `json:"new"` // artists not heard in the years before; empty if there are none to tell by
	Top     struct {
		Songs   []obj      `json:"songs"`
		Plays   []int      `json:"plays"`
		Artists []*yearTop `json:"artists"`
		Albums  []*yearTop `json:"albums"`
		Genres  []*yearTop `json:"genres"`
	} `json:"top"`
}
type yearDay struct {
	Day     string `json:"day"`
	Plays   int    `json:"plays"`
	Seconds int    `json:"seconds"`
}

const yearList = 10

func best(all map[string]*yearTop, most int) []*yearTop {
	list := slices.SortedFunc(maps.Values(all), func(a, b *yearTop) int {
		return cmp.Or(b.Plays-a.Plays, cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(b.last, a.last), cmp.Compare(a.Name, b.Name))
	})
	return append([]*yearTop{}, list[:min(len(list), most)]...)
}

// year is what someone listened to in a year, where the one asking lives,
// of what is still in the library.
func (c *call) year() (any, error) {
	id, _, _, err := c.whose()
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(clean(c.q.Get("zone"), 60))
	if err != nil {
		zone = time.UTC
	}
	out := yearTold{Year: c.num("year", 0, 9999), Years: []int{}, New: []*yearTop{}}
	out.Top.Songs, out.Top.Plays = []obj{}, []int{}
	seen, args := c.where(`p.user_id = ?`, id)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT p.at, f.id, f.duration, f.artist, f.album, f.album_artist, f.album_key, f.genre, f.art, f.picture
		FROM music_plays p JOIN music_songs f ON f.id = p.song_id WHERE `+seen+` ORDER BY p.at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	songs, artists, albums, genres := map[string]*yearTop{}, map[string]*yearTop{}, map[string]*yearTop{}, map[string]*yearTop{}
	before := map[string]bool{} // artists heard in earlier years
	days := map[string]*yearDay{}
	for rows.Next() {
		var at, song, art, picture int64
		var seconds float64
		var artist, album, albumArtist, albumKey, genre string
		if err := rows.Scan(&at, &song, &seconds, &artist, &album, &albumArtist, &albumKey, &genre, &art, &picture); err != nil {
			return nil, err
		}
		t := time.Unix(at, 0).In(zone)
		if y := t.Year(); len(out.Years) == 0 || out.Years[len(out.Years)-1] != y {
			out.Years = append(out.Years, y)
			if out.Year == 0 {
				out.Year = y // the last with something
			}
		}
		if t.Year() < out.Year {
			for _, a := range split(artist) {
				before[keyOf(a)] = true
			}
		}
		if t.Year() != out.Year {
			continue
		}
		add := func(in map[string]*yearTop, key, id, name string) *yearTop {
			x := in[key]
			if x == nil {
				x = &yearTop{ID: id, Name: name, last: at, song: song}
				in[key] = x
			}
			x.Plays++
			x.Seconds += seconds
			return x
		}
		out.Plays++
		out.Seconds += seconds
		out.Months[t.Month()-1] += int(seconds)
		out.Hours[t.Hour()] += int(seconds)
		day := t.Format(time.DateOnly)
		if days[day] == nil {
			days[day] = &yearDay{Day: day}
		}
		days[day].Plays++
		days[day].Seconds += int(seconds)
		add(songs, strconv.FormatInt(song, 10), "", "")
		if album != "" {
			x := add(albums, albumKey, "al-"+albumKey, album)
			x.Artist = shown(albumArtist)
			if x.Cover == "" && art > 0 {
				x.Cover = artID(art, picture)
			}
		}
		for _, a := range split(artist) {
			add(artists, keyOf(a), "ar-"+keyOf(a), a)
		}
		for _, g := range split(genre) {
			add(genres, fold(g), "", g)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out.Songs, out.Artists, out.Albums, out.Days = len(songs), len(artists), len(albums), len(days)
	row, last := 0, ""
	for _, day := range slices.Sorted(maps.Keys(days)) {
		if t, _ := time.Parse(time.DateOnly, day); t.AddDate(0, 0, -1).Format(time.DateOnly) == last {
			row++
		} else {
			row = 1
		}
		last = day
		out.Streak = max(out.Streak, row)
		if d := days[day]; out.Best == nil || d.Seconds > out.Best.Seconds {
			out.Best = d
		}
	}
	out.Top.Artists, out.Top.Albums, out.Top.Genres = best(artists, yearList), best(albums, yearList), best(genres, yearList)
	if len(before) > 0 {
		maps.DeleteFunc(artists, func(k string, _ *yearTop) bool { return before[k] })
		out.New = best(artists, yearList)
	}
	top := best(songs, yearList)
	ids := make([]int64, len(top))
	for i, x := range top {
		ids[i] = x.song
	}
	there, err := c.songsByID(ids)
	if err != nil {
		return nil, err
	}
	for _, x := range top {
		if s := there[x.song]; s != nil {
			out.Top.Songs, out.Top.Plays = append(out.Top.Songs, s), append(out.Top.Plays, x.Plays)
		}
	}
	return out, nil
}
