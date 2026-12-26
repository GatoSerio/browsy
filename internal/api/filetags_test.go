package api

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTagsAndLabels(t *testing.T) {
	e := newEnv(t)
	srv := srvOf(e)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	writeFile(t, filepath.Join(media, "family", "a.jpg"), []byte("jpg"))
	writeFile(t, filepath.Join(media, "family", "b.txt"), []byte("txt"))
	writeFile(t, filepath.Join(media, "closed", "c.txt"), []byte("no"))
	for _, n := range []string{"ana", "rui"} {
		admin.ok("POST", "/api/admin/users", map[string]any{"username": n, "password": "another-long-pw"}, 200)
	}
	grantTo(admin, userID(t, e, "ana"), "media", "", "write")
	grantTo(admin, userID(t, e, "ana"), "media", "closed", "none")
	grantTo(admin, userID(t, e, "rui"), "media", "family", "write")
	ana, rui := loginAs(e, "ana"), loginAs(e, "rui")

	var it itemTags
	json.Unmarshal(ana.ok("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "family/a.jpg", "tags": []string{"Holidays", "  sunny   beach ", "holidays", "#Sun", ""}, "label": "red"}, 200), &it)
	if !reflect.DeepEqual(it.Tags, []string{"Holidays", "sunny beach", "Sun"}) || it.Label != "red" {
		t.Fatalf("set = %+v", it)
	}
	ana.ok("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "family/a.jpg", "label": "pink"}, 400)
	// Only what they can open.
	if code, _ := ana.do("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "closed/c.txt", "tags": []string{"x"}}); code != 404 && code != 403 {
		t.Fatalf("tag a closed file = %d", code)
	}
	if code, _ := ana.do("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "family/../closed/c.txt", "tags": []string{"x"}}); code == 200 {
		t.Fatal("tagged through ..")
	}
	if code, _ := ana.do("GET", "/api/tags/folder?"+q("media", "closed"), nil); code == 200 {
		t.Fatal("listed tags in a closed folder")
	}
	ana.ok("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "family/missing.txt", "tags": []string{"x"}}, 404)

	folder := func(c *client, p string) map[string]itemTags {
		m := map[string]itemTags{}
		json.Unmarshal(c.ok("GET", "/api/tags/folder?"+q("media", p), nil, 200), &m)
		return m
	}
	if m := folder(ana, "family"); len(m) != 1 || m["a.jpg"].Label != "red" || len(m["a.jpg"].Tags) != 3 {
		t.Fatalf("folder = %+v", m)
	}
	// Each person has their own.
	if m := folder(rui, "family"); len(m) != 0 {
		t.Fatalf("rui sees ana's tags: %+v", m)
	}
	rui.ok("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "family/a.jpg", "tags": []string{"rui-only"}}, 200)
	if m := folder(ana, "family"); len(m["a.jpg"].Tags) != 3 {
		t.Fatalf("rui changed ana's tags: %+v", m)
	}

	// Several at once.
	var res struct{ Changed int }
	json.Unmarshal(ana.ok("POST", "/api/tags/batch", map[string]any{"disk": "media", "dir": "family", "names": []string{"a.jpg", "b.txt"}, "add": []string{"Work"}, "remove": []string{"sun"}, "label": "blue"}, 200), &res)
	m := folder(ana, "family")
	if res.Changed != 2 || !reflect.DeepEqual(m["a.jpg"].Tags, []string{"Holidays", "sunny beach", "Work"}) || !reflect.DeepEqual(m["b.txt"].Tags, []string{"Work"}) || m["b.txt"].Label != "blue" {
		t.Fatalf("batch = %d %+v", res.Changed, m)
	}
	ana.ok("POST", "/api/tags/batch", map[string]any{"disk": "media", "dir": "family", "names": []string{"../closed"}, "add": []string{"x"}}, 400)

	// Tags follow a rename, and a move, and stay through the trash.
	ana.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "", "from": "family", "to": "fam"}, 200)
	json.Unmarshal(ana.ok("GET", "/api/tags/item?"+q("media", "fam/a.jpg"), nil, 200), &it)
	if it.Label != "blue" || len(it.Tags) != 3 {
		t.Fatalf("after rename = %+v", it)
	}
	ana.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "fam", "from": "b.txt", "to": "notes.txt"}, 200)
	if m := folder(ana, "fam"); m["notes.txt"].Label != "blue" {
		t.Fatalf("after file rename = %+v", m)
	}
	var trashed []struct{ ID string }
	ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "fam", "names": []string{"notes.txt"}}, 200)
	json.Unmarshal(ana.ok("GET", "/api/trash", nil, 200), &trashed)
	ana.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{trashed[0].ID}}, 200)
	if m := folder(ana, "fam"); m["notes.txt"].Label != "blue" {
		t.Fatalf("after restore = %+v", m)
	}

	// Search: tag:, a tag's first letters, a label; only one's own.
	if err := srv.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	type hit struct {
		Path  string
		Tags  []string
		Label string
	}
	search := func(c *client, qs string) []hit {
		var r struct{ Hits []hit }
		json.Unmarshal(c.ok("GET", "/api/search?"+qs, nil, 200), &r)
		return r.Hits
	}
	if h := search(ana, "q=tag:work"); len(h) != 2 {
		t.Fatalf("tag:work = %+v", h)
	}
	// A tag with a space, in quotes (straight, or curly as phones type them).
	for _, typed := range []string{`tag:"sunny beach"`, `#'Sunny Beach' jpg`, "tag:“sunny beach”"} {
		if h := search(ana, "q="+url.QueryEscape(typed)); len(h) != 1 || h[0].Path != "fam/a.jpg" {
			t.Fatalf("%s = %+v", typed, h)
		}
	}
	if h := search(ana, "q=tag:Holidays+jpg"); len(h) != 1 || h[0].Path != "fam/a.jpg" || h[0].Label != "blue" || len(h[0].Tags) != 3 {
		t.Fatalf("tag: and a word = %+v", h)
	}
	if h := search(ana, "q=holi"); len(h) != 1 || h[0].Path != "fam/a.jpg" {
		t.Fatalf("tag prefix = %+v", h)
	}
	if h := search(ana, "q=sunny+jpg"); len(h) != 1 {
		t.Fatalf("tag word and name word = %+v", h)
	}
	if h := search(ana, "q=notes"); len(h) != 1 || h[0].Path != "fam/notes.txt" {
		t.Fatalf("plain name search = %+v", h)
	}
	if h := search(ana, "label=blue&sort=name"); len(h) != 2 {
		t.Fatalf("label = %+v", h)
	}
	if h := search(ana, "tag=sunny+beach"); len(h) != 1 {
		t.Fatalf("tag param = %+v", h)
	}
	if h := search(rui, "q=tag:work"); len(h) != 0 {
		t.Fatalf("rui finds ana's tags: %+v", h)
	}
	if h := search(rui, "q=holi"); len(h) != 0 {
		t.Fatalf("rui finds by ana's tags: %+v", h)
	}
	if h := search(rui, "q=tag:rui-only"); len(h) != 1 {
		t.Fatalf("rui's own tag = %+v", h)
	}

	// The tag list, most used first.
	var tags []struct {
		Tag   string
		Count int
	}
	json.Unmarshal(ana.ok("GET", "/api/tags", nil, 200), &tags)
	if len(tags) != 3 || tags[0].Tag != "Work" || tags[0].Count != 2 {
		t.Fatalf("tags = %+v", tags)
	}

	// Losing access: the tags can't be read or changed there.
	grantTo(admin, userID(t, e, "rui"), "media", "fam", "none")
	if code, _ := rui.do("GET", "/api/tags/item?"+q("media", "fam/a.jpg"), nil); code == 200 {
		t.Fatal("tags read without access")
	}
	if h := search(rui, "q=tag:rui-only"); len(h) != 0 {
		t.Fatalf("found without access: %+v", h)
	}
	os.RemoveAll(filepath.Join(media, "fam"))
}

func TestSearchTagTerms(t *testing.T) {
	rest, tags, label := searchTagTerms("beach tag:Holidays #sun label:red label:pink 2025")
	if rest != "beach label:pink 2025" || !reflect.DeepEqual(tags, []string{"Holidays", "sun"}) || label != "red" {
		t.Fatalf("%q %q %q", rest, tags, label)
	}
	// Tags with spaces, in quotes of any kind; other quotes are left alone.
	for _, c := range []struct {
		q, rest string
		tags    []string
	}{
		{`tag:"summer trip" beach`, "beach", []string{"summer trip"}},
		{`beach TAG:'Summer  Trip'`, "beach", []string{"Summer Trip"}},
		{`#"summer trip" tag:work`, "", []string{"summer trip", "work"}},
		{"tag:“summer trip” it's", "it's", []string{"summer trip"}},
		{"#‘summer trip’", "", []string{"summer trip"}},
		{`tag:"summer tr`, "", []string{"summer tr"}}, // still typing
		{`tag:"" photo`, "photo", nil},
		{`say "hello world"`, `say "hello world"`, nil},
		{`hashtag:"x y"`, `hashtag:"x y"`, nil},
	} {
		rest, tags, _ := searchTagTerms(c.q)
		if rest != c.rest || !reflect.DeepEqual(tags, c.tags) {
			t.Errorf("%s: rest %q tags %q", c.q, rest, tags)
		}
	}
	if got := cleanTag("  ##a   b\x00c  "); got != "a b c" && got != "a bc" {
		t.Fatalf("cleanTag = %q", got)
	}
	if got := cleanTag(strings.Repeat("x", 60)); len(got) != 40 {
		t.Fatalf("long tag = %d", len(got))
	}
}
