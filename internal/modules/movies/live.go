package movies

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
)

// Browsers can play few kinds of file, but often what is in the others: then
// the picture goes in another box as it is, and only the sound is made anew
// if it has to. That costs a small server next to nothing. The picture itself
// is never converted.

// ffmpegOn is ffmpeg about to read a film from a moment on. It is told the
// format, never left to guess, and sees only this file.
func (l *library) ffmpegOn(ctx context.Context, f *film, file *os.File, from float64, before, then []string) *exec.Cmd {
	args := append([]string{"-v", "error", "-nostdin"}, before...)
	if from > 0 {
		args = append(args, "-ss", strconv.FormatFloat(from, 'f', 6, 64))
	}
	args = append(args, "-protocol_whitelist", "file", "-f", video[formatOf(f.path)].demuxer, "-i", "file:/proc/self/fd/3", "-map_metadata", "-1", "-map_chapters", "-1")
	cmd := exec.CommandContext(ctx, l.ffmpeg, append(args, then...)...)
	cmd.ExtraFiles = []*os.File{file}
	cmd.Env = []string{}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// after is a moment to ask for that begins at the whole picture at from:
// ffmpeg looks for one an eighth of a second before what it is told.
func after(from float64) float64 {
	if from <= 0 {
		return 0
	}
	return from + 0.14
}

// remux is what is asked of it: the picture as it is, with one of the sounds.
func (c *call) remux(f *film, in inside, audio int, sound string) ([]string, error) {
	v := slices.IndexFunc(in.Streams, func(s stream) bool { return s.Type == "video" })
	if v < 0 {
		return nil, notFound
	}
	args := []string{"-map", "0:" + strconv.Itoa(v), "-c:v", "copy"}
	if in.Streams[v].Codec == "hevc" {
		args = append(args, "-tag:v", "hvc1") // the only name Apple's players take
	}
	if audio < 0 {
		return append(args, "-an"), nil
	}
	if audio >= len(in.Streams) || in.Streams[audio].Type != "audio" {
		return nil, notFound
	}
	args = append(args, "-map", "0:"+strconv.Itoa(audio))
	switch sound {
	case "copy":
		return append(args, "-c:a", "copy", "-strict", "-2"), nil
	case "opus":
		return append(args, "-c:a", "libopus", "-b:a", "160k", "-ac", "2"), nil
	}
	return append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2"), nil
}

// liveFrom tells where a film can begin near a moment: at the last whole
// picture before it. What is made from there on counts its time from it.
func (c *call) liveFrom() (any, error) {
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	at, err := c.keyframe(f, c.at(f))
	return obj{"from": at}, err
}

func (c *call) at(f *film) float64 {
	at := number(c.q.Get("at"), 0)
	if f.seconds > 0 {
		at = min(at, f.seconds)
	}
	return at
}

func (l *library) keyframe(f *film, at float64) (float64, error) {
	if at <= 0 || l.ffprobe == "" {
		return 0, nil
	}
	file, err := l.Open(f.disk, f.path)
	if err != nil {
		return 0, notFound
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.ffprobe, "-v", "error", "-protocol_whitelist", "file", "-f", video[formatOf(f.path)].demuxer, "-select_streams", "v:0",
		"-read_intervals", strconv.FormatFloat(at, 'f', 3, 64)+"%+#1", "-show_entries", "packet=pts_time", "-of", "csv=p=0", "-i", "file:/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{file}
	cmd.Env = []string{}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		slog.Debug("movies: no keyframe", "err", err)
		return at, nil
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return min(number(strings.Trim(first, ", \r"), 0), at), nil
}

// want is what the player asks for.
func (c *call) want() (f *film, in inside, audio int, sound string, err error) {
	if c.ffmpeg == "" {
		return nil, in, 0, "", notFound
	}
	if f, err = c.film(); err != nil {
		return nil, in, 0, "", err
	}
	in, _, err = f.read()
	audio = -1
	if s := c.q.Get("audio"); s != "" {
		var bad error
		if audio, bad = strconv.Atoi(s); bad != nil {
			return nil, in, 0, "", notFound
		}
	}
	return f, in, audio, c.q.Get("sound"), err
}

// live sends a film in a box browsers can open, made as it is sent. The
// player asks anew to go to another place.
func (c *call) live() error {
	f, in, audio, sound, err := c.want()
	if err != nil {
		return err
	}
	until, err := c.untilTime(c.r)
	if err != nil {
		return err
	}
	how, err := c.remux(f, in, audio, sound)
	if err != nil {
		return err
	}
	h := c.w.Header()
	h.Set("Content-Type", "video/mp4")
	h.Set("Accept-Ranges", "none")
	h.Set("Cache-Control", "no-store")
	if c.r.Method == http.MethodHead {
		return nil
	}
	how = append(how, "-movflags", "frag_keyframe+empty_moov+default_base_moof", "-f", "mp4", "pipe:1")
	return c.pipe(f, after(c.at(f)), until, nil, how)
}

// pipe sends what ffmpeg makes of a film.
func (c *call) pipe(f *film, from float64, until time.Time, before, then []string) error {
	done, ok := c.making.Try(c.user.ID)
	if !ok {
		return errTooMany
	}
	defer done()
	file, err := c.Open(f.disk, f.path)
	if err != nil {
		return notFound
	}
	defer file.Close()
	ctx, cancel := context.WithCancel(c.r.Context())
	defer cancel()
	if !until.IsZero() {
		ctx, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	}
	cmd := c.ffmpegOn(ctx, f, file, from, before, then)
	var said bytes.Buffer
	cmd.Stderr = &limited{&said, 2000}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	n, copyErr := io.Copy(flushed{c.w, http.NewResponseController(c.w)}, out)
	if copyErr != nil {
		cancel()
	}
	err = cmd.Wait()
	if c.r.Context().Err() != nil || copyErr != nil {
		return nil // they left
	}
	if err != nil || ctx.Err() != nil {
		if ctx.Err() == nil {
			slog.Warn("movies: not converted", "path", f.path, "err", err, "ffmpeg", said.String())
			if n == 0 {
				return refused(http.StatusUnprocessableEntity)
			}
		}
		panic(http.ErrAbortHandler) // half a film mustn't look like a whole one
	}
	return nil
}

// flushed sends each piece at once: the player waits for it.
type flushed struct {
	w  io.Writer
	rc *http.ResponseController
}

func (f flushed) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	_ = f.rc.Flush()
	return n, err
}

// webSubtitle sends subtitles as browsers read them, from a moment on. Those
// inside the film come as it is read, well ahead of who is watching.
func (c *call) webSubtitle() error {
	f, err := c.film()
	if err != nil {
		return err
	}
	in, subs, err := f.read()
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(chi.URLParam(c.r, "n"))
	if err != nil || n < 0 || n >= len(in.Streams)+len(subs) {
		return notFound
	}
	c.w.Header().Set("Cache-Control", "private, no-store")
	if n < len(in.Streams) {
		if in.Streams[n].Type != "subtitle" || !textSubs[in.Streams[n].Codec] || c.ffmpeg == "" {
			return notFound
		}
		until, err := c.untilTime(c.r)
		if err != nil {
			return err
		}
		// Those of some minutes at a time: they lie all over the film, which has
		// to be read from the disk to find them.
		var before []string
		if s, _ := strconv.Atoi(c.q.Get("for")); s > 0 {
			before = []string{"-t", strconv.Itoa(min(s, 3600))}
		}
		c.w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		return c.pipe(f, c.at(f), until, before, []string{"-map", "0:" + strconv.Itoa(n), "-c:s", "webvtt", "-flush_packets", "1", "-f", "webvtt", "pipe:1"})
	}
	p := subs[n-len(in.Streams)].Path
	if !c.CanRead(c.r, f.disk, p) {
		return notFound
	}
	b, err := c.readSubtitle(f.disk, p)
	if err != nil {
		return err
	}
	c.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.w.Header().Set("X-Format", formatOf(p)) // the web app knows them all
	_, err = c.w.Write(b)
	return err
}

// ---- in parts, for Apple's browsers ----

// Safari plays no film that is still being made, only one in small parts with
// a list of them (HLS). The parts go in a folder of their own, a few ahead of
// who is watching, and are removed behind them.

const (
	partSeconds = 6
	partsFirst  = 3
	partsAhead  = 12
	partsBehind = 20
	partsIdle   = 3 * time.Minute // since anything was asked for
)

type parts struct {
	id     string
	user   int64
	dir    string
	cancel context.CancelFunc

	mu     sync.Mutex
	last   int // the part last asked for
	asked  time.Time
	paused bool
}

type allParts struct {
	mu   sync.Mutex
	sets map[string]*parts
}

// partsStart begins to make them, and tells where their list is.
func (c *call) partsStart() (any, error) {
	f, in, audio, sound, err := c.want()
	if err != nil {
		return nil, err
	}
	until, err := c.untilTime(c.r)
	if err != nil {
		return nil, err
	}
	how, err := c.remux(f, in, audio, sound)
	if err != nil {
		return nil, err
	}
	from, err := c.keyframe(f, c.at(f))
	if err != nil {
		return nil, err
	}
	c.dropParts(c.user.ID, c.q.Get("instead")) // of the same player, before
	done, ok := c.making.Try(c.user.ID)
	if !ok {
		return nil, errTooMany
	}
	base, err := c.CacheDir()
	if err != nil {
		done()
		return nil, err
	}
	p := &parts{id: rand.Text(), user: c.user.ID, asked: time.Now()}
	p.dir = filepath.Join(base, "parts-"+p.id)
	file, err := c.Open(f.disk, f.path)
	if err == nil {
		if err = os.Mkdir(p.dir, 0o700); err != nil {
			file.Close()
		}
	}
	if err != nil {
		done()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !until.IsZero() {
		ctx, cancel = context.WithDeadline(ctx, until)
	}
	p.cancel = cancel
	how = append(how, "-f", "hls", "-hls_time", strconv.Itoa(partSeconds), "-hls_list_size", "0", "-hls_playlist_type", "event", "-hls_segment_type", "fmp4",
		"-hls_flags", "independent_segments+temp_file", "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_filename", filepath.Join(p.dir, "p%d.m4s"), filepath.Join(p.dir, "list.m3u8"))
	cmd := c.ffmpegOn(ctx, f, file, after(from), nil, how)
	var said bytes.Buffer
	cmd.Stderr = &limited{&said, 2000}
	if err := cmd.Start(); err != nil {
		cancel()
		file.Close()
		os.RemoveAll(p.dir)
		done()
		return nil, err
	}
	c.parts.mu.Lock()
	if c.parts.sets == nil {
		c.parts.sets = map[string]*parts{}
	}
	c.parts.sets[p.id] = p
	c.parts.mu.Unlock()
	made := make(chan struct{})
	go func() {
		defer done()
		defer file.Close()
		if err := cmd.Wait(); err != nil && ctx.Err() == nil {
			slog.Warn("movies: not converted", "path", f.path, "err", err, "ffmpeg", said.String())
		}
		close(made)
	}()
	go c.library.watchParts(ctx, p, cmd.Process, made)
	return obj{"list": "parts/" + p.id + "/list.m3u8", "from": from, "id": p.id}, nil
}

// watchParts holds ffmpeg back when it is far enough ahead, and ends it all
// once nobody asks any more.
func (l *library) watchParts(ctx context.Context, p *parts, proc *os.Process, made <-chan struct{}) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	defer func() {
		p.cancel()
		<-made
		l.parts.mu.Lock()
		delete(l.parts.sets, p.id)
		l.parts.mu.Unlock()
		os.RemoveAll(p.dir)
	}()
	gone, running := 0, true
	for {
		select {
		case <-ctx.Done():
			return
		case <-made:
			made, running = closed, false
		case <-tick.C:
		}
		p.mu.Lock()
		last, idle := p.last, time.Since(p.asked)
		p.mu.Unlock()
		if idle > partsIdle {
			return
		}
		if running {
			_, err := os.Stat(filepath.Join(p.dir, partName(last+partsAhead)))
			if hold := err == nil; hold != p.paused {
				p.paused = hold
				sig := syscall.SIGCONT
				if hold {
					sig = syscall.SIGSTOP
				}
				_ = proc.Signal(sig)
			}
		} else {
			select { // it said so already: now only the time passes
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
		for ; gone < last-partsBehind; gone++ {
			_ = os.Remove(filepath.Join(p.dir, partName(gone)))
		}
	}
}

var closed = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

func partName(n int) string { return fmt.Sprintf("p%d.m4s", n) }

// dropParts ends a set of the person's.
func (l *library) dropParts(user int64, id string) {
	l.parts.mu.Lock()
	defer l.parts.mu.Unlock()
	if p := l.parts.sets[id]; p != nil && p.user == user {
		p.cancel()
	}
}

var partFile = regexp.MustCompile(`^(?:list\.m3u8|init\.mp4|p(\d{1,6})\.m4s)$`)

func (c *call) partsFile() error {
	name := chi.URLParam(c.r, "file")
	m := partFile.FindStringSubmatch(name)
	c.parts.mu.Lock()
	p := c.parts.sets[chi.URLParam(c.r, "set")]
	c.parts.mu.Unlock()
	if m == nil || p == nil || p.user != c.user.ID {
		return notFound
	}
	p.mu.Lock()
	p.asked = time.Now()
	if m[1] != "" {
		p.last = atoi(m[1])
	}
	p.mu.Unlock()
	// The first ones take a moment.
	var b []byte
	var err error
	for range 100 {
		b, err = os.ReadFile(filepath.Join(p.dir, name))
		if name == "list.m3u8" && c.partsMade(p) < partsFirst {
			err = os.ErrNotExist // a player gives up on a list that is too short
		}
		if !errors.Is(err, os.ErrNotExist) || m[1] != "" && atoi(m[1]) < c.partsMade(p) {
			break
		}
		select {
		case <-c.r.Context().Done():
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err != nil {
		return notFound
	}
	h := c.w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "video/mp4")
	if name == "list.m3u8" {
		h.Set("Content-Type", "application/vnd.apple.mpegurl")
		b = bytes.Replace(b, []byte("#EXTM3U\n"), []byte("#EXTM3U\n#EXT-X-START:TIME-OFFSET=0,PRECISE=YES\n"), 1) // not at the newest, as live
	}
	http.ServeContent(c.w, c.r, "", time.Time{}, bytes.NewReader(b))
	return nil
}

// partsMade is how many there were so far, by the list; all, once it ended.
func (l *library) partsMade(p *parts) int {
	b, _ := os.ReadFile(filepath.Join(p.dir, "list.m3u8"))
	if bytes.Contains(b, []byte("#EXT-X-ENDLIST")) {
		return math.MaxInt
	}
	return bytes.Count(b, []byte("#EXTINF"))
}

// clearParts removes what a restart left.
func (l *library) clearParts() {
	dir, err := l.CacheDir()
	if err != nil {
		return
	}
	old, _ := filepath.Glob(filepath.Join(dir, "parts-*"))
	for _, d := range old {
		_ = os.RemoveAll(d)
	}
}
