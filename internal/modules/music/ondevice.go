package music

import (
	"encoding/json"
	"strconv"
	"strings"
)

// onDevice says, of the songs a browser keeps for when there is no
// connection, which the person still sees, as they are now, and which are
// only away: their disk isn't there, say. The browser deletes the others.
func (c *call) onDevice() (any, error) {
	var req struct {
		Songs []string `json:"songs"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, s := range req.Songs {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			ids = append(ids, n)
		}
	}
	list, _ := json.Marshal(ids)
	const these = `f.id IN (SELECT value FROM json_each(?))`
	songs, err := c.songs(these, "", string(list))
	if err != nil {
		return nil, err
	}
	gone := *c
	gone.cond = strings.Replace(c.cond, isHere, `f.missing_since IS NOT NULL`, 1)
	w, args := gone.where(these, string(list))
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id FROM music_songs f WHERE `+w, args...)
	missing, err := idsOf(rows, err)
	if err != nil {
		return nil, err
	}
	away := []string{}
	for _, n := range missing {
		away = append(away, strconv.FormatInt(n, 10))
	}
	return obj{"songs": songs, "away": away}, nil
}
