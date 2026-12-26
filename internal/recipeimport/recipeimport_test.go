package recipeimport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

const page = `<!doctype html><html><head>
<script type="application/ld+json">{"@context":"https://schema.org","@graph":[
 {"@type":"WebSite","name":"Site"},
 {"@type":["Recipe","NewsArticle"],"name":"Pão &amp; Manteiga",
  "description":"<p>A simple <b>loaf</b>.</p>",
  "image":[{"@type":"ImageObject","url":"/img/loaf.jpg"}],
  "author":{"@type":"Person","name":"Ana"},
  "recipeYield":["1","1 loaf"],
  "prepTime":"PT20M","cookTime":"PT1H5M","totalTime":"P0DT1H25M",
  "keywords":"bread, easy","recipeCategory":"Bread",
  "recipeIngredient":["500 g strong white flour","350 ml water","1½ tsp salt","2 eggs","Butter, to serve"],
  "recipeInstructions":[
   {"@type":"HowToSection","name":"Dough","itemListElement":[
     {"@type":"HowToStep","text":"Mix the flour, salt and water."},
     {"@type":"HowToStep","text":"Knead for 10 min. Beat in the egg."}]},
   {"@type":"HowToStep","text":"Bake at 220 °C #1 rack @ the top -- careful."}]}
]}</script></head><body></body></html>`

func TestFromHTML(t *testing.T) {
	r := FromHTML(page)
	if r == nil {
		t.Fatal("no recipe")
	}
	if r.Name != "Pão & Manteiga" || r.Description != "A simple loaf ." || r.Author != "Ana" || r.Yield != "1 loaf" {
		t.Errorf("got %+v", r)
	}
	if r.Prep != "20 min" || r.Cook != "1 h 5 min" || r.Total != "1 h 25 min" {
		t.Errorf("times %q %q %q", r.Prep, r.Cook, r.Total)
	}
	if strings.Join(r.Tags, "|") != "Bread|bread|easy" && strings.Join(r.Tags, "|") != "Bread|easy" {
		t.Errorf("tags %v", r.Tags)
	}
	if len(r.Instructions) != 2 || r.Instructions[0].Name != "Dough" || len(r.Instructions[0].Steps) != 2 || len(r.Instructions[1].Steps) != 1 {
		t.Errorf("instructions %+v", r.Instructions)
	}
	if r.Image != "/img/loaf.jpg" {
		t.Errorf("image %q", r.Image)
	}
}

func TestParseIngredient(t *testing.T) {
	for in, want := range map[string]Ingredient{
		"500 g strong white flour":           {"500", "g", "strong white flour", ""},
		"2 ½ cups plain flour, sifted":       {"2.5", "cups", "plain flour", "sifted"},
		"1½ tsp salt":                        {"1.5", "tsp", "salt", ""},
		"2-3 cloves garlic (finely chopped)": {"2-3", "cloves", "garlic", "finely chopped"},
		"3 eggs":                             {"3", "", "eggs", ""},
		"Salt, to taste":                     {"", "", "Salt", "to taste"},
		"1/2 cup of milk":                    {"1/2", "cup", "milk", ""},
		"2 colheres de sopa de azeite":       {"2", "colheres de sopa", "azeite", ""},
		"lemon":                              {"", "", "lemon", ""},
		"1 large onion":                      {"1", "", "large onion", ""},
	} {
		if got := ParseIngredient(in); got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

func TestCooklang(t *testing.T) {
	r := FromHTML(page)
	r.URL = "https://example.com/loaf?x=1"
	out := Cooklang(r, "Pão & Manteiga.jpg")
	for _, want := range []string{
		"title: \"Pão & Manteiga\"\n",
		"servings: 1 loaf\n",
		"prep time: 20 min\n",
		"time: 1 h 25 min\n",
		"source: \"https://example.com/loaf?x=1\"\n",
		"image: \"Pão & Manteiga.jpg\"\n",
		"tags:\n  - Bread\n",
		"You will need @Butter{}(to serve).",
		"== Dough ==",
		"Mix the @strong white flour{500%g}, @salt{1.5%tsp} and @water{350%ml}.",
		"Beat in the @eggs{2}.",
		"Bake at 220 °C no. 1 rack at the top — careful.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.20.0.1": false, "169.254.169.254": false,
		"100.100.1.1": false, "::1": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
	} {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func TestFetchBlocksPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(page)) }))
	defer srv.Close()
	f := New()
	if _, err := f.Fetch(context.Background(), srv.URL); !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback fetched: %v", err)
	}
	for _, u := range []string{"file:///etc/passwd", "ftp://x/y", "http://user:pw@example.com/", "/relative", "gopher://a"} {
		if _, err := f.Fetch(context.Background(), u); !errors.Is(err, ErrURL) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestFetch(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/go":
			http.Redirect(w, r, "/recipe", http.StatusFound)
		case "/recipe":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(page))
		case "/img/loaf.jpg":
			w.Write([]byte("\xff\xd8\xff\xe0 jpeg"))
		case "/none":
			w.Write([]byte("<html>nothing</html>"))
		case "/big":
			w.Write(make([]byte, MaxPage+10))
		case "/away":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}
	}))
	defer srv.Close()
	f := New()
	f.AllowPrivate = true
	ctx := context.Background()
	r, err := f.Fetch(ctx, srv.URL+"/go")
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != srv.URL+"/recipe" || r.Image != srv.URL+"/img/loaf.jpg" {
		t.Errorf("url %q image %q", r.URL, r.Image)
	}
	if img := f.FetchImage(ctx, r.Image); img == nil || img.Ext != ".jpg" {
		t.Errorf("image %+v", img)
	}
	if img := f.FetchImage(ctx, srv.URL+"/none"); img != nil {
		t.Error("html taken as an image")
	}
	if _, err := f.Fetch(ctx, srv.URL+"/none"); !errors.Is(err, ErrNoRecipe) {
		t.Errorf("none: %v", err)
	}
	if _, err := f.Fetch(ctx, srv.URL+"/big"); err == nil {
		t.Error("big page read")
	}
	if _, err := f.Fetch(ctx, srv.URL+"/away"); err == nil {
		t.Error("redirect to file: followed")
	}
}

func TestHostile(t *testing.T) {
	for _, s := range []string{
		`<script type="application/ld+json">{"@type":"Recipe","recipeInstructions":[[[[[[[[["x"]]]]]]]]]}</script>`,
		`<script type="application/ld+json">{"@type":"Recipe","name":"a","recipeIngredient":"@{}#~--","recipeInstructions":"1. @@@ {{{ }}}\n2. step"}</script>`,
		`<script type="application/ld+json">not json</script>`,
		`<script type="application/ld+json">{"@graph":{"@graph":{"@graph":{"@graph":{"@graph":{"@graph":{"@graph":{"@type":"Recipe","name":"deep"}}}}}}}}</script>`,
	} {
		if r := FromHTML(s); r != nil {
			_ = Cooklang(r, "")
		}
	}
	r := FromHTML(`<script type="application/ld+json">{"@type":"Recipe","name":"a","recipeIngredient":["2 eggs"],"recipeInstructions":"1. Add @ {eggs}\n2. step"}</script>`)
	out := Cooklang(r, "")
	if strings.Count(out, "@") != 1 || strings.Contains(out, "{eggs}") {
		t.Errorf("markup leaked:\n%s", out)
	}
}
