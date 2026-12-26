package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/recipeimport"
)

func TestImportRecipe(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	os.MkdirAll(filepath.Join(e.disks, "media", "Receitas"), 0o755)

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bolo":
			w.Write([]byte(`<script type="application/ld+json">{"@type":"Recipe","name":"Bolo: de/laranja","image":"/b.jpg",
				"recipeIngredient":["3 ovos","200 g açúcar"],"recipeInstructions":"Bata os ovos com o açúcar."}</script>`))
		case "/b.jpg":
			w.Write([]byte("\xff\xd8\xff\xe0 jpeg"))
		default:
			w.Write([]byte("<p>no recipe</p>"))
		}
	}))
	defer site.Close()

	// By default nothing on the home network can be fetched.
	code, _ := admin.do("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": site.URL + "/bolo"})
	if code != 400 {
		t.Fatalf("loopback import: %d", code)
	}
	admin.ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": "file:///etc/passwd"}, 400)

	old := importFetcher
	importFetcher = recipeimport.New()
	importFetcher.AllowPrivate = true
	defer func() { importFetcher = old }()

	var got struct{ Name, Photo string }
	json.Unmarshal(admin.ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": site.URL + "/bolo", "photo": true}, 200), &got)
	if got.Name != "Bolo de laranja.cook" || got.Photo != "Bolo de laranja.jpg" {
		t.Fatalf("got %+v", got)
	}
	b, _ := os.ReadFile(filepath.Join(e.disks, "media", "Receitas", got.Name))
	if !strings.Contains(string(b), "Bata os @ovos{3} com o @açúcar{200%g}.") {
		t.Errorf("cook:\n%s", b)
	}
	// Again: a second name, and the photo is not overwritten.
	json.Unmarshal(admin.ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": site.URL + "/bolo", "photo": true}, 200), &got)
	if got.Name != "Bolo de laranja (1).cook" || got.Photo != "Bolo de laranja (1).jpg" {
		t.Fatalf("again %+v", got)
	}
	admin.ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": site.URL + "/other"}, 422)
	e.client().ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "Receitas", "url": site.URL + "/bolo"}, 401)
}
