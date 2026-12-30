package movies

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// inside is what ffprobe says a film's file holds, as kept.
type inside struct {
	Bitrate  int64     `json:"bitrate,omitempty"`
	Streams  []stream  `json:"streams,omitempty"`
	Chapters []chapter `json:"chapters,omitempty"`
}

type stream struct {
	Type      string  `json:"type"` // video, audio, subtitle, picture or other
	Codec     string  `json:"codec,omitempty"`
	Profile   string  `json:"profile,omitempty"`
	Level     int     `json:"level,omitempty"`
	Lang      string  `json:"lang,omitempty"`
	Title     string  `json:"title,omitempty"`
	Default   bool    `json:"default,omitempty"`
	Forced    bool    `json:"forced,omitempty"`
	Deaf      bool    `json:"deaf,omitempty"`
	Width     int     `json:"width,omitempty"`
	Height    int     `json:"height,omitempty"`
	Aspect    string  `json:"aspect,omitempty"`
	FPS       float64 `json:"fps,omitempty"`
	Bits      int     `json:"bits,omitempty"`
	Pixels    string  `json:"pixels,omitempty"`
	Range     string  `json:"range,omitempty"` // "" (SDR), HDR10, HLG, DOVI…
	Interlace bool    `json:"interlace,omitempty"`
	Channels  int     `json:"channels,omitempty"`
	Layout    string  `json:"layout,omitempty"`
	Rate      int     `json:"rate,omitempty"`
	Bitrate   int64   `json:"bitrate,omitempty"`
}

type chapter struct {
	Start float64 `json:"start"`
	Name  string  `json:"name,omitempty"`
}

// probeAll reads the films' files that weren't read yet.
func (l *library) probeAll(ctx context.Context) error {
	if l.ffprobe == "" {
		return nil
	}
	rows, err := l.DB().QueryContext(ctx, `SELECT id, disk, path FROM movies_films WHERE probed = 0 AND missing_since IS NULL ORDER BY added_at DESC`)
	if err != nil {
		return err
	}
	type job struct {
		id int64
		at place
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.at.disk, &j.at.path); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	defer l.todo.Store(0)
	for i, j := range jobs {
		l.todo.Store(int64(len(jobs) - i))
		in, seconds, err := l.probe(ctx, j.at)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			// Not tried again until the file changes. It may still play.
			slog.Warn("movies: not read", "path", j.at.path, "err", err)
		}
		b, _ := json.Marshal(in)
		if _, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET probed = 1, seconds = ?, inside = ? WHERE id = ?`, seconds, b, j.id); err != nil {
			return err
		}
	}
	return nil
}

// probe asks ffprobe about a file. It is told the format, never left to
// guess (some make it open other files), and sees only this file.
func (l *library) probe(ctx context.Context, at place) (in inside, seconds float64, err error) {
	f, err := l.Open(at.disk, at.path)
	if err != nil {
		return in, 0, err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.ffprobe, "-v", "error", "-protocol_whitelist", "file", "-f", video[formatOf(at.path)].demuxer,
		"-show_format", "-show_streams", "-show_chapters", "-of", "json", "-i", "file:/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	cmd.WaitDelay = 2 * time.Second
	var out, said bytes.Buffer
	cmd.Stdout = &limited{&out, 4 << 20}
	cmd.Stderr = &limited{&said, 2000}
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(said.String()); s != "" {
			slog.Debug("movies: ffprobe", "said", s)
		}
		return in, 0, err
	}
	return readProbe(out.Bytes())
}

// limited keeps the first n bytes.
type limited struct {
	b *bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	l.b.Write(p[:min(len(p), max(0, l.n-l.b.Len()))])
	return len(p), nil
}

func readProbe(b []byte) (in inside, seconds float64, err error) {
	var x struct {
		Format struct {
			Duration string `json:"duration"`
			BitRate  string `json:"bit_rate"`
		} `json:"format"`
		Streams []struct {
			Type       string         `json:"codec_type"`
			Codec      string         `json:"codec_name"`
			Profile    string         `json:"profile"`
			Level      int            `json:"level"`
			Width      int            `json:"width"`
			Height     int            `json:"height"`
			Aspect     string         `json:"display_aspect_ratio"`
			FPS        string         `json:"avg_frame_rate"`
			Pixels     string         `json:"pix_fmt"`
			Transfer   string         `json:"color_transfer"`
			Order      string         `json:"field_order"`
			Channels   int            `json:"channels"`
			Layout     string         `json:"channel_layout"`
			SampleRate string         `json:"sample_rate"`
			BitRate    string         `json:"bit_rate"`
			Is         map[string]int `json:"disposition"`
			Tags       map[string]any `json:"tags"`
			Side       []struct {
				Type       string `json:"side_data_type"`
				Compatible *int   `json:"dv_bl_signal_compatibility_id"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Chapters []struct {
			Start string         `json:"start_time"`
			Tags  map[string]any `json:"tags"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		return in, 0, err
	}
	in.Bitrate = int64(number(x.Format.BitRate, 0))
	for _, s := range x.Streams {
		o := stream{Type: "other", Codec: s.Codec, Title: tag(s.Tags, "title"), Lang: tag(s.Tags, "language"),
			Default: s.Is["default"] == 1, Forced: s.Is["forced"] == 1, Deaf: s.Is["hearing_impaired"] == 1}
		if o.Lang == "und" {
			o.Lang = ""
		}
		if n := langOf(o.Lang); n != "" {
			o.Lang = n
		}
		o.Bitrate, _ = strconv.ParseInt(s.BitRate, 10, 64)
		switch s.Type {
		case "video":
			o.Type = "video"
			if s.Is["attached_pic"] == 1 {
				o.Type = "picture"
				break
			}
			o.Profile, o.Level, o.Width, o.Height, o.Pixels = s.Profile, s.Level, s.Width, s.Height, s.Pixels
			o.Aspect, o.FPS, o.Bits = s.Aspect, rate(s.FPS), 8
			if strings.Contains(s.Pixels, "10") {
				o.Bits = 10
			} else if strings.Contains(s.Pixels, "12") {
				o.Bits = 12
			}
			o.Interlace = s.Order != "" && s.Order != "progressive" && s.Order != "unknown"
			o.Range = map[string]string{"smpte2084": "HDR10", "arib-std-b67": "HLG"}[s.Transfer]
			for _, d := range s.Side {
				if !strings.HasPrefix(d.Type, "DOVI") {
					continue
				}
				o.Range = "DOVI"
				if d.Compatible != nil {
					o.Range += map[int]string{1: "WithHDR10", 2: "WithSDR", 4: "WithHLG"}[*d.Compatible]
				}
			}
		case "audio":
			o.Type, o.Profile, o.Channels, o.Layout = "audio", s.Profile, s.Channels, s.Layout
			o.Rate, _ = strconv.Atoi(s.SampleRate)
		case "subtitle":
			o.Type = "subtitle"
		}
		in.Streams = append(in.Streams, o)
	}
	for _, c := range x.Chapters {
		if len(in.Chapters) < 200 {
			in.Chapters = append(in.Chapters, chapter{number(c.Start, 0), tag(c.Tags, "title")})
		}
	}
	return in, number(x.Format.Duration, 0), nil
}

func tag(tags map[string]any, name string) string {
	for k, v := range tags {
		if s, ok := v.(string); ok && strings.EqualFold(k, name) {
			return clean(s, 200)
		}
	}
	return ""
}

// rate reads "24000/1001".
func rate(s string) float64 {
	a, b, _ := strings.Cut(s, "/")
	n, d := number(a, 0), number(b, 1)
	return n / d
}
