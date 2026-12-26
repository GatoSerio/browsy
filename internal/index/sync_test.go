package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func idOf(t *testing.T, ix *Indexer, disk, p string) int64 {
	t.Helper()
	e, err := ix.Lookup(context.Background(), 0, disk, p)
	if err != nil {
		t.Fatalf("lookup %s:%s: %v", disk, p, err)
	}
	return e.ID
}

func TestSyncFeed(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	for _, d := range []string{"media", "backup"} {
		if err := ix.ScanDisk(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	start, _, _ := ix.Cursor(ctx)
	if start == 0 {
		t.Fatal("first scan should log creates")
	}

	// A rescan with nothing changed logs nothing (folder mtimes don't count).
	ix.ScanDisk(ctx, "media")
	if c, _, _ := ix.Cursor(ctx); c != start {
		t.Fatalf("rescan logged %d changes", c-start)
	}

	// A folder renamed through Browsy keeps the IDs of everything inside.
	photo := idOf(t, ix, "media", "Photos/Holidays 2023/Café.jpg")
	folder := idOf(t, ix, "media", "Photos/Holidays 2023")
	os.Rename(filepath.Join(root, "media/Photos/Holidays 2023"), filepath.Join(root, "media/Photos/Summer"))
	if err := ix.Moved(ctx, "media", "Photos/Holidays 2023", "media", "Photos/Summer"); err != nil {
		t.Fatal(err)
	}
	ix.RefreshDir(ctx, "media", "Photos")
	if idOf(t, ix, "media", "Photos/Summer/Café.jpg") != photo || idOf(t, ix, "media", "Photos/Summer") != folder {
		t.Fatal("IDs changed on move")
	}
	if r := search(t, ix, "summer cafe"); len(r) != 1 {
		t.Fatalf("search after move: %v", r)
	}

	// A rename seen only by a folder refresh (e.g. over Samba) keeps the ID too.
	notes := idOf(t, ix, "media", "Docs/notes.txt")
	os.Rename(filepath.Join(root, "media/Docs/notes.txt"), filepath.Join(root, "media/Docs/notes-old.txt"))
	ix.RefreshDir(ctx, "media", "Docs")
	if idOf(t, ix, "media", "Docs/notes-old.txt") != notes {
		t.Fatal("rename seen by refresh lost the ID")
	}

	// Edit a file and add one, then move one to the other disk.
	old := time.Now().Add(-time.Hour)
	os.WriteFile(filepath.Join(root, "media/Docs/notes-old.txt"), []byte("changed!"), 0o644)
	os.Chtimes(filepath.Join(root, "media/Docs/notes-old.txt"), old, old)
	os.WriteFile(filepath.Join(root, "media/Docs/new.txt"), []byte("n"), 0o644)
	ix.RefreshDir(ctx, "media", "Docs")
	os.MkdirAll(filepath.Join(root, "backup/Docs"), 0o755)
	os.Rename(filepath.Join(root, "media/Docs/new.txt"), filepath.Join(root, "backup/Docs/new.txt"))
	ix.Moved(ctx, "media", "Docs/new.txt", "backup", "Docs/new.txt")
	ix.RefreshDir(ctx, "backup", "")
	os.Remove(filepath.Join(root, "media/Docs/Relatório anual.pdf"))
	ix.RefreshDir(ctx, "media", "Docs")

	all, next, more, err := ix.Changes(ctx, start, []string{"media", "backup"}, 100)
	if err != nil || more {
		t.Fatal(err, more)
	}
	var ops []string
	for _, c := range all {
		ops = append(ops, c.Op+" "+c.Disk+":"+c.Path)
	}
	want := []string{
		"move media:Photos/Summer", "move media:Photos/Summer/IMG_2023_beach.jpg", "move media:Photos/Summer/Café.jpg",
		"move media:Docs/notes-old.txt",
		"update media:Docs/notes-old.txt", "create media:Docs/new.txt",
		"create backup:Docs", "move backup:Docs/new.txt",
		"delete media:Docs/Relatório anual.pdf",
	}
	pos := map[string]int{}
	for i, o := range ops {
		pos[o] = i
	}
	for _, w := range want {
		if _, ok := pos[w]; !ok || len(ops) != len(want) {
			t.Fatalf("changes:\n%v\nwant\n%v", ops, want)
		}
	}
	if pos["create backup:Docs"] > pos["move backup:Docs/new.txt"] || pos["move media:Photos/Summer"] != 0 {
		t.Fatalf("order: %v", ops)
	}
	all3, all4 := all[pos["move media:Docs/notes-old.txt"]], all[pos["update media:Docs/notes-old.txt"]]
	if all3.OldPath != "Docs/notes.txt" || all4.ETag == "" {
		t.Fatalf("details: %+v %+v", all3, all4)
	}

	// Only media: the move to backup reads as a delete.
	media, _, _, _ := ix.Changes(ctx, start, []string{"media"}, 100)
	var sawDelete bool
	for _, c := range media {
		if c.Disk != "media" {
			t.Fatalf("other disk leaked: %+v", c)
		}
		sawDelete = sawDelete || (c.Op == "delete" && c.Path == "Docs/new.txt")
	}
	if !sawDelete {
		t.Fatalf("move away should read as delete: %+v", media)
	}

	// Paging.
	page, n1, more, _ := ix.Changes(ctx, start, []string{"media", "backup"}, 4)
	if len(page) != 4 || !more {
		t.Fatalf("page 1: %d %v", len(page), more)
	}
	rest, n2, more, _ := ix.Changes(ctx, n1, []string{"media", "backup"}, 100)
	if len(rest) != len(all)-4 || more || n2 != next {
		t.Fatalf("page 2: %d %v %d/%d", len(rest), more, n2, next)
	}

	// Listing.
	list, _, err := ix.List(ctx, "media", "Photos", 0, 100)
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %v %+v", err, list)
	}

	// Pruning expires old cursors.
	if err := ix.PruneChanges(ctx, time.Hour, 3); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ix.Changes(ctx, start, []string{"media"}, 10); !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("old cursor: %v", err)
	}
	latest, floor, _ := ix.Cursor(ctx)
	if latest-floor != 3 {
		t.Fatalf("kept %d", latest-floor)
	}
	if got, _, _, err := ix.Changes(ctx, floor, []string{"media", "backup"}, 10); err != nil || len(got) != 3 {
		t.Fatalf("from floor: %v %d", err, len(got))
	}
}
