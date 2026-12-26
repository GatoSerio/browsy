package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

// Saved searches: a search with its filters, kept under a name and shown as
// a smart folder ("Photos from 2025", "PDFs over 10 MB") that lists what
// matches now. Each person has their own. The search page reads the
// filters; the server only checks they are search filters.

type savedSearch struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name"`
	Params    map[string]string `json:"params"`
	CreatedAt time.Time         `json:"createdAt"`
}

// savedParams are the search page's filters (web/src/pages/Search.tsx).
var savedParams = map[string]bool{
	"q": true, "in": true, "kind": true, "disk": true, "min": true, "max": true, "days": true,
	"year": true, "from": true, "to": true, "sort": true, "tag": true, "label": true,
}

const maxSavedSearches = 100

// cleanSaved checks a saved search's name and filters.
func cleanSaved(name string, params map[string]string) (string, map[string]string, string) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", nil, "give the search a name"
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", nil, "use a shorter name (up to 80 characters)"
	}
	out := map[string]string{}
	for k, v := range params {
		if !savedParams[k] {
			return "", nil, "unknown search filter: " + k
		}
		if len(v) > 500 {
			return "", nil, "a filter is too long"
		}
		if v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return "", nil, "there is nothing to search for"
	}
	return name, out, ""
}

func (s *Server) savedList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, name, params, created_at FROM saved_searches WHERE user_id = ? ORDER BY name COLLATE NOCASE, id`, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []savedSearch{}
	for rows.Next() {
		var ss savedSearch
		var params string
		var at int64
		if rows.Scan(&ss.ID, &ss.Name, &params, &at) != nil {
			continue
		}
		json.Unmarshal([]byte(params), &ss.Params)
		if ss.Params == nil {
			ss.Params = map[string]string{}
		}
		ss.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, ss)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) savedCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string            `json:"name"`
		Params map[string]string `json:"params"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, params, problem := cleanSaved(req.Name, req.Params)
	if problem != "" {
		fail(w, http.StatusBadRequest, problem)
		return
	}
	u := userFrom(r)
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM saved_searches WHERE user_id = ?`, u.ID).Scan(&n)
	if n >= maxSavedSearches {
		fail(w, http.StatusBadRequest, "you have 100 saved searches: delete some first")
		return
	}
	b, _ := json.Marshal(params)
	now := time.Now()
	res, err := s.DB.Exec(`INSERT INTO saved_searches(user_id, name, params, created_at) VALUES (?,?,?,?)`, u.ID, name, string(b), now.Unix())
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, savedSearch{ID: id, Name: name, Params: params, CreatedAt: time.Unix(now.Unix(), 0).UTC()})
}

func (s *Server) savedUpdate(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	u := userFrom(r)
	var cur savedSearch
	var params string
	if s.DB.QueryRow(`SELECT name, params FROM saved_searches WHERE id = ? AND user_id = ?`, id, u.ID).Scan(&cur.Name, &params) != nil {
		fail(w, http.StatusNotFound, "no such saved search")
		return
	}
	json.Unmarshal([]byte(params), &cur.Params)
	var req struct {
		Name   *string           `json:"name"`
		Params map[string]string `json:"params"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name != nil {
		cur.Name = *req.Name
	}
	if req.Params != nil {
		cur.Params = req.Params
	}
	name, p, problem := cleanSaved(cur.Name, cur.Params)
	if problem != "" {
		fail(w, http.StatusBadRequest, problem)
		return
	}
	b, _ := json.Marshal(p)
	if _, err := s.DB.Exec(`UPDATE saved_searches SET name = ?, params = ? WHERE id = ? AND user_id = ?`, name, string(b), id, u.ID); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) savedDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	res, err := s.DB.Exec(`DELETE FROM saved_searches WHERE id = ? AND user_id = ?`, id, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such saved search")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
