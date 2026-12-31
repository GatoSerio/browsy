package movies

import (
	"cmp"
	"context"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module/works"
)

// Making room: what was seen, and nobody holds on to, can go to the trash.
// Only an admin does it, and only by hand.

// held is what people did with a film, all together: nobody is named.
type held struct {
	seen, waiting         int
	last                  int64
	going, favorite, want bool
	locked                bool
}

func (l *library) heldAll(ctx context.Context) (map[int64]*held, error) {
	out := map[int64]*held{}
	rows, err := l.DB().QueryContext(ctx, `SELECT f.id, f.locked OR coalesce(s.locked, 0), coalesce(SUM(m.seen), 0), coalesce(MAX(m.position > 0), 0), coalesce(MAX(m.favorite), 0), coalesce(MAX(m.want), 0), coalesce(MAX(m.played), 0)
		FROM movies_films f LEFT JOIN movies_shows s ON s.id = f.show_id LEFT JOIN movies_marks m ON m.film_id = f.id AND m.user_id IN (SELECT u.id FROM users u WHERE `+auth.Active("u")+`)
		WHERE f.missing_since IS NULL GROUP BY f.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		h := &held{}
		if err := rows.Scan(&id, &h.locked, &h.seen, &h.going, &h.favorite, &h.want, &h.last); err != nil {
			return nil, err
		}
		out[id] = h
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	// Whole series that someone likes, or means to watch.
	if err := l.eachPair(ctx, `SELECT f.id, x.want FROM movies_show_marks x JOIN movies_films f ON f.show_id = x.show_id JOIN users u ON u.id = x.user_id
		WHERE (x.favorite OR x.want) AND `+auth.Active("u"), func(id, want int64) {
		if h := out[id]; h != nil {
			h.favorite, h.want = h.favorite || want == 0, h.want || want == 1
		}
	}); err != nil {
		return nil, err
	}
	// Someone in the middle of a series hasn't got to this episode yet.
	err = l.eachPair(ctx, `SELECT f.id, COUNT(*) FROM movies_films f
		JOIN (SELECT DISTINCT e.show_id, m.user_id FROM movies_marks m JOIN movies_films e ON e.id = m.film_id JOIN users u ON u.id = m.user_id WHERE (m.seen OR m.position > 0) AND e.show_id IS NOT NULL AND `+auth.Active("u")+`) w ON w.show_id = f.show_id
		LEFT JOIN movies_marks m ON m.film_id = f.id AND m.user_id = w.user_id
		WHERE NOT coalesce(m.seen, 0) GROUP BY f.id`, func(id, n int64) {
		if h := out[id]; h != nil {
			h.waiting = int(n)
		}
	})
	return out, err
}

func (l *library) eachPair(ctx context.Context, q string, fn func(a, b int64)) error {
	rows, err := l.DB().QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		fn(a, b)
	}
	return rows.Err()
}

// why is what keeps a seen film here; "" if nothing does.
func (h *held) why(before int64) string {
	switch {
	case h.locked:
		return "locked"
	case h.favorite:
		return "favorite"
	case h.want:
		return "want"
	case h.going:
		return "going"
	case h.waiting > 0:
		return "waiting"
	case h.last > before:
		return "recent"
	}
	return ""
}

// canGo are the films that were seen and nothing keeps, and how many are kept
// for each reason.
func (c *call) canGo(days int) (out []*film, all map[int64]*held, kept map[string]int, err error) {
	films, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, nil, nil, err
	}
	if all, err = c.heldAll(c.r.Context()); err != nil {
		return nil, nil, nil, err
	}
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	kept = map[string]int{}
	for _, f := range films {
		h := all[f.id]
		if h == nil || h.seen == 0 {
			continue
		}
		if why := h.why(before); why != "" {
			kept[why]++
		} else {
			out = append(out, f)
		}
	}
	return out, all, kept, nil
}

func (c *call) cleanDays() int {
	n, err := strconv.Atoi(c.q.Get("days"))
	if err != nil {
		return 7
	}
	return min(max(n, 0), 3650)
}

func (c *call) cleanList() (any, error) {
	films, all, kept, err := c.canGo(c.cleanDays())
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, f := range films {
		o, h := f.card(), all[f.id]
		o["size"], o["by"], o["last"], o["path"] = f.size, h.seen, h.last, f.disk+"/"+f.path
		out = append(out, o)
	}
	return obj{"films": out, "kept": kept}, nil
}

// cleanGo moves films to the trash, those that may still go: someone may have
// begun one since the list was shown.
func (c *call) cleanGo() (any, error) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	days := c.cleanDays()
	may, asked := map[string]*film{}, time.Time{}
	steps := []step{}
	for _, id := range req.IDs {
		steps = append(steps, step{id, func(c *call) error {
			if time.Since(asked) > cleanLook {
				films, _, _, err := c.canGo(days)
				if err != nil {
					return err
				}
				asked = time.Now()
				clear(may)
				for _, f := range films {
					may[f.uid] = f
				}
			}
			f := may[plainID(id)]
			if f == nil {
				return nil // it stays, and the page says why
			}
			return c.cleanOne(f)
		}})
	}
	return obj{"n": c.queue(workClean, steps)}, nil
}

// cleanLook is how long what may go is taken as true.
const cleanLook = 5 * time.Second

func (c *call) cleanOne(f *film) error {
	in, err := c.folderOf(c.r.Context())
	if err != nil {
		return err
	}
	// Begun, it is done whole, even if the person stops it now.
	c.r = c.r.WithContext(context.WithoutCancel(c.r.Context()))
	d := done{}
	if !d.throw(c, f, in(f)) {
		return works.Say(d.Failed[0].Why)
	}
	c.sweep(c.r, f, in(f))
	c.Audit(c.r, "movies_clean", f.disk, f.path, obj{"bytes": f.size})
	return nil
}

// lock keeps a film or a series from ever being offered there.
func (c *call) lock() (any, error) {
	var req struct {
		On bool `json:"on"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	f, err := c.any()
	if err != nil {
		return nil, err
	}
	table, id := "movies_films", f.id
	if f.path == "" {
		table, id = "movies_shows", f.show.id
	}
	_, err = c.DB().ExecContext(c.r.Context(), `UPDATE `+table+` SET locked = ? WHERE id = ?`, req.On, id)
	return obj{"ok": true}, err
}

func (l *library) isLocked(ctx context.Context, f *film) (on bool, err error) {
	q, id := `SELECT f.locked OR coalesce(s.locked, 0) FROM movies_films f LEFT JOIN movies_shows s ON s.id = f.show_id WHERE f.id = ?`, f.id
	if f.path == "" {
		q, id = `SELECT locked FROM movies_shows WHERE id = ?`, f.show.id
	}
	err = l.DB().QueryRowContext(ctx, q, id).Scan(&on)
	return on, err
}

func (l *library) keepRoutes(r chi.Router) {
	r.Get("/tidy", l.fromWeb((*call).tidyAll))
	r.Get("/tidy/{lack}", l.fromWeb((*call).tidyList))
	r.Post("/fine", l.fromWeb((*call).tidyFine))
	r.Post("/copies", l.fromWeb((*call).copiesKeep))
	r.Get("/clean", l.fromWeb((*call).cleanList))
	r.Post("/clean", l.fromWeb((*call).cleanGo))
	r.Put("/item/{id}/lock", l.fromWeb((*call).lock))
}
