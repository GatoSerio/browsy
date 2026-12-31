package movies

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/GatoSerio/browsy/internal/module"
)

// A TV with Jellyfin's app open keeps a line to Browsy, and does what it is
// told there: play these songs, pause, go on. So it is one more of the
// person's devices that play (Host.AddPlayer). What it plays it says in
// requests of its own, as it does with a film.

type tvs struct {
	mu sync.Mutex
	by map[string]*tv // person and device
}

type tv struct {
	user          int64
	id, name, app string
	asked         bool // it said what it can do:
	control       bool // be told what to play
	mute          bool // and not how loud
	line          *websocket.Conn
	say           func(module.Player)
	leave         func()
	songs         []module.Song // what it was sent
	from          string        // the module they are of
	item          string        // what plays, as the app names it
	now           module.Player
	said          time.Time     // when it was so
	counted       bool          // the song was heard
	news          chan struct{} // closed when it says something
	last          time.Time
}

const (
	mostTVs    = 500
	tvMark     = "tv-" // how a TV's id begins
	keepAlive  = 60    // seconds; the app writes twice in that time
	mostToSend = 150   // the app takes no more
)

// tvAnswer is how long a TV has to begin, and tvSoon to say that it did
// something smaller.
var tvAnswer, tvSoon = 8 * time.Second, 2 * time.Second

func (c *call) tvKey() (key, device string) {
	device = cmp.Or(sent(c.r)["DeviceId"], c.key)
	return strconv.FormatInt(c.user.ID, 10) + " " + device, device
}

// tv is the device of a request. new: also if it isn't known. Call it with mu.
func (c *call) tv(new bool) *tv {
	key, device := c.tvKey()
	t := c.tvs.by[key]
	if t == nil && new {
		if c.tvs.by == nil {
			c.tvs.by = map[string]*tv{}
		}
		if len(c.tvs.by) >= mostTVs {
			oldest := ""
			for k, x := range c.tvs.by {
				if x.line == nil && (oldest == "" || x.last.Before(c.tvs.by[oldest].last)) {
					oldest = k
				}
			}
			if oldest == "" {
				return nil
			}
			delete(c.tvs.by, oldest)
		}
		about := sent(c.r)
		sum := sha256.Sum256([]byte(key + " " + device))
		t = &tv{user: c.user.ID, id: tvMark + hex.EncodeToString(sum[:12]), name: cmp.Or(clean(about["Device"], 40), "TV"), app: clean(about["Client"], 40),
			now: module.Player{Volume: 1}, news: make(chan struct{})}
		c.tvs.by[key] = t
	}
	if t != nil {
		t.last = time.Now()
	}
	return t
}

// canDo: the app says what it can be told.
func (c *call) canDo() (any, error) {
	can := struct {
		SupportsMediaControl bool
		SupportedCommands    []string
	}{strings.EqualFold(c.q.Get("supportsmediacontrol"), "true"), c.many("supportedcommands")}
	if strings.HasSuffix(c.r.URL.Path, "ull") {
		if err := readBody(c.r, &can); err != nil {
			return nil, err
		}
	}
	c.tvs.mu.Lock()
	defer c.tvs.mu.Unlock()
	if t := c.tv(true); t != nil {
		t.asked, t.control, t.mute = true, can.SupportsMediaControl, !has(can.SupportedCommands, "SetVolume")
		t.now.NoVolume = t.mute
		c.show(t)
	}
	return nil, nil
}

// show has the TV among the person's devices while it can be told something.
// Call it with mu.
func (c *call) show(t *tv) {
	// The app says what it can do as it starts: not again if Browsy does.
	on := t.line != nil && (t.control || !t.asked && strings.Contains(t.app, "Android TV"))
	switch {
	case on && t.leave == nil:
		r := c.r.Clone(context.WithoutCancel(c.r.Context()))
		t.say, t.leave = c.AddPlayer(r, t.id, t.name, func(ctx context.Context, what module.Tell) (module.Player, error) { return c.tellTV(ctx, r, t, what) })
		t.say(t.at())
	case !on && t.leave != nil:
		t.leave()
		t.say, t.leave = nil, nil
	}
}

// at is what it plays, as far as it should be by now.
func (t *tv) at() module.Player {
	p := t.now
	if p.Playing {
		p.Seconds += time.Since(t.said).Seconds()
		if p.Length > 0 {
			p.Seconds = min(p.Seconds, p.Length)
		}
	}
	return p
}

// socket is the line. The app opens it while it is on the screen.
func (l *library) socket(w http.ResponseWriter, r *http.Request) {
	key := sent(r)["Token"]
	c, ok := l.who(w, r, key)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	line, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // it has been told
	}
	defer line.CloseNow()
	line.SetReadLimit(64 << 10)
	l.tvs.mu.Lock()
	t := c.tv(true)
	if t == nil {
		l.tvs.mu.Unlock()
		line.Close(websocket.StatusTryAgainLater, "")
		return
	}
	if t.line != nil {
		go t.line.CloseNow() // the same TV, connecting again
	}
	t.line = line
	c.show(t)
	l.tvs.mu.Unlock()
	defer func() {
		l.tvs.mu.Lock()
		defer l.tvs.mu.Unlock()
		if t.line == line {
			t.line = nil
			c.show(t)
		}
	}()
	if write(r.Context(), line, "ForceKeepAlive", keepAlive) != nil {
		return
	}
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 2*keepAlive*time.Second)
		_, b, err := line.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		var m struct{ MessageType string }
		if json.Unmarshal(b, &m) != nil || m.MessageType != "KeepAlive" {
			continue // it asks for news of things that Browsy doesn't tell
		}
		// Its password may have been taken out since.
		if _, ok := l.who(w, r, key); !ok || write(r.Context(), line, "KeepAlive", nil) != nil {
			return
		}
	}
}

func write(ctx context.Context, line *websocket.Conn, kind string, data any) error {
	var id [16]byte
	_, _ = rand.Read(id[:])
	m := obj{"MessageType": kind, "MessageId": hex.EncodeToString(id[:])}
	if data != nil {
		m["Data"] = data
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return line.Write(ctx, websocket.MessageText, b)
}

// ---- telling it ----

const (
	noAnswer = module.Refused("that device doesn’t answer: it may be asleep")
	onlyNew  = module.Refused("a TV can’t add to what it plays: play it now instead")
	onlyMine = module.Refused("a TV plays films and songs only")
	notThere = module.Refused("there are no songs in it")
	noFilm   = module.Refused("there is no such film")
	notNow   = module.Refused("not at this hour")
)

var playstates = map[string]string{"pause": "Pause", "resume": "Unpause", "skip": "NextTrack", "back": "PreviousTrack", "seek": "Seek", "give": "Stop"}

// tellTV has the TV do something. r is from the person whose TV it is.
func (l *library) tellTV(ctx context.Context, r *http.Request, t *tv, what module.Tell) (module.Player, error) {
	me := l.userID(l.User(r))
	tell := func(kind string, data obj) error {
		l.tvs.mu.Lock()
		line := t.line
		l.tvs.mu.Unlock()
		data["ControllingUserId"] = me
		if line == nil || write(ctx, line, kind, data) != nil {
			return noAnswer
		}
		return nil
	}
	state := func(do string, seconds float64) error {
		return tell("Playstate", obj{"Command": do, "SeekPositionTicks": ticks(seconds)})
	}
	if what.Do == "next" || what.Do == "last" {
		return module.Player{}, onlyNew
	}
	if v := what.Volume; v != nil {
		l.tvs.mu.Lock()
		mute := t.mute
		l.tvs.mu.Unlock()
		if !mute {
			if err := tell("GeneralCommand", obj{"Name": "SetVolume", "Arguments": map[string]string{"Volume": strconv.Itoa(int(math.Round(*v * 100)))}}); err != nil {
				return module.Player{}, err
			}
		}
	}
	switch what.Do {
	case "volume":
		return l.waitTV(ctx, t, tvSoon, func() bool { return math.Abs(t.now.Volume-*what.Volume) < 0.02 }), nil
	case "play":
		return l.playOnTV(ctx, r, t, what.List, tell, state)
	}

	l.tvs.mu.Lock()
	was, playing := t.item, t.now.Playing
	list := t.rest()
	l.tvs.mu.Unlock()
	if what.Do == "give" && (list == nil || !playing) {
		return l.waitTV(ctx, t, 0, nil), nil // a film stays
	}
	l.tvs.mu.Lock()
	before := t.news
	l.tvs.mu.Unlock()
	if err := state(playstates[what.Do], what.To); err != nil {
		return module.Player{}, err
	}
	now := l.waitTV(ctx, t, tvSoon, func() bool {
		switch what.Do {
		case "pause", "give":
			return !t.now.Playing
		case "resume":
			return t.now.Playing
		case "seek":
			return t.news != before
		}
		return t.item != was && t.item != "" || t.news != before && t.item != ""
	})
	if what.Do == "give" {
		now.List = list
	}
	return now, nil
}

func (l *library) playOnTV(ctx context.Context, r *http.Request, t *tv, list *module.ToPlay, tell func(string, obj) error, state func(string, float64) error) (module.Player, error) {
	// It doesn't go back to what came before, so that isn't sent.
	items := list.Items[list.At:]
	items = items[:min(len(items), mostToSend)]
	if list.Module == "movies" {
		return l.filmOnTV(ctx, r, t, items, list.Seconds, tell)
	}
	songs := l.Songs(r)
	if songs == nil || list.Module != songs.Module {
		return module.Player{}, onlyMine
	}
	found, err := songs.Get(r, items)
	if err != nil {
		return module.Player{}, err
	}
	if len(found) == 0 {
		return module.Player{}, notThere
	}
	ids := []string{}
	for _, s := range found {
		ids = append(ids, l.songUID(s.ID))
	}
	l.tvs.mu.Lock()
	t.songs, t.from, t.item = found, songs.Module, ""
	l.tvs.mu.Unlock()
	now, err := l.begin(ctx, t, ids, 0, tvAnswer, tell)
	// A song it always begins at the start.
	if s := list.Seconds; err == nil && s > 3 && found[0].ID == list.Items[list.At] && state("Seek", s) == nil {
		now = l.waitTV(ctx, t, tvSoon, func() bool { return t.at().Seconds >= s-2 })
	}
	return now, err
}

// filmOnTV plays films or episodes, one after the other.
func (l *library) filmOnTV(ctx context.Context, r *http.Request, t *tv, uids []string, seconds float64, tell func(string, obj) error) (module.Player, error) {
	if _, ok, err := l.mayWatch(r); err != nil || !ok {
		if err == nil {
			err = notNow
		}
		return module.Player{}, err
	}
	in, _ := json.Marshal(uids)
	found, err := l.filmsOf(r, `f.uid IN (SELECT value FROM json_each(?))`, string(in))
	if err != nil {
		return module.Player{}, err
	}
	ids := slices.DeleteFunc(slices.Clone(uids), func(id string) bool { return !slices.ContainsFunc(found, func(f *film) bool { return f.uid == id }) })
	if len(ids) == 0 {
		return module.Player{}, noFilm
	}
	if ids[0] != uids[0] {
		seconds = 0
	}
	l.tvs.mu.Lock()
	t.songs, t.from, t.item = nil, "", ""
	l.tvs.mu.Unlock()
	return l.begin(ctx, t, ids, seconds, 2*tvAnswer, tell)
}

// begin sends what to play, and waits for the TV to say that it began.
func (l *library) begin(ctx context.Context, t *tv, ids []string, seconds float64, most time.Duration, tell func(string, obj) error) (module.Player, error) {
	if err := tell("Play", obj{"PlayCommand": "PlayNow", "ItemIds": ids, "StartPositionTicks": ticks(seconds), "StartIndex": 0}); err != nil {
		return module.Player{}, err
	}
	began := func() bool { return slices.Contains(ids, t.item) }
	now := l.waitTV(ctx, t, most, began)
	l.tvs.mu.Lock()
	defer l.tvs.mu.Unlock()
	if !began() {
		return module.Player{}, noAnswer
	}
	return now, nil
}

// waitTV waits until something is so, for a while, and says how it is then.
func (l *library) waitTV(ctx context.Context, t *tv, most time.Duration, so func() bool) module.Player {
	end := time.After(most)
	for {
		l.tvs.mu.Lock()
		now, news := t.at(), t.news
		done := so == nil || so()
		l.tvs.mu.Unlock()
		if done {
			return now
		}
		select {
		case <-news:
		case <-end:
			return now
		case <-ctx.Done():
			return now
		}
	}
}

// rest is what it plays of the songs it was sent, for another device to go on
// with. Call it with mu.
func (t *tv) rest() *module.ToPlay {
	list := &module.ToPlay{Module: t.from, Seconds: t.at().Seconds}
	at := -1
	for i, s := range t.songs {
		if strings.HasSuffix(t.item, songTail(s.ID)) && at < 0 {
			at = i
		}
		list.Items = append(list.Items, s.ID)
	}
	if t.item == "" || at < 0 {
		return nil
	}
	list.At = at
	return list
}

// ---- what it says ----

// hears: the app plays a song, or (over) stopped with it.
func (c *call) hears(song string, req *report, over bool) error {
	c.tvs.mu.Lock()
	defer c.tvs.mu.Unlock()
	t := c.tv(false)
	if t == nil {
		return nil
	}
	uid := c.songUID(song)
	if over && t.item != uid {
		return nil // the next one began already
	}
	var err error
	if t.item != uid {
		i := slices.IndexFunc(t.songs, func(s module.Song) bool { return s.ID == song })
		s := module.Song{}
		if i >= 0 {
			s = t.songs[i]
		} else if s, err = c.song(song); err != nil {
			return err
		}
		err = c.count(t, t.at().Seconds)
		t.item, t.counted = uid, false
		t.now.Title, t.now.Artist, t.now.Cover, t.now.Length, t.now.Seconds = s.Title, s.Artist, s.Picture, s.Seconds, 0
		t.now.Playing = false
		err = errors.Join(err, c.Songs(c.r).Heard(c.r, song, t.app, false))
	}
	was := t.at().Seconds
	c.update(t, req, over)
	err = errors.Join(err, c.count(t, max(was, t.now.Seconds)))
	if over {
		t.nothing()
	}
	t.tell()
	return err
}

// count keeps that a song was heard, once half of it was, or four minutes.
func (c *call) count(t *tv, seconds float64) error {
	song := c.songID(t.item)
	if t.counted || song == "" || t.now.Length <= 0 || seconds < min(t.now.Length/2, 240) {
		return nil
	}
	t.counted = true
	return c.Songs(c.r).Heard(c.r, song, t.app, true)
}

// sees: it plays a film.
func (c *call) sees(f *film, req *report, over bool) {
	c.tvs.mu.Lock()
	defer c.tvs.mu.Unlock()
	t := c.tv(false)
	if t == nil || over && t.item != f.uid {
		return
	}
	if t.item != f.uid {
		t.item = f.uid
		t.now.Title, t.now.Artist, t.now.Length, t.now.Seconds = f.title, f.show.title, f.seconds, 0
		t.now.Cover = "/api/m/movies/item/" + f.uid + "/picture/poster"
	}
	c.update(t, req, over)
	if over {
		t.nothing()
	}
	t.tell()
}

func (c *call) update(t *tv, req *report, over bool) {
	if p := req.PositionTicks; p != nil && *p >= 0 {
		t.now.Seconds = float64(*p) / ticksPerSecond
	} else {
		t.now.Seconds = t.at().Seconds
	}
	t.now.Playing, t.said = !req.IsPaused && !over, time.Now()
	if v := req.VolumeLevel; v != nil {
		t.now.Volume = min(max(*v/100, 0), 1)
	}
	if req.IsMuted {
		t.now.Volume = 0
	}
}

func (t *tv) nothing() {
	t.item = ""
	t.now = module.Player{Volume: t.now.Volume, NoVolume: t.now.NoVolume}
}

func (t *tv) tell() {
	close(t.news)
	t.news = make(chan struct{})
	if t.say != nil {
		t.say(t.at())
	}
}
