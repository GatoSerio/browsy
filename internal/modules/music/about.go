package music

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
	"golang.org/x/net/html"
)

// Who the artists are, from Wikipedia: a few words and a photo. Nothing is
// asked until an admin turns it on. Then only names are sent, one artist at
// a time, and what comes is kept, so that each is asked about once.
//
// Wikidata knows which of all the things called Queen makes music: it has
// MusicBrainz's number for them. It leads to the page in each language, and
// to a photo that is free to use.

// WikiAt is where it asks. Every is the rest between two artists, when nobody
// waits: each is five or six questions, and Wikimedia takes only so many a
// minute.
type WikiAt struct {
	Data, Pedia, Commons, Files string
	Every                       time.Duration
}

var wikiAt atomic.Pointer[WikiAt]

func init() {
	AskWikiAt(WikiAt{Data: "https://www.wikidata.org", Pedia: "https://{lang}.wikipedia.org", Commons: "https://commons.wikimedia.org", Every: 20 * time.Second})
}

// AskWikiAt changes that, for tests, and gives what it was.
func AskWikiAt(w WikiAt) (old WikiAt) {
	if o := wikiAt.Swap(&w); o != nil {
		old = *o
	}
	wikiUntil.Store(0)
	return old
}

const (
	aboutAgain = 30 * 24 * time.Hour // for those it didn't know
	aboutPause = 10 * time.Minute    // after a failure, and between looks for new artists
	shortWait  = 2 * time.Second
	maxWiki    = 8 << 20
	maxAbout   = 6000 // characters
	photoWidth = 500  // one of the sizes Wikimedia makes
)

type about struct {
	once sync.Once
	turn chan struct{} // one question at a time
	wake chan struct{}
}

type aboutRow struct {
	Entity, Text, Page, Photo, PhotoBy, PhotoPage string
	Picked                                        bool
	Asked                                         int64
}

var (
	errNoWiki  = errors.New("not there")
	errResting = errors.New("too many questions: it said to wait")
	langRe     = regexp.MustCompile(`^[a-z]{2,3}$`)
	entityRe   = regexp.MustCompile(`^Q[1-9]\d{0,11}$`)
)

func (l *library) aboutSet(ctx context.Context) (lang, contact string, on bool, err error) {
	err = l.DB().QueryRowContext(ctx, `SELECT lang, contact FROM music_about`).Scan(&lang, &contact)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return lang, contact, err == nil, err
}

func (l *library) aboutRow(ctx context.Context, key string) (*aboutRow, error) {
	a := &aboutRow{}
	err := l.DB().QueryRowContext(ctx, `SELECT entity, picked, text, page, photo, photo_by, photo_page, asked_at FROM music_artist_info WHERE key = ?`, key).
		Scan(&a.Entity, &a.Picked, &a.Text, &a.Page, &a.Photo, &a.PhotoBy, &a.PhotoPage, &a.Asked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (a *aboutRow) fresh() bool {
	return a != nil && a.Asked > 0 && (a.Entity != "" || a.Picked || time.Since(time.Unix(a.Asked, 0)) < aboutAgain)
}

// aboutArtist is what is known of an artist the person sees; it is asked for
// if nobody did yet. nil if it is off, or nothing came; later if it is worth
// asking again.
func (c *call) aboutArtist(key, name string) (a *aboutRow, later bool, err error) {
	lang, contact, on, err := c.aboutSet(c.r.Context())
	if err != nil || !on || nobody(key) {
		return nil, false, err
	}
	a, err = c.learn(c.r.Context(), key, name, lang, contact)
	if err != nil {
		if c.r.Context().Err() == nil {
			wikiProblem(err)
		}
		return nil, true, nil
	}
	return a, false, nil
}

// wikiUntil is when it may be asked again, in unix ms, if it said to wait.
var wikiUntil atomic.Int64

func wikiProblem(err error) {
	if errors.Is(err, errResting) {
		return // expected
	}
	var at *url.Error // which has the name in it
	if errors.As(err, &at) {
		err = at.Err
	}
	slog.Warn("music: Wikipedia", "err", err)
}

func (l *library) takeTurn(ctx context.Context) (func(), error) {
	select {
	case l.about.turn <- struct{}{}:
		return func() { <-l.about.turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *library) learn(ctx context.Context, key, name, lang, contact string) (*aboutRow, error) {
	if a, err := l.aboutRow(ctx, key); err != nil || a.fresh() {
		return a, err
	}
	done, err := l.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	old, err := l.aboutRow(ctx, key) // someone else may have asked meanwhile
	if err != nil || old.fresh() {
		return old, err
	}
	a := &aboutRow{}
	var pages map[string]string
	if old != nil && old.Picked {
		a.Entity, a.Picked = old.Entity, true
	} else {
		all, err := whoIs(ctx, contact, name, lang)
		if err != nil {
			return nil, err
		}
		if len(all) > 0 {
			a.Entity, pages = all[0].ID, all[0].pages
		}
	}
	return a, l.fill(ctx, key, lang, contact, a, pages)
}

// fill gets what there is about a.Entity, and keeps it. pages are its titles
// by site, if they are known.
func (l *library) fill(ctx context.Context, key, lang, contact string, a *aboutRow, pages map[string]string) error {
	if a.Entity != "" {
		if err := a.read(ctx, contact, lang, pages); err != nil {
			return err
		}
	}
	a.Asked = time.Now().Unix()
	// Not if it was turned off, or to another language, while it asked.
	_, err := l.DB().ExecContext(ctx, `INSERT OR REPLACE INTO music_artist_info(key, entity, picked, text, page, photo, photo_by, photo_page, asked_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ? FROM music_about WHERE lang = ?`, key, a.Entity, a.Picked, a.Text, a.Page, a.Photo, a.PhotoBy, a.PhotoPage, a.Asked, lang)
	if err == nil && a.Photo != "" {
		if _, err := l.fetchPhoto(ctx, contact, key, a); err != nil && ctx.Err() == nil {
			wikiProblem(err) // when someone looks, then
		}
	}
	return err
}

// askAbout goes through the artists while nobody waits, so that their photos
// are there when someone looks.
func (l *library) askAbout(ctx context.Context) {
	l.about.once.Do(func() {
		go func() {
			for ctx.Err() == nil {
				pause := l.askSome(ctx)
				select {
				case <-ctx.Done():
				case <-l.about.wake:
				case <-time.After(pause):
				}
			}
		}()
	})
}

func (l *library) askSome(ctx context.Context) (pause time.Duration) {
	defer func() {
		if e := recover(); e != nil {
			slog.Error("music: crash", "err", e, "stack", string(debug.Stack()))
			pause = aboutPause
		}
	}()
	lang, contact, on, err := l.aboutSet(ctx)
	if err != nil || !on {
		return aboutPause
	}
	rows, err := l.DB().QueryContext(ctx, `SELECT a.key, min(a.name) FROM music_artists a JOIN music_songs f ON f.id = a.song_id
		LEFT JOIN music_artist_info i ON i.key = a.key
		WHERE f.missing_since IS NULL AND a.album = 1 AND (i.key IS NULL OR i.asked_at = 0 OR i.entity = '' AND NOT i.picked AND i.asked_at < ?) GROUP BY a.key LIMIT 100`, time.Now().Add(-aboutAgain).Unix())
	if err != nil {
		return aboutPause
	}
	defer rows.Close()
	var next [][2]string
	for rows.Next() {
		var x [2]string
		if rows.Scan(&x[0], &x[1]) == nil && !nobody(x[0]) {
			next = append(next, x)
		}
	}
	rows.Close()
	for _, x := range next {
		if now, _, on, err := l.aboutSet(ctx); err != nil || !on || now != lang {
			return 0 // begin again
		}
		if _, err := l.learn(ctx, x[0], x[1], lang, contact); err != nil {
			if ctx.Err() == nil {
				wikiProblem(err)
			}
			if errors.Is(err, errResting) {
				return time.Until(time.UnixMilli(wikiUntil.Load())) + 5*time.Second
			}
			return aboutPause
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(wikiAt.Load().Every):
		}
	}
	if len(next) > 0 {
		return 0
	}
	return aboutPause
}

// ---- asking ----

func wikiHost(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && slices.ContainsFunc([]string{"wikidata.org", "wikipedia.org", "wikimedia.org"}, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) })
}

var wikiClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !wikiHost(r.URL) {
			return errors.New("refused a redirect to " + r.URL.Host)
		}
		return nil
	},
}

// askWiki asks one thing. Told to wait a second or two, it does.
func askWiki(ctx context.Context, contact, address string) ([]byte, error) {
	for try := 1; ; try++ {
		b, err := askOnce(ctx, contact, address)
		wait := time.Until(time.UnixMilli(wikiUntil.Load()))
		if !errors.Is(err, errResting) || try == 4 || wait > shortWait {
			return b, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(max(wait, 0) + 100*time.Millisecond):
		}
	}
}

func askOnce(ctx context.Context, contact, address string) ([]byte, error) {
	if time.Now().UnixMilli() < wikiUntil.Load() {
		return nil, errResting
	}
	r, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server)")
	if contact != "" {
		r.Header.Set("User-Agent", "Browsy (self-hosted file server; "+contact+")")
	}
	res, err := wikiClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errNoWiki
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		wait, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		if wait <= 0 {
			wait = 60
		}
		wikiUntil.Store(time.Now().Add(time.Duration(min(wait, 3600)) * time.Second).UnixMilli())
		return nil, errResting
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", res.Request.URL.Host, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxWiki+1))
	if err == nil && len(b) > maxWiki {
		err = errors.New("the answer is too big")
	}
	return b, err
}

func wikiJSON(ctx context.Context, contact, base string, q url.Values, v any) error {
	q.Set("format", "json")
	q.Set("formatversion", "2")
	b, err := askWiki(ctx, contact, base+"/w/api.php?"+q.Encode())
	if err != nil {
		return err
	}
	var no struct {
		Error struct{ Code string }
	}
	if json.Unmarshal(b, &no) == nil && no.Error.Code != "" {
		return errors.New("it answered " + clean(no.Error.Code, 50))
	}
	return json.Unmarshal(b, v)
}

type who struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	About string `json:"about"` // "Portuguese rock band"
	pages map[string]string
}

// whoIs finds the music makers with a name, the likeliest first: those
// called just that before those also called that, and among them the one with
// a page in most languages.
func whoIs(ctx context.Context, contact, name, lang string) ([]who, error) {
	var found struct {
		Query struct {
			Search []struct{ Title string }
		}
	}
	words := clean(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`"\:|`, r) {
			return ' '
		}
		return r
	}, name), 200)
	if words == "" {
		return nil, nil
	}
	// P434: the artist's number in MusicBrainz.
	err := wikiJSON(ctx, contact, wikiAt.Load().Data, url.Values{"action": {"query"}, "list": {"search"}, "srsearch": {`"` + words + `" haswbstatement:P434`}, "srlimit": {"15"}, "srprop": {""}}, &found)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, x := range found.Query.Search {
		if entityRe.MatchString(x.Title) {
			ids = append(ids, x.Title)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	type text struct{ Value string }
	var got struct {
		Entities map[string]struct{ Labels, Aliases, Descriptions, Sitelinks json.RawMessage }
	}
	if err := wikiJSON(ctx, contact, wikiAt.Load().Data, url.Values{"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")}, "props": {"labels|aliases|descriptions|sitelinks"}}, &got); err != nil {
		return nil, err
	}
	same := func(s string) bool { return withoutArticle(fold(s)) == withoutArticle(fold(name)) }
	type ranked struct {
		who
		exact bool
		links int
	}
	var all []ranked
	for _, id := range ids {
		e, ok := got.Entities[id]
		if !ok {
			continue
		}
		// None of something comes as a list, not as an object: then it stays empty.
		labels, about, aliases := map[string]text{}, map[string]text{}, map[string][]text{}
		json.Unmarshal(e.Labels, &labels)
		json.Unmarshal(e.Descriptions, &about)
		json.Unmarshal(e.Aliases, &aliases)
		links := pagesOf(e.Sitelinks)
		x := ranked{who: who{id, clean(cmp.Or(labels[lang].Value, labels["en"].Value, labels["mul"].Value, name), 200), clean(cmp.Or(about[lang].Value, about["en"].Value), 200), links}, links: len(links)}
		also := false
		for _, t := range labels {
			x.exact = x.exact || same(t.Value)
		}
		for _, ts := range aliases {
			also = also || slices.ContainsFunc(ts, func(t text) bool { return same(t.Value) })
		}
		if x.exact || also {
			all = append(all, x)
		}
	}
	slices.SortStableFunc(all, func(a, b ranked) int {
		if a.exact != b.exact {
			return map[bool]int{true: -1, false: 1}[a.exact]
		}
		return b.links - a.links
	})
	out := make([]who, len(all))
	for i, x := range all {
		out[i] = x.who
	}
	return out, nil
}

func pagesOf(b json.RawMessage) map[string]string {
	links, out := map[string]struct{ Title string }{}, map[string]string{}
	json.Unmarshal(b, &links)
	for site, x := range links {
		out[site] = x.Title
	}
	return out
}

// emptied: what is left of "(; born 1970)" when the sounds and signs before
// it are taken out.
var emptied = regexp.MustCompile(`\(\s*[;,:]\s*`)

// read gets the page and the photo of a.Entity.
func (a *aboutRow) read(ctx context.Context, contact, lang string, pages map[string]string) error {
	if pages == nil {
		var e struct {
			Entities map[string]struct {
				Sitelinks json.RawMessage
			}
		}
		if err := wikiJSON(ctx, contact, wikiAt.Load().Data, url.Values{"action": {"wbgetentities"}, "ids": {a.Entity}, "props": {"sitelinks"}, "sitefilter": {lang + "wiki|enwiki"}}, &e); err != nil {
			return err
		}
		pages = pagesOf(e.Entities[a.Entity].Sitelinks)
	}
	for _, in := range []string{lang, "en"} {
		title := pages[in+"wiki"]
		if title == "" {
			continue
		}
		var p struct {
			Query struct {
				Pages []struct{ Extract string }
			}
		}
		base := strings.ReplaceAll(wikiAt.Load().Pedia, "{lang}", in)
		if err := wikiJSON(ctx, contact, base, url.Values{"action": {"query"}, "prop": {"extracts"}, "exintro": {"1"}, "explaintext": {"1"}, "redirects": {"1"}, "titles": {title}}, &p); err != nil {
			return err
		}
		if len(p.Query.Pages) > 0 {
			a.Text = tidyText(p.Query.Pages[0].Extract)
		}
		if a.Text != "" {
			a.Page = "https://" + in + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
			break
		}
	}
	return a.readPhoto(ctx, contact)
}

func (a *aboutRow) readPhoto(ctx context.Context, contact string) error {
	var cl struct {
		Claims json.RawMessage
	}
	if err := wikiJSON(ctx, contact, wikiAt.Load().Data, url.Values{"action": {"wbgetclaims"}, "entity": {a.Entity}, "property": {"P18"}}, &cl); err != nil {
		return err
	}
	claims := map[string][]struct {
		Rank     string
		Mainsnak struct {
			Datavalue struct{ Value json.RawMessage }
		}
	}{}
	json.Unmarshal(cl.Claims, &claims)
	file := ""
	for _, x := range claims["P18"] {
		var name string
		if json.Unmarshal(x.Mainsnak.Datavalue.Value, &name) == nil && name != "" && (file == "" || x.Rank == "preferred") {
			file = name
		}
	}
	if file == "" {
		return nil
	}
	type meta struct{ Value any }
	var p struct {
		Query struct {
			Pages []struct {
				Imageinfo []struct {
					ThumbURL, DescriptionURL string
					ExtMetadata              json.RawMessage
				}
			}
		}
	}
	if err := wikiJSON(ctx, contact, wikiAt.Load().Commons, url.Values{"action": {"query"}, "titles": {"File:" + file}, "prop": {"imageinfo"}, "iiprop": {"url|extmetadata"}, "iiurlwidth": {strconv.Itoa(photoWidth)}, "iiextmetadatafilter": {"Artist|LicenseShortName"}}, &p); err != nil {
		return err
	}
	if len(p.Query.Pages) == 0 || len(p.Query.Pages[0].Imageinfo) == 0 {
		return nil
	}
	i := p.Query.Pages[0].Imageinfo[0]
	if !photoAddress(i.ThumbURL) {
		return nil
	}
	a.Photo = i.ThumbURL
	if u, err := url.Parse(i.DescriptionURL); err == nil && wikiHost(u) {
		a.PhotoPage = i.DescriptionURL
	}
	m := map[string]meta{}
	json.Unmarshal(i.ExtMetadata, &m)
	var by []string
	for _, k := range []string{"Artist", "LicenseShortName"} {
		if s, ok := m[k].Value.(string); ok {
			if s = clean(plain(s), 120); s != "" {
				by = append(by, s)
			}
		}
	}
	a.PhotoBy = strings.Join(by, ", ")
	return nil
}

func photoAddress(s string) bool {
	if wikiAt.Load().Files != "" && strings.HasPrefix(s, wikiAt.Load().Files+"/") {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && u.User == nil && u.Port() == "" && wikiHost(u)
}

// plain is a bit of HTML without its tags.
func plain(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			b.Write(z.Text())
		}
	}
}

func tidyText(s string) string {
	s = strings.ReplaceAll(emptied.ReplaceAllString(strings.TrimSpace(s), "("), "()", "")
	var out []string
	n := 0
	for _, p := range strings.Split(s, "\n") {
		if p = clean(p, maxAbout); p == "" {
			continue
		}
		if n += len([]rune(p)); n > maxAbout && len(out) > 0 {
			break
		}
		out = append(out, p)
	}
	return strings.Join(out, "\n\n")
}

// ---- the photo ----

// photo answers with an artist's photo, if there is one and the person sees
// the artist. It is kept as a file that may go: then it is fetched again.
func (c *call) photo(key string) (bool, error) {
	ctx := c.r.Context()
	a, err := c.aboutRow(ctx, key)
	if err != nil || a == nil || a.Photo == "" {
		return false, err
	}
	w, args := c.where(`a.key = ?`, key)
	var one int
	if err := c.DB().QueryRowContext(ctx, `SELECT 1 FROM music_artists a CROSS JOIN music_songs f ON f.id = a.song_id WHERE `+w+` LIMIT 1`, args...).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return false, errUnknown
	} else if err != nil {
		return false, err
	}
	b, err := c.photoFile(ctx, key, a)
	if err != nil {
		if ctx.Err() == nil {
			wikiProblem(err)
		}
		return false, nil // the cover of an album, then
	}
	h := c.w.Header()
	h.Set("Content-Type", http.DetectContentType(b))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(c.w, c.r, "", time.Unix(a.Asked, 0), bytes.NewReader(b))
	return true, nil
}

func isPhoto(b []byte) bool {
	return slices.Contains([]string{"image/jpeg", "image/png", "image/webp"}, http.DetectContentType(b))
}

func (l *library) photoName(key string, a *aboutRow) (string, error) {
	dir, err := l.CacheDir()
	return filepath.Join(dir, "artists", key+"-"+strconv.FormatInt(a.Asked, 36)), err
}

func (l *library) photoFile(ctx context.Context, key string, a *aboutRow) ([]byte, error) {
	name, err := l.photoName(key, a)
	if err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(name); err == nil && isPhoto(b) {
		return b, nil
	}
	done, err := l.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if b, err := os.ReadFile(name); err == nil && isPhoto(b) {
		return b, nil
	}
	_, contact, on, err := l.aboutSet(ctx)
	if err != nil || !on {
		return nil, cmp.Or(err, errNoWiki)
	}
	return l.fetchPhoto(ctx, contact, key, a)
}

// fetchPhoto gets it and keeps it, for whoever has the turn.
func (l *library) fetchPhoto(ctx context.Context, contact, key string, a *aboutRow) ([]byte, error) {
	name, err := l.photoName(key, a)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(name)
	b, err := askWiki(ctx, contact, a.Photo)
	if err != nil {
		return nil, err
	}
	if !isPhoto(b) {
		return nil, errors.New("the photo isn't one")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return b, nil // it can still be shown
	}
	old, _ := filepath.Glob(filepath.Join(dir, key+"-*"))
	for _, x := range old {
		os.Remove(x)
	}
	if err := os.WriteFile(name+".new", b, 0o600); err == nil {
		os.Rename(name+".new", name)
	}
	return b, nil
}

// ---- for the web app ----

type aboutJSON struct {
	Known     bool   `json:"known"` // who it is
	Later     bool   `json:"later"` // it didn't answer: worth asking again
	Text      string `json:"text"`
	Page      string `json:"page"`
	Photo     string `json:"photo"` // as a cover's ID
	PhotoBy   string `json:"photoBy"`
	PhotoPage string `json:"photoPage"`
}

func showAbout(key string, a *aboutRow) aboutJSON {
	if a == nil {
		return aboutJSON{}
	}
	out := aboutJSON{Known: a.Entity != "", Text: a.Text, Page: a.Page, PhotoBy: a.PhotoBy, PhotoPage: a.PhotoPage}
	if a.Photo != "" {
		out.Photo = "ar-" + key + "_" + strconv.FormatInt(a.Asked, 36)
	}
	return out
}

func (c *call) artistAbout() (any, error) {
	key, name, err := c.artistOf(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	a, later, err := c.aboutArtist(key, name)
	out := showAbout(key, a)
	out.Later = later
	return out, err
}

type aboutSettings struct {
	On      bool   `json:"on"`
	Lang    string `json:"lang"`
	Contact string `json:"contact"`
}

func (l *library) aboutGet(w http.ResponseWriter, r *http.Request) {
	lang, contact, on, err := l.aboutSet(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, aboutSettings{on, lang, contact})
}

func (l *library) aboutPut(w http.ResponseWriter, r *http.Request) {
	var req aboutSettings
	if !l.Read(w, r, &req) {
		return
	}
	req.Contact = strings.TrimSpace(req.Contact)
	if req.On && !langRe.MatchString(req.Lang) {
		l.Fail(w, http.StatusBadRequest, "choose a language")
		return
	}
	if req.Contact != "" && !module.IsContact(req.Contact) {
		l.Fail(w, http.StatusBadRequest, "give a web address that starts with https://, or an e-mail address")
		return
	}
	err := l.changeAbout(r.Context(), req)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_wikipedia", "", "", map[string]any{"on": req.On, "language": req.Lang, "contact": req.Contact != ""})
	select {
	case l.about.wake <- struct{}{}:
	default:
	}
	l.aboutGet(w, r)
}

func (l *library) changeAbout(ctx context.Context, s aboutSettings) error {
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var lang string
	if err := tx.QueryRowContext(ctx, `SELECT lang FROM music_about`).Scan(&lang); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Another language, or off: what came goes, but not who an admin said
	// they are.
	if !s.On || s.Lang != lang {
		for _, q := range []string{`DELETE FROM music_artist_info WHERE NOT picked`, `UPDATE music_artist_info SET text = '', page = '', photo = '', photo_by = '', photo_page = '', asked_at = 0`} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	if s.On {
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO music_about(one, lang, contact) VALUES (1, ?, ?)`, s.Lang, s.Contact)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM music_about`)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// corrected finds the artist an admin corrects.
func (l *library) corrected(w http.ResponseWriter, r *http.Request) (key, name, lang, contact string, ok bool) {
	c, ok := l.webCall(w, r)
	if !ok {
		return
	}
	key, name, err := c.artistOf(chi.URLParam(r, "id"))
	if err != nil {
		l.refused(w, err)
		return "", "", "", "", false
	}
	lang, contact, on, err := l.aboutSet(r.Context())
	if err != nil {
		l.Error(w, err)
		return "", "", "", "", false
	}
	if !on {
		l.Fail(w, http.StatusForbidden, "Wikipedia is off")
		return "", "", "", "", false
	}
	return key, name, lang, contact, true
}

func (l *library) wikiFailed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		wikiProblem(err)
		msg := "Wikipedia didn't answer"
		if errors.Is(err, errResting) {
			msg = "Wikipedia takes no more questions for now, try again in a minute"
		}
		l.Fail(w, http.StatusBadGateway, msg)
	}
}

func (l *library) artistWho(w http.ResponseWriter, r *http.Request) {
	key, name, lang, contact, ok := l.corrected(w, r)
	if !ok {
		return
	}
	if q := clean(r.URL.Query().Get("name"), 200); q != "" {
		name = q
	}
	done, err := l.takeTurn(r.Context())
	if err != nil {
		return
	}
	defer done()
	all, err := whoIs(r.Context(), contact, name, lang)
	if err != nil {
		l.wikiFailed(w, r, err)
		return
	}
	a, err := l.aboutRow(r.Context(), key)
	if err != nil {
		l.Error(w, err)
		return
	}
	now := ""
	if a != nil {
		now = a.Entity
	}
	l.JSON(w, http.StatusOK, map[string]any{"now": now, "found": append([]who{}, all...)})
}

// artistPick: an admin says who an artist is, or that Wikipedia has none ("").
func (l *library) artistPick(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID string }
	if !l.Read(w, r, &req) {
		return
	}
	if req.ID != "" && !entityRe.MatchString(req.ID) {
		l.Fail(w, http.StatusBadRequest, "choose one of them")
		return
	}
	key, name, lang, contact, ok := l.corrected(w, r)
	if !ok {
		return
	}
	done, err := l.takeTurn(r.Context())
	if err != nil {
		return
	}
	defer done()
	a := &aboutRow{Entity: req.ID, Picked: true}
	if err := l.fill(r.Context(), key, lang, contact, a, nil); err != nil {
		l.wikiFailed(w, r, err)
		return
	}
	l.Audit(r, "music_artist_chosen", "", "", map[string]any{"artist": name, "wikidata": req.ID})
	l.JSON(w, http.StatusOK, showAbout(key, a))
}
