package books

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Which Kobos a person has, and where they are in the books on them.

// ---- the Kobos ----

var koboAgent = regexp.MustCompile(`\(Kobo Touch (\d{4})/([\d.]{1,20})\)`)

// koboModels are by the number a Kobo gives in its User-Agent, where they
// all are a "Kobo Touch".
var koboModels = map[string]string{
	"0310": "Touch", "0320": "Touch", "0330": "Glo", "0340": "Mini", "0350": "Aura HD", "0360": "Aura", "0370": "Aura H2O",
	"0371": "Glo HD", "0372": "Touch 2.0", "0373": "Aura ONE", "0374": "Aura H2O", "0375": "Aura", "0376": "Clara HD",
	"0377": "Forma", "0380": "Forma", "0381": "Aura ONE", "0382": "Nia", "0383": "Sage", "0384": "Libra H2O", "0386": "Clara 2E",
	"0387": "Elipsa", "0388": "Libra 2", "0389": "Elipsa 2E", "0390": "Libra Colour", "0391": "Clara BW", "0393": "Clara Colour",
	"0395": "Clara BW",
}

// koboSynced notes that a Kobo has all there is for it.
func (l *library) koboSynced(r *http.Request, k *kobo) {
	var model, firmware string
	if m := koboAgent.FindStringSubmatch(r.UserAgent()); m != nil {
		model, firmware = koboModels[m[1]], m[2]
	}
	if _, err := l.DB().ExecContext(r.Context(), `UPDATE books_kobos SET synced_at = ?, listed = 1,
		model = CASE ? WHEN '' THEN model ELSE ? END, firmware = CASE ? WHEN '' THEN firmware ELSE ? END WHERE id = ?`,
		time.Now().Unix(), model, model, firmware, firmware, k.id); err != nil {
		slog.Warn("books: when a Kobo synced", "err", err)
	}
}

type koboSeen struct {
	ID       int64  `json:"id"`
	Model    string `json:"model,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	Synced   int64  `json:"synced,omitempty"` // unix seconds
	Books    int    `json:"books"`
}

func (l *library) koboDevices(w http.ResponseWriter, r *http.Request) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT k.id, k.model, k.firmware, k.synced_at,
			(SELECT count(*) FROM books_kobo_items i WHERE i.kobo_id = k.id AND i.shelf = 0 AND i.state = ? AND i.book_id IS NOT NULL)
		FROM books_kobos k WHERE k.user_id = ? AND k.listed = 1 ORDER BY k.synced_at DESC, k.id DESC`, koboThere, l.User(r).ID)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer rows.Close()
	out := []koboSeen{}
	for rows.Next() {
		var k koboSeen
		if err := rows.Scan(&k.ID, &k.Model, &k.Firmware, &k.Synced, &k.Books); err != nil {
			l.Error(w, err)
			return
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, out)
}

// koboUnlist takes one off the list. What it was sent is kept: if it still
// syncs, it is listed again, and doesn't get every book a second time.
func (l *library) koboUnlist(w http.ResponseWriter, r *http.Request) {
	if _, err := l.DB().ExecContext(r.Context(), `UPDATE books_kobos SET listed = 0 WHERE id = ? AND user_id = ?`, idParam(r, "id"), l.User(r).ID); err != nil {
		l.Error(w, err)
		return
	}
	l.koboDevices(w, r)
}

// ---- where someone is in a book ----

// koboReading is what a Kobo tells of one book.
type koboReading struct {
	LastModified    string
	CurrentBookmark *struct {
		LastModified                 string
		ProgressPercent              *float64 // of the book
		ContentSourceProgressPercent *float64 // of the chapter
		Location                     *struct{ Source string }
	}
	StatusInfo *struct{ LastModified, Status string }
}

// koboTold keeps where the person is, unless they read on in Browsy since.
func (l *library) koboTold(r *http.Request, x *koboItem, body []byte) error {
	var told struct{ ReadingStates []koboReading }
	if err := json.Unmarshal(body, &told); err != nil {
		return err
	}
	if x.of == 0 || len(told.ReadingStates) == 0 {
		return nil
	}
	s := told.ReadingStates[0]
	when, finished := s.LastModified, s.StatusInfo != nil && s.StatusInfo.Status == "Finished"
	p := spot{Finished: finished, Progress: 1}
	if finished {
		when = cmp.Or(s.StatusInfo.LastModified, when)
	} else {
		// One not begun yet says so too: that isn't a place.
		if s.CurrentBookmark == nil || s.CurrentBookmark.ProgressPercent == nil || !(*s.CurrentBookmark.ProgressPercent > 0) {
			return nil
		}
		when = cmp.Or(s.CurrentBookmark.LastModified, when)
		p.Progress = portion(s.CurrentBookmark.ProgressPercent)
	}
	now := time.Now()
	p.Updated = now.UnixMilli()
	if t, err := time.Parse(time.RFC3339, when); err == nil && t.Before(now) {
		p.Updated = t.UnixMilli()
	}

	b, err := l.koboBookOf(r, x)
	if err != nil {
		return err
	}
	i := asEPUB(b.Files)
	if i < 0 {
		return nil
	}
	f := &b.Files[i]
	if f.Place != nil && f.Place.Updated >= p.Updated {
		return nil // also what it told before
	}
	if !finished {
		cs, err := l.chapters(r.Context(), f)
		if err != nil {
			return err
		}
		source := ""
		if c := s.CurrentBookmark.Location; c != nil {
			source = c.Source
		}
		var in *float64
		if in = s.CurrentBookmark.ContentSourceProgressPercent; in == nil {
			source = "" // the chapter alone could be far from it
		}
		p.At, p.Frac = placeIn(cs, source, portion(in), p.Progress)
	}
	_, err = l.DB().ExecContext(r.Context(), `INSERT INTO books_places(user_id, file_id, at, frac, progress, finished, updated_at)
			SELECT ?, id, ?, ?, ?, ?, ? FROM books_files WHERE disk = ? AND path = ? AND book_id = ?
			ON CONFLICT(user_id, file_id) DO UPDATE SET at = excluded.at, frac = excluded.frac, progress = excluded.progress,
				finished = excluded.finished, updated_at = excluded.updated_at WHERE excluded.updated_at > updated_at`,
		l.User(r).ID, p.At, p.Frac, p.Progress, p.Finished, p.Updated, f.Disk, f.Path, b.ID)
	return err
}

// portion makes a percentage a part of one.
func portion(percent *float64) float64 {
	if percent == nil {
		return 0
	}
	return math.Min(1, math.Max(0, *percent/100))
}

// chapter is one as the reader counts them (web/src/lib/epub.ts).
type chapter struct {
	path string
	size uint64
}

// placeIn is the chapter and how far into it: by its file, or if that isn't
// known, by how far into the book.
func placeIn(cs []chapter, source string, in, progress float64) (at int64, frac float64) {
	if source != "" {
		// Kobos write a file's folders with ! in some places.
		source, _, _ = strings.Cut(strings.ReplaceAll(source, "!", "/"), "#")
		names := []string{source}
		if s, err := url.PathUnescape(source); err == nil && s != source {
			names = append(names, s)
		}
		for _, name := range names {
			name = "/" + strings.ToLower(strings.Trim(name, "/"))
			for i, c := range cs {
				p := "/" + strings.ToLower(c.path)
				if strings.HasSuffix(name, p) || strings.HasSuffix(p, name) {
					return int64(i), in
				}
			}
		}
	}
	var all float64
	for _, c := range cs {
		all += float64(c.size)
	}
	left := progress * all
	for i, c := range cs {
		if size := float64(c.size); size > 0 && (left <= size || i == len(cs)-1) {
			return int64(i), math.Min(1, left/size)
		} else {
			left -= size
		}
	}
	return 0, 0
}

// chapters lists a book's, in reading order.
func (l *library) chapters(ctx context.Context, f *fileInfo) ([]chapter, error) {
	src, err := l.Open(f.Disk, f.Path)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	if isKindle(f.Format) {
		e, err := l.unmobi(ctx, src)
		if err != nil {
			return nil, err
		}
		defer e.Close()
		src = e
	}
	size, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	return epubChapters(src, size)
}

func epubChapters(r io.ReaderAt, size int64) ([]chapter, error) {
	z, err := ziplimit.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	c, err := zipFile(z, "META-INF/container.xml")
	if err != nil {
		return nil, err
	}
	pkg, err := packagePath(c)
	c.Close()
	if err != nil {
		return nil, err
	}
	o, err := zipFile(z, pkg)
	if err != nil {
		return nil, err
	}
	defer o.Close()
	var p struct {
		Items []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Refs []struct {
			ID     string `xml:"idref,attr"`
			Linear string `xml:"linear,attr"`
		} `xml:"spine>itemref"`
	}
	if err := decodeXML(o, &p); err != nil {
		return nil, err
	}
	sizes, href := map[string]uint64{}, map[string]string{}
	for _, f := range z.File {
		sizes[strings.ToLower(f.Name)] = f.UncompressedSize64
	}
	for _, i := range p.Items {
		name, _, _ := strings.Cut(i.Href, "#")
		if s, err := url.PathUnescape(name); err == nil {
			name = s
		}
		// From the root: no ../ leads above it.
		href[i.ID] = strings.TrimPrefix(path.Join("/", path.Dir(pkg), name), "/")
	}
	var out []chapter
	for _, ref := range p.Refs {
		name := href[ref.ID]
		if size, ok := sizes[strings.ToLower(name)]; ok && name != "" && ref.Linear != "no" {
			out = append(out, chapter{name, size})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no chapters")
	}
	return out, nil
}

// koboState: where someone is in a book. A place that can't be kept is
// logged, and the Kobo told all is well: it would only try again each time.
func (l *library) koboState(w http.ResponseWriter, r *http.Request, k *kobo) {
	x := l.koboMine(w, r, k)
	if x == nil {
		return
	}
	if r.Method == http.MethodGet {
		l.JSON(w, http.StatusOK, []any{})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxKoboBody))
	if err != nil {
		l.Fail(w, http.StatusBadRequest, "can't read that")
		return
	}
	if err := l.koboTold(r, x, body); err != nil && !errors.Is(err, sql.ErrNoRows) && r.Context().Err() == nil {
		slog.Warn("books: a place from a Kobo wasn't kept", "book", x.of, "err", err)
	}
	ok := object{"Result": "Success"}
	l.JSON(w, http.StatusOK, object{"RequestResult": "Success", "UpdateResults": []object{{
		"EntitlementId": x.uuid, "CurrentBookmarkResult": ok, "StatisticsResult": ok, "StatusInfoResult": ok,
	}}})
}
