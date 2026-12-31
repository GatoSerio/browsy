package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type tFiles struct {
	Files []struct {
		File, Kind, Colour, Begins string
		Bytes                      *int64
		Files                      int
		Tags                       []string
		Picture                    any
	}
	Total int
	More  bool
}

func (l tFiles) names() string {
	out := []string{}
	for _, f := range l.Files {
		out = append(out, f.File)
	}
	return strings.Join(out, "|")
}

// sees gives what a tool answers, with its pictures.
func (a tAgent) sees(tool string, args, into any) (pictures []image.Point) {
	a.t.Helper()
	res, err := a.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res.IsError {
		a.t.Fatal(tool, err, res)
	}
	json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), into)
	for _, c := range res.Content[1:] {
		p := c.(*mcp.ImageContent)
		of, err := jpeg.DecodeConfig(bytes.NewReader(p.Data))
		if err != nil || p.MIMEType != "image/jpeg" {
			a.t.Fatal(p.MIMEType, err)
		}
		pictures = append(pictures, image.Pt(of.Width, of.Height))
	}
	return pictures
}

func (a tAgent) tools() (out []string) {
	a.t.Helper()
	l, err := a.ListTools(context.Background(), nil)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, x := range l.Tools {
		out = append(out, x.Name)
	}
	return out
}

type tOut struct {
	Suggested, Changed int
	LeftOut            []struct{ ID, Why string }
}

func (o tOut) why() string {
	out := []string{}
	for _, x := range o.LeftOut {
		out = append(out, x.ID+": "+x.Why)
	}
	return strings.Join(out, "|")
}

func filesEnv(t *testing.T) (e *env, admin, ana *client) {
	e = newEnv(t)
	media := filepath.Join(e.disks, "media")
	for p, b := range map[string]string{
		"Scans/scan1.pdf": "one", "Scans/scan2.pdf": "two", "Scans/notes.txt": "Electricity bill, March 2024", "Scans/.env": "PASSWORD=x",
		"Trips/Rome/a.txt": "a", "Private/secret.txt": "hidden", "Bills/old.pdf": "older",
	} {
		writeFile(t, filepath.Join(media, p), []byte(b))
	}
	admin = e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	grantTo(admin, userID(t, e, "ana"), "media", "Scans", "write")
	grantTo(admin, userID(t, e, "ana"), "media", "Trips", "read")
	if err := srvOf(e).Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	admin.letAgentsIn()
	return e, admin, loginAs(e, "ana")
}

func TestAgentsFiles(t *testing.T) {
	e, admin, ana := filesEnv(t)
	media := filepath.Join(e.disks, "media")
	there := func(p string, want bool) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(media, p)); (err == nil) != want {
			t.Fatalf("%s there: %v", p, err)
		}
	}
	a, id, _ := admin.agent("Claude", "files")
	b, _, _ := ana.agent("Muse", "files")
	if n := a.tools(); slices.Contains(n, "files_look") || !slices.Contains(n, "files_find") {
		t.Fatal(n)
	}

	var all struct {
		Disks []struct {
			Disk        string
			OnlyFolders []string
			Kinds       []struct{ Kind string }
			MayChange   bool
		}
		Tags []struct{ Tag string }
	}
	if a.gets("files_overview", nil, &all); len(all.Disks) != 3 || !all.Disks[1].MayChange || len(all.Disks[1].Kinds) == 0 {
		t.Fatalf("%+v", all)
	}
	all.Disks = nil
	if b.gets("files_overview", nil, &all); len(all.Disks) != 1 || strings.Join(all.Disks[0].OnlyFolders, "|") != "Scans|Trips" || all.Disks[0].Kinds != nil {
		t.Fatalf("%+v", all)
	}
	for _, x := range []struct {
		who  tAgent
		args map[string]any
		want string
	}{
		{a, map[string]any{"kind": "pdf", "sort": "name"}, "media/Bills/old.pdf|media/Scans/scan1.pdf|media/Scans/scan2.pdf"},
		{b, map[string]any{"kind": "pdf", "sort": "name"}, "media/Scans/scan1.pdf|media/Scans/scan2.pdf"},
		{b, map[string]any{"text": "secret"}, ""},
		{a, map[string]any{"text": "secret"}, "media/Private/secret.txt"},
		{a, map[string]any{"text": "electricity"}, ""}, // not what is in them
		{a, map[string]any{"folder": "media/Trips", "kind": "folder"}, "media/Trips/Rome"},
		{a, map[string]any{"folder": "media/Trip"}, ""},
		{a, map[string]any{"folder": "media", "minSize": 20, "to": "2001-01-01"}, ""},
		{a, map[string]any{"folder": "media", "minSize": 20, "from": "2001-01-01"}, "media/Scans/notes.txt"},
	} {
		var got tFiles
		if x.who.gets("files_find", x.args, &got); got.names() != x.want || got.Total != len(got.Files) || got.More {
			t.Fatalf("%v: %+v", x.args, got)
		}
	}
	a.no("files_find", map[string]any{"from": "yesterday"}, "2024-01-31")
	b.no("files_find", map[string]any{"folder": "private"}, "no disk")

	var in tFiles
	if a.gets("files_folder", map[string]any{"folder": "media", "limit": 2}, &in); in.names() != "media/Bills|media/escape" || in.Total != 5 || !in.More || in.Files[0].Files != 1 {
		t.Fatalf("%+v", in)
	}
	in = tFiles{}
	if b.gets("files_folder", map[string]any{"folder": "media"}, &in); in.names() != "media/Scans|media/Trips" {
		t.Fatalf("%+v", in)
	}
	b.no("files_folder", map[string]any{"folder": "media/Private"}, "not found")
	b.no("files_folder", map[string]any{"folder": "media/../private"}, "")
	b.no("files_space", map[string]any{"folder": "media"}, "")
	var use struct {
		Files   int
		Largest []struct{ Name string }
	}
	if a.gets("files_space", map[string]any{"folder": "media/Scans"}, &use); use.Files != 4 || use.Largest[0].Name != "notes.txt" {
		t.Fatalf("%+v", use)
	}
	b.no("files_duplicates", map[string]any{"what": "same"}, "whole disk")
	var twice struct {
		Looked string
		Total  int
	}
	if a.gets("files_duplicates", map[string]any{"what": "same"}, &twice); !strings.HasPrefix(twice.Looked, "never") {
		t.Fatalf("%+v", twice)
	}
	a.gets("files_duplicates", map[string]any{"what": "alike"}, nil)

	// Tags are the person's own, and at once.
	var out tOut
	if b.gets("files_tag", map[string]any{"files": []string{"media/Scans/scan1.pdf", "media/Private/secret.txt"}, "add": []string{"#to pay"}, "colour": "red"}, &out); out.Changed != 1 || out.why() != "media/Private/secret.txt: not found" {
		t.Fatalf("%+v", out)
	}
	in = tFiles{}
	if b.gets("files_find", map[string]any{"tag": "to pay"}, &in); in.names() != "media/Scans/scan1.pdf" || in.Files[0].Colour != "red" {
		t.Fatalf("%+v", in)
	}
	in = tFiles{}
	if a.gets("files_find", map[string]any{"tag": "to pay"}, &in); in.Total != 0 {
		t.Fatalf("%+v", in)
	}
	b.gets("files_tag", map[string]any{"files": []string{"media/Scans/scan1.pdf"}, "remove": []string{"To Pay"}, "colour": "none"}, nil)
	in = tFiles{}
	if b.gets("files_folder", map[string]any{"folder": "media/Scans"}, &in); len(in.Files) != 4 || in.Files[2].Tags != nil || in.Files[2].Colour != "" {
		t.Fatalf("%+v", in)
	}

	// Names and folders.
	mv := func(file, name, folder string) map[string]string {
		return map[string]string{"file": file, "name": name, "folder": folder}
	}
	suggest := func(who tAgent, files ...map[string]string) tOut {
		t.Helper()
		var o tOut
		who.gets("files_suggest_places", map[string]any{"title": "Bills", "why": "Sure", "files": files}, &o)
		return o
	}
	for _, x := range []struct {
		who  tAgent
		it   map[string]string
		want string
	}{
		{a, mv("media/Scans/none.pdf", "x.pdf", ""), "isn’t there"},
		{a, mv("media/Scans/scan1.pdf", "", ""), "there already"},
		{a, mv("media/Scans/scan1.pdf", "scan2.pdf", ""), "that name already"},
		{a, mv("media/Scans/scan1.pdf", "scan1.exe", ""), "ending"},
		{a, mv("media/Scans/scan1.pdf", "a/b.pdf", ""), "name"},
		{a, mv("media/Trips", "", "media/Trips/Rome"), "inside itself"},
		{a, mv("media/Trips", "", "backup"), "stays on its disk"},
		{a, mv("media/Scans/scan1.pdf", "", "nodisk/x"), "no such disk"},
		{a, mv("media", "x", ""), "no such file"},
		{b, mv("media/Trips/Rome/a.txt", "b.txt", ""), "read-only"},
		{b, mv("media/Private/secret.txt", "b.txt", ""), "not found"},
		{b, mv("media/Scans/scan1.pdf", "", "media/Bills"), "read-only"},
		{b, mv("media/Scans", "Papers", ""), ""},
	} {
		if o := suggest(x.who, x.it); o.Suggested != 0 || len(o.LeftOut) != 1 || (!strings.Contains(o.why(), x.want)) {
			t.Fatalf("%v: %+v", x.it, o)
		}
	}
	o := suggest(a, mv("media/Scans/scan1.pdf", "2024-03 Electricity.pdf", "media/Bills/2024/March"), mv("media/Scans/notes.txt", "", "backup"),
		mv("media/Private/secret.txt", "", "media/Scans"), mv("media/Trips/Rome", "Roma", "media/Trips/Italy"), mv("media/Bills/old.pdf", "OLD.pdf", ""), mv("media/Scans/scan2.pdf", "2024-03 electricity.pdf", "media/Bills/2024/March"))
	if o.Suggested != 5 || !strings.Contains(o.why(), "the same name") {
		t.Fatalf("%+v", o)
	}
	there("Scans/scan1.pdf", true)
	of := admin.suggestions()[0]
	items := admin.suggestion(of.ID)
	if of.Module != "files" || items[0].Changes[0].To != "2024-03 Electricity.pdf" || items[0].Changes[1].From != "media/Scans" || items[0].Changes[1].To != "media/Bills/2024/March" || items[0].By != "" || items[2].By != opensUp || items[3].Key != "media/Trips/Rome/" {
		t.Fatalf("%+v %+v", of, items)
	}
	ids := []int64{}
	for _, x := range items {
		ids = append(ids, x.ID)
	}
	grantTo(admin, userID(t, e, "ana"), "media", "Trips/Rome", "write") // follows it
	if failed := admin.answers("yes", ids...); len(failed) != 0 {
		t.Fatal(failed)
	}
	for p, want := range map[string]bool{"Bills/2024/March/2024-03 Electricity.pdf": true, "Scans/scan1.pdf": false, "Scans/notes.txt": false, "../backup/notes.txt": true, "Scans/secret.txt": true, "Trips/Italy/Roma/a.txt": true, "Trips/Rome": false, "Bills/OLD.pdf": true} {
		there(p, want)
	}
	ana.ok("PUT", "/api/tags/item", map[string]any{"disk": "media", "path": "Trips/Italy/Roma/a.txt", "tags": []string{"x"}}, 200)
	soon(t, "found there", func() bool {
		in = tFiles{}
		b.gets("files_find", map[string]any{"text": "roma", "kind": "folder"}, &in)
		return in.names() == "media/Trips/Italy/Roma"
	})
	// One can't go back: something else is there now.
	writeFile(t, filepath.Join(media, "Scans", "notes.txt"), []byte("new"))
	failed := admin.answers("undo", ids...)
	if len(failed) != 1 || !strings.Contains(fmt.Sprint(failed), "that name already") {
		t.Fatal(failed)
	}
	for p, want := range map[string]bool{"Bills/2024": false, "Scans/scan1.pdf": true, "../backup/notes.txt": true, "Private/secret.txt": true, "Trips/Italy": false, "Trips/Rome/a.txt": true, "Bills/old.pdf": true} {
		there(p, want)
	}

	// What is asked changed meanwhile.
	if o := suggest(b, mv("media/Scans/scan2.pdf", "bill.pdf", "")); o.Suggested != 1 {
		t.Fatalf("%+v", o)
	}
	os.Remove(filepath.Join(media, "Scans/scan2.pdf"))
	mine := ana.suggestion(ana.suggestions()[0].ID)
	if failed := ana.answers("yes", mine[0].ID); !strings.Contains(fmt.Sprint(failed), "isn’t there") {
		t.Fatal(failed)
	}

	// What a key may see can change; the key stays.
	ana.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{"files"}, "pictures": true}, 404)
	admin.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{}}, 400)
	admin.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{"files"}, "pictures": true}, 200)
	if n := a.tools(); !slices.Contains(n, "files_look") {
		t.Fatal(n)
	}
	var list struct{ Agents []agent }
	if json.Unmarshal(admin.ok("GET", "/api/me/agents", nil, 200), &list); !list.Agents[0].Pictures {
		t.Fatalf("%+v", list)
	}
}

func TestAgentsLook(t *testing.T) {
	e, _, ana := filesEnv(t)
	photo := image.NewRGBA(image.Rect(0, 0, 900, 600))
	for i := range photo.Pix {
		photo.Pix[i] = color.Gray{uint8(i / 9)}.Y
	}
	var b bytes.Buffer
	jpeg.Encode(&b, photo, nil)
	media := filepath.Join(e.disks, "media")
	writeFile(t, filepath.Join(media, "Scans/photo.jpg"), b.Bytes())
	writeFile(t, filepath.Join(media, "Private/photo.jpg"), b.Bytes())

	plain, _, _ := ana.agent("Plain", "files")
	if s, ok := plain.useAny("files_look", map[string]any{"files": []string{"media/Scans/notes.txt"}}); ok {
		t.Fatal(s)
	}
	a, id, _ := ana.agent("Muse", "files")
	ana.mayLook(id, "files")
	var got tFiles
	a.sees("files_look", map[string]any{"files": []string{"media/Scans/notes.txt", "media/Scans/.env", "media/Private/photo.jpg", "media/Private/secret.txt"}}, &got)
	if got.Files[0].Begins != "Electricity bill, March 2024" || got.Files[1].Begins != "" || got.Files[2].Picture != "not found" || got.Files[3].Begins != "" {
		t.Fatalf("%+v", got)
	}
	a.no("files_look", map[string]any{"files": []string{}}, "1 to 6")
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return
	}
	film := filepath.Join(media, "Scans/film.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=9:size=320x180:rate=5", "-pix_fmt", "yuv420p", film).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	p := a.sees("files_look", map[string]any{"files": []string{"media/Scans/photo.jpg", "media/Scans/film.mp4"}}, &got)
	if len(p) != 2 || p[0] != image.Pt(600, 400) || p[1] != image.Pt(3*480, 3*270) || got.Files[1].Picture != 2.0 {
		t.Fatal(p, got)
	}
	at, err := srvOf(e).Thumbs.Sheet(context.Background(), film, stat(t, film))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(at)
	defer f.Close()
	nine, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	// The test picture has a clock: no two moments are the same.
	moments := map[string]bool{}
	for i := range 9 {
		var m bytes.Buffer
		for y := range 270 {
			for x := range 480 {
				r, _, _, _ := nine.At(i%3*480+x, i/3*270+y).RGBA()
				m.WriteByte(byte(r >> 8))
			}
		}
		moments[m.String()] = true
	}
	if len(moments) != 9 {
		t.Fatal(len(moments))
	}
	if p := a.sees("files_look", map[string]any{"files": []string{"media/Scans/photo.jpg"}, "large": true}, &got); p[0].X != 900 {
		t.Fatal(p)
	}
}

func stat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// useAny is use, for a tool that may not be there.
func (a tAgent) useAny(tool string, args any) (string, bool) {
	res, err := a.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error(), false
	}
	return res.Content[0].(*mcp.TextContent).Text, !res.IsError
}

// aPDF has pages with these words.
func aPDF(pages ...string) []byte {
	var b bytes.Buffer
	at, kids := []int{}, ""
	put := func(s string) {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(at), s)
	}
	b.WriteString("%PDF-1.4\n")
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
	}
	put("<</Type/Catalog/Pages 2 0 R>>")
	put(fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", len(pages), kids))
	put("<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	for i, words := range pages {
		put(fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 400]/Contents %d 0 R/Resources<</Font<</F 3 0 R>>>>>>", 5+2*i))
		text := "BT /F 20 Tf 20 300 Td (" + words + ") Tj ET"
		put(fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(text), text))
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF", len(at)+1, start)
	return b.Bytes()
}

// mayLook lets a key see pictures.
func (c *client) mayLook(id int64, area string) {
	c.e.t.Helper()
	c.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{area}, "pictures": true}, 200)
}

func TestAgentsLookInModules(t *testing.T) {
	t.Run("books", func(t *testing.T) {
		t.Parallel()
		e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
		lib := filepath.Join(e.disks, "media", "Livros")
		realEPUB(t, filepath.Join(lib, "x1.epub"), "x1", "", nil)
		writeFile(t, filepath.Join(lib, "Someone - Notes.pdf"), aPDF("Title", "ISBN", "Three"))
		admin := e.client()
		admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		srvOf(e).startModules(ctx)
		srvOf(e).Index.ScanDisk(ctx, "media")
		admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
		soon(t, "books", func() bool { return len(admin.books("")) == 2 })
		admin.letAgentsIn()
		a, id, _ := admin.agent("Claude", "books")
		if slices.Contains(a.tools(), "books_look") {
			t.Fatal("looks without leave")
		}
		admin.mayLook(id, "books")
		var got struct {
			Begins              string
			Pictures, FirstPage int
		}
		of := func(text string) int64 {
			var l struct{ Books []struct{ ID int64 } }
			a.gets("books_find", map[string]any{"text": text}, &l)
			return l.Books[0].ID
		}
		if a.sees("books_look", map[string]any{"id": of("x1")}, &got); got.Begins != "Era uma vez. Fim." {
			t.Fatalf("%+v", got)
		}
		a.no("books_look", map[string]any{"id": 99}, "no such book")
		if _, err := exec.LookPath("pdftoppm"); err != nil {
			return
		}
		if p := a.sees("books_look", map[string]any{"id": of("notes")}, &got); len(p) != 3 || p[0].Y != 1200 || got.Pictures != 3 {
			t.Fatal(p, got)
		}
		if p := a.sees("books_look", map[string]any{"id": of("notes"), "page": 3}, &got); len(p) != 1 || got.FirstPage != 3 {
			t.Fatal(p, got)
		}
	})
	t.Run("music", func(t *testing.T) {
		t.Parallel()
		m := newMusic(t, true)
		m.admin.letAgentsIn()
		a, id, _ := m.admin.agent("Claude", "music")
		m.admin.mayLook(id, "music")
		var l struct{ Albums []struct{ ID string } }
		a.gets("music_find_albums", nil, &l)
		ids := []string{"al-none"}
		for _, x := range l.Albums {
			ids = append(ids, x.ID)
		}
		var got struct{ List []struct{ Picture any } }
		a.sees("music_look", map[string]any{"ids": ids}, &got)
		if len(got.List) != len(ids) || got.List[0].Picture != "there is no picture of this" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("movies", func(t *testing.T) {
		t.Parallel()
		m := newMovies(t)
		m.admin.letAgentsIn()
		a, id, _ := m.ana.agent("Claude", "movies")
		m.ana.mayLook(id, "movies")
		var l tToldList
		a.gets("movies_find", map[string]any{"kind": "film"}, &l)
		var got struct{ List []struct{ Picture any } }
		// The test's films aren't real ones.
		if a.sees("movies_look", map[string]any{"ids": []string{l.List[0].ID}}, &got); got.List[0].Picture != "there is no picture of this" {
			t.Fatalf("%+v", got)
		}
		a.no("movies_look", map[string]any{"ids": []string{"nonsense"}}, "no such film")
	})
}
