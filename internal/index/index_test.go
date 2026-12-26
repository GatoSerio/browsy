package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
)

func setup(t *testing.T) (*Indexer, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "disks")
	files := map[string]string{
		"media/Photos/Holidays 2023/IMG_2023_beach.jpg": "x",
		"media/Photos/Holidays 2023/Café.jpg":           "xx",
		"media/Docs/Relatório anual.pdf":                "xxx",
		"media/Docs/notes.txt":                          "hello",
		"media/.browsy-trash/abc/secret.txt":            "deleted",
		"backup/Photos/IMG_2023_beach.jpg":              "x",
	}
	for p, c := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
	}
	d, err := db.Open(filepath.Join(base, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d, root, false, time.Hour), root
}

func names(r *Result) []string {
	var out []string
	for _, h := range r.Hits {
		out = append(out, h.Disk+":"+h.Path)
	}
	return out
}

func search(t *testing.T, ix *Indexer, text string, mod ...func(*Query)) []string {
	t.Helper()
	q := Query{Text: text, Disks: []string{"media", "backup"}}
	for _, m := range mod {
		m(&q)
	}
	r, err := ix.Search(context.Background(), q)
	if err != nil {
		t.Fatalf("search %q: %v", text, err)
	}
	return names(r)
}

func TestScanAndSearch(t *testing.T) {
	ix, _ := setup(t)
	ctx := context.Background()
	for _, d := range []string{"media", "backup"} {
		if err := ix.ScanDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		q    string
		want int
	}{
		{"beach", 2},          // whole word, both disks
		{"bea", 2},            // prefix
		{"2023", 4},           // split on underscores; also everything under "Holidays 2023"
		{"img_2023", 2},       // typed with underscore
		{"cafe", 1},           // accents ignored
		{"relatorio", 1},      // accents ignored
		{"holidays beach", 1}, // all words must match (path + name)
		{"secret", 0},         // trash is not indexed
		{"zzz", 0},
		{`"`, 0}, // only punctuation
	}
	for _, c := range cases {
		if got := search(t, ix, c.q); len(got) != c.want {
			t.Errorf("search %q: got %v, want %d hits", c.q, got, c.want)
		}
	}

	// The name match ranks above a match only in the path.
	got := search(t, ix, "holidays")
	if len(got) != 3 || got[0] != "media:Photos/Holidays 2023" {
		t.Errorf("ranking: %v", got)
	}
	// Filters and disk restriction.
	if got := search(t, ix, "", func(q *Query) { q.Kind = "pdf" }); len(got) != 1 {
		t.Errorf("kind filter: %v", got)
	}
	if got := search(t, ix, "", func(q *Query) { q.MinSize = 3; q.Kind = ""; q.Sort = "-size" }); len(got) != 2 || got[0] != "media:Docs/notes.txt" {
		t.Errorf("size filter/sort: %v", got)
	}
	if got := search(t, ix, "beach", func(q *Query) { q.Disks = []string{"backup"} }); len(got) != 1 {
		t.Errorf("disk restriction: %v", got)
	}
}

func TestRefreshDir(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	ix.ScanDisk(ctx, "media")

	// A folder arrives from elsewhere (moved in) with contents; a file is deleted.
	os.MkdirAll(filepath.Join(root, "media/Docs/Taxes/2024"), 0o755)
	os.WriteFile(filepath.Join(root, "media/Docs/Taxes/2024/irs.pdf"), []byte("x"), 0o644)
	os.Remove(filepath.Join(root, "media/Docs/notes.txt"))
	if err := ix.RefreshDir(ctx, "media", "Docs"); err != nil {
		t.Fatal(err)
	}
	if got := search(t, ix, "irs"); len(got) != 1 {
		t.Errorf("new nested file not indexed: %v", got)
	}
	if got := search(t, ix, "notes"); len(got) != 0 {
		t.Errorf("deleted file still indexed: %v", got)
	}

	// Renaming a folder removes the old paths below it and adds the new ones.
	os.Rename(filepath.Join(root, "media/Photos/Holidays 2023"), filepath.Join(root, "media/Photos/Summer"))
	ix.RefreshDir(ctx, "media", "Photos")
	if got := search(t, ix, "beach", func(q *Query) { q.Disks = []string{"media"} }); len(got) != 1 || got[0] != "media:Photos/Summer/IMG_2023_beach.jpg" {
		t.Errorf("after folder rename: %v", got)
	}
	if got := search(t, ix, "holidays"); len(got) != 0 {
		t.Errorf("old folder still indexed: %v", got)
	}

	// A folder that appears while a full scan runs (after the walk passed it)
	// is added by a refresh and must survive that scan's final cleanup.
	scanGen := time.Now().UnixNano()
	os.MkdirAll(filepath.Join(root, "media/Late"), 0o755)
	os.WriteFile(filepath.Join(root, "media/Late/late-file.txt"), []byte("x"), 0o644)
	ix.RefreshDir(ctx, "media", "")
	ix.db.Exec(`DELETE FROM files WHERE disk = 'media' AND seen < ?`, scanGen)
	if got := search(t, ix, "late"); len(got) != 2 {
		t.Errorf("rows added during a scan were removed by its cleanup: %v", got)
	}
}

func TestWatcherPicksUpChanges(t *testing.T) {
	ix, root := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ix.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(search(t, ix, "beach")) < 2 {
		time.Sleep(50 * time.Millisecond)
	}
	os.WriteFile(filepath.Join(root, "media/Docs/new-report.txt"), []byte("x"), 0o644)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(search(t, ix, "report")) == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("file created outside Browsy was not indexed by the watcher")
}

func TestUsage(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	if err := ix.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	u, err := ix.Usage(ctx, "media", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	// 1 + 2 + 3 + 5 bytes in 4 files; the trash is not counted.
	if u.Total.Size != 11 || u.Total.Files != 4 || u.Total.Dirs != 3 || !u.Indexed {
		t.Fatalf("total: %+v", u.Total)
	}
	if len(u.Children) != 2 || u.Children[0].Name != "Docs" || u.Children[0].Size != 8 || u.Children[1].Size != 3 {
		t.Fatalf("children: %+v", u.Children)
	}
	if len(u.Kinds) == 0 || u.Kinds[0].Kind != "text" || u.Kinds[0].Size != 5 {
		t.Fatalf("kinds: %+v", u.Kinds)
	}
	u, _ = ix.Usage(ctx, "media", "Photos/", 0)
	if u.Total.Size != 3 || len(u.Children) != 1 || u.Children[0].Files != 2 || len(u.Kinds) != 1 {
		t.Fatalf("subfolder: %+v", u)
	}
	u, _ = ix.Usage(ctx, "media", "", 1)
	if len(u.Children) != 1 || u.Others == nil || u.Others.Size != 3 {
		t.Fatalf("limit: %+v", u)
	}

	// A change is picked up (the cache follows the index version).
	os.WriteFile(filepath.Join(root, "media", "Docs", "big.bin"), make([]byte, 100), 0o644)
	ix.RefreshDir(ctx, "media", "Docs")
	ix.usage.mu.Lock()
	ix.usage.disks["media"].computed = time.Time{} // skip the 30 s throttle
	ix.usage.mu.Unlock()
	u, _ = ix.Usage(ctx, "media", "", 0)
	if u.Total.Size != 111 {
		t.Fatalf("after change: %+v", u.Total)
	}
}
