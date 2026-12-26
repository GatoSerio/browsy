package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
)

func TestOldSessionRows(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	d.Exec(`INSERT INTO users(id, username, pw_hash, role) VALUES (1, 'a', 'x', 'admin')`)
	// As written before: created_at by its default, expires_at by the old code.
	if _, err := d.Exec(`INSERT INTO sessions(token_hash, user_id, expires_at, user_agent, ip) VALUES (?,?,?,?,?)`, hashToken("tok"), 1, time.Now().Add(time.Hour).UTC(), "ua", "1.2.3.4:5"); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "tok"})
	s := &Sessions{DB: d}
	u, err := s.Lookup(r.Context(), r)
	if err != nil || u.ID != 1 || u.RecentlyConfirmed() == false {
		t.Fatalf("lookup = %+v, %v", u, err)
	}
	list, err := s.List(r.Context(), 1, u.SessionID)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("list = %+v, %v", list, err)
	}
}
