package music

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// The wave of a song: how loud each part of it is. It is made once, the first
// time a song plays where it is shown, and kept.

const (
	waveParts = 300
	waveRate  = 2000 // samples a second: plenty for so few parts
	waveStep  = 100  // samples added up at a time, as nobody knows how many will come
	waveMost  = 6 * 60 * 60
	waveFor   = 2 * time.Minute
)

func (c *call) wave() (any, error) {
	s, err := c.source(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	var size, ctime int64
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT size, ctime FROM music_songs WHERE id = ?`, s.id).Scan(&size, &ctime); err != nil {
		return nil, err
	}
	var wave []byte
	kept := func() bool {
		err = c.DB().QueryRowContext(c.r.Context(), `SELECT wave FROM music_waves WHERE song_id = ? AND size = ? AND ctime = ?`, s.id, size, ctime).Scan(&wave)
		return err == nil
	}
	if !kept() {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if c.ffmpeg == "" {
			return obj{"wave": []int{}}, nil
		}
		done, err := c.waves.Take(c.r.Context(), c.user.ID)
		if err != nil {
			return nil, err
		}
		defer done()
		if !kept() { // someone else may have asked meanwhile
			if wave, err = c.waveOf(s); err != nil {
				if c.r.Context().Err() != nil {
					return nil, err
				}
				slog.Warn("music: no wave", "path", s.at.path, "err", err)
				wave = []byte{} // nor will there be one next time
			}
			if _, err := c.DB().ExecContext(c.r.Context(), `INSERT OR REPLACE INTO music_waves(song_id, size, ctime, wave) VALUES (?, ?, ?, ?)`, s.id, size, ctime, wave); err != nil {
				return nil, err
			}
		}
	}
	out := make([]int, len(wave)) // as numbers: Go writes bytes as text
	for i, b := range wave {
		out[i] = int(b)
	}
	return obj{"wave": out}, nil
}

func (c *call) waveOf(s source) ([]byte, error) {
	f, err := c.Open(s.at.disk, s.at.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(c.r.Context(), waveFor)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.ffmpeg, "-v", "error", "-nostdin", "-threads", "1", "-protocol_whitelist", "file", "-f", demuxers[formatOf(s.at.path)], "-i", "file:/proc/self/fd/3",
		"-map", "0:a:0", "-t", strconv.Itoa(waveMost), "-ac", "1", "-ar", strconv.Itoa(waveRate), "-f", "s16le", "-c:a", "pcm_s16le", "pipe:1")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	steps, readErr := loudness(out)
	if readErr != nil {
		cmd.Process.Kill()
	}
	if err := cmd.Wait(); len(steps) == 0 || ctx.Err() != nil {
		return nil, errors.Join(errors.New("nothing to hear in it"), err, readErr)
	}
	return partsOf(steps), nil
}

// loudness adds up the squares of every few samples.
func loudness(r io.Reader) (steps []float64, err error) {
	in := bufio.NewReaderSize(r, 32<<10)
	b := make([]byte, 2*waveStep)
	for {
		n, err := io.ReadFull(in, b)
		var sum float64
		for i := 0; i+1 < n; i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(b[i:])))
			sum += v * v
		}
		if n > 1 {
			steps = append(steps, sum/float64(n/2))
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return steps, nil
		}
		if err != nil {
			return steps, err
		}
	}
}

func partsOf(steps []float64) []byte {
	parts, most := make([]float64, waveParts), 0.0
	for i := range parts {
		from := i * len(steps) / waveParts
		to := max((i+1)*len(steps)/waveParts, from+1)
		for _, v := range steps[from:to] {
			parts[i] += v / float64(to-from)
		}
		parts[i] = math.Sqrt(parts[i])
		most = max(most, parts[i])
	}
	out := make([]byte, waveParts)
	for i, v := range parts {
		if most > 0 {
			out[i] = byte(math.Round(255 * v / most))
		}
	}
	return out
}
