package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/module"
)

// The same song more than once: an MP3 beside a FLAC, or one on an album
// and on a collection. An admin chooses what stays; the rest goes to the
// trash, never further, and what people had in it passes to the one that
// stays.

const (
	copySame   = "same"   // on the same album, in the same place
	copyAlbums = "albums" // on different ones: often both are wanted
	copyApart  = "copy"   // in music_apart
	copyWithin = 2        // seconds that two of one song may differ
	copyShown  = 100
)

type copyFile struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Year     int     `json:"year,omitempty"`
	Track    int     `json:"track,omitempty"`
	Disc     int     `json:"disc,omitempty"`
	Seconds  float64 `json:"seconds"`
	Format   string  `json:"format"`
	Bitrate  int     `json:"bitrate,omitempty"`
	Bits     int     `json:"bits,omitempty"`
	Rate     int     `json:"rate,omitempty"`
	Size     int64   `json:"size"`
	Disk     string  `json:"disk"`
	Path     string  `json:"path"`
	Cover    string  `json:"cover,omitempty"`
	Words    bool    `json:"words,omitempty"`
	Audience int     `json:"audience"` // a number that files the same people can open share
	Locked   bool    `json:"locked,omitempty"`

	id, mtime int64
	album     string
	lrc       string
}

type copies struct {
	Why   string      `json:"why"`
	Key   string      `json:"key"` // to say that they aren't the same
	Songs []*copyFile `json:"songs"`
}

// better puts the one that sounds best first.
func better(a, b *copyFile) int {
	named := func(x *copyFile) int { // what is called a copy comes after
		if module.CopyNamed(x.Path) {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(min(b.Bits, 1), min(a.Bits, 1)), cmp.Compare(b.Bits, a.Bits), cmp.Compare(b.Rate*min(b.Bits, 1), a.Rate*min(a.Bits, 1)),
		cmp.Compare(b.Bitrate, a.Bitrate), cmp.Compare(b.Size, a.Size), named(a)-named(b), cmp.Compare(a.id, b.id))
}

// onePlace: they can be one song of an album. "Intro" can be on each disc.
func onePlace(a, b *copyFile) bool {
	return a.album == b.album && (a.Track == 0 || b.Track == 0 || a.Track == b.Track) && (a.Disc == 0 || b.Disc == 0 || a.Disc == b.Disc)
}

const copyCols = `SELECT f.id, f.title, f.artist, f.album, f.year, f.track, f.disc, f.duration, f.bitrate, f.bits, f.rate, f.size, f.mtime, f.disk, f.path, f.art, f.picture, f.album_key, f.lrc, f.words
	FROM music_songs f WHERE `

func (c *call) copyFiles(q string, args ...any) ([]*copyFile, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*copyFile
	for rows.Next() {
		x := &copyFile{}
		var art, picture int64
		var words bool
		if err := rows.Scan(&x.id, &x.Title, &x.Artist, &x.Album, &x.Year, &x.Track, &x.Disc, &x.Seconds, &x.Bitrate, &x.Bits, &x.Rate, &x.Size, &x.mtime, &x.Disk, &x.Path, &art, &picture, &x.album, &x.lrc, &words); err != nil {
			return nil, err
		}
		x.ID, x.Format, x.Words, x.Album = strconv.FormatInt(x.id, 10), strings.ToUpper(strings.TrimPrefix(path.Ext(x.Path), ".")), words || x.lrc != "", named(x.Album, unknownAlbum)
		if art > 0 {
			x.Cover = artID(art, picture)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// name is its artist and title, read in one way.
func (x *copyFile) name() string { return fold(x.Artist) + "|" + fold(x.Title) }

func (c *call) copies() ([]*copies, error) {
	ctx := c.r.Context()
	apart := map[string]bool{}
	rows, err := c.DB().QueryContext(ctx, `SELECT names FROM music_apart WHERE kind = ?`, copyApart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		apart[n] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// What has no artist is told apart by its file's name only, which says
	// too little.
	w, args := c.where(`f.artist != ? AND f.duration > 0`, unknownArtist)
	songs, err := c.copyFiles(copyCols+w+` ORDER BY f.duration, f.id`, args...)
	if err != nil {
		return nil, err
	}
	by := map[string][]*copyFile{}
	for _, x := range songs {
		by[x.name()] = append(by[x.name()], x)
	}
	out := []*copies{}
	add := func(why string, songs []*copyFile) {
		slices.SortFunc(songs, better)
		ids := []int64{}
		for _, s := range songs {
			ids = append(ids, s.id)
		}
		slices.Sort(ids)
		key := strings.Trim(strings.ReplaceAll(fmt.Sprint(ids), " ", ","), "[]")
		if !apart[key] {
			out = append(out, &copies{why, key, songs})
		}
	}
	for _, all := range by {
		// By length: each group starts with its shortest.
		for len(all) > 1 {
			n := 1
			for n < len(all) && all[n].Seconds-all[0].Seconds <= copyWithin {
				n++
			}
			group := all[:n]
			all = all[n:]
			if n < 2 {
				continue
			}
			// Those of one album first; what is left is one of each.
			var each []*copyFile
			for len(group) > 0 {
				var same, rest []*copyFile
				for _, s := range group {
					if len(same) == 0 || !slices.ContainsFunc(same, func(x *copyFile) bool { return !onePlace(s, x) }) {
						same = append(same, s)
					} else {
						rest = append(rest, s)
					}
				}
				if len(same) > 1 {
					add(copySame, same)
				}
				each, group = append(each, same[0]), rest
			}
			if len(each) > 1 && slices.ContainsFunc(each, func(s *copyFile) bool { return s.album != each[0].album }) {
				add(copyAlbums, each)
			}
		}
	}
	slices.SortFunc(out, func(a, b *copies) int {
		return cmp.Or(strings.Compare(b.Why, a.Why), strings.Compare(fold(a.Songs[0].Artist), fold(b.Songs[0].Artist)), strings.Compare(fold(a.Songs[0].Album), fold(b.Songs[0].Album)),
			cmp.Compare(a.Songs[0].Disc, b.Songs[0].Disc), cmp.Compare(a.Songs[0].Track, b.Songs[0].Track), strings.Compare(a.Key, b.Key))
	})
	return out, nil
}

// locks says who can open each song of a group, as a number, and which the
// person can't change.
func (c *call) locks() func(g *copies) error {
	numbers, dirs := map[string]int{}, map[place]string{}
	return func(g *copies) error {
		for _, s := range g.Songs {
			d := place{s.Disk, s.Path}.dir()
			a, ok := dirs[d]
			if !ok {
				var err error
				if a, err = c.Audience(c.r.Context(), d.disk, d.path); err != nil {
					return err
				}
				dirs[d] = a
			}
			if _, ok := numbers[a]; !ok {
				numbers[a] = len(numbers)
			}
			s.Audience, s.Locked = numbers[a], !c.CanWrite(c.r, s.Disk, s.Path)
		}
		return nil
	}
}

// easy: of one place on an album, all but the best can go, and the same
// people can open that one.
func (g *copies) easy() bool {
	return g.Why == copySame && !slices.ContainsFunc(g.Songs[1:], func(s *copyFile) bool { return s.Locked || s.Audience != g.Songs[0].Audience })
}

func (c *call) copiesList() (any, error) {
	if err := onlyAdmins(c); err != nil {
		return nil, err
	}
	all, err := c.copies()
	if err != nil {
		return nil, err
	}
	// Both kinds are shown, however many there are of the first.
	shown, counts := []*copies{}, map[string]int{copySame: 0, copyAlbums: 0}
	easy, songs, size := 0, 0, int64(0)
	lock := c.locks()
	for _, g := range all {
		counts[g.Why]++
		show := counts[g.Why] <= copyShown
		if show || g.Why == copySame {
			if err := lock(g); err != nil {
				return nil, err
			}
		}
		if show {
			shown = append(shown, g)
		}
		if g.easy() {
			easy++
			for _, s := range g.Songs[1:] {
				songs++
				size += s.Size
			}
		}
	}
	return obj{"groups": shown, "same": counts[copySame], "albums": counts[copyAlbums], "easy": obj{"groups": easy, "songs": songs, "size": size}}, nil
}

var errChanged = sayNo{http.StatusConflict, "these changed since the list was made: look at them again"}

// copiesTrash keeps one song of a group and sends others to the trash; or,
// with best, does so in every group where it is clear which stays. except are
// the groups to leave.
func (c *call) copiesTrash() (any, error) {
	if err := onlyAdmins(c); err != nil {
		return nil, err
	}
	var req struct {
		Key    string   `json:"key"`
		Keep   string   `json:"keep"`
		Trash  []string `json:"trash"`
		Best   bool     `json:"best"`
		Except []string `json:"except"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	steps := []step{}
	add := func(key string, songs []*copyFile) {
		steps = append(steps, step{key, func(c *call) error { return c.trashCopies(songs[0], songs[1:]) }})
	}
	if req.Best {
		all, err := c.copies()
		if err != nil {
			return nil, err
		}
		lock := c.locks()
		for _, g := range all {
			if g.Why != copySame || slices.Contains(req.Except, g.Key) {
				continue
			}
			if err := lock(g); err != nil {
				return nil, err
			}
			if g.easy() {
				add(g.Key, g.Songs)
			}
		}
		return obj{"n": c.queue(workCopies, steps, c.pictures)}, nil
	}
	if req.Key == "" || req.Keep == "" || len(req.Trash) == 0 || len(req.Trash) > mostEdited || slices.Contains(req.Trash, req.Keep) {
		return nil, sayNo{http.StatusBadRequest, "choose what stays and what goes"}
	}
	songs := []*copyFile{}
	for _, s := range append([]string{req.Keep}, req.Trash...) {
		id, err := c.songID(s)
		if err != nil {
			return nil, err
		}
		x, err := c.copyFile(id)
		if err != nil {
			return nil, err
		}
		if len(songs) > 0 && !songs[0].isLike(x) {
			return nil, errChanged
		}
		songs = append(songs, x)
	}
	add(req.Key, songs)
	return obj{"n": c.queue(workCopies, steps, c.pictures)}, nil
}

func (c *call) copyFile(id int64) (*copyFile, error) {
	w, args := c.where(`f.id = ?`, id)
	x, err := c.copyFiles(copyCols+w, args...)
	if err == nil && len(x) == 0 {
		err = errChanged
	}
	if err != nil {
		return nil, err
	}
	return x[0], nil
}

// isLike: they go by one name and are as long. Longest and shortest of a
// group are no more than copyWithin apart.
func (x *copyFile) isLike(y *copyFile) bool {
	return x.id != y.id && x.name() == y.name() && math.Abs(x.Seconds-y.Seconds) <= copyWithin
}

func (c *call) trashCopies(keep *copyFile, gone []*copyFile) error {
	if err := onlyAdmins(c); err != nil { // they were when they asked
		return err
	}
	c.editing.Lock()
	defer c.editing.Unlock()
	for _, was := range append([]*copyFile{keep}, gone...) {
		now, err := c.copyFile(was.id)
		if err != nil {
			return err
		}
		if now.name() != was.name() || now.album != was.album || now.Size != was.Size || now.mtime != was.mtime || now.Disk != was.Disk || now.Path != was.Path {
			return errChanged
		}
		*was = *now
	}
	for _, s := range gone {
		switch err := c.reallyTwo(keep, s); {
		case errors.Is(err, errOneFile):
			return sayNo{http.StatusConflict, "these two are one file, seen in two places: taking one away could take both"}
		case errors.Is(err, errStale):
			return errChanged
		case err != nil:
			slog.Warn("music: copies", "err", err)
			return sayNo{http.StatusConflict, "one of them can't be read now, so nothing was changed"}
		}
	}
	for _, s := range gone {
		if err := c.Trash(c.r, s.Disk, s.Path); err != nil {
			slog.Warn("music: copies", "disk", s.Disk, "path", s.Path, "err", err)
			return sayNo{http.StatusConflict, "“" + s.Path + "” couldn't be moved to the trash"}
		}
		ctx := context.WithoutCancel(c.r.Context())
		c.Audit(c.r, "music_copy_trashed", s.Disk, s.Path, map[string]string{"keptDisk": keep.Disk, "kept": keep.Path})
		if err := c.handOver(ctx, s.id, keep.id); err != nil {
			return err
		}
		if err := c.trashWords(ctx, s, keep); err != nil {
			slog.Warn("music: copies", "disk", s.Disk, "path", s.lrc, "err", err)
		}
	}
	return nil
}

var errOneFile = errors.New("one file")

// reallyTwo checks, on the disk, that both are there as they were listed,
// can be read, and aren't one file.
func (c *call) reallyTwo(a, b *copyFile) error {
	var is [2]os.FileInfo
	for i, s := range []*copyFile{a, b} {
		f, err := c.Open(s.Disk, s.Path)
		if err != nil {
			return err
		}
		is[i], err = f.Stat()
		f.Close()
		if err != nil {
			return err
		}
		info, _, err := c.library.read(place{s.Disk, s.Path})
		if err != nil {
			return err
		}
		if is[i].Size() != s.Size || is[i].ModTime().Unix() != s.mtime || math.Abs(info.Duration-s.Seconds) > 1 {
			return errStale
		}
	}
	if os.SameFile(is[0], is[1]) {
		return errOneFile
	}
	return nil
}

// handOver gives a song what people did with another, which goes.
func (l *library) handOver(ctx context.Context, from, to int64) error {
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE music_marks AS m SET plays = m.plays + n.plays, starred = coalesce(m.starred, n.starred), played = nullif(max(coalesce(m.played, 0), coalesce(n.played, 0)), 0),
			rating = CASE WHEN m.rating > 0 THEN m.rating ELSE n.rating END
			FROM music_marks n WHERE n.song_id = ?1 AND n.user_id = m.user_id AND m.song_id = ?2`,
		`UPDATE OR IGNORE music_marks SET song_id = ?2 WHERE song_id = ?1`,
		// A playlist that has both has it once.
		`DELETE FROM music_playlist_songs WHERE song_id = ?1 AND playlist_id IN (SELECT playlist_id FROM music_playlist_songs WHERE song_id = ?2)`,
		`UPDATE music_playlist_songs SET song_id = ?2 WHERE song_id = ?1`,
		`UPDATE OR IGNORE music_bookmarks SET song_id = ?2 WHERE song_id = ?1`,
		`UPDATE OR IGNORE music_plays SET song_id = ?2 WHERE song_id = ?1`,
		`DELETE FROM music_songs WHERE id = ?1 AND ?2`,
	} {
		if _, err := tx.ExecContext(ctx, q, from, to); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// trashWords sends the lyrics beside a song that went along with it, if the
// one that stays has its own and no other song uses them.
func (c *call) trashWords(ctx context.Context, gone, keep *copyFile) error {
	if gone.lrc == "" || !keep.Words || keep.Disk == gone.Disk && keep.lrc == gone.lrc {
		return nil
	}
	var used bool
	err := c.DB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM music_songs WHERE disk = ? AND lrc = ?)`, gone.Disk, gone.lrc).Scan(&used)
	if err != nil || used {
		return err
	}
	return c.Trash(c.r, gone.Disk, gone.lrc)
}
