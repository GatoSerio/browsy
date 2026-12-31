package movies

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/GatoSerio/browsy/internal/module/works"
)

// Long work on the library goes on in Browsy's queue (module/works).

const (
	workOrder = "order"
	workClean = "clean"
)

var workKinds = map[string]works.Kind{
	workOrder: {Title: "Put films and episodes in order", Lane: "changes"},
	workClean: {Title: "Make room: films to the trash", Lane: "changes"},
}

// step is one thing to do; key is how the page knows it.
type step struct {
	key string
	do  func(c *call) error
}

func (c *call) queue(kind string, steps []step) int {
	l, out := c.library, []works.Step{}
	for _, s := range steps {
		out = append(out, works.Step{Key: s.key, Do: func(r *http.Request) error {
			c := &call{library: l, r: r, q: url.Values{}, user: l.User(r)}
			if !c.user.Admin { // any more
				return works.Stop{Err: works.Say("admins only")}
			}
			return s.do(c)
		}})
	}
	return c.works.Add(c.r, c.user.ID, kind, out, func(context.Context) error { l.changed(); return nil })
}

// workNow is what of one kind waits and what failed, for its page.
func (c *call) workNow() (any, error) {
	now, ok := c.works.Now(c.user.ID, c.q.Get("kind"))
	if !ok {
		return nil, refused(http.StatusBadRequest)
	}
	return now, nil
}

// picked are the films chosen from a list that may be longer than what was
// shown: Only these, or all that are ready but Except. Also are those that
// aren't chosen unless someone says so.
type picked struct {
	Only   []string `json:"only"`
	Except []string `json:"except"`
	Also   []string `json:"also"`
}

func (p picked) has(id string, ready bool) bool {
	if p.Only != nil {
		return slices.Contains(p.Only, id)
	}
	return ready && !slices.Contains(p.Except, id) || slices.Contains(p.Also, id)
}
