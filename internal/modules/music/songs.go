package music

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/GatoSerio/browsy/internal/module"
)

// forApps gives the songs to the apps of other modules: the TV that Movies
// knows plays music too.
func (l *library) forApps() *module.Songs {
	return &module.Songs{
		Get: func(r *http.Request, ids []string) (out []module.Song, err error) {
			err = l.asPerson(r, func(c *call) error { out, err = c.forApp(ids); return err })
			return out, err
		},
		SendPicture: func(w http.ResponseWriter, r *http.Request, id string) {
			err := l.asPerson(r, func(c *call) error {
				c.w, c.q = w, url.Values{"id": {id}, "size": {"600"}}
				_, err := c.coverArt()
				return err
			})
			if err != nil {
				w.WriteHeader(http.StatusNotFound)
			}
		},
		Heard: func(r *http.Request, id, app string, done bool) error {
			return l.asPerson(r, func(c *call) error {
				c.q = url.Values{"id": {id}, "c": {app}, "submission": {strconv.FormatBool(done)}}
				_, err := c.scrobble()
				return err
			})
		},
	}
}

func (c *call) forApp(ids []string) ([]module.Song, error) {
	want := []int64{}
	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			want = append(want, n)
		}
	}
	in, _ := json.Marshal(want)
	w, args := c.where(`f.id IN (SELECT value FROM json_each(?))`, string(in))
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.title, f.artist, f.album, f.album_artist, f.genre, f.year, f.track, f.disc,
		f.duration, f.bitrate, f.rate, f.channels, f.disk, f.path, f.art, f.picture FROM music_songs f WHERE `+w, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[int64]module.Song{}
	for rows.Next() {
		var id, art, picture int64
		var s module.Song
		if err := rows.Scan(&id, &s.Title, &s.Artist, &s.Album, &s.AlbumArtist, &s.Genre, &s.Year, &s.Track, &s.Disc,
			&s.Seconds, &s.Kbps, &s.Rate, &s.Channels, &s.Disk, &s.Path, &art, &picture); err != nil {
			return nil, err
		}
		s.ID, s.Artist, s.AlbumArtist, s.Format = strconv.FormatInt(id, 10), shown(s.Artist), shown(s.AlbumArtist), formatOf(s.Path)
		s.Kind = audio[s.Format]
		if art > 0 {
			s.Picture = "/api/m/music/rest/getCoverArt?" + url.Values{"id": {artID(art, picture)}, "size": {"600"}}.Encode()
		}
		by[id] = s
	}
	out := []module.Song{}
	for _, id := range want {
		if s, ok := by[id]; ok {
			out = append(out, s)
		}
	}
	return slices.Clip(out), rows.Err()
}
