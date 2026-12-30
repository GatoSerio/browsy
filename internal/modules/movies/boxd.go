package movies

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Letterboxd takes and gives files: it has no way in for a server like this
// one. Only films: it knows no series.

const mostBoxd = 20 << 20

// boxdSend gives the films a person saw, in the form Letterboxd imports.
func (l *library) boxdSend(w http.ResponseWriter, r *http.Request) {
	c := &call{library: l, w: w, r: r, q: r.URL.Query(), user: l.User(r)}
	rows, err := c.boxdRows()
	if err != nil {
		l.Error(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="browsy-letterboxd.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	out := csv.NewWriter(w)
	_ = out.Write([]string{"tmdbID", "imdbID", "Title", "Year", "Rating10", "WatchedDate", "Rewatch"})
	_ = out.WriteAll(rows)
}

func (c *call) boxdRows() ([][]string, error) {
	ctx := c.r.Context()
	diary, err := c.diary(ctx, c.user.ID, `show = ''`)
	if err != nil {
		return nil, err
	}
	stars := map[int64]int{}
	films, err := c.filmsOf(c.r, isMovie+` AND (m.seen OR m.stars > 0)`)
	if err != nil {
		return nil, err
	}
	for _, f := range films {
		stars[f.id] = f.stars
	}
	row := func(ids map[string]string, title string, year, stars int, day string, again bool) []string {
		t := traktIDsOf(ids)
		x := []string{"", t.IMDB, title, "", "", day, ""}
		if t.TMDB > 0 {
			x[0] = strconv.Itoa(t.TMDB)
		}
		if year > 0 {
			x[3] = strconv.Itoa(year)
		}
		if stars > 0 {
			x[4] = strconv.Itoa(stars)
		}
		if again {
			x[6] = "true"
		}
		return x
	}
	var out [][]string
	seen, had := map[string]bool{}, map[int64]bool{}
	for _, d := range diary {
		out = append(out, row(d.ids, d.title, d.year, cmp.Or(stars[d.film], d.stars), time.Unix(d.at, 0).In(c.zone()).Format(time.DateOnly), seen[d.key()]))
		seen[d.key()], had[d.film] = true, true
	}
	for _, f := range films { // when isn't known
		if had[f.id] {
			continue
		}
		ids := map[string]string{}
		if err := json.Unmarshal([]byte(f.ids), &ids); err != nil {
			return nil, err
		}
		out = append(out, row(ids, f.title, f.year, f.stars, "", false))
	}
	return out, nil
}

// boxdBring reads what Letterboxd exports, the .zip or one of its files, and
// marks the films that are here. Nothing here is taken back.
func (c *call) boxdBring() (any, error) {
	b, err := io.ReadAll(io.LimitReader(c.r.Body, mostBoxd+1))
	if err != nil {
		return nil, refused(http.StatusBadRequest)
	}
	if len(b) > mostBoxd {
		return nil, refusal("that file is too large to be from Letterboxd")
	}
	seen, err := readBoxd(b)
	if err != nil {
		return nil, err
	}
	films, err := c.filmsOf(c.r, isMovie)
	if err != nil {
		return nil, err
	}
	known, err := c.allSaid(c.r.Context())
	if err != nil {
		return nil, err
	}
	here := finder[*film]{}
	for _, f := range films {
		ids := map[string]string{}
		_ = json.Unmarshal([]byte(f.ids), &ids)
		here.add(f, filmKeys("", f.title, known["movie"+strconv.FormatInt(f.id, 10)].Original, f.year, ids))
	}
	defer c.brought(c.r.Context(), c.user.ID)
	marked, rated := map[*film]bool{}, 0
	missing, lost := []obj{}, map[string]bool{}
	for _, x := range seen {
		keys := filmKeys("", x.title, "", x.year, x.ids)
		f, ok := here.find(keys)
		if !ok {
			if k := x.title + strconv.Itoa(x.year); !lost[k] {
				if lost[k] = true; len(missing) < mostMissing {
					missing = append(missing, obj{"title": x.title, "year": x.year})
				}
			}
			continue
		}
		if err := c.sawThen(c.r.Context(), c.user.ID, f.id, x.at); err != nil {
			return nil, err
		}
		marked[f] = marked[f] || !f.seen
		if x.stars > 0 && f.stars == 0 {
			f.stars = x.stars
			rated++
			if _, err := c.DB().ExecContext(c.r.Context(), `UPDATE movies_marks SET stars = ?1 WHERE user_id = ?2 AND film_id = ?3`, x.stars, c.user.ID, f.id); err != nil {
				return nil, err
			}
			if _, err := c.DB().ExecContext(c.r.Context(), `UPDATE movies_diary SET stars = ?1 WHERE user_id = ?2 AND film_id = ?3`, x.stars, c.user.ID, f.id); err != nil {
				return nil, err
			}
		}
	}
	n := 0
	for _, fresh := range marked {
		if fresh {
			n++
		}
	}
	return obj{"seen": n, "stars": rated, "missing": len(lost), "missingList": missing}, nil
}

type boxdFilm struct {
	title string
	year  int
	ids   map[string]string
	stars int
	at    int64
}

// The files of an export that say what was seen, the best first.
var boxdFiles = []string{"diary.csv", "ratings.csv", "watched.csv"}

func readBoxd(b []byte) ([]boxdFilm, error) {
	bad := refusal("that isn't a file from Letterboxd")
	if !bytes.HasPrefix(b, []byte("PK")) {
		return readBoxdCSV(bytes.NewReader(b))
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, bad
	}
	var out []boxdFilm
	found := false
	for _, name := range boxdFiles {
		i := slices.IndexFunc(z.File, func(f *zip.File) bool { return path.Clean(f.Name) == name }) // not those of deleted ones
		if i < 0 {
			continue
		}
		r, err := z.File[i].Open()
		if err != nil {
			return nil, bad
		}
		some, err := readBoxdCSV(io.LimitReader(r, mostBoxd))
		r.Close()
		if err != nil {
			return nil, err
		}
		found = true
		out = append(out, some...)
	}
	if !found {
		return nil, bad
	}
	return out, nil
}

func readBoxdCSV(r io.Reader) ([]boxdFilm, error) {
	bad := refusal("that isn't a file from Letterboxd")
	in := csv.NewReader(r)
	in.FieldsPerRecord, in.LazyQuotes = -1, true
	head, err := in.Read()
	if err != nil {
		return nil, bad
	}
	at := map[string]int{}
	for i, h := range head {
		at[strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(h, "\ufeff"), " ", ""))] = i
	}
	if _, ok := at["name"]; ok {
		at["title"] = at["name"]
	}
	if _, ok := at["title"]; !ok {
		return nil, bad
	}
	var out []boxdFilm
	for len(out) < mostThere {
		row, err := in.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, bad
		}
		get := func(col string) string {
			if i, ok := at[col]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		x := boxdFilm{title: clean(get("title"), 300), year: atoi(get("year")), ids: map[string]string{"Tmdb": get("tmdbid"), "Imdb": get("imdbid")}}
		if x.title == "" {
			continue
		}
		stars := number(get("rating10"), 0)
		if stars == 0 {
			stars = number(get("rating"), 0) * 2 // half stars
		}
		if stars <= 10 {
			x.stars = int(math.Round(stars))
		}
		if day, err := time.Parse(time.DateOnly, get("watcheddate")); err == nil && day.Year() >= 1900 && day.Before(time.Now()) {
			x.at = day.Add(12 * time.Hour).Unix()
		}
		out = append(out, x)
	}
	return out, nil
}
