package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// 0028: a database left by the previous version keeps its upload links
// (rows, index, owner cascade) and from then on never gives an id twice,
// not even one only an unfinished upload still names.
func TestUpgradeUploadRequestIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(d, "0027_upload_activity"); err != nil {
		t.Fatal(err)
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO users(id, username, pw_hash, role) VALUES (1, 'ana', 'x', 'user'), (2, 'bo', 'x', 'user')`)
	for i, tok := range []string{"tok-one-xxxxxxxxxx", "tok-two-xxxxxxxxxx", "tok-three-xxxxxxxx"} {
		mustExec(`INSERT INTO upload_requests(id, token, user_id, disk, path, label, pw_hash, max_bytes, created_at, files, bytes, charged)
			VALUES (?, ?, ?, 'media', 'Drop', 'L', 'h', 1000, 1, 2, 300, 4096)`, i+1, tok, 1+i%2)
	}
	mustExec(`DELETE FROM upload_requests WHERE id = 3`)
	// A deleted link's id still named by an unfinished upload.
	mustExec(`INSERT INTO uploads(id, user_id, disk, dir, name, size, request_id) VALUES ('u1', 1, 'media', 'Drop', 'a', 10, 7)`)
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n, maxBytes, charged int64
	var label, pw string
	if err := d.QueryRow(`SELECT COUNT(*) FROM upload_requests`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("links after upgrade: %d %v", n, err)
	}
	d.QueryRow(`SELECT label, pw_hash, max_bytes, charged FROM upload_requests WHERE id = 2`).Scan(&label, &pw, &maxBytes, &charged)
	if label != "L" || pw != "h" || maxBytes != 1000 || charged != 4096 {
		t.Fatalf("row not kept: %q %q %d %d", label, pw, maxBytes, charged)
	}
	var sqlText string
	d.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'upload_requests'`).Scan(&sqlText)
	if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'upload_requests_user'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("index upload_requests_user lost")
	}
	res, err := d.Exec(`INSERT INTO upload_requests(token, user_id, disk, path, created_at) VALUES ('tok-new-xxxxxxxxxx', 1, 'media', 'Drop', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if id <= 7 {
		t.Fatalf("new link got id %d, used before (schema %s)", id, sqlText)
	}
	d.Exec(`DELETE FROM upload_requests WHERE id = ?`, id)
	res, _ = d.Exec(`INSERT INTO upload_requests(token, user_id, disk, path, created_at) VALUES ('tok-new2-xxxxxxxxx', 1, 'media', 'Drop', 1)`)
	if id2, _ := res.LastInsertId(); id2 == id {
		t.Fatalf("id %d given twice", id)
	}
	// Still removed with its owner.
	if _, err := d.Exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	d.QueryRow(`SELECT COUNT(*) FROM upload_requests WHERE user_id = 2`).Scan(&n)
	if n != 0 {
		t.Fatal("a deleted owner's links were kept")
	}
	if err := d.QueryRow(`PRAGMA foreign_key_check`).Scan(); err != sql.ErrNoRows {
		t.Fatalf("foreign key check: %v", err)
	}
}

// Links already sent go on working, and the accounts keep their logins.
func TestUpgradeAccountLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(d, "0039_contacts"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users(id, username, pw_hash, role, totp_secret) VALUES (1, 'paulo', 'x', 'admin', 's'), (2, 'ana', '', 'user', NULL)`,
		`INSERT INTO account_links(id, user_id, kind, token_hash, created_at, expires_at, created_by, emailed_to) VALUES (5, 2, 'invite', 'h', 10, 20, 1, 'ana@example.com')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var got string
	if err := d.QueryRow(`SELECT l.id || l.user_id || kind || token_hash || l.created_at || l.expires_at || created_by || emailed_to || activated_at || activated_ip
		FROM account_links l JOIN users u ON u.id = l.user_id`).Scan(&got); err != nil || got != "52inviteh10201ana@example.com0" {
		t.Fatalf("link after the upgrade: %q %v", got, err)
	}
	if err := d.QueryRow(`SELECT pw_hash || totp_secret FROM users WHERE id = 1`).Scan(&got); err != nil || got != "xs" {
		t.Fatalf("account after the upgrade: %q %v", got, err)
	}
	if _, err := d.Exec(`INSERT INTO account_links(user_id, kind, token_hash, created_at, expires_at) VALUES (1, 'enroll', 'i', 1, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	var n int
	if d.QueryRow(`SELECT COUNT(*) FROM account_links WHERE user_id = 2`).Scan(&n); n != 0 {
		t.Fatal("a link outlived its account")
	}
}
