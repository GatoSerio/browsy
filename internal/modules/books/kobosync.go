package books

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// A Kobo's own sync. The Kobo asks one address (api_endpoint in its
// settings) for everything that belongs to its account: books, collections,
// the shop. Pointed at /kobosync/<app password>, it gets the books of the
// shelves its owner chose from here, and all the rest from Kobo's server.
//
// Kobo doesn't document this. What is here follows what other servers that
// Kobos sync with (calibre-web, for one) were found to need.
//
// Each answer with something new has a number, which the Kobo gives back
// the next time. What was sent under a later number never arrived, and is
// sent again.

const koboSyncAt = "kobosync"

// Kobo's servers. Tests change them.
var (
	KoboStore  = "https://storeapi.kobo.com"
	KoboImages = "https://cdn.kobo.com/book-images"
)

const (
	koboPageSize  = 100  // books in one answer
	maxKoboBooks  = 5000 // on all its shelves
	maxStoreReply = 16 << 20
	maxKoboBody   = 4 << 20
	koboForget    = 400 * 24 * time.Hour
)

// syncable are the formats that go to a Kobo as its own.
var syncable = []string{"epub", "azw3", "mobi"}

type koboSync struct {
	mu      sync.Mutex // one answer made at a time
	refused sync.Map   // kobo id → when Kobo last refused its login (time.Time)
}

// kobo is one that syncs, making a request.
type kobo struct {
	id, user, seq int64
	at            string // its address here, password included
}

type koboHandler func(w http.ResponseWriter, r *http.Request, k *kobo)

func (l *library) koboSyncRoutes(r chi.Router) {
	r.Route("/{key}", func(r chi.Router) {
		r.Get("/v1/initialization", l.koboOf(l.koboInit))
		r.Get("/v1/library/sync", l.koboOf(l.koboSyncNow))
		r.Get("/v1/library/{uuid}/metadata", l.koboOf(l.koboMetadata))
		r.Get("/v1/library/{uuid}/state", l.koboOf(l.koboState))
		r.Put("/v1/library/{uuid}/state", l.koboOf(l.koboState))
		r.Delete("/v1/library/{uuid}", l.koboOf(l.koboDelete))
		r.Post("/v1/library/tags", l.koboOf(l.koboTagNew))
		for _, p := range []string{"/v1/library/tags/{uuid}", "/v1/library/tags/{uuid}/items", "/v1/library/tags/{uuid}/items/delete"} {
			r.HandleFunc(p, l.koboOf(l.koboTag))
		}
		r.Get("/image/{uuid}/{width}/{height}/{grey}/image.jpg", l.koboOf(l.koboImage))
		r.Get("/image/{uuid}/{width}/{height}/{quality}/{grey}/image.jpg", l.koboOf(l.koboImage))
		r.Get("/get/{uuid}/{format}/{name}", l.koboOf(l.koboGet))
		r.Head("/get/{uuid}/{format}/{name}", l.koboOf(l.koboGet))
		r.HandleFunc("/*", l.koboOf(l.koboRest))
	})
}

// koboOf finds which Kobo asks, by the password in the address.
func (l *library) koboOf(h koboHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := chi.URLParam(r, "key")
		w, r, ok := l.App(w, r, "", key, nil)
		if !ok {
			l.Fail(w, http.StatusUnauthorized, "this address isn't valid any more: make a new one in Books, E-readers")
			return
		}
		sum := sha256.Sum256([]byte("kobo:" + strings.ToLower(key)))
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		k := &kobo{user: l.User(r).ID, at: scheme + "://" + r.Host + "/" + koboSyncAt + "/" + key}
		now := time.Now()
		err := l.DB().QueryRowContext(r.Context(), `SELECT id, seq FROM books_kobos WHERE key = ? AND user_id = ? AND seen_at > ?`,
			hex.EncodeToString(sum[:]), k.user, now.Add(-24*time.Hour).Unix()).Scan(&k.id, &k.seq)
		if errors.Is(err, sql.ErrNoRows) { // new, or not seen today
			if _, err = l.DB().ExecContext(r.Context(), `DELETE FROM books_kobos WHERE seen_at < ?`, now.Add(-koboForget).Unix()); err == nil {
				err = l.DB().QueryRowContext(r.Context(), `INSERT INTO books_kobos(user_id, key, seen_at) VALUES (?, ?, ?)
					ON CONFLICT(key) DO UPDATE SET seen_at = excluded.seen_at RETURNING id, seq`, k.user, hex.EncodeToString(sum[:]), now.Unix()).Scan(&k.id, &k.seq)
			}
		}
		if err != nil {
			l.Error(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r, k)
	}
}

// ---- Kobo's own server ----

var store = &http.Client{
	Timeout: 25 * time.Second,
	// Its answers go to the Kobo as they are, redirects too.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// storePath is the part of a request's address that is Kobo's.
func storePath(r *http.Request) string {
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/"+koboSyncAt+"/")
	_, p, _ = strings.Cut(p, "/")
	if r.URL.RawQuery != "" {
		p += "?" + r.URL.RawQuery
	}
	return "/" + p
}

// notForStore are the headers that are about this connection, or that a
// proxy added about the visitor.
func notForStore(name string) bool {
	switch name {
	case "Host", "Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Accept-Encoding", "Content-Length", "Cookie", "Forwarded", "Via", "True-Client-Ip", "X-Real-Ip", "Cdn-Loop":
		return true
	}
	return strings.HasPrefix(name, "X-Forwarded-") || strings.HasPrefix(name, "Cf-") || strings.HasPrefix(name, "Proxy-") || strings.HasPrefix(name, "Tailscale-")
}

type storeReply struct {
	status int
	header http.Header
	body   []byte
}

// askStore passes a request on to Kobo. token is what Kobo's own part of
// the sync goes on from.
func (l *library) askStore(r *http.Request, body []byte, token string) (*storeReply, error) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, KoboStore+storePath(r), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for name, v := range r.Header {
		if !notForStore(name) {
			req.Header[name] = v
		}
	}
	req.Header.Del(tokenHeader)
	if token != "" {
		req.Header.Set(tokenHeader, token)
	}
	res, err := store.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxStoreReply+1))
	if err == nil && len(b) > maxStoreReply {
		err = errors.New("the answer is too long")
	}
	return &storeReply{res.StatusCode, res.Header, b}, err
}

func (l *library) storeSilent(w http.ResponseWriter, err error) {
	slog.Warn("books: Kobo's server didn't answer", "err", err)
	l.Fail(w, http.StatusBadGateway, "Kobo's server didn't answer")
}

// koboRest is all that isn't about books from here.
func (l *library) koboRest(w http.ResponseWriter, r *http.Request, _ *kobo) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		http.Redirect(w, r, KoboStore+storePath(r), http.StatusTemporaryRedirect)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxKoboBody))
	if err != nil {
		l.Fail(w, http.StatusBadRequest, "can't read that")
		return
	}
	l.passOn(w, r, body)
}

func (l *library) passOn(w http.ResponseWriter, r *http.Request, body []byte) {
	res, err := l.askStore(r, body, r.Header.Get(tokenHeader))
	if err != nil {
		l.storeSilent(w, err)
		return
	}
	l.relay(w, res)
}

func (l *library) relay(w http.ResponseWriter, res *storeReply) {
	for name, v := range res.header {
		if name == "Content-Type" || name == "Location" || name == "Www-Authenticate" || strings.HasPrefix(name, "X-Kobo-") {
			w.Header()[name] = v
		}
	}
	w.WriteHeader(res.status)
	w.Write(res.body)
}

// ---- the addresses it uses ----

const resourcesSetting = "kobo_resources"

// koboInit gives the Kobo its list of addresses: Kobo's, with the covers
// from here. The last list is kept, for when Kobo's server is away.
func (l *library) koboInit(w http.ResponseWriter, r *http.Request, k *kobo) {
	var list struct{ Resources map[string]any }
	res, err := l.askStore(r, nil, "")
	switch {
	case err != nil:
		slog.Warn("books: Kobo's server didn't answer", "err", err)
	case res.status == http.StatusUnauthorized:
		// Its login at Kobo ended: told so, it makes a new one and asks
		// again. If that didn't help, it still gets the books from here.
		last, again := l.kobo.refused.Load(k.id)
		if l.kobo.refused.Store(k.id, time.Now()); !again || time.Since(last.(time.Time)) > 10*time.Minute {
			l.relay(w, res)
			return
		}
	case res.status == http.StatusOK && json.Unmarshal(res.body, &list) == nil && len(list.Resources) > 0:
		l.kobo.refused.Delete(k.id)
		if j, err := json.Marshal(list.Resources); err == nil {
			if _, err := l.DB().ExecContext(r.Context(), `INSERT INTO books_settings(name, value) VALUES (?, ?)
				ON CONFLICT(name) DO UPDATE SET value = excluded.value WHERE value != excluded.value`, resourcesSetting, string(j)); err != nil {
				slog.Warn("books: Kobo's addresses not kept", "err", err)
			}
		}
	default:
		slog.Warn("books: Kobo's server gave no addresses", "status", res.status)
	}
	if len(list.Resources) == 0 {
		var kept string
		if l.DB().QueryRowContext(r.Context(), `SELECT value FROM books_settings WHERE name = ?`, resourcesSetting).Scan(&kept) == nil {
			json.Unmarshal([]byte(kept), &list.Resources)
		}
	}
	if len(list.Resources) == 0 {
		list.Resources = map[string]any{}
		for name, p := range koboPaths {
			list.Resources[name] = KoboStore + p
		}
	}
	at, _ := url.Parse(k.at)
	list.Resources["image_host"] = at.Scheme + "://" + at.Host
	list.Resources["image_url_template"] = k.at + "/image/{ImageId}/{Width}/{Height}/false/image.jpg"
	list.Resources["image_url_quality_template"] = k.at + "/image/{ImageId}/{Width}/{Height}/{Quality}/{IsGreyscale}/image.jpg"
	w.Header().Set("X-Kobo-Apitoken", "e30=") // {}
	l.JSON(w, http.StatusOK, list)
}

// koboPaths are the addresses a sync needs, if Kobo never gave its own.
var koboPaths = map[string]string{
	"device_auth":        "/v1/auth/device",
	"device_refresh":     "/v1/auth/refresh",
	"library_sync":       "/v1/library/sync",
	"library_items":      "/v1/user/library",
	"library_metadata":   "/v1/library/{Ids}/metadata",
	"delete_entitlement": "/v1/library/{Ids}",
	"reading_state":      "/v1/library/{Ids}/state",
	"tags":               "/v1/library/tags",
	"delete_tag":         "/v1/library/tags/{TagId}",
	"rename_tag":         "/v1/library/tags/{TagId}",
	"tag_items":          "/v1/library/tags/{TagId}/Items",
	"delete_tag_items":   "/v1/library/tags/{TagId}/items/delete",
	"user_profile":       "/v1/user/profile",
}

// ---- the sync ----

const tokenHeader = "X-Kobo-Synctoken"

// syncToken is what the Kobo keeps between syncs: how far it is here, and
// how far at Kobo.
type syncToken struct {
	Seq   *int64 `json:"browsy"`
	Store string `json:"store,omitempty"`
}

func readToken(s string) (t syncToken) {
	if strings.Contains(s, ".") {
		return syncToken{Store: s} // Kobo's own: this Kobo synced there until now
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &t) != nil || t.Seq == nil {
		return syncToken{} // none, or another server's
	}
	return t
}

func (t syncToken) String() string {
	b, _ := json.Marshal(t)
	return base64.StdEncoding.EncodeToString(b)
}

// storeSync is Kobo's own part of a sync. A Kobo that synced with another
// server before brings that one's token, which Kobo's server fails on (500)
// every time: then it starts over, without one.
func (l *library) storeSync(r *http.Request, token string) (*storeReply, error) {
	res, err := l.askStore(r, nil, token)
	if err != nil || token == "" || res.status < 400 || res.status == http.StatusUnauthorized || res.status == http.StatusTooManyRequests {
		return res, err
	}
	slog.Info("books: Kobo's server didn't take the Kobo's place in its sync, asked from the start", "status", res.status)
	return l.askStore(r, nil, "")
}

func (l *library) koboSyncNow(w http.ResponseWriter, r *http.Request, k *kobo) {
	token := readToken(r.Header.Get(tokenHeader))
	var had int64
	if token.Seq != nil {
		had = *token.Seq
	}
	news, seq, more, err := l.koboNews(r, k, had)
	if err != nil {
		l.Error(w, err)
		return
	}
	if !more {
		if news, seq, more, err = l.koboPlaces(r, k, had, seq, news); err != nil {
			l.Error(w, err)
			return
		}
	}
	token.Seq = &seq
	if more {
		w.Header().Set("X-Kobo-Sync", "continue")
	} else if res, err := l.storeSync(r, token.Store); err != nil {
		slog.Warn("books: synced without Kobo's server", "err", err)
	} else {
		var theirs []any
		if res.status != http.StatusOK || json.Unmarshal(res.body, &theirs) != nil {
			slog.Warn("books: synced without Kobo's server", "status", res.status)
		} else {
			news = append(news, theirs...)
			if t := res.header.Get(tokenHeader); t != "" {
				token.Store = t
			}
			for _, h := range []string{"X-Kobo-Sync", "X-Kobo-Sync-Mode", "X-Kobo-Recent-Reads"} {
				if v := res.header.Get(h); v != "" {
					w.Header().Set(h, v)
				}
			}
		}
	}
	if !more {
		l.koboSynced(r, k)
	}
	w.Header().Set(tokenHeader, token.String())
	l.JSON(w, http.StatusOK, news)
}

// koboItem is a book or shelf a Kobo was told of.
type koboItem struct {
	id                int64
	uuid              string
	shelf             bool
	of                int64 // the book or shelf; 0: it is gone
	print             string
	first, seq, state int64

	// Of a book, where the Kobo stands in it (migration 0015).
	place, placeSeq    int64
	told, stands, sent string
}

const (
	koboThere = iota
	koboOff
	koboDeleted
)

func (l *library) koboItems(ctx context.Context, k *kobo) ([]*koboItem, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, uuid, shelf, COALESCE(book_id, shelf_id, 0), print, first, seq, state, place, place_seq, told, stands, sent FROM books_kobo_items WHERE kobo_id = ? ORDER BY id`, k.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*koboItem
	for rows.Next() {
		x := &koboItem{}
		if err := rows.Scan(&x.id, &x.uuid, &x.shelf, &x.of, &x.print, &x.first, &x.seq, &x.state, &x.place, &x.placeSeq, &x.told, &x.stands, &x.sent); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// koboBook is a book as a Kobo shows it.
type koboBook struct {
	*bookInfo
	Language, Publisher, Description string
	size                             int64
}

// koboWants is what should be on the person's Kobos: shelves by name, with
// the books on each, and those books by title.
func (l *library) koboWants(r *http.Request) (shelves []counted, on map[int64][]int64, books []*koboBook, err error) {
	chosen, err := l.koboChosen(r)
	if err != nil {
		return nil, nil, nil, err
	}
	all, err := l.shelfList(r, syncable...)
	if err != nil {
		return nil, nil, nil, err
	}
	on = map[int64][]int64{}
	by := map[int64]*koboBook{}
	for _, s := range all {
		if !chosen[s.ID] {
			continue
		}
		shelves = append(shelves, s)
		found, _, err := l.search(r, filter{author: -1, shelf: s.ID, formats: syncable, sort: "title", limit: maxKoboBooks})
		if err != nil {
			return nil, nil, nil, err
		}
		for _, b := range found {
			i := asEPUB(b.Files)
			if i < 0 || by[b.ID] == nil && len(books) >= maxKoboBooks {
				continue
			}
			if by[b.ID] == nil {
				by[b.ID] = &koboBook{bookInfo: b, size: b.Files[i].Size}
				books = append(books, by[b.ID])
			}
			on[s.ID] = append(on[s.ID], b.ID)
		}
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT b.id, b.language, b.publisher, b.description FROM books_books b
		WHERE b.id IN (SELECT x.book_id FROM books_shelf_books x JOIN books_kobo_shelves k ON k.shelf_id = x.shelf_id WHERE k.user_id = ?)`, l.User(r).ID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var x koboBook
		if err := rows.Scan(&id, &x.Language, &x.Publisher, &x.Description); err != nil {
			return nil, nil, nil, err
		}
		if b := by[id]; b != nil {
			b.Language, b.Publisher, b.Description = x.Language, x.Publisher, x.Description
		}
	}
	return shelves, on, books, rows.Err()
}

func printOf(v any) string {
	j, _ := json.Marshal(v)
	sum := sha256.Sum256(j)
	return hex.EncodeToString(sum[:16])
}

func newUUID() string {
	b := random(16)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return uuidOf(b)
}

func uuidOf(b []byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type object = map[string]any

func koboTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// koboNews is what changed since the answer had, which this Kobo got: a
// page of it, the number that page goes by, and whether there is more.
func (l *library) koboNews(r *http.Request, k *kobo, had int64) (news []any, seq int64, more bool, err error) {
	l.kobo.mu.Lock()
	defer l.kobo.mu.Unlock()
	news = []any{}
	shelves, on, books, err := l.koboWants(r)
	if err != nil {
		return nil, 0, false, err
	}
	items, err := l.koboItems(r.Context(), k)
	if err != nil {
		return nil, 0, false, err
	}
	tx, err := l.DB().BeginTx(r.Context(), nil)
	if err != nil {
		return nil, 0, false, err
	}
	defer tx.Rollback()
	// As it is now: another answer may have been made meanwhile.
	if err := tx.QueryRow(`SELECT seq FROM books_kobos WHERE id = ?`, k.id).Scan(&seq); err != nil {
		return nil, 0, false, err
	}
	if had > seq {
		had = 0 // from before a backup was restored
	}
	seq++
	now := time.Now()

	haveBook, haveShelf := map[int64]*koboItem{}, map[int64]*koboItem{}
	wantBook, wantShelf := map[int64]bool{}, map[int64]bool{}
	for _, b := range books {
		wantBook[b.ID] = true
	}
	for _, s := range shelves {
		wantShelf[s.ID] = true
	}
	full := func() bool { more = more || len(news) >= koboPageSize; return more }
	set := func(x *koboItem) error {
		_, err := tx.Exec(`UPDATE books_kobo_items SET print = ?, first = ?, seq = ?, state = ? WHERE id = ?`, x.print, x.first, x.seq, x.state, x.id)
		return err
	}

	// What goes, first.
	for _, x := range items {
		if x.of != 0 && (x.shelf && wantShelf[x.of] || !x.shelf && wantBook[x.of]) {
			if x.shelf {
				haveShelf[x.of] = x
			} else {
				haveBook[x.of] = x
			}
			continue
		}
		if x.state == koboDeleted || x.state == koboOff && x.seq <= had {
			if _, err := tx.Exec(`DELETE FROM books_kobo_items WHERE id = ?`, x.id); err != nil {
				return nil, 0, false, err
			}
			continue
		}
		if full() {
			break
		}
		if x.shelf {
			news = append(news, object{"DeletedTag": object{"Tag": object{"Id": x.uuid, "LastModified": koboTime(now)}}})
		} else {
			news = append(news, object{"ChangedEntitlement": object{"BookEntitlement": koboEntitlement(x.uuid, now, true)}})
		}
		x.state, x.seq = koboOff, seq
		if err := set(x); err != nil {
			return nil, 0, false, err
		}
	}

	// tell says whether there is news about one that stays, and notes it.
	tell := func(x *koboItem, shelf bool, of int64, print string) (*koboItem, bool, error) {
		if x == nil {
			x = &koboItem{uuid: newUUID(), shelf: shelf, of: of, print: print, first: seq, seq: seq}
			var book, onShelf any = of, nil
			if shelf {
				book, onShelf = nil, of
			}
			res, err := tx.Exec(`INSERT INTO books_kobo_items(kobo_id, uuid, shelf, book_id, shelf_id, print, first, seq) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				k.id, x.uuid, shelf, book, onShelf, print, seq, seq)
			if err == nil {
				x.id, err = res.LastInsertId()
			}
			return x, true, err
		}
		if x.state == koboDeleted || x.state == koboThere && x.print == print && x.seq <= had {
			return x, false, nil
		}
		if x.state == koboOff || x.first > had {
			x.first = seq
			// New there, it opens at the start.
			if _, err := tx.Exec(`UPDATE books_kobo_items SET place = 0, place_seq = 0, told = '', stands = '', sent = '' WHERE id = ?`, x.id); err != nil {
				return x, false, err
			}
		}
		x.state, x.print, x.seq = koboThere, print, seq
		return x, true, set(x)
	}

	for _, b := range books {
		x := haveBook[b.ID]
		print := printOf([]any{k.host(), b.Title, b.Authors, b.Series, b.SeriesIndex, b.Year, b.Cover, b.Language, b.Publisher, b.Description, b.size})
		if x != nil && x.state == koboThere && x.print == print && x.seq <= had {
			continue
		}
		if x != nil && x.state == koboDeleted {
			continue
		}
		if full() {
			break
		}
		x, _, err := tell(x, false, b.ID, print)
		if err != nil {
			return nil, 0, false, err
		}
		haveBook[b.ID] = x
		kind := "ChangedEntitlement"
		if x.first == seq {
			kind = "NewEntitlement"
		}
		news = append(news, object{kind: object{"BookEntitlement": koboEntitlement(x.uuid, now, false), "BookMetadata": k.metadata(b, x.uuid)}})
	}

	// Then the shelves: all their books were told of.
	if !more {
		for _, s := range shelves {
			ids := []string{}
			for _, b := range on[s.ID] {
				if x := haveBook[b]; x != nil && x.state == koboThere {
					ids = append(ids, x.uuid)
				}
			}
			x, isNews, err := tell(haveShelf[s.ID], true, s.ID, printOf([]any{s.Name, ids}))
			if err != nil {
				return nil, 0, false, err
			}
			if !isNews {
				continue
			}
			kind := "ChangedTag"
			if x.first == seq {
				kind = "NewTag"
			}
			in := []object{}
			for _, id := range ids {
				in = append(in, object{"RevisionId": id, "Type": "ProductRevisionTagItem"})
			}
			news = append(news, object{kind: object{"Tag": object{"Id": x.uuid, "Name": s.Name, "Type": "UserTag", "Items": in, "Created": koboTime(now), "LastModified": koboTime(now)}}})
		}
	}
	if len(news) == 0 {
		seq = had // nothing to confirm
	} else if _, err := tx.Exec(`UPDATE books_kobos SET seq = ? WHERE id = ?`, seq, k.id); err != nil {
		return nil, 0, false, err
	}
	return news, seq, more, tx.Commit()
}

// host is its address here without the password.
func (k *kobo) host() string { return k.at[:strings.LastIndex(k.at, "/")] }

func koboEntitlement(uuid string, now time.Time, removed bool) object {
	return object{
		"Accessibility":       "Full",
		"ActivePeriod":        object{"From": koboTime(now)},
		"Created":             koboTime(now),
		"CrossRevisionId":     uuid,
		"Id":                  uuid,
		"IsHiddenFromArchive": false,
		"IsLocked":            false,
		"IsRemoved":           removed,
		"LastModified":        koboTime(now),
		"OriginCategory":      "Imported",
		"RevisionId":          uuid,
		"Status":              "Active",
	}
}

const koboNoCategory = "00000000-0000-0000-0000-000000000001"

func (k *kobo) metadata(b *koboBook, uuid string) object {
	names, roles := []string{}, []object{}
	for _, a := range b.Authors {
		names, roles = append(names, a.Name), append(roles, object{"Name": a.Name})
	}
	cover := uuid
	if b.Cover != 0 { // Kobos keep covers by this name: a new one needs another
		cover += "-" + strconv.FormatInt(b.Cover, 10)
	}
	m := object{
		"Categories":              []string{koboNoCategory},
		"ContributorRoles":        roles,
		"Contributors":            names,
		"CoverImageId":            cover,
		"CrossRevisionId":         uuid,
		"CurrentDisplayPrice":     object{"CurrencyCode": "USD", "TotalAmount": 0},
		"CurrentLoveDisplayPrice": object{"TotalAmount": 0},
		"Description":             b.Description,
		"DownloadUrls":            []object{{"Format": "KEPUB", "Platform": "Generic", "Size": b.size, "Url": k.file(b.bookInfo, uuid, "kepub")}},
		"EntitlementId":           uuid,
		"ExternalIds":             []string{},
		"Genre":                   koboNoCategory,
		"IsEligibleForKoboLove":   false,
		"IsInternetArchive":       false,
		"IsPreOrder":              false,
		"IsSocialEnabled":         true,
		"Language":                cmp.Or(b.Language, "en"),
		"PhoneticPronunciations":  object{},
		"PublicationDate":         fmt.Sprintf("%04d-01-01T00:00:00Z", max(b.Year, 1)),
		"Publisher":               object{"Imprint": "", "Name": b.Publisher},
		"RevisionId":              uuid,
		"Title":                   b.Title,
		"WorkId":                  uuid,
	}
	if b.Series != "" {
		sum := sha256.Sum256([]byte("series:" + fold(b.Series)))
		m["Series"] = object{"Id": uuidOf(sum[:16]), "Name": b.Series, "Number": strconv.FormatFloat(b.SeriesIndex, 'f', -1, 64), "NumberFloat": b.SeriesIndex}
	}
	return m
}

func (k *kobo) file(b *bookInfo, uuid, format string) string {
	return k.at + "/get/" + uuid + "/" + format + "/" + url.PathEscape(downloadName(b, format))
}

// ---- one book ----

const uuidLen = 36

// koboFind finds what this Kobo calls by the name in the address. nil: it
// isn't from here, but Kobo's.
func (l *library) koboFind(r *http.Request, k *kobo, uuid string) (*koboItem, error) {
	x := &koboItem{uuid: strings.ToLower(uuid)}
	err := l.DB().QueryRowContext(r.Context(), `SELECT id, shelf, COALESCE(book_id, shelf_id, 0), state, place, place_seq, told, stands, sent FROM books_kobo_items WHERE uuid = ? AND kobo_id = ?`, x.uuid, k.id).
		Scan(&x.id, &x.shelf, &x.of, &x.state, &x.place, &x.placeSeq, &x.told, &x.stands, &x.sent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return x, err
}

// koboBookOf loads the book, if it is one the person can open.
func (l *library) koboBookOf(r *http.Request, x *koboItem) (*bookDetail, error) {
	if x.shelf {
		return nil, sql.ErrNoRows
	}
	return l.load(r, x.of)
}

// koboMine is koboFind for a request about one book or shelf. If it isn't
// from here, or can't be found out, it has answered.
func (l *library) koboMine(w http.ResponseWriter, r *http.Request, k *kobo) *koboItem {
	x, err := l.koboFind(r, k, chi.URLParam(r, "uuid"))
	if err != nil {
		l.Error(w, err)
	} else if x == nil {
		l.koboRest(w, r, k)
	}
	return x
}

func (l *library) koboMetadata(w http.ResponseWriter, r *http.Request, k *kobo) {
	x := l.koboMine(w, r, k)
	if x == nil {
		return
	}
	b, err := l.koboBookOf(r, x)
	i := -1
	if err == nil {
		i = asEPUB(b.Files)
	}
	if i < 0 {
		l.Fail(w, http.StatusNotFound, "no such book")
		return
	}
	l.JSON(w, http.StatusOK, []object{k.metadata(&koboBook{bookInfo: &b.bookInfo, Language: b.Language, Publisher: b.Publisher, Description: b.Description, size: b.Files[i].Size}, x.uuid)})
}

// koboDelete: a book deleted on the Kobo stays away from it, and stays on
// its shelf here.
func (l *library) koboDelete(w http.ResponseWriter, r *http.Request, k *kobo) {
	x := l.koboMine(w, r, k)
	if x == nil {
		return
	}
	if _, err := l.DB().ExecContext(r.Context(), `UPDATE books_kobo_items SET state = ? WHERE id = ?`, koboDeleted, x.id); err != nil {
		l.Error(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *library) koboImage(w http.ResponseWriter, r *http.Request, k *kobo) {
	name := chi.URLParam(r, "uuid")
	x, err := l.koboFind(r, k, name[:min(len(name), uuidLen)])
	if err != nil {
		l.Error(w, err)
		return
	}
	if x == nil { // of a book from Kobo
		http.Redirect(w, r, fmt.Sprintf("%s/%s/%s/%s/false/image.jpg", KoboImages, url.PathEscape(name),
			url.PathEscape(chi.URLParam(r, "width")), url.PathEscape(chi.URLParam(r, "height"))), http.StatusTemporaryRedirect)
		return
	}
	b, err := l.koboBookOf(r, x)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	r.URL.RawQuery = "size=1600" // also shown full screen, while it sleeps
	l.showCover(w, r, b)
}

func (l *library) koboGet(w http.ResponseWriter, r *http.Request, k *kobo) {
	x, err := l.koboFind(r, k, chi.URLParam(r, "uuid"))
	if err != nil {
		l.Error(w, err)
		return
	}
	format := chi.URLParam(r, "format")
	if x == nil || format != "kepub" && format != "epub" {
		http.NotFound(w, r)
		return
	}
	b, err := l.koboBookOf(r, x)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// The Kobo only says that a download failed: what happened is told here.
	sent, start := &counting{ResponseWriter: w}, time.Now()
	l.sendBook(sent, r, b, format, k.file(&b.bookInfo, x.uuid, "epub"))
	log, msg := slog.Info, "books: sent to a Kobo"
	if want := w.Header().Get("Content-Length"); r.Context().Err() != nil || sent.status >= 400 || r.Method == http.MethodGet && want != "" && want != strconv.FormatInt(sent.n, 10) {
		log, msg = slog.Warn, "books: a Kobo didn't get all of a book"
	}
	log(msg, "book", b.ID, "title", b.Title, "format", format, "status", sent.status, "bytes", sent.n, "took", time.Since(start).Round(time.Millisecond))
}

// counting notes what an answer was.
type counting struct {
	http.ResponseWriter
	status int
	n      int64
}

func (c *counting) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *counting) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func (c *counting) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// ---- collections made on the Kobo ----

// koboTagNew: one with books from here can't go to Kobo, which doesn't know
// them. It stays on the Kobo.
func (l *library) koboTagNew(w http.ResponseWriter, r *http.Request, k *kobo) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxKoboBody))
	if err != nil {
		l.Fail(w, http.StatusBadRequest, "can't read that")
		return
	}
	var tag struct {
		Items []struct {
			RevisionID string `json:"RevisionId"`
		}
	}
	json.Unmarshal(body, &tag)
	for _, i := range tag.Items {
		x, err := l.koboFind(r, k, i.RevisionID)
		if err != nil {
			l.Error(w, err)
			return
		}
		if x != nil {
			l.JSON(w, http.StatusCreated, newUUID())
			return
		}
	}
	l.passOn(w, r, body)
}

// koboTag: a shelf from here is changed in Browsy, not on the Kobo.
func (l *library) koboTag(w http.ResponseWriter, r *http.Request, k *kobo) {
	if x := l.koboMine(w, r, k); x != nil {
		status := http.StatusOK
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/items") {
			status = http.StatusCreated
		}
		l.JSON(w, status, object{})
	}
}

// ---- in Browsy: which shelves ----

func (l *library) koboChosen(r *http.Request) (map[int64]bool, error) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT shelf_id FROM books_kobo_shelves WHERE user_id = ?`, l.User(r).ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// koboShelves lists the ones that go to the person's Kobos.
func (l *library) koboShelves(w http.ResponseWriter, r *http.Request) {
	chosen, err := l.koboChosen(r)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, slices.AppendSeq([]int64{}, maps.Keys(chosen)))
}

func (l *library) koboShelfSet(w http.ResponseWriter, r *http.Request) {
	id, me := idParam(r, "id"), l.User(r).ID
	var err error
	if r.Method == http.MethodDelete {
		_, err = l.DB().ExecContext(r.Context(), `DELETE FROM books_kobo_shelves WHERE user_id = ? AND shelf_id = ?`, me, id)
	} else {
		var n int
		if err = l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_shelves WHERE id = ? AND (user_id = ? OR user_id IS NULL)`, id, me).Scan(&n); err == nil && n == 0 {
			l.Fail(w, http.StatusNotFound, "no such shelf")
			return
		}
		if err == nil {
			_, err = l.DB().ExecContext(r.Context(), `INSERT OR IGNORE INTO books_kobo_shelves(user_id, shelf_id) VALUES (?, ?)`, me, id)
		}
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.koboShelves(w, r)
}
