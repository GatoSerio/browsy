package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module"
)

// What every AI agent has, whatever its key lets it see (agents.go).

const mostAcross = 50 // of each kind, when asked everywhere

// commonTools get the tools the key has, to use them all at once.
func (s *Server) commonTools(theirs []module.Tool) []module.Tool {
	few := module.Schema{"type": "integer", "minimum": 1, "maximum": mostAcross, "description": "How many of each kind, 10 unless you say."}
	return []module.Tool{
		{Name: "status", Title: "Browsy, and what this key may see", Args: module.Object(module.Schema{}), Do: s.tellStatus,
			About: "Tells Browsy's version, what this key may see and what it isn't let into, when the disks were last looked through, and how many suggestions wait. Look here when something seems to be missing."},
		{Name: "search", Title: "Search everywhere", Args: module.Object(module.Schema{"text": module.Text("Words in a name, a title or who made it."), "limit": few}, "text"),
			About: "Looks for something in every part this key may see, and lists what was found by the tool that found it. To see more or narrow it down, use that tool.",
			Do:    func(r *http.Request, args json.RawMessage) (any, error) { return s.tellEverywhere(r, theirs, args) }},
		{Name: "recent", Title: "What is new, and what was used last", Args: module.Object(module.Schema{"limit": few}),
			About: "Lists in every part this key may see what came last and what the person opened, played, watched or read last.",
			Do:    func(r *http.Request, args json.RawMessage) (any, error) { return s.tellLately(r, theirs, args) }},
		s.suggestionsTool(),
		{Name: "suggestions_withdraw", Title: "Take suggestions back", Writes: true, Do: s.agentWithdraws,
			About: "Takes back a suggestion of yours, or some of the things in it, that still waits for an answer. What the person answered stays as it is.",
			Args: module.Object(module.Schema{"id": module.Schema{"type": "integer", "description": "The suggestion, from suggestions."},
				"things": module.List(module.Schema{"type": "string"}, "The ids of only these things in it.")}, "id")},
	}
}

func (s *Server) tellStatus(r *http.Request, _ json.RawMessage) (any, error) {
	ctx, u, a := r.Context(), userFrom(r), agentFrom(r)
	closed := slices.DeleteFunc(s.agentAreas(u), func(id string) bool { return slices.Contains(a.Areas, id) })
	open := slices.DeleteFunc(slices.Clone(a.Areas), func(id string) bool { return !slices.Contains(s.agentAreas(u), id) })
	scans, err := s.Index.Status(ctx)
	if err != nil {
		return nil, err
	}
	type look struct {
		Disk  string     `json:"disk"`
		State string     `json:"state"` // "scanning", "done" or "failed"
		Last  *time.Time `json:"lastLooked,omitempty"`
	}
	p, looks := s.permsFor(u), []look{}
	for _, d := range scans {
		if p.Visible(d.Disk) {
			looks = append(looks, look{d.Disk, d.Status, d.FinishedAt})
		}
	}
	live, _, some := s.Index.WatchInfo()
	var waiting, yours int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(x.agent_id = ?), 0) FROM suggestions x JOIN suggestion_items i ON i.suggestion_id = x.id WHERE x.user_id = ? AND i.state = 'new'`, a.ID, u.ID).Scan(&waiting, &yours); err != nil {
		return nil, err
	}
	out := map[string]any{
		"version": s.Version, "now": time.Now().Format(time.RFC3339),
		"key":   map[string]any{"name": a.Name, "maySee": open, "pictures": a.Pictures},
		"disks": looks, "changesSeenAtOnce": live && !some,
		"suggestionsWaiting": map[string]int{"all": waiting, "yours": yours},
	}
	if len(closed) > 0 || !a.Pictures {
		out["notLetInto"], out["toChangeThat"] = closed, "The person can, with the pencil beside this key in Account."
	}
	return out, nil
}

// across asks several tools the same. One that fails doesn't take the others
// with it.
func across(r *http.Request, t module.Tool, ask module.Schema) (any, error) {
	b, _ := json.Marshal(ask)
	v, err := doTool(r, t, b)
	if err == nil || r.Context().Err() != nil {
		return v, err
	}
	var no module.Refused
	if !errors.As(err, &no) {
		slog.Error("agent's tool", "tool", t.Name, "err", err)
		no = "something went wrong in Browsy"
	}
	return map[string]string{"error": string(no)}, nil
}

func ofEach(limit int) int {
	if limit <= 0 {
		return 10
	}
	return min(limit, mostAcross)
}

func (s *Server) tellEverywhere(r *http.Request, theirs []module.Tool, args json.RawMessage) (any, error) {
	var a struct {
		Text  string
		Limit int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Text) == "" {
		return nil, module.Refused("say what to look for")
	}
	out := map[string]any{}
	for _, t := range theirs {
		if !t.Finds {
			continue
		}
		v, err := across(r, t, module.Schema{"text": a.Text, "limit": ofEach(a.Limit)})
		if err != nil {
			return nil, err
		}
		out[t.Name] = v
	}
	return map[string]any{"found": out}, nil
}

func (s *Server) tellLately(r *http.Request, theirs []module.Tool, args json.RawMessage) (any, error) {
	var a struct{ Limit int }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	put := func(area, what string, v any) {
		if out[area] == nil {
			out[area] = map[string]any{}
		}
		out[area][what] = v
	}
	if slices.Contains(agentFrom(r).Areas, filesArea) {
		type used struct {
			File string    `json:"file"`
			Did  string    `json:"did"` // "opened", "uploaded" or "edited"
			At   time.Time `json:"at"`
		}
		list := []used{}
		for _, p := range s.recentPlaces(r.Context(), userFrom(r), ofEach(a.Limit)) {
			list = append(list, used{path.Join(p.Disk, p.Path), p.Action, p.At})
		}
		put(filesArea, "used", list)
	}
	for _, t := range theirs {
		area, _, _ := strings.Cut(t.Name, "_")
		for what, ask := range t.Lately {
			ask = maps.Clone(ask)
			ask["limit"] = ofEach(a.Limit)
			v, err := across(r, t, ask)
			if err != nil {
				return nil, err
			}
			put(area, what, v)
		}
	}
	return out, nil
}

// ---- suggestions ----

func (s *Server) agentWithdraws(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		ID     int64
		Things []string
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Things) > mostSuggested {
		return nil, module.Refused("at most 500 things at a time")
	}
	user, key := userFrom(r).ID, agentFrom(r).ID
	var there int
	if err := s.DB.QueryRowContext(r.Context(), `SELECT count(*) FROM suggestions WHERE id = ? AND user_id = ? AND agent_id = ?`, a.ID, user, key).Scan(&there); err != nil {
		return nil, err
	}
	if there == 0 {
		return nil, module.Refused("you have no such suggestion")
	}
	// Kept, but shown to nobody: the person may be accepting it right now.
	things, _ := json.Marshal(append([]string{}, a.Things...))
	res, err := s.DB.ExecContext(r.Context(), `UPDATE suggestion_items SET state = 'withdrawn', failed = '', changed_at = ?1 WHERE suggestion_id = ?2 AND state = 'new'
		AND (?3 = '[]' OR key IN (SELECT value FROM json_each(?3)))`, time.Now().Unix(), a.ID, string(things))
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.Jobs.Tell(user, jobs.Event{Type: "suggestions"})
	}
	return map[string]int64{"withdrawn": n}, nil
}

type checkCtx struct{}

// checking is a suggestion that is only tried.
type checking struct{ would []module.Suggested }

func checkOf(r *http.Request) *checking {
	c, _ := r.Context().Value(checkCtx{}).(*checking)
	return c
}

// checkable lets a tool that suggests be asked first what would come of it.
func checkable(t module.Tool) module.Tool {
	props := maps.Clone(t.Args["properties"].(module.Schema))
	props["check"] = module.Schema{"type": "boolean", "description": "Only tell what would be suggested and what left out, and put nothing before the person."}
	t.Args = maps.Clone(t.Args)
	t.Args["properties"] = props
	do := t.Do
	t.Do = func(r *http.Request, args json.RawMessage) (any, error) {
		var all map[string]json.RawMessage
		if json.Unmarshal(args, &all) != nil || all["check"] == nil {
			return do(r, args)
		}
		var check bool
		if json.Unmarshal(all["check"], &check) != nil {
			return nil, module.Refused("check is true or false")
		}
		delete(all, "check")
		args, _ = json.Marshal(all)
		if !check {
			return do(r, args)
		}
		c := &checking{would: []module.Suggested{}}
		v, err := do(r.WithContext(context.WithValue(r.Context(), checkCtx{}, c)), args)
		if err != nil {
			return nil, err
		}
		var said struct{ LeftOut json.RawMessage }
		b, err := json.Marshal(v)
		if err == nil {
			err = json.Unmarshal(b, &said)
		}
		return map[string]any{"wouldSuggest": c.would, "leftOut": said.LeftOut, "next": "Nothing was suggested yet. Send it again without check."}, err
	}
	return t
}
