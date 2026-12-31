package movies

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// The songs of Music, for the TV: they aren't in the lists of the app, but it
// plays those it is sent (tv.go).

// The app wants ids as long as a film's. A song's is eight letters of the
// server's own, then its number.
func (l *library) songMark() string {
	sum := sha256.Sum256([]byte("song " + l.server))
	return hex.EncodeToString(sum[:8])
}

func (l *library) songUID(id string) string {
	return l.songMark() + songTail(id)
}

func songTail(id string) string {
	n, _ := strconv.ParseInt(id, 10, 64)
	return hex.EncodeToString(binary.BigEndian.AppendUint64(nil, uint64(n)))
}

// songID is the song an id of the app means; "" if it isn't one, or the
// person has no music.
func (c *call) songID(uid string) string {
	rest, ok := strings.CutPrefix(plainID(uid), c.songMark())
	b, err := hex.DecodeString(rest)
	if !ok || err != nil || len(b) != 8 || c.Songs(c.r) == nil {
		return ""
	}
	return strconv.FormatInt(int64(binary.BigEndian.Uint64(b)), 10)
}

func (c *call) songIDs(uids []string) (out []string) {
	for _, u := range uids {
		if id := c.songID(u); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (c *call) song(id string) (s module.Song, err error) {
	songs, err := c.Songs(c.r).Get(c.r, []string{id})
	if err == nil && len(songs) == 0 {
		err = notFound
	}
	if err != nil {
		return s, err
	}
	return songs[0], nil
}

func (c *call) songItems(ids []string) (any, error) {
	songs, err := c.Songs(c.r).Get(c.r, ids)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, s := range songs {
		out = append(out, c.songItem(s))
	}
	return list(out, len(out), 0), nil
}

func (c *call) songItem(s module.Song) obj {
	id, ticket := c.songUID(s.ID), c.ticket(c.key)
	out := c.base(id, "Audio", s.Title)
	source := obj{
		"Protocol": "File", "Id": id, "Path": nameOf(s.Path), "Type": "Default", "Container": s.Format, "Name": stem(nameOf(s.Path)), "IsRemote": false, "ETag": ticket,
		"ReadAtNativeFramerate": false, "IgnoreDts": false, "IgnoreIndex": false, "GenPtsInput": false, "SupportsTranscoding": false, "SupportsDirectStream": false,
		"SupportsDirectPlay": true, "IsInfiniteStream": false, "RequiresOpening": false, "RequiresClosing": false, "RequiresLooping": false, "SupportsProbing": true,
		"MediaStreams":     []obj{streamOf(0, stream{Type: "audio", Codec: s.Format, Rate: s.Rate, Channels: s.Channels, Bitrate: int64(s.Kbps) * 1000, Default: true})},
		"MediaAttachments": []obj{}, "Formats": []string{}, "RequiredHttpHeaders": obj{}, "TranscodingSubProtocol": "http", "HasSegments": false,
		"RunTimeTicks": ticks(s.Seconds), "DefaultAudioStreamIndex": 0,
	}
	for k, v := range map[string]any{
		"MediaType": "Audio", "IsFolder": false, "Album": s.Album, "AlbumArtist": s.AlbumArtist, "Artists": []string{s.Artist},
		"AlbumArtists": []obj{}, "ArtistItems": []obj{}, "RunTimeTicks": ticks(s.Seconds), "IndexNumber": s.Track, "ParentIndexNumber": s.Disc,
		"Genres": []string{}, "GenreItems": []obj{}, "Container": s.Format, "MediaSourceCount": 1, "MediaSources": []obj{source},
		"MediaStreams": source["MediaStreams"], "PlayAccess": "Full", "PrimaryImageAspectRatio": 1.0,
		"UserData": obj{"PlaybackPositionTicks": 0, "PlayCount": 0, "IsFavorite": false, "Played": false, "Key": id, "ItemId": id},
	} {
		out[k] = v
	}
	if s.Genre != "" {
		out["Genres"] = []string{s.Genre}
	}
	if s.Year > 0 {
		out["ProductionYear"] = s.Year
	}
	if s.Picture != "" {
		sum := sha256.Sum256([]byte(s.Picture))
		out["ImageTags"] = obj{"Primary": ticket + "." + hex.EncodeToString(sum[:4])}
	}
	return out
}

// sendSong sends a song's file as it is.
func (c *call) sendSong() error {
	id := c.songID(chi.URLParam(c.r, "id"))
	if id == "" {
		return notFound
	}
	s, err := c.song(id)
	if err != nil {
		return err
	}
	f, err := c.Open(s.Disk, s.Path)
	if err != nil {
		return notFound
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	h := c.w.Header()
	h.Set("Content-Type", s.Kind)
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(c.w, c.r, "", st.ModTime().Truncate(time.Second), f)
	return nil
}
