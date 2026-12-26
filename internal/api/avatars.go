package api

import (
	"bytes"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // decode PNG uploads too
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// Avatars: each person may have a picture, cropped round in the browser and
// sent as a square image. Browsy decodes it and saves a fresh JPEG in its
// data folder, so nothing else in the file (camera details, location) is
// kept, and a file that isn't a picture is refused. The web app and the
// Nextcloud apps show it; without one they show initials.

const (
	avatarMaxBytes = 4 << 20
	avatarMaxSide  = 1024
	avatarSide     = 512
)

func (s *Server) avatarPath(uid int64) string {
	return filepath.Join(s.Cfg.DataDir, "avatars", strconv.FormatInt(uid, 10)+".jpg")
}

// setAvatar stores the picture in body for the user.
func (s *Server) setAvatar(uid int64, body io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(body, avatarMaxBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > avatarMaxBytes {
		return errBadRequest("the picture is too big (4 MB at most)")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return errBadRequest("that isn't a JPEG or PNG picture")
	}
	if cfg.Width > avatarMaxSide*4 || cfg.Height > avatarMaxSide*4 || cfg.Width < 16 || cfg.Height < 16 {
		return errBadRequest("the picture must be between 16 and 4096 pixels on each side")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return errBadRequest("that isn't a JPEG or PNG picture")
	}
	img = squareAvatar(img)
	if err := os.MkdirAll(filepath.Dir(s.avatarPath(uid)), 0o755); err != nil {
		return err
	}
	tmp := s.avatarPath(uid) + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 88}); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.avatarPath(uid)); err != nil {
		return err
	}
	_, err = s.DB.Exec(`UPDATE users SET avatar = ? WHERE id = ?`, time.Now().UnixMilli(), uid)
	return err
}

// squareAvatar crops the middle square (the browser sends one already) and
// scales it down to avatarSide, on white (a PNG may be transparent).
func squareAvatar(src image.Image) image.Image {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	out := min(side, avatarSide)
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	if out == side {
		draw.Draw(dst, dst.Bounds(), src, image.Pt(x0, y0), draw.Over)
		return dst
	}
	// Box filter: each output pixel is the average of the source pixels it covers.
	for y := 0; y < out; y++ {
		sy0, sy1 := y0+y*side/out, y0+(y+1)*side/out
		for x := 0; x < out; x++ {
			sx0, sx1 := x0+x*side/out, x0+(x+1)*side/out
			var r, g, bl, a, n uint64
			for sy := sy0; sy < max(sy1, sy0+1); sy++ {
				for sx := sx0; sx < max(sx1, sx0+1); sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			// Over white: colour + (1 - alpha) * white, in 16-bit.
			w := 0xffff*n - a
			px := dst.PixOffset(x, y)
			dst.Pix[px+0] = uint8((r + w) / n >> 8)
			dst.Pix[px+1] = uint8((g + w) / n >> 8)
			dst.Pix[px+2] = uint8((bl + w) / n >> 8)
			dst.Pix[px+3] = 0xff
		}
	}
	return dst
}

func (s *Server) removeAvatar(uid int64) error {
	if err := os.Remove(s.avatarPath(uid)); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, err := s.DB.Exec(`UPDATE users SET avatar = 0 WHERE id = ?`, uid)
	return err
}

func (s *Server) avatarResult(w http.ResponseWriter, err error) {
	if err != nil {
		failShare(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// PUT /api/account/avatar (a JPEG or PNG), DELETE /api/account/avatar
func (s *Server) myAvatarSet(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	err := s.setAvatar(u.ID, r.Body)
	if err == nil {
		s.audit(r, "avatar_set", "", "", nil)
	}
	s.avatarResult(w, err)
}

func (s *Server) myAvatarDelete(w http.ResponseWriter, r *http.Request) {
	s.avatarResult(w, s.removeAvatar(userFrom(r).ID))
}

// PUT/DELETE /api/admin/users/{id}/avatar
func (s *Server) adminAvatarSet(w http.ResponseWriter, r *http.Request) {
	id, ok := s.existingUser(w, r)
	if !ok {
		return
	}
	err := s.setAvatar(id, r.Body)
	if err == nil {
		s.audit(r, "avatar_set", "", "", map[string]int64{"id": id})
	}
	s.avatarResult(w, err)
}

func (s *Server) adminAvatarDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.existingUser(w, r)
	if !ok {
		return
	}
	s.avatarResult(w, s.removeAvatar(id))
}

func (s *Server) existingUser(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE id = ?`, id).Scan(&n)
	if n == 0 {
		fail(w, http.StatusNotFound, "no such user")
		return 0, false
	}
	return id, true
}

// serveAvatar sends the user's picture, or 404 (show initials). Links carry
// the picture's version (?v=), so it can be kept for long.
func (s *Server) serveAvatar(w http.ResponseWriter, r *http.Request, uid int64) {
	f, err := os.Open(s.avatarPath(uid))
	if err != nil {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// GET /api/avatars/{id}: anyone logged in may see anyone's picture (they
// see names in sharing too).
func (s *Server) avatarGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	s.serveAvatar(w, r, id)
}

// GET /index.php/avatar/{user}/{size}[/dark]: the Nextcloud apps' avatars.
func (s *Server) ncAvatar(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ncAuth(w, r); !ok {
		return
	}
	var id int64
	if err := s.DB.QueryRow(`SELECT id FROM users WHERE username = ? AND avatar != 0`, chi.URLParam(r, "user")).Scan(&id); err != nil {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	s.serveAvatar(w, r, id)
}
