package movies

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// Links for people without an account, to a film, an episode, a season or a
// series: they watch, and download. A series is shown as it is when the link
// is opened, and only with what the one who made the link may still share.

type linked struct {
	of    *film // what the link is to
	files []*film
}

func (c *call) linked(item string) (*linked, error) {
	item = plainID(item)
	films, err := c.filmsOf(c.r, `f.uid = ?`, item)
	if err != nil {
		return nil, err
	}
	x := &linked{files: films}
	if len(films) > 0 {
		x.of = films[0]
	} else {
		shows, err := c.showsOf(c.r, `s.uid = ?`, item)
		if err != nil {
			return nil, err
		}
		where, args := `f.show_id = ?`, []any{}
		if len(shows) > 0 {
			x.of = shows[0]
		} else if x.of, err = c.seasonBy(item); err != nil {
			return nil, err
		} else {
			where += ` AND f.season = ?`
		}
		if args = append(args, x.of.show.id); x.of.kind == "Season" {
			args = append(args, x.of.season)
		}
		if x.files, err = c.filmsOf(c.r, where, args...); err != nil {
			return nil, err
		}
	}
	may, _ := c.Linkable(c.r)
	var out []*film
	for _, f := range x.files {
		if may(f.disk, f.path) {
			out = append(out, f)
		}
	}
	if x.files = out; len(out) == 0 {
		return nil, module.ErrNoLink
	}
	return x, nil
}

func (x *linked) name() string {
	switch f := x.of; f.kind {
	case "Season":
		return f.show.title + " – " + f.title
	case "Episode":
		return f.show.title + " – " + f.title
	default:
		return f.title
	}
}

// linkedName is module.Running.Linked.
func (l *library) linkedName(r *http.Request, item string) (string, error) {
	x, err := (&call{library: l, r: r, user: l.User(r)}).linked(item)
	if err == error(notFound) {
		return "", fs.ErrNotExist
	}
	if err != nil {
		return "", err
	}
	return x.name(), nil
}

func (l *library) linkRoutes(r chi.Router) {
	serve := func(f func(*call) error) http.HandlerFunc {
		return l.fromWeb(func(c *call) (any, error) {
			err := f(c)
			if errors.Is(err, module.ErrNoLink) || errors.Is(err, fs.ErrNotExist) {
				err = notFound
			}
			return sent1, err
		})
	}
	r.Get("/", serve((*call).linkShow))
	r.Get("/from/{id}", serve(func(c *call) error {
		if _, err := c.linkOne(); err != nil {
			return err
		}
		v, err := c.liveFrom()
		if err == nil {
			c.JSON(c.w, http.StatusOK, v)
		}
		return err
	}))
	for p, f := range map[string]func(*call) error{
		"/file/{id}": (*call).linkFile, "/picture/{id}/{kind}": (*call).linkPicture,
		"/live/{id}": func(c *call) error { return c.ifLinked((*call).live) }, "/subtitle/{id}/{n}": func(c *call) error { return c.ifLinked((*call).webSubtitle) },
	} {
		r.Get(p, serve(f))
		r.Head(p, serve(f))
	}
}

// linkOne is the film a request asks for, if the link has it.
func (c *call) linkOne() (*film, error) {
	x, err := c.linked(c.Link(c.r))
	if err != nil {
		return nil, err
	}
	id := plainID(chi.URLParam(c.r, "id"))
	for _, f := range x.files {
		if f.uid == id {
			return f, nil
		}
	}
	return nil, notFound
}

func (c *call) ifLinked(f func(*call) error) error {
	if _, err := c.linkOne(); err != nil {
		return err
	}
	return f(c)
}

// linkCard is what a stranger is told: nothing of who made the link.
func linkCard(f *film) obj {
	o := obj{"id": f.uid, "kind": f.kind, "title": f.title}
	if f.kind == "Episode" {
		o["season"], o["episode"], o["show"], o["plot"] = f.season, f.episode, f.show.title, f.plot
		if f.unnamed {
			o["title"] = ""
		}
	}
	return o
}

func (c *call) linkShow() error {
	x, err := c.linked(c.Link(c.r))
	if err != nil {
		return err
	}
	f := x.of
	o := linkCard(f)
	o["name"], o["plot"], o["year"], o["genres"], o["tagline"] = x.name(), f.plot, f.year, f.genres, f.tagline
	files := []obj{}
	for _, f := range x.files {
		y := linkCard(f)
		y["size"], y["seconds"] = f.size, f.seconds
		if y["file"], err = c.playable(f); err != nil {
			return err
		}
		files = append(files, y)
	}
	o["files"] = files
	c.w.Header().Set("Cache-Control", "no-store")
	c.JSON(c.w, http.StatusOK, o)
	return nil
}

func (c *call) linkFile() error {
	f, err := c.linkOne()
	if err != nil {
		return err
	}
	if c.q.Get("download") == "1" {
		c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(f.path)}))
		if c.r.Header.Get("Range") == "" && c.r.Method == http.MethodGet {
			c.LinkDownloaded(c.r)
		}
	}
	if err = c.sendFilm(c.w, c.r, f); err != nil {
		c.w.Header().Del("Content-Disposition")
	}
	return err
}

// linkPicture sends a picture of one of the link's films, or of what it is to.
func (c *call) linkPicture() error {
	x, err := c.linked(c.Link(c.r))
	if err != nil {
		return err
	}
	f := x.of
	if id := plainID(chi.URLParam(c.r, "id")); id != f.uid {
		if f, err = c.linkOne(); err != nil {
			return err
		}
	}
	size := "600"
	disk, p := f.disk, f.backdrop
	if chi.URLParam(c.r, "kind") == "backdrop" {
		if size = "1600"; p == "" && f.kind != "Movie" {
			disk, p = f.show.disk, f.show.backdrop
		}
	} else if disk, p, err = c.posterOf(f); err != nil {
		return err
	}
	if p == "" {
		return notFound
	}
	return c.sendPicture(c.w, c.r, disk, p, size)
}
