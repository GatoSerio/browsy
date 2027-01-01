package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
	"github.com/go-chi/chi/v5"
)

// What AI agents would change (agents.go), and the person saying yes or no.
// The modules make the changes, in the background, and can undo them.

const (
	mostSuggested = 500  // things at a time
	mostWaiting   = 5000 // for one person
	keepDecided   = 90 * 24 * time.Hour

	workSuggest = "suggestions"
	workUndo    = "suggestions-undo"
)

func (h moduleHost) Suggest(r *http.Request, kind, title, why string, items []module.Suggested) (int, []module.NotSuggested, error) {
	s, a, user := h.s, agentFrom(r), userFrom(r).ID
	not := []module.NotSuggested{}
	title, why = shortText(title, 200), shortText(why, 2000)
	switch {
	case a == nil:
		return 0, nil, errors.New("only agents suggest")
	case title == "":
		return 0, nil, module.Refused("give the suggestion a title")
	case len(items) > mostSuggested:
		return 0, nil, module.Refused("suggest at most 500 things at a time")
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	now := time.Now()
	if _, err := tx.Exec(`DELETE FROM suggestions WHERE user_id = ? AND created_at < ? AND NOT EXISTS (SELECT 1 FROM suggestion_items i WHERE i.suggestion_id = suggestions.id AND i.state = 'new')`,
		user, now.Add(-keepDecided).Unix()); err != nil {
		return 0, nil, err
	}
	var waiting int
	if err := tx.QueryRow(`SELECT count(*) FROM suggestions x JOIN suggestion_items i ON i.suggestion_id = x.id WHERE x.user_id = ? AND i.state = 'new'`, user).Scan(&waiting); err != nil {
		return 0, nil, err
	}
	if waiting+len(items) > mostWaiting {
		return 0, nil, module.Refused("too many suggestions wait for an answer: the person has to look at them first")
	}
	var id int64
	if err := tx.QueryRow(`INSERT INTO suggestions(user_id, agent_id, agent, module, kind, title, why, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		user, a.ID, a.Name, h.id, kind, title, why, now.Unix()).Scan(&id); err != nil {
		return 0, nil, err
	}
	added, fresh := 0, []module.Suggested{}
	for _, it := range items {
		b, _ := json.Marshal(it.Changes)
		var state string
		err := tx.QueryRow(`SELECT i.state FROM suggestion_items i JOIN suggestions x ON x.id = i.suggestion_id
			WHERE i.key = ? AND i.changes = ? AND x.user_id = ? AND x.module = ? AND x.kind = ? AND i.state IN ('new', 'no') ORDER BY i.id DESC LIMIT 1`, it.Key, string(b), user, h.id, kind).Scan(&state)
		switch {
		case err == nil && state == "no":
			not = append(not, module.NotSuggested{Key: it.Key, Why: "the person said no to this before"})
			continue
		case err == nil:
			not = append(not, module.NotSuggested{Key: it.Key, Why: "this waits for an answer already"})
			continue
		case !errors.Is(err, sql.ErrNoRows):
			return 0, nil, err
		}
		if _, err := tx.Exec(`INSERT INTO suggestion_items(suggestion_id, key, changes, name, by_whom, disk, path, why, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, it.Key, string(b), it.Name, it.By, it.Disk, it.Path, shortText(it.Why, 1000), now.Unix()); err != nil {
			return 0, nil, err
		}
		added, fresh = added+1, append(fresh, it)
	}
	if c := checkOf(r); c != nil {
		c.would = append(c.would, fresh...)
		return added, not, nil // and nothing stays
	}
	if added == 0 {
		return 0, not, nil // and the empty suggestion goes
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	s.audit(r, "agent_suggested", "", "", map[string]any{"agent": a.Name, "title": title, "n": added})
	s.Jobs.Tell(user, jobs.Event{Type: "suggestions"})
	return added, not, nil
}

func shortText(t string, most int) string {
	r := []rune(strings.TrimSpace(strings.ToValidUTF8(t, "")))
	return string(r[:min(len(r), most)])
}

// ---- the page ----

type suggestion struct {
	ID        int64     `json:"id"`
	Agent     string    `json:"agent"`
	Module    string    `json:"module"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Why       string    `json:"why"`
	CreatedAt time.Time `json:"createdAt"`
	New       int       `json:"waiting"`
	Done      int       `json:"accepted"`
	No        int       `json:"refused"`
	Undone    int       `json:"undone"`
}

// suggested lists the person's suggestions, the newest first. agent 0 is any.
func (s *Server) suggested(ctx context.Context, user, agent int64, most int) ([]suggestion, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT x.id, x.agent, x.module, x.kind, x.title, x.why, x.created_at,
		sum(i.state = 'new'), sum(i.state = 'done'), sum(i.state = 'no'), sum(i.state = 'undone')
		FROM suggestions x JOIN suggestion_items i ON i.suggestion_id = x.id
		WHERE x.user_id = ?1 AND (?2 = 0 OR x.agent_id = ?2) AND i.state != 'withdrawn' GROUP BY x.id ORDER BY sum(i.state = 'new') = 0, x.id DESC LIMIT ?3`, user, agent, most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []suggestion{}
	for rows.Next() {
		var x suggestion
		var at int64
		if err := rows.Scan(&x.ID, &x.Agent, &x.Module, &x.Kind, &x.Title, &x.Why, &at, &x.New, &x.Done, &x.No, &x.Undone); err != nil {
			return nil, err
		}
		x.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Server) suggestionsList(w http.ResponseWriter, r *http.Request) {
	out, err := s.suggested(r.Context(), userFrom(r).ID, 0, 200)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type suggestionItem struct {
	ID int64 `json:"id"`
	module.Suggested
	State  string `json:"state"`
	Failed string `json:"failed,omitempty"`

	was, module, kind string
}

const itemCols = `i.id, i.key, i.changes, i.name, i.by_whom, i.disk, i.path, i.why, i.state, i.failed, i.was, x.module, x.kind FROM suggestion_items i JOIN suggestions x ON x.id = i.suggestion_id`

func scanItem(scan func(...any) error) (x suggestionItem, err error) {
	var changes string
	if err = scan(&x.ID, &x.Key, &changes, &x.Name, &x.By, &x.Disk, &x.Path, &x.Why, &x.State, &x.Failed, &x.was, &x.module, &x.kind); err == nil {
		err = json.Unmarshal([]byte(changes), &x.Changes)
	}
	return x, err
}

// suggestionItems are the things in one, but for files the person can't see
// any more.
func (s *Server) suggestionItems(r *http.Request, id, agent int64) ([]suggestionItem, error) {
	u := userFrom(r)
	rows, err := s.DB.QueryContext(r.Context(), `SELECT `+itemCols+` WHERE x.id = ?1 AND x.user_id = ?2 AND (?3 = 0 OR x.agent_id = ?3) AND i.state != 'withdrawn' ORDER BY i.id`, id, u.ID, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []suggestionItem{}
	for rows.Next() {
		x, err := scanItem(rows.Scan)
		if err != nil {
			return nil, err
		}
		if !ofFiles(x.module) || s.accessAt(u, x.Disk, x.Path) >= Read {
			out = append(out, x)
		}
	}
	return out, rows.Err()
}

func (s *Server) suggestionGet(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	out, err := s.suggestionItems(r, id, 0)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// suggestionsAnswer: the person says yes or no to some, or takes a yes back.
func (s *Server) suggestionsAnswer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items  []int64
		Answer string // "yes", "no", "undo", or "wait": asked again
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Items) == 0 || len(req.Items) > mostWaiting {
		fail(w, http.StatusBadRequest, "nothing selected")
		return
	}
	user := userFrom(r).ID
	switch req.Answer {
	case "no", "wait":
		from, to := `'new'`, "no"
		if req.Answer == "wait" {
			from, to = `'no', 'undone'`, "new"
		}
		ids, _ := json.Marshal(req.Items)
		res, err := s.DB.ExecContext(r.Context(), `UPDATE suggestion_items SET state = ?, failed = '', changed_at = ? WHERE state IN (`+from+`) AND id IN (SELECT value FROM json_each(?))
			AND suggestion_id IN (SELECT id FROM suggestions WHERE user_id = ?)`, to, time.Now().Unix(), string(ids), user)
		if err != nil {
			failErr(w, err)
			return
		}
		n, _ := res.RowsAffected()
		writeJSON(w, http.StatusOK, map[string]int64{"n": n})
	case "yes", "undo":
		kind, undo := workSuggest, req.Answer == "undo"
		if undo {
			kind = workUndo
			slices.Reverse(req.Items) // the last change goes first
		}
		steps := []works.Step{}
		for _, id := range req.Items {
			steps = append(steps, works.Step{Key: strconv.FormatInt(id, 10), Do: func(r *http.Request) error { return s.answerOne(r, id, undo) }})
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"n": s.works.Add(r, user, kind, steps, nil)})
	default:
		fail(w, http.StatusBadRequest, "not understood")
	}
}

func (s *Server) answerOne(r *http.Request, id int64, undo bool) error {
	u := userFrom(r)
	x, err := scanItem(s.DB.QueryRowContext(r.Context(), `SELECT `+itemCols+` WHERE i.id = ? AND x.user_id = ?`, id, u.ID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return works.Say("this suggestion isn’t there any more")
	}
	if err != nil {
		return err
	}
	from, to := "new", "done"
	if undo {
		from, to = "done", "undone"
	}
	if x.State != from {
		return nil // answered elsewhere
	}
	how := s.howTo(x.module)[x.kind]
	if how.Do == nil {
		return works.Say("that part of Browsy is off")
	}
	if ofFiles(x.module) && s.accessAt(u, x.Disk, x.Path) < Write {
		err = module.Refused("you have read-only access here")
	} else if undo {
		if err = how.Undo(r, x.Suggested, x.was); err == nil {
			x.was = ""
		}
	} else {
		x.Was = x.was
		x.was, err = how.Do(r, x.Suggested)
	}
	if err != nil && r.Context().Err() != nil {
		return err
	}
	var no module.Refused
	if errors.As(err, &no) {
		err = works.Say(no)
	}
	failed := ""
	if err != nil {
		failed, to = s.works.Why(err), from
		err = works.Say(failed)
	}
	// It was done, or not: that is kept also if the person stops the work now.
	if _, e := s.DB.ExecContext(context.WithoutCancel(r.Context()), `UPDATE suggestion_items SET state = ?, failed = ?, was = ?, changed_at = ? WHERE id = ?`, to, failed, x.was, time.Now().Unix(), id); e != nil {
		return e
	}
	return err
}

// ofFiles: what is suggested there is about a file, which the person may have
// no rights to. Calendars and contacts look at that themselves.
func ofFiles(area string) bool { return area != calendarArea && area != contactsArea }

// howTo is how a part of Browsy does what is suggested for it.
func (s *Server) howTo(area string) map[string]module.Suggests {
	for _, c := range s.coreAreas(&auth.User{}) {
		if c.id == area {
			return c.suggests
		}
	}
	i := slices.IndexFunc(s.modules, func(m runningModule) bool { return m.id == area })
	if i < 0 {
		return nil
	}
	return s.modules[i].Suggests
}

// ---- for the agent ----

// suggestionsTool lets an agent see what became of what it suggested.
func (s *Server) suggestionsTool() module.Tool {
	return module.Tool{Name: "suggestions", Title: "What became of your suggestions",
		About: "Lists what you suggested before, the newest first, and how many things in each wait for an answer, were accepted, refused, or accepted and undone. With an id, lists the things in that one and what the person said to each.",
		Args:  module.Object(map[string]any{"id": map[string]any{"type": "integer", "description": "One suggestion, to see each thing in it."}}),
		Do: func(r *http.Request, args json.RawMessage) (any, error) {
			var ask struct {
				ID int64 `json:"id"`
			}
			if err := module.Args(args, &ask); err != nil {
				return nil, err
			}
			if ask.ID == 0 {
				list, err := s.suggested(r.Context(), userFrom(r).ID, agentFrom(r).ID, 50)
				return map[string]any{"suggestions": list}, err
			}
			items, err := s.suggestionItems(r, ask.ID, agentFrom(r).ID)
			if err != nil {
				return nil, err
			}
			said := map[string]string{"new": "waiting", "done": "accepted", "no": "refused", "undone": "undone"}
			type one struct {
				Key     string          `json:"id"`
				Name    string          `json:"name"`
				Changes []module.Change `json:"changes"`
				State   string          `json:"state"`
				Failed  string          `json:"failed,omitempty"`
			}
			out := []one{}
			for _, x := range items {
				out = append(out, one{x.Key, x.Name, x.Changes, said[x.State], x.Failed})
			}
			return map[string]any{"things": out}, nil
		}}
}
