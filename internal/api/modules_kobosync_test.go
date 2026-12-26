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

// sync does it all; lost throws the first answer away.
func (k *tKobo) sync(lost bool) {
	k.t.Helper()
	k.kinds, k.pages = nil, 0
	for {
		res, b := k.do("GET", "/v1/library/sync?Filter=ALL", "", "X-Kobo-Synctoken", k.token, "Authorization", "Bearer theirs", "X-Forwarded-For", "192.0.2.1", "Cookie", "a=b")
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
	realEPUB(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", nil)
	realEPUB(t, filepath.Join(lib, "emma.epub"), "Emma", "Jane Austen", nil)
	realEPUB(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", nil)
	realEPUB(t, filepath.Join(lib, "drm.epub"), "Protected", "Shop", map[string]string{"META-INF/rights.xml": "<rights/>"})
	writeAt(t, filepath.Join(lib, "Someone - Notes.pdf"), []byte("%PDF-1.4 notes"))

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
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
	n := len(shop.asked)
	if res, b := k.do("PUT", "/v1/library/"+maias+"/state", `{"ReadingStates":[{}]}`); res.StatusCode != 200 || !strings.Contains(string(b), `"RequestResult":"Success"`) {
		t.Fatal(res.StatusCode, string(b))
	}
	if res, _ := k.do("POST", "/v1/library/tags", `{"Name":"x","Items":[{"RevisionId":"`+maias+`"}]}`); res.StatusCode != 201 {
		t.Fatal(res.StatusCode)
	}
	if len(shop.asked) != n {
		t.Fatal("Kobo was told of a book from here", shop.asked[n:])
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
