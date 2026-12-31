package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module"
)

// moduleWork is what a module sees of its job (module.Work).
type moduleWork struct {
	s    *Server
	ctx  context.Context
	user int64
	j    *jobs.Job
}

func (h moduleHost) Queue(r *http.Request, lane, kind, title string, do func(module.Work) error) {
	user := userFrom(r).ID
	h.s.Jobs.SubmitIn(h.id+" "+lane, user, "m:"+h.id+":"+kind, title, func(ctx context.Context, j *jobs.Job) error {
		return do(moduleWork{h.s, ctx, user, j})
	})
}

func (w moduleWork) Steps(n int) { w.j.SetTotals(int64(n), 0) }
func (w moduleWork) Step()       { w.j.Add(0, true) }

var errLeft = errors.New("the person who asked for this can’t log in any more")

func (w moduleWork) Request() (*http.Request, error) {
	if err := w.ctx.Err(); err != nil {
		return nil, err
	}
	u := &auth.User{}
	dest, done := auth.UserDest(u)
	err := w.s.DB.QueryRowContext(w.ctx, `SELECT `+auth.UserCols+` FROM users u WHERE u.id = ? AND `+auth.Active("u"), w.user).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errLeft
	}
	if err != nil {
		return nil, err
	}
	done()
	return http.NewRequestWithContext(context.WithValue(w.ctx, userKey, u), "POST", "/", nil)
}
