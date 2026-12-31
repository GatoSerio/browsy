package music

import (
	"context"
	"errors"
	"net/http"

	"github.com/GatoSerio/browsy/internal/module/works"
)

// Long work on the library goes on in Browsy's queue (module/works).

const (
	workCopies = "copies"
	workInside = "inside"
	workNames  = "names"
	workSave   = "save"
	workAlbums = "look-albums"
	workLyrics = "look-lyrics"
)

// Looking up takes hours, mostly waiting for an answer: it has its own lanes.
var workKinds = map[string]works.Kind{
	workCopies: {Title: "Songs that are there twice, to the trash", Lane: "changes"},
	workInside: {Title: "Save details inside the songs", Lane: "changes"},
	workNames:  {Title: "Write names in one way", Lane: "changes"},
	workSave:   {Title: "Save the details found", Lane: "changes"},
	workAlbums: {Title: "Look up covers, years and genres", Lane: workAlbums},
	workLyrics: {Title: "Look up lyrics", Lane: workLyrics},
}

// step is one thing to do; key is how the page knows it.
type step struct {
	key string
	do  func(c *call) error
}

func (c *call) queue(kind string, steps []step, between func(context.Context) error) int {
	l, out := c.library, []works.Step{}
	for _, s := range steps {
		out = append(out, works.Step{Key: s.key, Do: func(r *http.Request) error {
			c := &call{library: l, r: r, q: r.URL.Query()}
			if err := c.scope(); err != nil {
				return err
			}
			return s.do(c)
		}})
	}
	return c.works.Add(c.r, c.user.ID, kind, out, between)
}

// said is what an error says to people, if it is meant for them.
func said(err error) (string, bool) {
	var no sayNo
	var not apiError
	return err.Error(), errors.As(err, &no) || errors.As(err, &not)
}

// workNow is what of one kind waits and what failed, for its page.
func (c *call) workNow() (any, error) {
	now, ok := c.works.Now(c.user.ID, c.q.Get("kind"))
	if !ok {
		return nil, sayNo{http.StatusBadRequest, "not understood"}
	}
	return now, nil
}
