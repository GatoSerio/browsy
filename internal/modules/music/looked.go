package music

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// Looking up all that lacks a cover, year, genre or lyrics, one after the
// other: the places asked are free and shared. Only what is surely the same
// album or song is kept, and only for what is missing. It waits for the
// person to save it, and until then nothing changes.

const (
	lookedAlbum = "album"
	lookedSong  = "song"

	lookAgain  = 30 * 24 * time.Hour // for what wasn't found
	silentMost = 3                   // in a row, and it rests
	restMost   = 6                   // rests in a row, and it stops
)

// LookRest is how long it rests when nobody answers. Tests shorten it.
var LookRest = 5 * time.Minute

var albumFields = []string{"cover", "year", "genre"}

type foundField struct {
	Field  string `json:"field"`
	Value  string `json:"value"`
	Source string `json:"source"`
	Timed  bool   `json:"timed,omitempty"`
}

// lookedKind is what the songs that lack something are looked up as.
func lookedKind(lack string) (kind, work string, ok bool) {
	if lack == "lyrics" {
		return lookedSong, workLyrics, true
	}
	return lookedAlbum, workAlbums, slices.Contains(albumFields, lack)
}

// lookedKey is the key in music_looked of a song (f).
func lookedKey(kind string) string {
	if kind == lookedSong {
		return `CAST(f.id AS TEXT)`
	}
	return `f.album_key`
}

var errNoSuchLack = sayNo{http.StatusBadRequest, "not understood"}

// look starts looking up all that lacks something. again: also what nobody
// knew lately.
func (c *call) look() (any, error) {
	var req struct {
		Lack  string `json:"lack"`
		Again bool   `json:"again"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	kind, work, ok := lookedKind(req.Lack)
	if !ok {
		return nil, errNoSuchLack
	}
	if ok, err := c.editsAny(); err != nil || !ok {
		return nil, cmp.Or(err, error(sayNo{http.StatusForbidden, "only people who can change the files can change their details"}))
	}
	places, err := c.placesNow(c.r.Context())
	if err != nil {
		return nil, err
	}
	ids := []string{"musicbrainz", "deezer"}
	if kind == lookedSong {
		ids = []string{"lrclib"}
	}
	if !slices.ContainsFunc(places, func(p lookupPlace) bool { return p.On && slices.Contains(ids, p.ID) }) {
		return nil, errOff
	}
	// What was found and waits isn't asked again, however old.
	since := time.Now().Add(-lookAgain).Unix()
	if req.Again {
		since = math.MaxInt64
	}
	w, args := c.where(lacks[req.Lack])
	key := lookedKey(kind)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT `+key+` FROM music_songs f WHERE `+w+`
		AND NOT EXISTS (SELECT 1 FROM music_looked l WHERE l.user_id = ? AND l.kind = ? AND l.key = `+key+` AND (l.found != '[]' OR l.looked_at > ? AND l.missed LIKE ?))
		GROUP BY 1 ORDER BY min(f.sort_artist), min(f.sort_album), min(f.disc), min(f.track), 1`, append(args, c.user.ID, kind, since, "% "+req.Lack+" %")...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps, rest := []step{}, &rests{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		steps = append(steps, step{k, func(c *call) error { return c.lookOne(kind, k, rest) }})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return obj{"n": c.queue(work, steps, nil)}, nil
}

// rests counts how often in a row nobody answered.
type rests struct{ silent, taken int }

var (
	errSilent = errors.New("nobody answers")
	errAwayIt = errors.New("not theirs to change")
)

func (c *call) lookOne(kind, key string, rest *rests) error {
	ask := c.lookAlbum
	if kind == lookedSong {
		ask = c.lookWords
	}
	found, missed, err := ask(key)
	var gone apiError
	switch {
	case errors.Is(err, errAwayIt), errors.As(err, &gone): // or it isn't there any more
		return nil
	case c.r.Context().Err() != nil:
		return c.r.Context().Err()
	case err == errOff:
		return errStop{err}
	case errors.Is(err, errSilent), errors.Is(err, errAsked):
		// It is asked about the next time. Asking on now would only make it worse.
		if rest.silent++; rest.silent < silentMost {
			return nil
		}
		if rest.taken++; rest.taken > restMost {
			return errStop{errors.New("nobody answers, try again later")}
		}
		rest.silent = 0
		select {
		case <-c.r.Context().Done():
		case <-time.After(LookRest):
		}
		return c.r.Context().Err()
	case err != nil:
		return err
	}
	*rest = rests{}
	if len(found)+len(missed) == 0 {
		return nil
	}
	if found == nil {
		found = []foundField{}
	}
	b, _ := json.Marshal(found)
	_, err = c.DB().ExecContext(c.r.Context(), `INSERT OR REPLACE INTO music_looked(user_id, kind, key, found, missed) VALUES (?, ?, ?, ?, ?)`, c.user.ID, kind, key, string(b), " "+strings.Join(missed, " ")+" ")
	return err
}

// lackingIn gives the songs of an album the person can change, how many it has
// in all, and the details that some of them lack.
func (c *call) lackingIn(album string) (songs []editSong, all int, lacking []string, err error) {
	songs, err = c.editable(nil, album)
	if err != nil {
		return nil, 0, nil, err
	}
	all = len(songs)
	songs = slices.DeleteFunc(songs, func(s editSong) bool { return s.Locked })
	if len(songs) == 0 {
		return nil, 0, nil, errAwayIt
	}
	for _, f := range albumFields {
		if slices.ContainsFunc(songs, func(s editSong) bool { return s.lacks(f) }) {
			lacking = append(lacking, f)
		}
	}
	return songs, all, lacking, nil
}

func (s editSong) lacks(field string) bool {
	if field == "cover" {
		return s.Cover == ""
	}
	return s.Now[field] == ""
}

func (c *call) lookAlbum(key string) (found []foundField, missed []string, err error) {
	songs, all, lacking, err := c.lackingIn(key)
	if err != nil || len(lacking) == 0 {
		return nil, nil, err
	}
	album, by := songs[0].Now["album"], cmp.Or(songs[0].Now["albumArtist"], songs[0].Now["artist"])
	if album == "" || by == "" {
		return nil, lacking, nil
	}
	done, err := c.asking()
	if err != nil {
		return nil, nil, errSilent
	}
	q := lookupQuery{Artist: by, Album: album, Songs: all}
	q.tidy()
	offers, failed, err := c.albumOffers(q)
	done()
	if err != nil {
		return nil, nil, err
	}
	if len(failed) > 0 && len(offers) == 0 {
		return nil, nil, errSilent
	}
	sure := slices.DeleteFunc(offers, func(o offer) bool { return !surelyAlbum(o, album, by, all) })
	whole := len(failed) == 0
	has := func(f string) bool {
		return slices.ContainsFunc(found, func(x foundField) bool { return x.Field == f })
	}
	if slices.Contains(lacking, "cover") {
		tries := 0
		for _, o := range sure {
			if o.Cover == "" || has("cover") || tries == 4 {
				continue
			}
			tries++
			switch b, err := c.coverFrom(c.r.Context(), o.Cover, false); {
			case err == nil:
				if _, err := module.AsCover(b, 100, 100); err == nil {
					found = append(found, foundField{Field: "cover", Value: o.Cover, Source: o.Source})
				}
			case !errors.Is(err, errNoSuch):
				whole = false
			}
		}
	}
	// MusicBrainz first: it knows when an album first came out, not only this edition.
	slices.SortStableFunc(sure, func(a, b offer) int {
		return strings.Compare(b.ID[:min(3, len(b.ID))], a.ID[:min(3, len(a.ID))])
	})
	for _, o := range sure[:min(len(sure), 3)] {
		if !slices.ContainsFunc(lacking, func(f string) bool { return f != "cover" && !has(f) }) {
			break
		}
		v, err := c.moreOf(o.ID)
		if err != nil {
			whole = false
			continue
		}
		more := v.(offer)
		for _, f := range []struct{ field, value string }{{"year", more.Year}, {"genre", more.Genre}} {
			if v, ok := fields[f.field].tidy(f.value); ok && v != "" && slices.Contains(lacking, f.field) && !has(f.field) {
				found = append(found, foundField{Field: f.field, Value: v, Source: more.Source})
			}
		}
	}
	if whole {
		missed = slices.DeleteFunc(lacking, has)
	}
	return found, missed, c.r.Context().Err()
}

func (c *call) lookWords(id string) ([]foundField, []string, error) {
	n, err := c.songID(id)
	if err != nil {
		return nil, nil, err
	}
	songs, err := c.editable([]int64{n}, "")
	if err != nil {
		return nil, nil, err
	}
	s := songs[0]
	if s.Locked {
		return nil, nil, errAwayIt
	}
	if s.Words {
		return nil, nil, nil
	}
	artist := s.Now["artist"]
	if n := split(artist); len(n) > 0 {
		artist = n[0]
	}
	q := lookupQuery{Title: s.Now["title"], Artist: artist, Seconds: s.Seconds}
	q.tidy()
	if fold(q.Title) == "" {
		return nil, []string{"lyrics"}, nil
	}
	done, err := c.asking()
	if err != nil {
		return nil, nil, errSilent
	}
	defer done()
	offers, err := c.lyricsOffers(q)
	var no sayNo
	if errors.As(err, &no) && no.status == http.StatusBadGateway {
		return nil, nil, errSilent
	}
	if err != nil {
		return nil, nil, err
	}
	w := surelyWords(offers, q.Title, artist, s.Seconds)
	if w == nil {
		return nil, []string{"lyrics"}, nil
	}
	return []foundField{{"lyrics", w.Text, "LRCLIB", w.Timed}}, nil, nil
}

// ---- what is surely the same ----

var (
	editionIn = regexp.MustCompile(`(?i)[(\[][^)\]]*\b(feat|ft|featuring|remaster(ed)?|deluxe|expanded|bonus|anniversary|edition)\b[^)\]]*[)\]]`)
	editionAt = regexp.MustCompile(`(?i) - [^-]*\bremaster(ed)?\b.*$`)
	theFirst  = regexp.MustCompile(`(?i)^the `)
	byMany    = regexp.MustCompile(`(?i)^(various( artists)?|v\.?a\.?|v[aá]rios( artistas)?)$`)
)

func squash(s string) string { return strings.ReplaceAll(fold(s), " ", "") }

// bareName is a name without what only tells its editions apart:
// "(Remastered 2011)", "[Deluxe Edition]", "(feat. Rui)". "(Live)" stays:
// that is another one.
func bareName(s string) string {
	return cmp.Or(squash(editionAt.ReplaceAllString(editionIn.ReplaceAllString(s, ""), "")), squash(s))
}

func sameName(a, b string) bool { return bareName(a) != "" && bareName(a) == bareName(b) }

func sameArtist(a, b string) bool {
	people := func(s string) (out []string) {
		for _, n := range append([]string{s}, strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(";,&", r) })...) {
			if n = squash(theFirst.ReplaceAllString(strings.TrimSpace(n), "")); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	of := people(b)
	return slices.ContainsFunc(people(a), func(n string) bool { return slices.Contains(of, n) })
}

// surelyAlbum: of an album by several, the number of songs has to agree too.
func surelyAlbum(o offer, album, artist string, songs int) bool {
	if !sameName(o.Album, album) {
		return false
	}
	if byMany.MatchString(strings.TrimSpace(artist)) {
		return o.Songs == songs
	}
	return sameArtist(o.AlbumArtist, artist)
}

// surelyWords: words with times only fit a recording as long as this one.
func surelyWords(offers []offerWords, title, artist string, seconds float64) *offerWords {
	for _, timed := range []bool{true, false} {
		for i, w := range offers {
			if w.Timed != timed || !sameName(w.Title, title) || !sameArtist(w.Artist, artist) {
				continue
			}
			if away := math.Abs(w.Seconds - seconds); away <= 3 || !timed && (w.Seconds == 0 || away <= 10) {
				return &offers[i]
			}
		}
	}
	return nil
}

// ---- what was found ----

type foundRow struct {
	ID     string       `json:"id"` // of this answer
	Key    string       `json:"key"`
	Title  string       `json:"title"`
	Artist string       `json:"artist"`
	Found  []foundField `json:"found"`
	Error  string       `json:"error,omitempty"`
	n      int64
}

const (
	foundShown = 60
	noneShown  = 300
	wordsShown = 400 // letters of lyrics, in the list
)

// foundWaits is a condition for answers (l) about what still lacks
// something, with its arguments.
func (c *call) foundWaits(lack, kind string) (string, []any) {
	w, args := c.where(lacks[lack])
	in := `f.album_key = l.key`
	if kind == lookedSong {
		in = `f.id = CAST(l.key AS INTEGER)`
	}
	return `l.user_id = ? AND l.kind = ? AND EXISTS (SELECT 1 FROM music_songs f WHERE ` + in + ` AND ` + w + `)`, append([]any{c.user.ID, kind}, args...)
}

// foundRows gives answers with their names.
func (c *call) foundRows(kind, cond string, args ...any) ([]foundRow, error) {
	name, in := `f.album, f.album_artist`, `f.album_key = l.key`
	if kind == lookedSong {
		name, in = `f.title, f.artist`, `f.id = CAST(l.key AS INTEGER)`
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT l.id, l.key, l.found, l.error, coalesce((SELECT json_array(`+name+`) FROM music_songs f WHERE `+in+` LIMIT 1), '["",""]') FROM music_looked l WHERE `+cond, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []foundRow{}
	for rows.Next() {
		var r foundRow
		var found, names string
		if err := rows.Scan(&r.n, &r.Key, &found, &r.Error, &names); err != nil {
			return nil, err
		}
		var n [2]string
		if err := cmp.Or(json.Unmarshal([]byte(found), &r.Found), json.Unmarshal([]byte(names), &n)); err != nil {
			return nil, err
		}
		r.ID, r.Title, r.Artist = strconv.FormatInt(r.n, 10), n[0], strings.ReplaceAll(n[1], "; ", ", ")
		out = append(out, r)
	}
	return out, rows.Err()
}

// foundList shows what waits to be saved, for what lacks lack, and what
// nobody knew. last is the newest answer there is: saving goes up to it.
func (c *call) foundList() (any, error) {
	lack := c.q.Get("lack")
	kind, _, ok := lookedKind(lack)
	if !ok {
		return nil, errNoSuchLack
	}
	after, _ := strconv.ParseInt(c.q.Get("after"), 10, 64)
	w, args := c.foundWaits(lack, kind)
	unknownLike := "% " + lack + " %"
	var n, none int
	var last, todo int64
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT coalesce(sum(l.found != '[]'), 0), coalesce(sum(l.found = '[]' AND l.missed LIKE ?), 0), coalesce(max(l.id), 0) FROM music_looked l WHERE `+w, append([]any{unknownLike}, args...)...).Scan(&n, &none, &last); err != nil {
		return nil, err
	}
	all, allArgs := c.where(lacks[lack])
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT count(DISTINCT `+lookedKey(kind)+`) FROM music_songs f WHERE `+all, allArgs...).Scan(&todo); err != nil {
		return nil, err
	}
	rows, err := c.foundRows(kind, w+` AND l.found != '[]' AND l.id > ? ORDER BY l.id LIMIT ?`, append(slices.Clone(args), after, foundShown)...)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		for j, f := range rows[i].Found {
			if r := []rune(f.Value); f.Field == "lyrics" && len(r) > wordsShown {
				rows[i].Found[j].Value = string(r[:wordsShown])
			}
		}
	}
	out := obj{"rows": rows, "n": n, "none": none, "last": strconv.FormatInt(last, 10), "lacking": todo}
	if after == 0 {
		unknown, err := c.foundRows(kind, w+` AND l.found = '[]' AND l.missed LIKE ? ORDER BY l.id DESC LIMIT ?`, append(slices.Clone(args), unknownLike, noneShown)...)
		if err != nil {
			return nil, err
		}
		out["unknown"] = unknown
	}
	return out, nil
}

// foundSave saves what was found, up to an answer the person knows of, but
// for the fields in except: those aren't offered again for a while.
func (c *call) foundSave() (any, error) {
	var req struct {
		Lack   string              `json:"lack"`
		Last   string              `json:"last"`
		Except map[string][]string `json:"except"` // answer → fields
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	kind, _, ok := lookedKind(req.Lack)
	last, err := strconv.ParseInt(req.Last, 10, 64)
	if !ok || err != nil {
		return nil, errNoSuchLack
	}
	w, args := c.foundWaits(req.Lack, kind)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT l.id FROM music_looked l WHERE `+w+` AND l.found != '[]' AND l.id <= ? ORDER BY l.id`, append(args, last)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps := []step{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		k := strconv.FormatInt(id, 10)
		not := req.Except[k]
		steps = append(steps, step{k, func(c *call) error { return c.saveFound(kind, id, not) }})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return obj{"n": c.queue(workSave, steps, nil)}, nil
}

func (c *call) saveFound(kind string, id int64, not []string) error {
	var key, b, missed string
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT key, found, missed FROM music_looked WHERE id = ? AND user_id = ? AND kind = ?`, id, c.user.ID, kind).Scan(&key, &b, &missed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var found []foundField
	if err := json.Unmarshal([]byte(b), &found); err != nil {
		return err
	}
	take := slices.DeleteFunc(slices.Clone(found), func(f foundField) bool { return slices.Contains(not, f.Field) })
	if len(take) > 0 {
		if kind == lookedSong {
			err = c.fillWords(key, take[0].Value)
		} else {
			err = c.fillAlbum(key, take)
		}
	}
	// What is done is done, even if the person stops it now.
	ctx := context.WithoutCancel(c.r.Context())
	if err != nil {
		if c.r.Context().Err() != nil {
			return err
		}
		err = sayNo{http.StatusConflict, c.why(err)}
		_, dbErr := c.DB().ExecContext(ctx, `UPDATE music_looked SET error = ? WHERE id = ?`, err.Error(), id)
		return cmp.Or(dbErr, err)
	}
	for _, f := range not {
		if slices.Contains(albumFields, f) || f == "lyrics" {
			missed += f + " "
		}
	}
	_, err = c.DB().ExecContext(ctx, `UPDATE music_looked SET found = '[]', missed = ?, error = '' WHERE id = ?`, missed, id)
	return err
}

// Both fill in only what is still missing: someone may have been here
// meanwhile.

func (c *call) fillWords(id, text string) error {
	s, err := c.source(id)
	if err != nil {
		return err
	}
	if !c.CanWrite(c.r, s.at.disk, s.at.path) {
		return sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
	}
	if had, err := c.words(s); err != nil || had != "" {
		return err
	}
	_, err = c.keepWords(s, text)
	return err
}

func (c *call) fillAlbum(key string, found []foundField) error {
	songs, _, _, err := c.lackingIn(key)
	if errors.Is(err, errAwayIt) {
		return sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
	}
	if err != nil {
		return err
	}
	sets := map[int64]map[string]*string{}
	var cover *string
	for _, f := range found {
		if f.Field == "cover" && slices.ContainsFunc(songs, func(s editSong) bool { return s.lacks("cover") }) {
			sum, err := c.coverFor(f.Value)
			if err != nil {
				return err
			}
			cover = &sum
		}
	}
	bare, others := []editSong{}, []editSong{}
	for _, s := range songs {
		id, _ := strconv.ParseInt(s.ID, 10, 64)
		sets[id] = map[string]*string{}
		for _, f := range found {
			if f.Field != "cover" && s.lacks(f.Field) {
				sets[id][f.Field] = &f.Value
			}
		}
		switch {
		case cover != nil && s.lacks("cover"):
			bare = append(bare, s)
		case len(sets[id]) > 0:
			others = append(others, s)
		}
	}
	change := func(id int64, _ func(string) string) map[string]*string { return sets[id] }
	if len(bare) > 0 {
		if _, err := c.apply(bare, change, cover, nil); err != nil {
			return err
		}
	}
	if len(others) > 0 {
		_, err = c.apply(others, change, nil, nil)
	}
	return err
}
