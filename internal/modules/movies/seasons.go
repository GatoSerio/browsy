package movies

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// Telling those who follow a series that it goes on, or that it ends.

// seriesChange is what is new about a series since it was last asked about.
type seriesChange struct {
	ended  bool
	season int    // one that was announced
	begins string // the day a season starts, and which
	first  int
}

func (l *library) saidBefore(ctx context.Context, show int64, tmdb int) (*said, error) {
	var b string
	err := l.DB().QueryRowContext(ctx, `SELECT data FROM movies_online WHERE kind = 'tv' AND item = ? AND tmdb = ? AND form = ?`, show, tmdb, form).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	s := &said{}
	if err == nil {
		err = json.Unmarshal([]byte(b), s)
	}
	return s, err
}

func (s said) lastSeason() (n int) {
	for x := range s.All {
		n = max(n, x)
	}
	return n
}

func seriesNews(was, now said) (x seriesChange) {
	x.ended = now.Ended && !was.Ended
	if n, old := now.lastSeason(), was.lastSeason(); old > 0 && n > old {
		x.season = n
	}
	if n := now.Next; n.Episode == 1 && n.Season > 1 && n.Aired != "" && (was.Next.Season != n.Season || was.Next.Aired != n.Aired) && n.Aired >= time.Now().Format(time.DateOnly) {
		x.begins, x.first = n.Aired, n.Season
	}
	return x
}

func (l *library) tellSeries(ctx context.Context, show int64, x seriesChange) {
	if err := l.tellChange(ctx, show, x); err != nil && ctx.Err() == nil {
		slog.Warn("movies: notices", "err", err)
	}
}

func (l *library) tellChange(ctx context.Context, show int64, x seriesChange) error {
	if x == (seriesChange{}) {
		return nil
	}
	people, err := l.toldOf(ctx, `n.series`)
	if err != nil || len(people) == 0 {
		return err
	}
	var title, uid, disk, p string
	if err := l.DB().QueryRowContext(ctx, `SELECT s.title, s.uid, f.disk, f.path FROM movies_shows s JOIN movies_films f ON f.show_id = s.id WHERE s.id = ? AND f.missing_since IS NULL ORDER BY f.id DESC LIMIT 1`, show).Scan(&title, &uid, &disk, &p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	may, err := l.Readers(ctx, disk, p)
	if err != nil {
		return err
	}
	for _, who := range people {
		if !who.admin && !slices.Contains(may, who.user) {
			continue
		}
		if on, err := l.isFollowed(ctx, who.user, show); err != nil {
			return err
		} else if on {
			l.tellOne(ctx, who, []module.Notice{{Title: title, Body: x.say(who.Lang), Path: "/movies/i/" + uid, Tag: "movies about " + uid}})
		}
	}
	return nil
}

var monthsPT = strings.Fields("janeiro fevereiro março abril maio junho julho agosto setembro outubro novembro dezembro")

func (x seriesChange) say(lang string) string {
	pt := strings.HasPrefix(lang, "pt")
	in := func(en, por string, args ...any) string {
		if pt {
			en = por
		}
		return fmt.Sprintf(en, args...)
	}
	switch {
	case x.begins != "":
		day, _ := time.Parse(time.DateOnly, x.begins)
		return in("Season %d starts on %s", "A temporada %d começa a %s", x.first, in(day.Format("2 January 2006"), strconv.Itoa(day.Day())+" de "+monthsPT[day.Month()-1]+" de "+strconv.Itoa(day.Year())))
	case x.season > 0:
		return in("It was renewed: there will be a season %d", "Foi renovada: vai haver a temporada %d", x.season)
	}
	return in("It has ended: there will be no more episodes", "Terminou: não vai haver mais episódios")
}
