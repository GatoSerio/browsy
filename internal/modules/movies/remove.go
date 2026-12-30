package movies

import (
	"context"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// Films that go to the trash, with what is only theirs.

// What people and programs call the pictures of a film or a series.
var usualNames = append(append([]string{"movie", "tvshow", "banner", "logo", "clearlogo", "clearart", "landscape", "thumb", "disc", "season"}, posterNames...), backdropNames...)

func isUsual(name string) bool {
	return slices.Contains(usualNames, strings.ToLower(name)) || seasonPicture.MatchString(name)
}

// inFolder lists the videos, subtitles, pictures and .nfo files in a folder
// and those inside it.
func (l *library) inFolder(ctx context.Context, disk, dir string) (videos, rest []module.File, err error) {
	exts := []string{".nfo"}
	for _, e := range pictures {
		exts = append(exts, "."+e)
	}
	for e := range subtitles {
		exts = append(exts, "."+e)
	}
	for e := range video {
		exts = append(exts, "."+e)
	}
	files, err := l.Files(ctx, disk, dir, exts)
	for _, f := range files {
		if video[formatOf(f.Path)].kind != "" {
			videos = append(videos, f)
		} else {
			rest = append(rest, f)
		}
	}
	return videos, rest, err
}

// along lists what goes with a film: the files named after it and, if it is
// alone in its folder, those with the usual names and its trailers.
func (l *library) along(ctx context.Context, f *film, in folder) ([]string, error) {
	dir, own := dirOf(f.path), stem(path.Base(f.path))
	videos, rest, err := l.inFolder(ctx, f.disk, dir)
	if err != nil {
		return nil, err
	}
	var others []string // the names of the other films right there
	alone := dir != in.Path && f.kind == "Movie"
	for _, v := range videos {
		if v.Path != f.path && !isExtra(strings.TrimPrefix(v.Path, dir)) {
			alone = false
			if dirOf(v.Path) == dir {
				others = append(others, stem(path.Base(v.Path)))
			}
		}
	}
	mine := func(name string) bool {
		after, ok := cutPrefixFold(name, own)
		if !ok || after != "" && !strings.ContainsRune(".-", rune(after[0])) {
			return false
		}
		return !slices.ContainsFunc(others, func(o string) bool { // "Film.2" isn't Film's
			_, ok := cutPrefixFold(name, o)
			return ok && len(o) > len(own)
		})
	}
	var out []string
	for _, x := range append(videos, rest...) {
		name, sub := stem(path.Base(x.Path)), strings.TrimPrefix(strings.TrimPrefix(dirOf(x.Path), dir), "/")
		isVideo := video[formatOf(x.Path)].kind != ""
		top, _, _ := strings.Cut(sub, "/")
		inSubs := slices.Contains([]string{"subs", "subtitles"}, strings.ToLower(top))
		switch {
		case x.Path == f.path:
			continue
		case isVideo && !isExtra(strings.TrimPrefix(x.Path, dir)):
			continue
		case sub == "" && mine(name):
		case inSubs && (mine(name) || strings.EqualFold(path.Base(dirOf(x.Path)), own)):
		case alone && (isVideo || inSubs || sub == "" && (isUsual(name) || subtitles[formatOf(x.Path)].codec != "")):
		default:
			continue
		}
		out = append(out, x.Path)
	}
	return out, nil
}

// throwAway moves a film's file to the trash, and then what goes with it.
func (l *library) throwAway(r *http.Request, f *film, in folder) error {
	along, err := l.along(r.Context(), f, in)
	if err != nil {
		return err
	}
	if err := l.Trash(r, f.disk, f.path); err != nil {
		return err
	}
	// It is gone: the pages don't wait for the next look to say so.
	if _, err := l.DB().ExecContext(r.Context(), `UPDATE movies_films SET missing_since = ? WHERE id = ?`, time.Now().Unix(), f.id); err != nil {
		return err
	}
	dirs := []string{dirOf(f.path)}
	for _, p := range along {
		if err := l.Trash(r, f.disk, p); err != nil {
			slog.Warn("movies: not moved to the trash", "path", p, "err", err)
		}
		if d := dirOf(p); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) }) // the deepest first
	for _, d := range dirs {
		l.RemoveEmpty(r, f.disk, d, in.Path)
	}
	return nil
}

// sweep removes what is left of a series, or a season, without episodes: its
// pictures, and its folder if that is all there was.
func (l *library) sweep(r *http.Request, f *film, in folder) {
	if f.kind != "Episode" {
		return
	}
	e, ok := episodeIn(in.name(), strings.TrimPrefix(f.path, in.Path))
	if !ok || e.dir == "" {
		return
	}
	top := path.Join(in.Path, e.dir)
	for dir := dirOf(f.path); dir == top || strings.HasPrefix(dir, top+"/"); dir = dirOf(dir) {
		videos, rest, err := l.inFolder(r.Context(), f.disk, dir)
		if err != nil || len(videos) > 0 {
			return
		}
		for _, x := range rest {
			if subtitles[formatOf(x.Path)].codec == "" && isUsual(stem(path.Base(x.Path))) {
				if err := l.Trash(r, f.disk, x.Path); err != nil {
					slog.Warn("movies: not moved to the trash", "path", x.Path, "err", err)
				}
			}
		}
		l.RemoveEmpty(r, f.disk, dir, in.Path)
	}
}

// folderOf is the library folder a film is in.
func (l *library) folderOf(ctx context.Context) (func(*film) folder, error) {
	all, err := l.folders(ctx)
	return func(f *film) folder {
		for _, x := range all {
			if x.uid == f.folder {
				return x
			}
		}
		return folder{Disk: f.disk, Path: dirOf(f.path)}
	}, err
}

// passMarks gives a film the marks of another copy of it: what people saw,
// where they are, their favourites.
func (l *library) passMarks(ctx context.Context, from, to int64) error {
	if _, err := l.DB().ExecContext(ctx, `INSERT INTO movies_marks(user_id, film_id, position, seen, plays, played, favorite, want, stars, stars_at)
		SELECT user_id, ?, position, seen, plays, played, favorite, want, stars, stars_at FROM movies_marks WHERE film_id = ?
		ON CONFLICT (user_id, film_id) DO UPDATE SET
			position = CASE WHEN coalesce(excluded.played, 0) > coalesce(played, 0) THEN excluded.position ELSE position END,
			seen = max(seen, excluded.seen), plays = plays + excluded.plays, played = nullif(max(coalesce(played, 0), coalesce(excluded.played, 0)), 0),
			favorite = max(favorite, excluded.favorite), want = max(want, excluded.want),
			stars = CASE WHEN stars > 0 THEN stars ELSE excluded.stars END`, to, from); err != nil {
		return err
	}
	if _, err := l.DB().ExecContext(ctx, `UPDATE movies_diary SET film_id = ? WHERE film_id = ?`, to, from); err != nil {
		return err
	}
	_, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET locked = max(locked, (SELECT locked FROM movies_films WHERE id = ?)) WHERE id = ?`, from, to)
	return err
}
