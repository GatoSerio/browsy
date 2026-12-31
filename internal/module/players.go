package module

import "net/http"

// Player is a device of a person that can play: Browsy open in a browser.
// Browsy can tell it what to play.
type Player struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Playing  bool    `json:"playing"`
	Blocked  bool    `json:"blocked,omitempty"` // the browser there wants a press before it makes a sound
	Title    string  `json:"title,omitempty"`   // of what is in it
	Artist   string  `json:"artist,omitempty"`
	Cover    string  `json:"cover,omitempty"`
	Seconds  float64 `json:"seconds,omitempty"` // how far it is
	Length   float64 `json:"length,omitempty"`
	Volume   float64 `json:"volume"`             // 0 to 1
	NoVolume bool    `json:"noVolume,omitempty"` // only its own buttons change it
	List     *ToPlay `json:"list,omitempty"`     // only when it was told to give what it has
}

// ToPlay is what to play: things of a module, as it knows them.
type ToPlay struct {
	Module  string   `json:"module"`
	Items   []string `json:"items"`
	At      int      `json:"at"` // which to start with
	Seconds float64  `json:"seconds"`
}

// Tell is what a player can be told to do.
type Tell struct {
	Do     string   `json:"do"` // one of Tells
	List   *ToPlay  `json:"list,omitempty"`
	Volume *float64 `json:"volume,omitempty"`
	To     float64  `json:"to,omitempty"` // seconds, for seek
}

// Tells are what a player understands. next and last put the list after what
// plays now, or at the end. give stops it, and it says what it had.
var Tells = []string{"play", "next", "last", "pause", "resume", "skip", "back", "seek", "volume", "give"}

// Song is one that another module's apps can play: Movies has the TV.
type Song struct {
	ID, Title, Artist, Album, AlbumArtist, Genre string
	Year, Track, Disc                            int
	Seconds                                      float64
	Kbps, Rate, Channels                         int
	Disk, Path, Format, Kind                     string // the file, for Host.Open, and its MIME type
	Picture                                      string // its address in the web app; "" for none
}

// Songs is what a module with songs offers for that. Each looks again at what
// the person making the request may hear.
type Songs struct {
	Module string // set by Browsy
	// Get is those of them that are there, in the order asked for.
	Get func(r *http.Request, ids []string) ([]Song, error)
	// SendPicture sends the picture of one.
	SendPicture func(w http.ResponseWriter, r *http.Request, id string)
	// Heard is told that the person began to hear one with an app, or (done)
	// heard enough of it to count.
	Heard func(r *http.Request, id, app string, done bool) error
}
