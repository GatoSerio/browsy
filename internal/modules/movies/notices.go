package movies

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
)

// Telling people of what is new: the episodes of the series they follow and,
// if they want, the films. On their devices (Host.Tell) and by e-mail.

// TellAfter is how long nothing new must have come before anyone is told, for
// a season to be one notice and not ten. Tests shorten it.
var TellAfter = 10 * time.Minute

const (
	tellAtMost = time.Hour          // it waits no longer than this
	tellEvery  = time.Minute        //
	oldNews    = 3 * 24 * time.Hour // a file older than this was only found now
	mostTold   = 4                  // more than this at once are one notice
)

type notices struct {
	Episodes bool   `json:"episodes"`
	Films    bool   `json:"films"`
	Series   bool   `json:"series"` // one they follow is renewed, or ends
	Mail     bool   `json:"mail"`
	Lang     string `json:"lang"`
}

func (c *call) noticesGet() (any, error) {
	var n notices
	var mail string
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT coalesce(n.episodes, 0), coalesce(n.films, 0), coalesce(n.series, 0), coalesce(n.mail, 0), coalesce(n.lang, ''), u.email FROM users u LEFT JOIN movies_notices n ON n.user_id = u.id WHERE u.id = ?`, c.user.ID).
		Scan(&n.Episodes, &n.Films, &n.Series, &n.Mail, &n.Lang, &mail)
	return obj{"episodes": n.Episodes, "films": n.Films, "series": n.Series, "mail": n.Mail, "address": mail, "canMail": c.MailFrom(c.r.Context()) != ""}, err
}

func (c *call) noticesPut() (any, error) {
	var n notices
	if err := readBody(c.r, &n); err != nil {
		return nil, err
	}
	if len(n.Lang) > 10 {
		return nil, refused(http.StatusBadRequest)
	}
	if _, err := c.DB().ExecContext(c.r.Context(), `INSERT INTO movies_notices(user_id, episodes, films, series, mail, lang) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET episodes = excluded.episodes, films = excluded.films, series = excluded.series, mail = excluded.mail, lang = excluded.lang`, c.user.ID, n.Episodes, n.Films, n.Series, n.Mail, n.Lang); err != nil {
		return nil, err
	}
	return c.noticesGet()
}

// follows: the person said so or, if they said nothing, they watch it, like
// it or mean to watch it. s is the series, u the person.
const follows = `coalesce((SELECT coalesce(x.follow, CASE WHEN x.favorite OR x.want THEN 1 END) FROM movies_show_marks x WHERE x.show_id = %[1]s AND x.user_id = %[2]s),
	EXISTS (SELECT 1 FROM movies_marks y JOIN movies_films z ON z.id = y.film_id WHERE z.show_id = %[1]s AND y.user_id = %[2]s AND (y.seen OR y.position > 0)))`

func (l *library) isFollowed(ctx context.Context, user, show int64) (on bool, err error) {
	err = l.DB().QueryRowContext(ctx, `SELECT `+fmt.Sprintf(follows, "?1", "?2"), show, user).Scan(&on)
	return on, err
}

func (c *call) webFollow() (any, error) {
	var req struct {
		On bool `json:"on"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	s, err := c.theShow()
	if err != nil {
		return nil, err
	}
	_, err = c.DB().ExecContext(c.r.Context(), `INSERT INTO movies_show_marks(user_id, show_id, follow) VALUES (?, ?, ?)
		ON CONFLICT (user_id, show_id) DO UPDATE SET follow = excluded.follow`, c.user.ID, s.id, req.On)
	return obj{"ok": true}, err
}

// ---- what is new ----

type news struct {
	id, show         int64
	uid, disk, path  string
	title, showTitle string
	showUID          string
	year             int
	season, episode  int
	last             int
}

func (l *library) tellNews(ctx context.Context) {
	if err := l.tellRound(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("movies: notices", "err", err)
	}
}

func (l *library) tellRound(ctx context.Context) error {
	s, err := l.setting(ctx, "told")
	if err != nil {
		return err
	}
	told, _ := strconv.ParseInt(s, 10, 64)
	all, newest, oldest, upTo, err := l.newsSince(ctx, told)
	if err != nil || upTo == told {
		return err
	}
	now := time.Now()
	if now.Sub(time.Unix(newest, 0)) < TellAfter && now.Sub(time.Unix(oldest, 0)) < tellAtMost {
		return nil // more may be on its way
	}
	// Before anyone is told: better once too few than again and again.
	if err := l.set(ctx, "told", strconv.FormatInt(upTo, 10)); err != nil {
		return err
	}
	if len(all) == 0 {
		return nil
	}
	return l.tellPeople(ctx, all)
}

// newsSince are the films and episodes that came after one, without other
// copies of what was here already.
func (l *library) newsSince(ctx context.Context, told int64) (out []news, newest, oldest, upTo int64, err error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT f.id, coalesce(f.show_id, 0), f.uid, f.disk, f.path, f.title, coalesce(s.title, ''), coalesce(s.uid, ''), f.year, f.season, f.episode, f.episode_to, f.added_at,
			EXISTS (SELECT 1 FROM movies_films o WHERE o.id < f.id AND CASE WHEN f.show_id IS NULL
				THEN o.show_id IS NULL AND (o.year = f.year AND o.sort_title = f.sort_title OR json_extract(o.ids, '$.Tmdb') = json_extract(f.ids, '$.Tmdb'))
				ELSE o.show_id = f.show_id AND f.episode > 0 AND o.season = f.season AND f.episode BETWEEN o.episode AND max(o.episode, o.episode_to) END)
		FROM movies_films f LEFT JOIN movies_shows s ON s.id = f.show_id WHERE f.id > ? AND f.missing_since IS NULL ORDER BY s.sort_title, f.season, f.episode, f.sort_title`, told)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	defer rows.Close()
	upTo = told
	old := time.Now().Add(-oldNews).Unix()
	for rows.Next() {
		var n news
		var added int64
		var copied bool
		if err := rows.Scan(&n.id, &n.show, &n.uid, &n.disk, &n.path, &n.title, &n.showTitle, &n.showUID, &n.year, &n.season, &n.episode, &n.last, &added, &copied); err != nil {
			return nil, 0, 0, 0, err
		}
		upTo = max(upTo, n.id)
		if added < old || copied {
			continue
		}
		newest = max(newest, added)
		if oldest == 0 || added < oldest {
			oldest = added
		}
		out = append(out, n)
	}
	return out, newest, oldest, upTo, rows.Err()
}

type told struct {
	notices
	user  int64
	admin bool
	mail  string
}

// toldOf are the people who want some of the notices.
func (l *library) toldOf(ctx context.Context, want string) ([]told, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT u.id, u.role = 'admin', u.email, n.episodes, n.films, n.mail, n.lang FROM movies_notices n JOIN users u ON u.id = n.user_id WHERE (`+want+`) AND `+auth.Active("u"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var people []told
	for rows.Next() {
		var p told
		if err := rows.Scan(&p.user, &p.admin, &p.mail, &p.Episodes, &p.Films, &p.Mail, &p.Lang); err != nil {
			return nil, err
		}
		people = append(people, p)
	}
	return people, rows.Err()
}

func (l *library) tellPeople(ctx context.Context, all []news) error {
	people, err := l.toldOf(ctx, `n.episodes OR n.films`)
	if err != nil || len(people) == 0 {
		return err
	}
	may := map[int64][]int64{} // who can open each file, besides admins
	for _, n := range all {
		if may[n.id], err = l.Readers(ctx, n.disk, n.path); err != nil {
			return err
		}
	}
	for _, p := range people {
		var mine []news
		for _, n := range all {
			if !p.admin && !slices.Contains(may[n.id], p.user) {
				continue
			}
			if n.show == 0 {
				if p.Films {
					mine = append(mine, n)
				}
				continue
			}
			if !p.Episodes {
				continue
			}
			on, err := l.isFollowed(ctx, p.user, n.show)
			if err != nil {
				return err
			}
			if on {
				mine = append(mine, n)
			}
		}
		l.tellOne(ctx, p, noticesOf(mine, p.Lang))
	}
	return nil
}

func (l *library) tellOne(ctx context.Context, p told, all []module.Notice) {
	if len(all) == 0 {
		return
	}
	send := all
	if len(all) > mostTold {
		var names []string
		for _, n := range all {
			names = append(names, n.Title)
		}
		send = []module.Notice{{Title: sayNew(p.Lang, "many", len(all)), Body: strings.Join(names, ", "), Path: "/movies", Tag: "movies"}}
	}
	for _, n := range send {
		n.Title, n.Body = clean(n.Title, 200), clean(n.Body, 500)
		if _, err := l.Tell(ctx, p.user, n); err != nil {
			slog.Warn("movies: notice", "err", err)
		}
	}
	if !p.Mail || p.mail == "" || l.MailFrom(ctx) == "" {
		return
	}
	var lines []string
	for _, n := range all {
		lines = append(lines, n.Title+"\n"+n.Body)
	}
	subject := all[0].Title + ": " + all[0].Body
	if len(all) > 1 {
		subject = sayNew(p.Lang, "many", len(all))
	}
	if err := l.Mail(ctx, p.mail, clean(subject, 150), strings.Join(lines, "\n\n"), nil); err != nil {
		slog.Warn("movies: notice by e-mail", "err", err)
	}
}

// noticesOf makes one for each series and each film.
func noticesOf(all []news, lang string) (out []module.Notice) {
	of := map[int64][]news{}
	for _, n := range all {
		if n.show != 0 {
			of[n.show] = append(of[n.show], n)
		}
	}
	for _, n := range all {
		if n.show == 0 {
			title := n.title
			if n.year > 0 {
				title += " (" + strconv.Itoa(n.year) + ")"
			}
			out = append(out, module.Notice{Title: title, Body: sayNew(lang, "film", 1), Path: "/movies/i/" + n.uid, Tag: "movies " + n.uid})
			continue
		}
		eps := of[n.show]
		if len(eps) == 0 {
			continue // told with the first
		}
		delete(of, n.show)
		body := sayNew(lang, "episodes", len(eps))
		if len(eps) == 1 {
			body = strings.Trim(n.code(lang)+" · "+n.title, " ·")
		}
		out = append(out, module.Notice{Title: n.showTitle, Body: body, Path: "/movies/i/" + n.showUID, Tag: "movies " + n.showUID})
	}
	return out
}

func (n news) code(lang string) string {
	if n.episode == 0 {
		return sayNew(lang, "episode", 1)
	}
	season := "S"
	if strings.HasPrefix(lang, "pt") {
		season = "T"
	}
	code := season + strconv.Itoa(n.season) + " E" + strconv.Itoa(n.episode)
	if n.last > n.episode {
		code += "–" + strconv.Itoa(n.last)
	}
	return code
}

// sayNew is what a notice says, in the languages of the web app.
func sayNew(lang, what string, n int) string {
	pt := strings.HasPrefix(lang, "pt")
	s := map[string][2]string{
		"film":     {"New film", "Novo filme"},
		"episode":  {"New episode", "Novo episódio"},
		"episodes": {"%d new episodes", "%d novos episódios"},
		"many":     {"%d new films and series", "%d novidades em Filmes"},
	}[what][map[bool]int{false: 0, true: 1}[pt]]
	if strings.Contains(s, "%d") {
		return fmt.Sprintf(s, n)
	}
	return s
}
