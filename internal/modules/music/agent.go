package music

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may do here (module.Tool): look, make the person's own
// playlists, and suggest details for songs.

const (
	suggestDetails = "details"
	suggestName    = "name"
)

// findArgs is what songs and albums can be looked for by.
func findArgs(more module.Schema, orders []string) module.Schema {
	p := module.Schema{
		"genre":     module.List(module.Text("a genre"), "One of these genres."),
		"artist":    module.Text("An artist's id (ar-…)."),
		"from":      module.Number("From this year."),
		"to":        module.Number("Up to this year."),
		"bpmFrom":   module.Number("From this speed, in beats a minute."),
		"bpmTo":     module.Number("Up to this speed."),
		"quality":   module.OneOf("How it is kept.", module.Names(quality)...),
		"lacks":     module.OneOf("What isn't known about it. names: no artist or album. whole: one album that shows as several.", module.Names(lacks)...),
		"starred":   module.Schema{"type": "boolean", "description": "Only the person's favourites."},
		"rating":    module.Schema{"type": "integer", "minimum": 1, "maximum": 5, "description": "The person gave it at least these stars."},
		"played":    module.OneOf("Whether the person played it.", "never", "yes"),
		"added":     module.Number("Added in the last days."),
		"lately":    module.Number("Played in the last days."),
		"notLately": module.Number("Not played in the last days."),
		"sort":      module.OneOf("In what order.", orders...),
	}
	maps.Copy(p, more)
	return module.Object(module.Page(p))
}

func (l *library) tools() []module.Tool {
	songFields := module.Schema{}
	for _, f := range fieldOrder {
		about := map[string]string{"artist": "Several are written with ; between them.", "albumArtist": "Several are written with ; between them.",
			"genre": "Several are written with ; between them.", "kind": "album, single, ep, compilation, live…", "bpm": "Beats a minute.", "year": "Of the album's first release."}[f]
		songFields[f] = module.Schema{"type": "string", "description": about}
	}
	songID := module.Text("A song's id.")
	playerID := module.Text("The device's id, from players.")
	volume := module.Schema{"type": "integer", "minimum": 0, "maximum": 100, "description": "How loud, from 0 to 100. Leave it out to keep it as it is."}
	return []module.Tool{
		{Name: "overview", Title: "The music library at a glance", Args: module.Object(module.Schema{}),
			About: "Tells how much music there is, the genres with their songs, how many songs lack something, and names of artists and genres that look written in several ways. Start here.",
			Do:    l.tool(func(c *call, _ json.RawMessage) (any, error) { return c.tellAll() })},
		{Name: "find_songs", Title: "Find songs", Finds: true, Lately: map[string]module.Schema{"played": {"sort": "recent", "played": "yes"}}, About: "Lists songs and what is known about each. Everything asked for must fit.",
			Args: findArgs(module.Schema{"text": module.Text("Words in the title, artist or album."), "album": module.Text("An album's id (al-…).")}, module.Names(songOrders)),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.tellSongs(args) })},
		{Name: "find_albums", Title: "Find albums", Finds: true, Lately: map[string]module.Schema{"added": {"sort": "newest"}}, About: "Lists albums. One counts if a song in it fits.",
			Args: findArgs(module.Schema{"text": module.Text("Words in the album's name or artist.")}, module.Names(albumOrders)),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.tellAlbums(args) })},
		{Name: "find_artists", Title: "Find artists", Finds: true, About: "Lists artists by name, with how many albums there are.",
			Args: module.Object(module.Page(module.Schema{"text": module.Text("Words in the name.")})),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.tellArtists(args) })},
		{Name: "look", Title: "See covers", Looks: true, About: "Shows the covers of up to 6 albums or songs, to tell which album or edition it is.",
			Args: module.Object(module.Schema{"ids": module.List(module.Text("An album's id (al-…) or a song's."), "Which ones.")}, "ids"),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentLooks(args) })},
		{Name: "playlists", Title: "Playlists", Args: module.Object(module.Schema{}),
			About: "Lists the playlists the person sees. Only those that are own can be changed.",
			Do:    l.tool(func(c *call, _ json.RawMessage) (any, error) { return c.tellPlaylists() })},
		{Name: "playlist", Title: "Songs in a playlist", About: "Lists the songs in a playlist, in order.",
			Args: module.Object(module.Page(module.Schema{"id": module.Text("The playlist's id (pl-…).")}), "id"),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.tellPlaylist(args) })},
		{Name: "make_playlist", Title: "Make a playlist", Writes: true, About: "Makes a new playlist of the person's own, at once. Nobody else sees it.",
			Args: module.Object(module.Schema{"name": module.Text("Its name."), "about": module.Text("A few words about it."), "songs": module.List(songID, "Its songs, in order.")}, "name", "songs"),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentMakes(args) })},
		{Name: "change_playlist", Title: "Change a playlist", Writes: true, About: "Renames one of the person's own playlists, adds songs at its end or takes some out, at once. The songs themselves stay in the library.",
			Args: module.Object(module.Schema{"id": module.Text("The playlist's id (pl-…)."), "name": module.Text("A new name."), "add": module.List(songID, "Songs to add at the end."), "remove": module.List(songID, "Songs to take out.")}, "id"),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentChanges(args) })},
		{Name: "mark", Title: "Change favourites and stars", Writes: true, About: "Puts songs, albums or artists among the person's favourites or takes them off, or gives them stars, at once. Only as the person says: the stars are their opinion.",
			Args: module.Object(module.Schema{"ids": module.List(module.Schema{"type": "string"}, "Songs, albums (al-…) or artists (ar-…). At most 200."), "favorite": module.Schema{"type": "boolean"},
				"stars": module.Schema{"type": "integer", "minimum": 0, "maximum": 5, "description": "1 to 5, or 0 to take them away."}}, "ids"),
			Do: l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentMarks(args) })},
		{Name: "players", Title: "Where music can play", Args: module.Object(module.Schema{}),
			About: "Lists the person's devices that have Browsy open now, and TVs with Jellyfin's app open, each with its name and what plays there. Look here before you play something.",
			Do:    l.tool(func(c *call, _ json.RawMessage) (any, error) { return c.tellPlayers(), nil })},
		{Name: "play", Title: "Play music on a device", Writes: true,
			About: "Plays songs, an album or a playlist on one of the person's devices, at once. Do it only when they ask for music. If they have several devices and didn't say which, ask. If blocked is true in the answer, the browser there wants a press on the page first: tell them.",
			Args: module.Object(module.Schema{"player": playerID, "songs": module.List(songID, "Songs, in order. At most 1000."), "album": module.Text("Or an album's id (al-…)."), "playlist": module.Text("Or a playlist's id (pl-…)."),
				"shuffle": module.Schema{"type": "boolean", "description": "In no order."}, "when": module.OneOf("now unless you say; next puts it after the song that plays, last at the end. A TV takes only now, and at most 150 songs.", "now", "next", "last"), "volume": volume}, "player"),
			Do: l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentPlays(args) })},
		{Name: "control_player", Title: "Control what plays", Writes: true, About: "Pauses, goes on, skips to the next song, goes back, or sets the volume on one of the person's devices.",
			Args: module.Object(module.Schema{"player": playerID, "do": module.OneOf("What to do.", "pause", "resume", "skip", "back", "volume"), "volume": volume}, "player", "do"),
			Do:   l.tool(func(c *call, args json.RawMessage) (any, error) { return c.agentControls(args) })},
		{Name: "suggest_details", Title: "Suggest details for songs",
			About: "Suggests what songs should say about themselves: title, artist, album, year, genre and so on. Nothing changes until the person says yes. The files aren't changed, only what Browsy says. An empty text takes a detail away. For an album, give each song in it.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"songs": module.List(module.Object(module.Schema{"id": songID, "set": module.Object(songFields), "why": module.Text("Only if this one has a reason of its own.")}, "id", "set"), "At most 500.")}, "title", "why", "songs"),
			Do: l.tool(func(c *call, args json.RawMessage) (any, error) { return c.suggestSongs(args) })},
		{Name: "suggest_names", Title: "Suggest one way to write a name",
			About: "Suggests to write an artist or a genre in one way in every song that has it in another. Use it to join genres too. Nothing changes until the person says yes.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"names": module.List(module.Object(module.Schema{"kind": module.OneOf("What it names.", "artist", "genre"), "from": module.List(module.Text("A name, exactly as it is written now."), "The ways to change."), "to": module.Text("The one way to write it."), "why": module.Text("Only if this one has a reason of its own.")}, "kind", "from", "to"), "At most 100.")}, "title", "why", "names"),
			Do: l.tool(func(c *call, args json.RawMessage) (any, error) { return c.suggestNames(args) })},
	}
}

func (l *library) suggests() map[string]module.Suggests {
	return map[string]module.Suggests{
		suggestDetails: {
			Do: func(r *http.Request, s module.Suggested) (was string, err error) {
				err = l.asPerson(r, func(c *call) (err error) { was, err = c.takeDetails(s); return err })
				return was, err
			},
			Undo: func(r *http.Request, s module.Suggested, was string) error {
				return l.asPerson(r, func(c *call) error { return c.undoDetails(s, was) })
			},
		},
		suggestName: {
			Do: func(r *http.Request, s module.Suggested) (was string, err error) {
				err = l.asPerson(r, func(c *call) error {
					had, err := c.rename(oneWayOf(s))
					b, _ := json.Marshal(had.and(s.Was))
					was = string(b)
					return err
				})
				return was, err
			},
			Undo: func(r *http.Request, s module.Suggested, was string) error {
				return l.asPerson(r, func(c *call) error { return c.undoRename(oneWayOf(s), was) })
			},
		},
	}
}

// asPerson does something with the songs the person asking sees. What it
// says to people is a module.Refused.
func (l *library) asPerson(r *http.Request, f func(c *call) error) error {
	c := &call{library: l, r: r, q: url.Values{}}
	if err := c.scope(); err != nil {
		return err
	}
	err := f(c)
	if err == nil {
		return nil
	}
	if say, ok := said(err); ok {
		return module.Refused(say)
	}
	return err
}

func (l *library) tool(f func(*call, json.RawMessage) (any, error)) func(*http.Request, json.RawMessage) (any, error) {
	return func(r *http.Request, args json.RawMessage) (v any, err error) {
		err = l.asPerson(r, func(c *call) (err error) { v, err = f(c, args); return err })
		return v, err
	}
}

// ---- looking ----

func (c *call) agentLooks(args json.RawMessage) (any, error) {
	var a struct{ IDs []string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.IDs) == 0 || len(a.IDs) > 6 {
		return nil, module.Refused("ask for 1 to 6 albums or songs")
	}
	told, seen := []obj{}, module.Seen{}
	for _, id := range a.IDs {
		o, w := obj{"id": id, "picture": string(module.NoPicture)}, &module.Kept{}
		c.w, c.q = w, url.Values{"id": {id}, "size": {"600"}}
		_, err := c.coverArt()
		if err != nil && !errors.Is(err, errUnknown) {
			return nil, err
		}
		if err == nil && w.Code == http.StatusOK {
			seen.Pictures = append(seen.Pictures, w.Body.Bytes())
			o["picture"] = len(seen.Pictures)
		}
		told = append(told, o)
	}
	seen.Told = obj{"list": told}
	return seen, nil
}

func (c *call) tellAll() (any, error) {
	h, err := c.health()
	if err != nil {
		return nil, err
	}
	g, err := c.getGenres()
	if err != nil {
		return nil, err
	}
	all := h.(obj)
	genres := []obj{}
	for _, x := range g["genres"].(obj)["genre"].([]obj) {
		genres = append(genres, obj{"name": x["value"], "songs": x["songCount"]})
	}
	slices.SortStableFunc(genres, func(a, b obj) int { return b["songs"].(int) - a["songs"].(int) })
	ways := all["ways"].([]twoWays)
	out := obj{"songs": all["songs"], "lacks": all["lacks"], "genres": genres[:min(len(genres), 500)], "writtenInSeveralWays": ways[:min(len(ways), module.MostTold)]}
	w, args := c.where("")
	var albums int
	err = c.DB().QueryRowContext(c.r.Context(), `SELECT count(DISTINCT f.album_key) FROM music_songs f WHERE `+w, args...).Scan(&albums)
	out["albums"] = albums
	return out, err
}

// lookedFor puts what an agent looks for where the web app's lists look for it.
func (c *call) lookedFor(args json.RawMessage, orders func(string) bool) (text, album string, limit, offset int, err error) {
	var a struct {
		Text, Artist, Album, Quality, Lacks, Played, Sort string
		Genre                                             []string
		From, To, BPMFrom, BPMTo                          int
		Rating, Added, Lately, NotLately, Limit, Offset   int
		Starred                                           bool
	}
	if err = module.Args(args, &a); err != nil {
		return
	}
	bad := func(what, v string, ok bool) {
		if v != "" && !ok && err == nil {
			err = module.Refused("there is no " + what + " " + strconv.Quote(v))
		}
	}
	bad("quality", a.Quality, quality[a.Quality] != "")
	bad("lacks", a.Lacks, lacks[a.Lacks] != "")
	bad("played", a.Played, a.Played == "never" || a.Played == "yes")
	bad("sort", a.Sort, orders(a.Sort))
	bad("artist's id", a.Artist, strings.HasPrefix(a.Artist, "ar-"))
	bad("album's id", a.Album, strings.HasPrefix(a.Album, "al-"))
	if err != nil {
		return
	}
	c.q["genre"] = a.Genre
	for k, v := range map[string]string{"artist": a.Artist, "quality": a.Quality, "lacks": a.Lacks, "played": a.Played, "sort": a.Sort} {
		if v != "" {
			c.q.Set(k, v)
		}
	}
	for k, v := range map[string]int{"from": a.From, "to": a.To, "bpmFrom": a.BPMFrom, "bpmTo": a.BPMTo, "rating": a.Rating, "added": a.Added, "lately": a.Lately, "notLately": a.NotLately} {
		if v > 0 {
			c.q.Set(k, strconv.Itoa(v))
		}
	}
	if a.Starred {
		c.q.Set("starred", "1")
	}
	return a.Text, strings.TrimPrefix(a.Album, "al-"), module.HowMany(a.Limit), max(a.Offset, 0), nil
}

func (c *call) tellSongs(args json.RawMessage) (any, error) {
	text, album, limit, offset, err := c.lookedFor(args, func(s string) bool { return songOrders[s] != "" })
	if err != nil {
		return nil, err
	}
	more, order, with := c.wanted()
	if text != "" {
		cond, a := words("f.find", text)
		more, with = and(more, cond), append(with, a...)
	}
	if album != "" {
		more, with = and(more, `f.album_key = ?`), append(with, album)
		if c.q.Get("sort") == "" {
			order = inAlbum
		}
	}
	songs, err := c.briefly("", more, `ORDER BY `+order+` LIMIT ? OFFSET ?`, append(with, limit+1, offset)...)
	return module.Told("songs", songs, limit), err
}

// briefly lists songs with what each says, as it is written.
func (c *call) briefly(join, more, rest string, args ...any) ([]obj, error) {
	w, all := c.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.title, f.artist, f.album, f.album_artist, f.genre, f.year, f.track, f.disc, f.kind, f.bpm, f.duration, f.path, f.album_key,
		coalesce(m.starred, 0) > 0, coalesce(m.rating, 0), coalesce(m.plays, 0)`+from+join+` WHERE `+w+` `+rest, append([]any{c.user.ID}, all...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id int64
		var title, artist, album, albumArtist, genre, kind, p, key string
		var year, track, disc, rating, plays int
		var bpm, seconds float64
		var starred bool
		if err := rows.Scan(&id, &title, &artist, &album, &albumArtist, &genre, &year, &track, &disc, &kind, &bpm, &seconds, &p, &key, &starred, &rating, &plays); err != nil {
			return nil, err
		}
		o := obj{"id": strconv.FormatInt(id, 10), "title": title, "artist": named(artist, unknownArtist), "album": named(album, unknownAlbum), "genre": genre,
			"albumId": "al-" + key, "seconds": int(math.Round(seconds)), "file": path.Base(p)}
		if albumArtist != artist {
			o["albumArtist"] = named(albumArtist, unknownArtist)
		}
		if kind != "" {
			o["kind"] = kind
		}
		if starred {
			o["starred"] = true
		}
		set(o, "year", year)
		set(o, "track", track)
		set(o, "disc", disc)
		set(o, "bpm", int(math.Round(bpm)))
		set(o, "rating", rating)
		set(o, "plays", plays)
		out = append(out, o)
	}
	return out, rows.Err()
}

func (c *call) tellAlbums(args json.RawMessage) (any, error) {
	text, _, limit, offset, err := c.lookedFor(args, func(s string) bool { return albumOrders[s] != "" })
	if err != nil {
		return nil, err
	}
	c.q.Set("size", strconv.Itoa(limit+1))
	c.q.Set("offset", strconv.Itoa(offset))
	if text != "" {
		// The words narrow the songs an album is counted by, all of them.
		cond, a := words("f.sort_album || ' ' || f.sort_artist", text)
		c.cond += ` AND ` + cond
		c.args = append(c.args, a...)
	}
	list, err := c.findAlbums()
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, a := range list.([]obj) {
		out = append(out, only(a, "id", "name", "artist", "artistId", "year", "songCount", "duration", "genres", "releaseTypes", "playCount", "userRating", "starred"))
	}
	return module.Told("albums", out, limit), nil
}

func only(o obj, keys ...string) obj {
	out := obj{}
	for _, k := range keys {
		if v, ok := o[k]; ok {
			out[k] = v
		}
	}
	return out
}

type page struct {
	ID, Text      string
	Limit, Offset int
}

func (c *call) tellArtists(args json.RawMessage) (any, error) {
	var a page
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	limit := module.HowMany(a.Limit)
	cond, with := words("a.sort", a.Text)
	list, err := c.artists(cond, `ORDER BY its_sort, a.key LIMIT ? OFFSET ?`, append(with, limit+1, max(a.Offset, 0))...)
	out := []obj{}
	for _, x := range list {
		out = append(out, only(x, "id", "name", "albumCount", "userRating", "starred"))
	}
	return module.Told("artists", out, limit), err
}

func (c *call) tellPlaylists() (any, error) {
	list, err := c.playlists("")
	out := []obj{}
	for _, p := range list {
		o := only(p, "id", "name", "comment", "songCount", "duration", "owner")
		o["own"] = p["readonly"] == false
		out = append(out, o)
	}
	return obj{"playlists": out}, err
}

func (c *call) tellPlaylist(args json.RawMessage) (any, error) {
	var a page
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	id, err := playlistID(a.ID)
	if err != nil {
		return nil, err
	}
	if p, err := c.playlists(`AND p.id = ?`, id); err != nil || len(p) == 0 {
		return nil, orUnknown(err)
	}
	limit := module.HowMany(a.Limit)
	songs, err := c.briefly(`JOIN music_playlist_songs s ON s.song_id = f.id `, `s.playlist_id = ?`, `ORDER BY s.pos LIMIT ? OFFSET ?`, id, limit+1, max(a.Offset, 0))
	return module.Told("songs", songs, limit), err
}

func orUnknown(err error) error {
	if err == nil {
		return errUnknown
	}
	return err
}

// ---- playlists ----

func (c *call) agentMakes(args json.RawMessage) (any, error) {
	var a struct {
		Name, About string
		Songs       []string
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	c.q = url.Values{"name": {a.Name}, "songId": a.Songs}
	made, err := c.createPlaylist()
	if err != nil {
		return nil, err
	}
	p := made["playlist"].(obj)
	if a.About != "" {
		c.q = url.Values{"playlistId": {p["id"].(string)}, "comment": {a.About}}
		if _, err := c.updatePlaylist(); err != nil {
			return nil, err
		}
	}
	return only(p, "id", "name", "songCount"), nil
}

func (c *call) agentChanges(args json.RawMessage) (any, error) {
	var a struct {
		ID, Name    string
		Add, Remove []string
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	c.q = url.Values{"playlistId": {a.ID}, "songIdToAdd": a.Add}
	if a.Name != "" {
		c.q.Set("name", a.Name)
	}
	id, err := c.mine("playlistId")
	if err != nil {
		return nil, err
	}
	if len(a.Remove) > 0 {
		now, err := c.playlist(id)
		if err != nil {
			return nil, err
		}
		for i, s := range now["playlist"].(obj)["entry"].([]obj) {
			if slices.Contains(a.Remove, s["id"].(string)) {
				c.q.Add("songIndexToRemove", strconv.Itoa(i))
			}
		}
	}
	if _, err := c.updatePlaylist(); err != nil {
		return nil, err
	}
	now, err := c.playlist(id)
	if err != nil {
		return nil, err
	}
	return only(now["playlist"].(obj), "id", "name", "songCount"), nil
}

// ---- playing ----

func heard(p module.Player) obj {
	o := obj{"id": p.ID, "name": p.Name, "playing": p.Playing, "volume": int(math.Round(p.Volume * 100))}
	if p.Title != "" {
		o["title"], o["artist"], o["seconds"], o["length"] = p.Title, p.Artist, int(p.Seconds), int(p.Length)
	}
	if p.Blocked {
		o["blocked"] = true
	}
	return o
}

func (c *call) tellPlayers() any {
	out := []obj{}
	for _, p := range c.Players(c.r) {
		out = append(out, heard(p))
	}
	o := obj{"players": out}
	if len(out) == 0 {
		o["note"] = "Browsy isn't open anywhere now. The person has to open it on the device that should play."
	}
	return o
}

func (c *call) agentPlays(args json.RawMessage) (any, error) {
	var a struct {
		Player, Album, Playlist, When string
		Songs                         []string
		Shuffle                       bool
		Volume                        *int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	ids, from := []string{}, 0
	add := func(songs []obj, err error) error {
		for _, s := range songs {
			ids = append(ids, s["id"].(string))
		}
		return err
	}
	if len(a.Songs) > 0 {
		from++
		for _, s := range a.Songs {
			if _, err := c.songID(s); err != nil {
				return nil, err
			}
		}
		ids = append(ids, a.Songs...)
	}
	if a.Album != "" {
		from++
		key, ok := strings.CutPrefix(a.Album, "al-")
		if !ok {
			return nil, errUnknown
		}
		if err := add(c.songs(`f.album_key = ?`, `ORDER BY `+inAlbum+` LIMIT 1000`, key)); err != nil {
			return nil, err
		}
	}
	if a.Playlist != "" {
		from++
		id, err := playlistID(a.Playlist)
		if err != nil {
			return nil, err
		}
		if p, err := c.playlists(`AND p.id = ?`, id); err != nil || len(p) == 0 {
			return nil, orUnknown(err)
		}
		if err := add(c.briefly(`JOIN music_playlist_songs s ON s.song_id = f.id `, `s.playlist_id = ?`, `ORDER BY s.pos LIMIT 1000`, id)); err != nil {
			return nil, err
		}
	}
	if from != 1 {
		return nil, module.Refused("say which songs, or an album, or a playlist: one of them")
	}
	if len(ids) == 0 {
		return nil, module.Refused("there are no songs in it")
	}
	if a.Shuffle {
		rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	}
	do := a.When
	if do == "" || do == "now" {
		do = "play"
	}
	now, err := c.TellPlayer(c.r, a.Player, module.Tell{Do: do, List: &module.ToPlay{Items: ids}, Volume: loud(a.Volume)})
	if err != nil {
		return nil, err
	}
	o := heard(now)
	o["songs"] = len(ids)
	return o, nil
}

func loud(percent *int) *float64 {
	if percent == nil {
		return nil
	}
	v := float64(min(max(*percent, 0), 100)) / 100
	return &v
}

func (c *call) agentControls(args json.RawMessage) (any, error) {
	var a struct {
		Player, Do string
		Volume     *int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	now, err := c.TellPlayer(c.r, a.Player, module.Tell{Do: a.Do, Volume: loud(a.Volume)})
	if err != nil {
		return nil, err
	}
	return heard(now), nil
}

// ---- suggesting details ----

const lookThere = "The person answers in Browsy, under Suggestions."

func (c *call) suggestSongs(args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Songs      []struct {
			ID  string         `json:"id"`
			Set map[string]any `json:"set"`
			Why string         `json:"why"`
		} `json:"songs"`
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Songs) == 0 {
		return nil, module.Refused("say which songs")
	}
	not, items, ids := []module.NotSuggested{}, []module.Suggested{}, []int64{}
	for _, s := range a.Songs {
		if n, err := c.songID(s.ID); err == nil && !slices.Contains(ids, n) {
			ids = append(ids, n)
		}
	}
	now := map[string]editSong{}
	if len(ids) > 0 {
		songs, err := c.editable(ids, "")
		if err != nil && !errors.Is(err, errUnknown) {
			return nil, err
		}
		for _, s := range songs {
			now[s.ID] = s
		}
	}
	for _, s := range a.Songs {
		is, ok := now[s.ID]
		if !ok {
			not = append(not, module.NotSuggested{Key: s.ID, Why: "there is no such song"})
			continue
		}
		it := module.Suggested{Key: s.ID, Name: is.Now["title"], By: byWhom(is.Now["artist"], is.Now["album"]), Disk: is.at.disk, Path: is.at.path, Why: s.Why}
		why := ""
		if is.Locked {
			why = "the person can't change this song"
		} else if it.Changes, why = changesOf(is, s.Set); why == "" && len(it.Changes) == 0 {
			why = "it says that already"
		}
		if why != "" {
			not = append(not, module.NotSuggested{Key: s.ID, Why: why})
			continue
		}
		items = append(items, it)
	}
	return c.suggest(suggestDetails, a.Title, a.Why, items, not)
}

func byWhom(artist, album string) string {
	return strings.Trim(shown(artist)+" · "+album, " ·")
}

func (c *call) suggest(kind, title, why string, items []module.Suggested, not []module.NotSuggested) (any, error) {
	added := 0
	if len(items) > 0 {
		n, more, err := c.Suggest(c.r, kind, title, why, items)
		if err != nil {
			return nil, err
		}
		added, not = n, append(not, more...)
	}
	return obj{"suggested": added, "leftOut": not, "next": lookThere}, nil
}

func (c *call) agentMarks(args json.RawMessage) (any, error) {
	var a struct {
		IDs      []string
		Favorite *bool
		Stars    *int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	switch {
	case len(a.IDs) == 0 || len(a.IDs) > module.MostTold:
		return nil, module.Refused("say which: 1 to 200 at a time")
	case a.Favorite == nil && a.Stars == nil:
		return nil, module.Refused("say what to change: favorite or stars")
	case a.Stars != nil && (*a.Stars < 0 || *a.Stars > 5):
		return nil, module.Refused("stars are from 0 (none) to 5")
	}
	// All are there, or none is changed.
	var songs []int64
	for _, id := range a.IDs {
		var err error
		if strings.HasPrefix(id, "al-") || strings.HasPrefix(id, "ar-") {
			_, _, err = c.named(id)
		} else {
			var n int64
			n, err = c.songID(id)
			songs = append(songs, n)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := c.sees(songs); err != nil {
		return nil, err
	}
	if a.Favorite != nil {
		c.q = url.Values{"id": a.IDs}
		if _, err := c.star(*a.Favorite); err != nil {
			return nil, err
		}
	}
	if a.Stars != nil {
		for _, id := range a.IDs {
			if err := c.rate(id, *a.Stars); err != nil {
				return nil, err
			}
		}
	}
	return obj{"done": len(a.IDs)}, nil
}

// changesOf is what a song would say instead, or why it can't.
func changesOf(is editSong, want map[string]any) (out []module.Change, why string) {
	for f := range want {
		if !slices.Contains(fieldOrder, f) {
			return nil, "there is no detail called " + strconv.Quote(f)
		}
	}
	for _, f := range fieldOrder {
		v, ok := want[f]
		if !ok {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64: // a year, not in quotation marks
			s = strconv.FormatFloat(x, 'f', -1, 64)
		case nil:
			continue
		default:
			return nil, f + ": write it as text"
		}
		to, err := tidied(f, &s)
		if err != nil {
			return nil, err.Error()
		}
		if to != is.Now[f] {
			out = append(out, module.Change{Field: f, From: is.Now[f], To: to})
		}
	}
	return out, ""
}

// one is the song a suggestion is for, if it still says what it said: from
// before it was taken, or since.
func (c *call) one(s module.Suggested, taken bool) (song editSong, id int64, err error) {
	if id, err = c.songID(s.Key); err != nil {
		return song, id, err
	}
	songs, err := c.editable([]int64{id}, "")
	if err != nil {
		return song, id, err
	}
	song = songs[0]
	if song.Locked {
		return song, id, sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
	}
	for _, ch := range s.Changes {
		is := ch.From
		if taken {
			is = ch.To
		}
		if song.Now[ch.Field] != is {
			return song, id, sayNo{http.StatusConflict, "it was changed meanwhile, and says something else now"}
		}
	}
	return song, id, nil
}

// theirNumbers: those in MusicBrainz are of what the song said.
func theirNumbers(s module.Suggested) bool {
	return slices.ContainsFunc(s.Changes, func(ch module.Change) bool { return ch.Field == "title" || ch.Field == "artist" || ch.Field == "album" })
}

func (c *call) takeDetails(s module.Suggested) (string, error) {
	song, id, err := c.one(s, false)
	if err != nil {
		return "", err
	}
	numbers := map[int64]mediatags.Brainz{}
	if theirNumbers(s) {
		numbers[id] = mediatags.Brainz{}
	}
	was, _ := json.Marshal(song.Brainz)
	_, err = c.apply([]editSong{song}, func(int64, func(string) string) map[string]*string {
		out := map[string]*string{}
		for _, ch := range s.Changes {
			out[ch.Field] = &ch.To
		}
		return out
	}, nil, numbers)
	return string(was), err
}

func (c *call) undoDetails(s module.Suggested, was string) error {
	song, id, err := c.one(s, true)
	if err != nil {
		return err
	}
	numbers := map[int64]mediatags.Brainz{}
	if theirNumbers(s) {
		var b mediatags.Brainz
		if err := json.Unmarshal([]byte(was), &b); err != nil {
			return fmt.Errorf("numbers before: %w", err)
		}
		numbers[id] = b
	}
	_, err = c.apply([]editSong{song}, func(int64, func(string) string) map[string]*string {
		out := map[string]*string{}
		for _, ch := range s.Changes {
			out[ch.Field] = &ch.From
		}
		return out
	}, nil, numbers)
	return err
}

// ---- suggesting names ----

const waysApart = "; " // no name has one

func (c *call) suggestNames(args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Names      []struct {
			Kind string   `json:"kind"`
			From []string `json:"from"`
			To   string   `json:"to"`
			Why  string   `json:"why"`
		} `json:"names"`
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Names) == 0 || len(a.Names) > 100 {
		return nil, module.Refused("suggest 1 to 100 names at a time")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	for _, n := range a.Names {
		key := n.Kind + " " + n.To
		to := clean(n.To, 300)
		from := slices.DeleteFunc(slices.Clone(n.From), func(s string) bool { return s == to || strings.TrimSpace(s) == "" })
		slices.Sort(from)
		from = slices.Compact(from)
		if nameFields[n.Kind] == nil || to == "" || strings.Contains(strings.Join(append(from, to), ""), ";") || len(from) == 0 || len(from) > 20 {
			not = append(not, module.NotSuggested{Key: key, Why: "give a kind, 1 to 20 names to change, and one to write instead, without ;"})
			continue
		}
		it := module.Suggested{Key: key, Name: to, Why: n.Why, Changes: []module.Change{{Field: n.Kind, From: strings.Join(from, waysApart), To: to}}}
		songs, at, err := c.withNames(oneWayOf(it))
		if err != nil {
			return nil, err
		}
		if songs == 0 {
			not = append(not, module.NotSuggested{Key: key, Why: "no song the person can change is written so"})
			continue
		}
		it.By, it.Disk, it.Path = strconv.Itoa(songs), at.disk, at.path
		items = append(items, it)
	}
	return c.suggest(suggestName, a.Title, a.Why, items, not)
}

func oneWayOf(s module.Suggested) oneWay {
	if len(s.Changes) == 0 {
		return oneWay{}
	}
	ch := s.Changes[0]
	return oneWay{Kind: ch.Field, From: strings.Split(ch.From, waysApart), To: ch.To}
}

// withNames counts the songs that have one of the names, and gives the first
// the person can change; none if they can't change any.
func (c *call) withNames(o oneWay) (n int, first place, err error) {
	w, args := c.withName(o)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.disk, f.path FROM music_songs f WHERE `+w+` ORDER BY f.sort_artist, f.sort_album, `+inAlbum, args...)
	if err != nil {
		return 0, first, err
	}
	defer rows.Close()
	for rows.Next() {
		var at place
		if err := rows.Scan(&at.disk, &at.path); err != nil {
			return 0, first, err
		}
		if first == (place{}) && c.CanWrite(c.r, at.disk, at.path) {
			first = at
		}
		n++
	}
	if first == (place{}) {
		n = 0
	}
	return n, first, rows.Err()
}

// and adds what songs said before an earlier go, which failed halfway.
func (b before) and(earlier string) before {
	had := before{}
	json.Unmarshal([]byte(earlier), &had) // or there was none
	for id, fields := range b {
		if had[id] == nil {
			had[id] = map[string]string{}
		}
		maps.Copy(had[id], fields)
	}
	return had
}

func (c *call) undoRename(o oneWay, was string) error {
	had := before{}
	if err := json.Unmarshal([]byte(was), &had); err != nil {
		return fmt.Errorf("names before: %w", err)
	}
	ids := []int64{}
	for id := range had {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for part := range slices.Chunk(ids, mostEdited) {
		songs, err := c.editable(part, "")
		if errors.Is(err, errUnknown) {
			continue // they are gone
		}
		if err != nil {
			return err
		}
		songs = slices.DeleteFunc(songs, func(s editSong) bool { return s.Locked })
		if len(songs) == 0 {
			continue
		}
		if _, err := c.apply(songs, func(id int64, now func(string) string) map[string]*string {
			out := map[string]*string{}
			for f, v := range had[id] {
				if now(f) == o.in(v) { // else someone wrote something else since
					out[f] = &v
				}
			}
			return out
		}, nil, nil); err != nil {
			return err
		}
	}
	return nil
}
