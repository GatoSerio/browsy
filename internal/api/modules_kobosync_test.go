package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/books"
)

// koboShop stands in for Kobo's server.
type koboShop struct {
	mu    sync.Mutex
	down  bool // answers 500
	init  int  // status of initialization
	asked []string
	last  http.Header
	body  string
}

func (k *koboShop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	k.asked, k.last, k.body = append(k.asked, r.Method+" "+r.URL.RequestURI()), r.Header.Clone(), string(b)
	if k.down {
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/initialization":
		w.WriteHeader(k.init)
		io.WriteString(w, `{"Resources":{"image_host":"https://kobo.example","store_home":"kobo.example/home"}}`)
	case "/v1/library/sync":
		if t := r.Header.Get("X-Kobo-Synctoken"); t != "" && !strings.HasPrefix(t, "shop.") {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("x-kobo-synctoken", "shop.2")
		io.WriteString(w, `[{"NewEntitlement":{"BookEntitlement":{"Id":"bought"}}}]`)
	default:
		w.WriteHeader(201)
		io.WriteString(w, `"theirs"`)
	}
}

func (k *koboShop) set(fn func()) { k.mu.Lock(); fn(); k.mu.Unlock() }

// tKobo is a Kobo that keeps what it is told.
type tKobo struct {
	t     *testing.T
	at    string
	token string
	books map[string]map[string]any // uuid → metadata
	tags  map[string][]string       // uuid → its name, and its books' uuids
	kinds []string                  // of the last sync
	sent  map[string]string         // uuid → where it was sent, in the last sync
	pages int
}

func (k *tKobo) do(method, path string, body string, headers ...string) (*http.Response, []byte) {
	k.t.Helper()
	req, _ := http.NewRequest(method, k.at+path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

// stateIn is the part of a reading state that moves a Kobo.
func stateIn(st map[string]any) string {
	m := st["CurrentBookmark"].(map[string]any)
	s := fmt.Sprint(st["StatusInfo"].(map[string]any)["Status"], " ", m["ProgressPercent"])
	if l, ok := m["Location"].(map[string]any); ok {
		s += fmt.Sprint(" ", l["Source"], " ", l["Type"], " ", l["Value"])
	}
	return s
}

// sync does it all; lost throws the first answer away.
func (k *tKobo) sync(lost bool) {
	k.t.Helper()
	k.kinds, k.pages, k.sent = nil, 0, map[string]string{}
	for {
		res, b := k.do("GET", "/v1/library/sync?Filter=ALL", "", "X-Kobo-Synctoken", k.token, "Authorization", "Bearer theirs", "X-Forwarded-For", "192.0.2.1", "Cookie", "a=b", "User-Agent", "Mozilla/5.0 (Linux; U; Android 2.0; en-us;) AppleWebKit/538.1 (KHTML, like Gecko) Version/4.0 Mobile Safari/538.1 (Kobo Touch 0388/4.38.21908)")
		if res.StatusCode != 200 {
			k.t.Fatal(res.StatusCode, string(b))
		}
		if lost {
			return
		}
		k.pages++
		var news []map[string]map[string]map[string]any
		if err := json.Unmarshal(b, &news); err != nil {
			k.t.Fatal(err, string(b))
		}
		for _, n := range news {
			for kind, v := range n {
				if e := v["BookEntitlement"]; e != nil {
					id := e["Id"].(string)
					if id == "bought" {
						continue
					}
					if e["IsRemoved"] == true {
						kind = "Removed"
						delete(k.books, id)
					} else {
						k.books[id] = v["BookMetadata"]
					}
				}
				if st := v["ReadingState"]; st != nil {
					k.sent[st["EntitlementId"].(string)] = stateIn(st)
				}
				if tag := v["Tag"]; tag != nil {
					id := tag["Id"].(string)
					if delete(k.tags, id); kind != "DeletedTag" {
						on := []string{tag["Name"].(string)}
						for _, i := range tag["Items"].([]any) {
							b := i.(map[string]any)["RevisionId"].(string)
							if k.books[b] == nil {
								k.t.Fatal("a shelf with a book it wasn't told of")
							}
							on = append(on, b)
						}
						k.tags[id] = on
					}
				}
				k.kinds = append(k.kinds, kind)
			}
		}
		k.token = res.Header.Get("X-Kobo-Synctoken")
		if res.Header.Get("X-Kobo-Sync") != "continue" {
			return
		}
	}
}

func (k *tKobo) has(books, tags, kinds string) {
	k.t.Helper()
	var b, t []string
	for _, m := range k.books {
		b = append(b, m["Title"].(string))
	}
	for _, tag := range k.tags {
		var on []string
		for _, id := range tag[1:] {
			if m := k.books[id]; m != nil {
				on = append(on, m["Title"].(string))
			}
		}
		t = append(t, tag[0]+": "+strings.Join(on, ", "))
	}
	slices.Sort(b)
	slices.Sort(t)
	if got := strings.Join(b, ", ") + " | " + strings.Join(t, "; ") + " | " + strings.Join(k.kinds, " "); got != books+" | "+tags+" | "+kinds {
		k.t.Fatalf("on the Kobo: %s\nwant: %s | %s | %s", got, books, tags, kinds)
	}
}

func (k *tKobo) uuid(title string) string {
	k.t.Helper()
	for id, m := range k.books {
		if m["Title"] == title {
			return id
		}
	}
	k.t.Fatal("not on the Kobo:", title)
	return ""
}

func TestBooksKoboSync(t *testing.T) {
	shop := &koboShop{init: 200}
	ts := httptest.NewServer(shop)
	defer ts.Close()
	store, images := books.KoboStore, books.KoboImages
	books.KoboStore, books.KoboImages = ts.URL, "https://images.example"
	defer func() { books.KoboStore, books.KoboImages = store, images }()

	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	realEPUB(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", map[string]string{
		"b.opf":        `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Os Maias</dc:title><dc:creator>Eça de Queirós</dc:creator></metadata><manifest><item id="t" href="t.xhtml" media-type="application/xhtml+xml"/><item id="c" href="in/c%202.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="t"/><itemref idref="c"/></spine></package>`,
		"in/c 2.xhtml": `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>x</title></head><body><p>Dois. Tres. Quatro. Cinco.</p></body></html>`,
	})
	realEPUB(t, filepath.Join(lib, "emma.epub"), "Emma", "Jane Austen", nil)
	realEPUB(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", nil)
	realEPUB(t, filepath.Join(lib, "drm.epub"), "Protected", "Shop", map[string]string{"META-INF/rights.xml": "<rights/>"})
	writeAt(t, filepath.Join(lib, "Someone - Notes.pdf"), []byte("%PDF-1.4 notes"))

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	for p, access := range map[string]string{"Livros": "read", "Livros/Kid": "none"} {
		admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": p, "access": access}, 200)
	}
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "five books", func() bool { return len(admin.books("")) == 5 })
	id := map[string]int64{}
	for _, b := range admin.books("") {
		id[b.Title] = b.ID
	}
	shelf := func(c *client, name string, shared bool, on ...string) string {
		var x struct{ ID int64 }
		ask := map[string]any{"name": name}
		if shared {
			ask["shared"] = true
		}
		json.Unmarshal(c.ok("POST", "/api/m/books/shelves", ask, 200), &x)
		for _, b := range on {
			c.ok("PUT", fmt.Sprintf("/api/m/books/shelves/%d/books/%d", x.ID, id[b]), nil, 200)
		}
		return itoa(x.ID)
	}
	family := shelf(admin, "Family", true, "The Hobbit", "Emma")
	private := shelf(admin, "Private", false, "Os Maias")
	mine := shelf(ana, "To read", false, "Os Maias", "Emma", "Notes")
	connect := func(c *client) *tKobo {
		var pw struct{ Password string }
		json.Unmarshal(c.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "Kobo sync"}, 200), &pw)
		return &tKobo{t: t, at: e.ts.URL + "/kobosync/" + pw.Password, books: map[string]map[string]any{}, tags: map[string][]string{}}
	}

	// Its addresses are Kobo's, but the covers come from here.
	k := connect(ana)
	res, b := k.do("GET", "/v1/initialization", "")
	if s := string(b); res.StatusCode != 200 || !strings.Contains(s, `"store_home":"kobo.example/home"`) || !strings.Contains(s, k.at+"/image/{ImageId}/") || strings.Contains(s, "https://kobo.example") {
		t.Fatal(res.StatusCode, s)
	}
	// A login that ended at Kobo is told once, so that it makes a new one.
	shop.set(func() { shop.init = 401 })
	for i, want := range []int{401, 200, 200} {
		if res, b := k.do("GET", "/v1/initialization", ""); res.StatusCode != want {
			t.Fatal(i, res.StatusCode, string(b))
		}
	}
	shop.set(func() { shop.init = 200 })
	if res, _ := (&tKobo{t: t, at: e.ts.URL + "/kobosync/aaaa-aaaa"}).do("GET", "/v1/library/sync", ""); res.StatusCode != 401 {
		t.Fatal(res.StatusCode)
	}

	// One that synced with another server before has a token Kobo fails on.
	k.token = "OTHER.eyJhIjoxfQ=="
	k.sync(false)
	k.sync(false)
	shop.set(func() {
		if n := len(shop.asked); shop.last.Get("X-Kobo-Synctoken") != "shop.2" || n < 3 {
			t.Fatal(shop.asked, shop.last)
		}
	})

	// Nothing is on it until shelves are chosen; what was bought at Kobo is.
	k.token = "shop.1"
	k.sync(false)
	k.has("", "", "")
	shop.set(func() {
		h := shop.last
		if h.Get("X-Kobo-Synctoken") != "shop.1" || h.Get("Authorization") != "Bearer theirs" || h.Get("Cookie") != "" || h.Get("X-Forwarded-For") != "" || shop.asked[len(shop.asked)-1] != "GET /v1/library/sync?Filter=ALL" {
			t.Fatal(shop.asked, h)
		}
	})
	ana.ok("PUT", "/api/m/books/kobo/shelves/"+private, nil, 404)
	ana.ok("PUT", "/api/m/books/kobo/shelves/"+mine, nil, 200)
	if b := string(ana.ok("GET", "/api/m/books/kobo/shelves", nil, 200)); strings.TrimSpace(b) != "["+mine+"]" {
		t.Fatal(b)
	}

	// An answer that got lost comes again.
	k.sync(true)
	k.sync(false)
	k.has("Emma, Os Maias", "To read: Emma, Os Maias", "NewEntitlement NewEntitlement NewTag")
	k.sync(false)
	k.has("Emma, Os Maias", "To read: Emma, Os Maias", "")
	shop.set(func() {
		if shop.last.Get("X-Kobo-Synctoken") != "shop.2" {
			t.Fatal(shop.last)
		}
	})

	// Everyone's shelf, with only the books she can open. Kobo away: no matter.
	shop.set(func() { shop.down = true })
	ana.ok("PUT", "/api/m/books/kobo/shelves/"+family, nil, 200)
	k.sync(false)
	k.has("Emma, Os Maias", "Family: Emma; To read: Emma, Os Maias", "NewTag")
	if res, _ := k.do("GET", "/v1/initialization", ""); res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	shop.set(func() { shop.down = false })

	// Corrected details and covers.
	maias := k.uuid("Os Maias")
	if k.books[maias]["CoverImageId"] != maias {
		t.Fatal(k.books[maias])
	}
	admin.ok("PATCH", fmt.Sprintf("/api/m/books/books/%d", id["Os Maias"]), map[string]any{"title": "Os Maias, II", "authors": []string{"Eça"}, "series": "Lisboa", "seriesIndex": 1.5, "year": 1888}, 200)
	s.DB.Exec(`INSERT INTO books_covers(book_id, jpeg, set_at) VALUES (?, ?, 77)`, id["Os Maias"], jpegOf(t, color.White))
	k.sync(false)
	k.has("Emma, Os Maias, II", "Family: Emma; To read: Emma, Os Maias, II", "ChangedEntitlement")
	m := k.books[maias]
	if j, _ := json.Marshal(m); !strings.Contains(string(j), `"Name":"Lisboa","Number":"1.5","NumberFloat":1.5`) || m["CoverImageId"] != maias+"-77" || m["PublicationDate"] != "1888-01-01T00:00:00Z" {
		t.Fatal(string(j))
	}
	if res, b := k.do("GET", "/v1/library/"+maias+"/metadata", ""); res.StatusCode != 200 || !strings.Contains(string(b), "Os Maias, II") {
		t.Fatal(res.StatusCode, string(b))
	}
	for _, p := range []string{"/355/530/false/image.jpg", "/355/530/100/true/image.jpg"} {
		if res, b := k.do("GET", "/image/"+maias+"-77"+p, ""); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || string(b) != jpegOf(t, color.White) {
			t.Fatal(res.StatusCode, len(b))
		}
	}
	if res, _ := k.do("GET", "/image/bought/355/530/false/image.jpg", ""); res.StatusCode != 307 || res.Header.Get("Location") != "https://images.example/bought/355/530/false/image.jpg" {
		t.Fatal(res.StatusCode, res.Header)
	}

	// The file is Kobo's kind of EPUB.
	link := m["DownloadUrls"].([]any)[0].(map[string]any)["Url"].(string)
	res, b = k.do("GET", strings.TrimPrefix(link, k.at), "")
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || res.StatusCode != 200 {
		t.Fatal(res.StatusCode, err)
	}
	text, _ := z.Open("t.xhtml")
	if b, _ := io.ReadAll(text); !bytes.Contains(b, []byte("koboSpan")) {
		t.Fatal("not converted")
	}
	// Another Kobo doesn't know these names, nor does it open her books.
	other := connect(admin)
	if res, _ := other.do("GET", strings.TrimPrefix(link, k.at), ""); res.StatusCode != 404 {
		t.Fatal(res.StatusCode)
	}

	// One that can't be converted goes as it is.
	ana.ok("PUT", fmt.Sprintf("/api/m/books/shelves/%s/books/%d", mine, id["Protected"]), nil, 200)
	k.sync(false)
	k.has("Emma, Os Maias, II, Protected", "Family: Emma; To read: Emma, Os Maias, II, Protected", "NewEntitlement ChangedTag")
	link = k.books[k.uuid("Protected")]["DownloadUrls"].([]any)[0].(map[string]any)["Url"].(string)
	res, _ = k.do("GET", strings.TrimPrefix(link, k.at), "")
	to, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != 302 || !strings.HasPrefix(to.String(), k.at+"/get/") {
		t.Fatal(res.StatusCode, to)
	}
	if res, b := k.do("GET", strings.TrimPrefix(to.String(), k.at), ""); res.StatusCode != 200 || len(b) == 0 {
		t.Fatal(res.StatusCode)
	}

	// Where she is, and collections: answered here for books from here.
	place := func() string {
		var b struct {
			Files []struct {
				Place *struct {
					At             int64
					Frac, Progress float64
					Finished       bool
				}
			}
		}
		json.Unmarshal(ana.ok("GET", fmt.Sprintf("/api/m/books/books/%d", id["Os Maias"]), nil, 200), &b)
		if b.Files[0].Place == nil {
			return "none"
		}
		return fmt.Sprint(*b.Files[0].Place)
	}
	tell := func(status, when, bookmark string) {
		t.Helper()
		res, b := k.do("PUT", "/v1/library/"+maias+"/state", `{"ReadingStates":[{"EntitlementId":"`+maias+`","LastModified":"`+when+`","StatusInfo":{"LastModified":"`+when+`","Status":"`+status+`"},"Statistics":null,"CurrentBookmark":`+bookmark+`}]}`)
		if res.StatusCode != 200 || !strings.Contains(string(b), `"RequestResult":"Success"`) {
			t.Fatal(res.StatusCode, string(b))
		}
	}
	at := func(percent, in int) string {
		return fmt.Sprintf(`{"ProgressPercent":%d,"ContentSourceProgressPercent":%d,"Location":{"Source":"in/c 2.xhtml","Type":"KoboSpan","Value":"kobo.9.9"}}`, percent, in)
	}
	n := len(shop.asked)
	for i, c := range []struct{ status, when, bookmark, want string }{
		{"ReadyToRead", "2026-01-01T10:00:00Z", `{"ProgressPercent":0}`, "none"},
		{"Reading", "2026-01-02T10:00:00Z", at(60, 25), "{1 0.25 0.6 false}"},
		{"Reading", "2026-01-01T10:00:00Z", at(10, 5), "{1 0.25 0.6 false}"}, // older
		{"Reading", "2026-01-03T10:00:00.0000000Z", at(70, 50), "{1 0.5 0.7 false}"},
		{"Reading", "2026-01-04T10:00:00Z", `{"ProgressPercent":100}`, "{1 1 1 false}"},
		{"Finished", "2026-01-05T10:00:00Z", `null`, "{0 0 1 true}"},
		{"Reading", "2026-01-06T10:00:00Z", at(55, 10), "{1 0.1 0.55 false}"},  // again
		{"Reading", "2999-01-06T10:00:00Z", at(56, 12), "{1 0.12 0.56 false}"}, // its clock is wrong
	} {
		if tell(c.status, c.when, c.bookmark); place() != c.want {
			t.Fatal(i, place(), c.want)
		}
	}
	if b := string(ana.ok("GET", "/api/m/books/home", nil, 200)); !strings.Contains(strings.Split(b, `"reading"`)[1], "Os Maias, II") {
		t.Fatal(b)
	}
	// Read on in Browsy since: that stays.
	ana.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/maias.epub", "at": 1, "frac": 0.9, "progress": 0.95}, 204)
	if tell("Reading", "2026-01-07T10:00:00Z", at(56, 12)); place() != "{1 0.9 0.95 false}" {
		t.Fatal(place())
	}
	// So the Kobo is sent there. An answer that got lost comes again.
	state := func(k *tKobo, want string) {
		t.Helper()
		if k.sent[maias] != want {
			t.Fatalf("sent to %q, want %q", k.sent[maias], want)
		}
	}
	read := func(frac, progress float64) {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		ana.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/maias.epub", "at": 1, "frac": frac, "progress": progress}, 204)
	}
	mark := func(n int) string {
		return fmt.Sprintf(`{"ProgressPercent":50,"ContentSourceProgressPercent":3,"Location":{"Source":"in/c 2.xhtml","Type":"KoboSpan","Value":"kobo.1.%d"}}`, n)
	}
	soonAt := func() string { return time.Now().Add(time.Hour).UTC().Format("2006-01-02T15:04:05Z") } // taken as now
	k.sync(true)
	k.sync(false)
	k.has("Emma, Os Maias, II, Protected", "Family: Emma; To read: Emma, Os Maias, II, Protected", "ChangedReadingState")
	state(k, "Reading 95 in/c 2.xhtml KoboSpan kobo.1.4")
	if res, b := k.do("GET", "/v1/library/"+maias+"/state", ""); res.StatusCode != 200 || !strings.Contains(string(b), `"Value":"kobo.1.4"`) {
		t.Fatal(res.StatusCode, string(b))
	}
	k.sync(false)
	state(k, "")
	// It didn't go there, and says its old place as new: that isn't kept, and it is sent again.
	tell("Reading", soonAt(), at(56, 12))
	if place() != "{1 0.9 0.95 false}" {
		t.Fatal(place())
	}
	k.sync(false)
	state(k, "Reading 95 in/c 2.xhtml KoboSpan kobo.1.4")
	// It did: also said with its own numbers.
	tell("Reading", soonAt(), mark(4))
	if place() != "{1 0.9 0.95 false}" {
		t.Fatal(place())
	}
	k.sync(false)
	state(k, "")
	// It goes back a page: that is a place, exact, and not sent back to it.
	tell("Reading", soonAt(), mark(2))
	if place() != "{1 0.23076923076923078 0.5 false}" { // 6 of 26 characters
		t.Fatal(place())
	}
	k.sync(false)
	state(k, "")
	// Only opened in Browsy: it stands there already.
	read(0.223, 0.5)
	k.sync(false)
	state(k, "")
	// Read on, and back to where the Kobo was before it was sent on.
	read(0.6, 0.8)
	k.sync(false)
	state(k, "Reading 80 in/c 2.xhtml KoboSpan kobo.1.3")
	read(0.223, 0.5)
	k.sync(false)
	state(k, "Reading 50 in/c 2.xhtml KoboSpan kobo.1.2")
	// Another Kobo of hers gets the place with the book.
	second := connect(ana)
	second.sync(false)
	if got := second.sent[second.uuid("Os Maias, II")]; got != "Reading 50 in/c 2.xhtml KoboSpan kobo.1.2" {
		t.Fatal(got)
	}
	if slices.Contains(second.kinds, "ChangedReadingState") {
		t.Fatal(second.kinds)
	}
	second.sync(false)
	if len(second.sent) != 0 {
		t.Fatal(second.sent)
	}
	// Read in Browsy to the end, or marked so.
	ana.ok("PUT", fmt.Sprintf("/api/m/books/books/%d/finished", id["Os Maias"]), nil, 200)
	k.sync(false)
	state(k, "Finished 100")
	tell("Finished", soonAt(), `null`)
	k.sync(false)
	state(k, "")
	// One whose pages can't be marked isn't sent, and stops nothing.
	ana.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/drm.epub", "at": 0, "frac": 0.5, "progress": 0.5}, 204)
	k.sync(false)
	if len(k.sent) != 0 {
		t.Fatal(k.sent)
	}
	s.DB.Exec(`DELETE FROM app_passwords WHERE id = (SELECT max(id) FROM app_passwords)`)
	s.DB.Exec(`DELETE FROM books_kobos WHERE id = (SELECT max(id) FROM books_kobos)`)
	// A shelf isn't a book, whatever its number.
	for tag := range k.tags {
		if res, _ := k.do("GET", "/v1/library/"+tag+"/metadata", ""); res.StatusCode != 404 {
			t.Fatal(res.StatusCode)
		}
	}
	if res, b := k.do("PUT", "/v1/library/"+maias+"/state", `{"ReadingStates":[{}]}`); res.StatusCode != 200 || !strings.Contains(string(b), `"RequestResult":"Success"`) {
		t.Fatal(res.StatusCode, string(b))
	}
	if res, _ := k.do("POST", "/v1/library/tags", `{"Name":"x","Items":[{"RevisionId":"`+maias+`"}]}`); res.StatusCode != 201 {
		t.Fatal(res.StatusCode)
	}
	for _, a := range shop.asked[n:] {
		if a != "GET /v1/library/sync?Filter=ALL" {
			t.Fatal("Kobo was told of a book from here", a)
		}
	}
	// The rest is Kobo's.
	if res, b := k.do("POST", "/v1/library/tags", `{"Name":"x","Items":[{"RevisionId":"bought"}]}`); res.StatusCode != 201 || string(b) != `"theirs"` || !strings.Contains(shop.body, "bought") {
		t.Fatal(res.StatusCode, string(b))
	}
	if res, _ := k.do("PUT", "/v1/library/bought/state", `{}`); res.StatusCode != 201 {
		t.Fatal(res.StatusCode)
	}
	if res, _ := k.do("GET", "/v1/products/a%2Fb?c=1", ""); res.StatusCode != 307 || res.Header.Get("Location") != ts.URL+"/v1/products/a%2Fb?c=1" {
		t.Fatal(res.StatusCode, res.Header)
	}

	// Deleted on the Kobo: it stays away, and on its shelf in Browsy.
	if res, _ := k.do("DELETE", "/v1/library/"+maias, ""); res.StatusCode != 204 {
		t.Fatal(res.StatusCode)
	}
	delete(k.books, maias)
	k.sync(false)
	k.has("Emma, Protected", "Family: Emma; To read: Emma, Protected", "ChangedTag")

	// Her Kobos, and nobody else's.
	devices := func(c *client) (out []struct {
		ID, Synced      int64
		Model, Firmware string
		Books           int
	}) {
		json.Unmarshal(c.ok("GET", "/api/m/books/kobo/devices", nil, 200), &out)
		return out
	}
	d := devices(ana)
	if len(d) != 1 || d[0].Synced < time.Now().Unix()-60 || d[0].Model != "Libra 2" || d[0].Firmware != "4.38.21908" || d[0].Books != 2 {
		t.Fatal(d)
	}
	admin.ok("DELETE", "/api/m/books/kobo/devices/"+itoa(d[0].ID), nil, 200)
	if o := devices(admin); len(o) != 1 || o[0].Synced != 0 || len(devices(ana)) != 1 {
		t.Fatal(o)
	}
	ana.ok("DELETE", "/api/m/books/kobo/devices/"+itoa(d[0].ID), nil, 200)
	if len(devices(ana)) != 0 {
		t.Fatal("still listed")
	}
	k.sync(false)
	k.has("Emma, Protected", "Family: Emma; To read: Emma, Protected", "")
	if len(devices(ana)) != 1 {
		t.Fatal("it syncs, and isn't listed")
	}

	// Off a shelf it stays if another has it; off all, or deleted, it goes.
	ana.ok("DELETE", fmt.Sprintf("/api/m/books/shelves/%s/books/%d", mine, id["Emma"]), nil, 200)
	k.sync(false)
	k.has("Emma, Protected", "Family: Emma; To read: Protected", "ChangedTag")
	ana.ok("DELETE", "/api/m/books/kobo/shelves/"+family, nil, 200)
	k.sync(true)
	k.sync(false)
	k.has("Protected", "To read: Protected", "Removed DeletedTag")
	s.DB.Exec(`DELETE FROM books_books WHERE id = ?`, id["Protected"])
	k.sync(false)
	k.has("", "To read: ", "Removed ChangedTag")
	ana.ok("DELETE", "/api/m/books/shelves/"+mine, nil, 200)
	k.sync(false)
	k.has("", "", "DeletedTag")
	k.sync(false)
	k.has("", "", "")

	// Many, a page at a time, with an answer lost in the middle.
	many := shelf(admin, "Many", false)
	for i := range 250 {
		s.DB.Exec(`INSERT INTO books_books(id, match, title, sort_title) VALUES (?, '', ?, ?)`, 5000+i, fmt.Sprintf("B%03d", i), fmt.Sprintf("b%03d", i))
		if _, err := s.DB.Exec(`INSERT INTO books_files(book_id, disk, path, format, size, mtime, print, meta) VALUES (?, 'media', ?, 'epub', 1, 1, ?, '{}')`, 5000+i, fmt.Sprintf("Livros/x%d.epub", i), itoa(int64(i))); err != nil {
			t.Fatal(err)
		}
		s.DB.Exec(`INSERT INTO books_shelf_books(shelf_id, book_id) VALUES (?, ?)`, many, 5000+i)
	}
	admin.ok("PUT", "/api/m/books/kobo/shelves/"+many, nil, 200)
	other.sync(true)
	other.sync(false)
	if len(other.books) != 250 || len(other.tags) != 1 || other.pages != 3 {
		t.Fatal(len(other.books), other.tags, other.pages)
	}
	other.sync(false)
	if len(other.kinds) != 0 {
		t.Fatal(other.kinds)
	}

	// Revoked in Account.
	s.DB.Exec(`DELETE FROM app_passwords WHERE user_id = ?`, made.ID)
	if res, _ := k.do("GET", "/v1/library/sync", ""); res.StatusCode != 401 {
		t.Fatal(res.StatusCode)
	}
}
