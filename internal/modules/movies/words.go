package movies

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
)

// Adding subtitles to a film: from a file, or from OpenSubtitles.com with an
// account of the admin's. They are kept beside the film, where every player
// finds them.

func (l *library) wordsRoutes(r chi.Router) {
	r.Get("/item/{id}/words", l.fromWeb((*call).wordsLook))
	r.Post("/item/{id}/words", l.fromWeb((*call).wordsTake))
	r.Post("/item/{id}/words/file", l.fromWeb((*call).wordsPut))
	r.Delete("/item/{id}/words/{n}", l.fromWeb((*call).wordsRemove))
}

// ---- keeping them ----

var wordLang = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Z]{2})?$`)

// wordsKind tells what kind of subtitles some text is; "" for none.
func wordsKind(b []byte) string {
	head := bytes.TrimLeft(bytes.TrimPrefix(b[:min(len(b), 64<<10)], []byte("\ufeff")), " \t\r\n")
	switch {
	case bytes.HasPrefix(head, []byte("WEBVTT")):
		return "vtt"
	case bytes.HasPrefix(bytes.ToLower(head), []byte("[script info]")):
		return "ass"
	case srtTime.Match(head):
		return "srt"
	}
	return ""
}

var srtTime = regexp.MustCompile(`\d{1,2}:\d\d:\d\d[,.]\d{1,3}[ \t]*-->[ \t]*\d{1,2}:\d\d:\d\d`)

// keepWords writes subtitles beside a film, and the film has them at once.
func (c *call) keepWords(f *film, b []byte, lang string, forced, deaf bool) error {
	if lang != "" && (!wordLang.MatchString(lang) || langOf(lang) == "") {
		return refusal("no such language")
	}
	b = inUTF8(b)
	kind := wordsKind(b)
	if kind == "" {
		return refusal("those aren't subtitles Browsy knows: .srt, .vtt or .ass")
	}
	name := stem(f.path)
	if lang != "" {
		name += "." + lang
	}
	if forced {
		name += ".forced"
	}
	if deaf {
		name += ".sdh"
	}
	c.syncing.Lock()
	defer c.syncing.Unlock()
	for i := 1; ; i++ {
		p := name + "." + kind
		if i > 1 {
			p = name + "." + strconv.Itoa(i) + "." + kind
		}
		err := c.Save(c.r, f.disk, p, nil, bytes.NewReader(b), int64(len(b)))
		if errors.Is(err, fs.ErrExist) && i < 20 {
			continue
		}
		if err != nil {
			return err
		}
		c.Audit(c.r, "movies_subtitles", f.disk, p, nil)
		s := subtitleOf(p, strings.TrimPrefix(stem(p), stem(f.path)))
		return c.changeWords(c.r.Context(), f.id, func(all []subtitle) []subtitle { return append(all, s) })
	}
}

// changeWords changes what is known to be beside a film, before the next look.
func (l *library) changeWords(ctx context.Context, id int64, change func([]subtitle) []subtitle) error {
	defer l.changed()
	var b string
	if err := l.DB().QueryRowContext(ctx, `SELECT subs FROM movies_films WHERE id = ?`, id).Scan(&b); err != nil {
		return err
	}
	var all []subtitle
	if err := json.Unmarshal([]byte(b), &all); err != nil {
		return err
	}
	all = change(all)
	slices.SortFunc(all, func(a, b subtitle) int { return strings.Compare(a.Path, b.Path) })
	out, _ := json.Marshal(all)
	_, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET subs = ? WHERE id = ?`, out, id)
	return err
}

// toWrite is the film the address names, if the person may write beside it.
func (c *call) toWrite() (*film, error) {
	f, err := c.film()
	if err == nil && !c.CanWrite(c.r, f.disk, dirOf(f.path)) {
		err = refusal("you can't change the folder this film is in")
	}
	return f, err
}

// wordsPut keeps a file the person has. Its text is the body.
func (c *call) wordsPut() (any, error) {
	f, err := c.toWrite()
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(c.r.Body, maxSubtitle+1))
	if err != nil {
		return nil, refused(http.StatusBadRequest)
	}
	if len(b) > maxSubtitle {
		return nil, refusal("that file is too large to be subtitles")
	}
	return obj{"ok": true}, c.keepWords(f, b, c.q.Get("lang"), c.q.Get("forced") == "1", c.q.Get("deaf") == "1")
}

// wordsRemove moves subtitles beside a film to the trash.
func (c *call) wordsRemove() (any, error) {
	f, err := c.toWrite()
	if err != nil {
		return nil, err
	}
	in, subs, err := f.read()
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(chi.URLParam(c.r, "n"))
	if n -= len(in.Streams); err != nil || n < 0 || n >= len(subs) {
		return nil, notFound
	}
	p := subs[n].Path
	c.syncing.Lock()
	defer c.syncing.Unlock()
	if err := c.Trash(c.r, f.disk, p); err != nil {
		return nil, err
	}
	return obj{"ok": true}, c.changeWords(c.r.Context(), f.id, func(all []subtitle) []subtitle {
		return slices.DeleteFunc(all, func(s subtitle) bool { return s.Path == p })
	})
}

// ---- OpenSubtitles.com ----

const (
	wordsKeyFor = "movies: opensubtitles"
	mostWords   = 60
)

var wordsAt atomic.Pointer[string]

func init() { LookForWordsAt("https://api.opensubtitles.com/api/v1") }

// LookForWordsAt changes where subtitles are looked for, for tests.
func LookForWordsAt(at string) (old string) {
	if o := wordsAt.Swap(&at); o != nil {
		old = *o
	}
	return old
}

// wordsAccount is what an admin gave. Without a name and password it may let
// fewer be taken, or none.
type wordsAccount struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

// wordsLogin is the login, kept while it lasts.
type wordsLogin struct {
	mu    sync.Mutex
	token string
	of    wordsAccount
	until time.Time
}

var (
	errWordsKey   = refusal("OpenSubtitles doesn't accept the key")
	errWordsLogin = refusal("OpenSubtitles doesn't accept the username or password")
	errWordsMany  = refusal("no more subtitles can be taken from OpenSubtitles today")
	errWordsBusy  = refusal("OpenSubtitles didn't answer, try again in a while")
)

var wordsClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error { // the key goes nowhere else
		if len(via) >= 3 || r.URL.Host != via[0].URL.Host || r.URL.Scheme != via[0].URL.Scheme {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func (l *library) wordsAccount(ctx context.Context) (a wordsAccount, err error) {
	sealed, err := l.setting(ctx, "opensubtitles")
	if err != nil || sealed == "" {
		return a, err
	}
	b, err := l.Unseal(sealed, wordsKeyFor)
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal([]byte(b), &a)
}

// askWords asks one thing. A 406 says there is nothing left for today.
func askWords(ctx context.Context, a wordsAccount, token, method, what string, q url.Values, body, into any) error {
	at := *wordsAt.Load() + what
	if len(q) > 0 {
		at += "?" + q.Encode()
	}
	var in io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		in = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, at, in)
	if err != nil {
		return err
	}
	r.Header.Set("Api-Key", a.Key)
	r.Header.Set("User-Agent", "Browsy v1")
	r.Header.Set("Accept", "application/json")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := wordsClient.Do(r)
	if err != nil {
		slog.Debug("movies: OpenSubtitles", "err", err)
		return errWordsBusy
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	switch res.StatusCode {
	case http.StatusOK, http.StatusCreated:
		if err != nil || json.Unmarshal(b, into) != nil {
			return errWordsBusy
		}
		return nil
	case http.StatusUnauthorized:
		if what == "/login" {
			return errWordsLogin
		}
		return errWordsKey
	case http.StatusForbidden:
		return errWordsKey
	case http.StatusBadRequest:
		if what == "/login" {
			return errWordsLogin
		}
	case http.StatusNotAcceptable:
		return errWordsMany
	}
	slog.Warn("movies: OpenSubtitles", "status", res.StatusCode, "said", clean(string(b), 300))
	return errWordsBusy
}

// login is the token to send; "" for an account without a name.
func (w *wordsLogin) login(ctx context.Context, a wordsAccount) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if a.Name == "" {
		return "", nil
	}
	if w.of == a && time.Now().Before(w.until) {
		return w.token, nil
	}
	var x struct {
		Token string `json:"token"`
	}
	if err := askWords(ctx, a, "", "POST", "/login", nil, obj{"username": a.Name, "password": a.Password}, &x); err != nil {
		return "", err
	}
	w.token, w.of, w.until = x.Token, a, time.Now().Add(12*time.Hour)
	return x.Token, nil
}

func (w *wordsLogin) forget() {
	w.mu.Lock()
	w.until = time.Time{}
	w.mu.Unlock()
}

type wordsFound struct {
	File    int64  `json:"file"`
	Lang    string `json:"lang"`
	Name    string `json:"name"`
	By      string `json:"by,omitempty"`
	Taken   int    `json:"taken"`
	Same    bool   `json:"same,omitempty"` // made for this very file
	Deaf    bool   `json:"deaf,omitempty"`
	Forced  bool   `json:"forced,omitempty"`
	Machine bool   `json:"machine,omitempty"`
	Trusted bool   `json:"trusted,omitempty"`
}

// wordsLook lists what there is for a film.
func (c *call) wordsLook() (any, error) {
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	a, err := c.wordsAccount(c.r.Context())
	if err != nil {
		return nil, err
	}
	out := obj{"on": a.Key != "", "may": c.CanWrite(c.r, f.disk, dirOf(f.path)), "found": []wordsFound{}}
	langs := []string{}
	for _, s := range c.many("lang") {
		if wordLang.MatchString(s) {
			langs = append(langs, strings.ToLower(s))
		}
	}
	if a.Key == "" || len(langs) == 0 || len(langs) > 10 {
		return out, nil
	}
	slices.Sort(langs)
	q := url.Values{"languages": {strings.Join(langs, ",")}}
	if h, err := c.wordsHash(f); err != nil {
		slog.Debug("movies: no hash", "err", err)
	} else if h != "" {
		q.Set("moviehash", h)
	}
	if err := c.wordsAbout(f, q); err != nil {
		return nil, err
	}
	var x struct {
		Data []struct {
			About struct {
				Lang    string `json:"language"`
				Taken   int    `json:"download_count"`
				Release string `json:"release"`
				Same    bool   `json:"moviehash_match"`
				Deaf    bool   `json:"hearing_impaired"`
				Forced  bool   `json:"foreign_parts_only"`
				AI      bool   `json:"ai_translated"`
				Machine bool   `json:"machine_translated"`
				Trusted bool   `json:"from_trusted"`
				By      struct {
					Name string `json:"name"`
				} `json:"uploader"`
				Files []struct {
					ID   int64  `json:"file_id"`
					Name string `json:"file_name"`
				} `json:"files"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := askWords(c.r.Context(), a, "", "GET", "/subtitles", q, nil, &x); err != nil {
		return nil, err
	}
	found := []wordsFound{}
	for _, d := range x.Data {
		// One in several files is for a film cut in as many.
		if s := d.About; len(s.Files) == 1 && s.Files[0].ID > 0 {
			found = append(found, wordsFound{s.Files[0].ID, asWritten(s.Lang), clean(cmp.Or(s.Release, s.Files[0].Name), 200), clean(s.By.Name, 60), s.Taken, s.Same, s.Deaf, s.Forced, s.AI || s.Machine, s.Trusted})
		}
	}
	slices.SortStableFunc(found, func(a, b wordsFound) int {
		first := func(x bool) int {
			if x {
				return 0
			}
			return 1
		}
		return cmp.Or(first(a.Same)-first(b.Same), first(!a.Machine)-first(!b.Machine), first(!a.Forced)-first(!b.Forced), cmp.Compare(b.Taken, a.Taken))
	})
	out["found"] = found[:min(len(found), mostWords)]
	return out, nil
}

// asWritten is a language as it is written here: pt-PT, not pt-pt.
func asWritten(lang string) string {
	base, region, ok := strings.Cut(strings.ToLower(lang), "-")
	if !ok {
		return base
	}
	return base + "-" + strings.ToUpper(region)
}

// wordsAbout says which film or episode it is.
func (c *call) wordsAbout(f *film, q url.Values) error {
	ids := map[string]string{}
	of := f.ids
	parent := ""
	if f.kind == "Episode" {
		parent = "parent_"
		if err := c.DB().QueryRowContext(c.r.Context(), `SELECT ids FROM movies_shows WHERE id = ?`, f.show.id).Scan(&of); err != nil {
			return err
		}
		q.Set("season_number", strconv.Itoa(f.season))
		q.Set("episode_number", strconv.Itoa(f.episode))
	}
	if err := json.Unmarshal([]byte(of), &ids); err != nil {
		return err
	}
	imdb := strings.TrimLeft(strings.TrimPrefix(ids["Imdb"], "tt"), "0")
	switch {
	case atoi(ids["Tmdb"]) > 0:
		q.Set(parent+"tmdb_id", strconv.Itoa(atoi(ids["Tmdb"])))
	case atoi(imdb) > 0:
		q.Set(parent+"imdb_id", imdb)
	case f.kind == "Episode":
		q.Set("query", strings.ToLower(f.show.title))
	default:
		q.Set("query", strings.ToLower(f.title))
		if f.year > 0 {
			q.Set("year", strconv.Itoa(f.year))
		}
	}
	return nil
}

// wordsHash is what OpenSubtitles knows a file by: its size and its first and
// last 64 KiB, added up.
func (l *library) wordsHash(f *film) (string, error) {
	const part = 64 << 10
	r, err := l.Open(f.disk, f.path)
	if err != nil {
		return "", err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil || st.Size() < part {
		return "", err
	}
	sum := uint64(st.Size())
	b := make([]byte, part)
	for _, at := range []int64{0, st.Size() - part} {
		if _, err := io.ReadFull(io.NewSectionReader(r, at, part), b); err != nil {
			return "", err
		}
		for i := 0; i < part; i += 8 {
			sum += binary.LittleEndian.Uint64(b[i:])
		}
	}
	return fmt.Sprintf("%016x", sum), nil
}

// wordsTake brings one of those and keeps it beside the film.
func (c *call) wordsTake() (any, error) {
	var req struct {
		File   int64  `json:"file"`
		Lang   string `json:"lang"`
		Forced bool   `json:"forced"`
		Deaf   bool   `json:"deaf"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	f, err := c.toWrite()
	if err != nil {
		return nil, err
	}
	ctx := c.r.Context()
	a, err := c.wordsAccount(ctx)
	if err != nil {
		return nil, err
	}
	if a.Key == "" || req.File <= 0 {
		return nil, refused(http.StatusBadRequest)
	}
	var x struct {
		Link      string `json:"link"`
		Remaining int    `json:"remaining"`
	}
	for try := 0; ; try++ {
		token, err := c.words.login(ctx, a)
		if err != nil {
			return nil, err
		}
		err = askWords(ctx, a, token, "POST", "/download", nil, obj{"file_id": req.File, "sub_format": "srt"}, &x)
		if err == error(errWordsKey) && token != "" && try == 0 { // the login ran out
			c.words.forget()
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	b, err := c.fetchWords(ctx, x.Link)
	if err != nil {
		return nil, err
	}
	return obj{"ok": true, "left": x.Remaining}, c.keepWords(f, b, req.Lang, req.Forced, req.Deaf)
}

// fetchWords reads the file a download is at: a link without the key.
func (l *library) fetchWords(ctx context.Context, link string) ([]byte, error) {
	u, err := url.Parse(link)
	home, _ := url.Parse(*wordsAt.Load())
	theirs := func(h string) bool { return h == "opensubtitles.com" || strings.HasSuffix(h, ".opensubtitles.com") }
	if err != nil || u.Host != home.Host && (u.Scheme != "https" || !theirs(u.Hostname())) {
		slog.Warn("movies: OpenSubtitles gave a link elsewhere")
		return nil, errWordsBusy
	}
	r, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return nil, errWordsBusy
	}
	r.Header.Set("User-Agent", "Browsy v1")
	res, err := wordsClient.Do(r)
	if err != nil {
		return nil, errWordsBusy
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxSubtitle))
	if err != nil || res.StatusCode != http.StatusOK {
		return nil, errWordsBusy
	}
	return b, nil
}

// ---- for admins ----

func (l *library) wordsGet(w http.ResponseWriter, r *http.Request) {
	a, err := l.wordsAccount(r.Context())
	if err != nil {
		slog.Warn("movies: OpenSubtitles", "err", err) // the key of the seals was lost
	}
	l.JSON(w, http.StatusOK, obj{"on": a.Key != "", "name": a.Name})
}

func (l *library) wordsSet(w http.ResponseWriter, r *http.Request) {
	var a wordsAccount
	if !l.Read(w, r, &a) {
		return
	}
	a.Key, a.Name = strings.TrimSpace(a.Key), strings.TrimSpace(a.Name)
	if len(a.Key)+len(a.Name)+len(a.Password) > 1000 || (a.Name == "") != (a.Password == "") {
		l.Fail(w, http.StatusBadRequest, "give both the username and the password, or neither")
		return
	}
	sealed := ""
	if a.Key != "" {
		err := askWords(r.Context(), a, "", "GET", "/infos/languages", nil, nil, &obj{})
		if err == nil {
			_, err = l.words.login(r.Context(), a)
		}
		if err != nil {
			l.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		b, _ := json.Marshal(a)
		if sealed, err = l.Seal(string(b), wordsKeyFor); err != nil {
			l.Error(w, err)
			return
		}
	}
	if err := l.set(r.Context(), "opensubtitles", sealed); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "movies_opensubtitles", "", "", obj{"on": a.Key != ""})
	l.wordsGet(w, r)
}
