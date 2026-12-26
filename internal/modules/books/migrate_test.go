package books

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

// Shelves made before some were everyone's keep their books.
func TestSharedShelvesMigration(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "x.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	do := func(q string) {
		t.Helper()
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(q)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string) (n int) {
		t.Helper()
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	do(`CREATE TABLE users(id INTEGER PRIMARY KEY); INSERT INTO users VALUES (1), (2)`)
	files, _ := filepath.Glob("migrations/*.sql")
	slices.Sort(files)
	for _, f := range files {
		if filepath.Base(f) == "0008_shared_mail.sql" {
			do(`INSERT INTO books_books(id, match, title, sort_title) VALUES (7, '', 'A', 'a'), (8, '', 'B', 'b')`)
			do(`INSERT INTO books_shelves(id, user_id, name) VALUES (1, 1, 'X'), (5, 2, 'X')`)
			do(`INSERT INTO books_shelf_books(shelf_id, book_id, added_at) VALUES (1, 7, 100), (5, 7, 200), (5, 8, 300)`)
		}
		b, err := migrations.ReadFile(filepath.ToSlash(f))
		if err != nil {
			t.Fatal(err)
		}
		do(string(b))
	}
	if n := count(`SELECT sum(added_at) FROM books_shelf_books`); n != 600 {
		t.Fatal(n)
	}
	do(`DELETE FROM users WHERE id = 1; DELETE FROM books_books WHERE id = 8`)
	if n := count(`SELECT count(*) FROM books_shelf_books`); n != 1 {
		t.Fatalf("%d left: what belongs to a shelf or a book doesn't go with it", n)
	}
	if n := count(`SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatal(n)
	}
}
