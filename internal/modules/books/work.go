package books

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/GatoSerio/browsy/internal/module/works"
)

// Long work on the library goes on in Browsy's queue (module/works).

const (
	workDoubles = "duplicates"
	workTidy    = "tidy"
	workBeside  = "beside"
	workInside  = "inside"
	workLook    = "look"
	workSave    = "save"
)

var workKinds = map[string]works.Kind{
	workDoubles: {Title: "Books that are there twice, to the trash", Lane: "changes"},
	workTidy:    {Title: "Put books in their place", Lane: "changes"},
	workBeside:  {Title: "Save details beside the books", Lane: "changes"},
	workInside:  {Title: "Save details inside the books", Lane: "changes"},
	workSave:    {Title: "Save the details found for books", Lane: "changes"},
	workLook:    {Title: "Look up details of books", Lane: workLook}, // hours, and mostly waiting for an answer
}

const (
	saidChanged works.Say = "It changed since the list was made"
	saidDenied  works.Say = "You can't change it"
)

// queue does steps in the background, and answers how many were added.
func (l *library) queue(w http.ResponseWriter, r *http.Request, kind string, steps []works.Step) {
	for i, s := range steps {
		steps[i].Do = func(r *http.Request) error {
			if !l.User(r).Admin { // any more
				return works.Stop{Err: works.Say("admins only")}
			}
			return s.Do(r)
		}
	}
	var between func(context.Context) error
	if kind != workLook && kind != workSave { // these change no files
		between = func(context.Context) error { l.changed(); return nil }
	}
	l.JSON(w, http.StatusOK, map[string]int{"n": l.works.Add(r, l.User(r).ID, kind, steps, between)})
}

func (l *library) workNow(w http.ResponseWriter, r *http.Request) {
	now, ok := l.works.Now(l.User(r).ID, r.URL.Query().Get("kind"))
	if !ok {
		l.Fail(w, http.StatusBadRequest, "not understood")
		return
	}
	l.JSON(w, http.StatusOK, now)
}

// picked are the files chosen from a list that may be longer than what was
// shown: Only these, or all that are ready but Except. Also are those that
// aren't chosen unless someone says so.
type picked struct {
	Only   []int64 `json:"only"`
	Except []int64 `json:"except"`
	Also   []int64 `json:"also"`
}

func (p picked) has(id int64, ready bool) bool {
	if p.Only != nil {
		return slices.Contains(p.Only, id)
	}
	return ready && !slices.Contains(p.Except, id) || slices.Contains(p.Also, id)
}

// gone are steps for those that were chosen by hand and aren't on the list
// any more: they only say so.
func (p picked) gone(steps []works.Step, listed func(id int64) bool) []works.Step {
	for _, id := range slices.Concat(p.Only, p.Also) {
		if !listed(id) {
			steps = append(steps, works.Step{Key: itoa(id), Do: func(*http.Request) error { return saidChanged }})
		}
	}
	return steps
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
