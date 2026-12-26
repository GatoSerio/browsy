package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/recipeimport"
)

// importFetcher fetches recipe pages; only public addresses (tests swap it).
var importFetcher = recipeimport.New()

// fsImportRecipe reads the recipe at a link and saves it in a folder as
// Title.cook, with its photo as Title.jpg next to it.
func (s *Server) fsImportRecipe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk  string `json:"disk"`
		Dir   string `json:"dir"`
		URL   string `json:"url"`
		Photo bool   `json:"photo"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if _, err := recipeimport.CheckURL(req.URL); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	rec, err := importFetcher.Fetch(ctx, req.URL)
	switch {
	case errors.Is(err, recipeimport.ErrNoRecipe):
		fail(w, http.StatusUnprocessableEntity, "No recipe was found on that page. Sites that show one usually describe it for search engines; this one doesn’t.")
		return
	case errors.Is(err, recipeimport.ErrBlocked), errors.Is(err, recipeimport.ErrURL):
		fail(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
		return
	}

	stem := recipeStem(rec.Name)
	rel := relTo(root, dirAbs)
	u := userFrom(r)
	cookName, err := s.uniqueOpenName(u, req.Disk, rel, dirAbs, stem+".cook")
	if err != nil {
		failErr(w, err)
		return
	}
	stem = strings.TrimSuffix(cookName, ".cook")
	var img *recipeimport.Image
	if req.Photo && rec.Image != "" {
		img = importFetcher.FetchImage(ctx, rec.Image)
	}
	imgName := ""
	if img != nil {
		imgName = stem + img.Ext
		if _, err := os.Lstat(filepath.Join(dirAbs, imgName)); err == nil || s.nameClosed(u, req.Disk, path.Join(rel, imgName)) {
			img, imgName = nil, ""
		}
	}
	text := recipeimport.Cooklang(rec, "")
	if err := s.checkWrite(r.Context(), u, req.Disk, path.Join(rel, cookName), int64(len(text))+int64(len(imgData(img)))); err != nil {
		failErr(w, err)
		return
	}
	if err := writeNew(filepath.Join(dirAbs, cookName), []byte(text)); err != nil {
		failErr(w, err)
		return
	}
	s.wroteQuota(req.Disk, path.Join(rel, cookName), int64(len(text)))
	if img != nil {
		if err := writeNew(filepath.Join(dirAbs, imgName), img.Data); err == nil {
			s.wroteQuota(req.Disk, path.Join(rel, imgName), int64(len(img.Data)))
		} else {
			imgName = ""
		}
	}
	s.audit(r, "newfile", req.Disk, path.Join(rel, cookName), map[string]any{"from": rec.URL})
	s.addRecent(u, req.Disk, path.Join(rel, cookName), "edited")
	s.changed(req.Disk, rel)
	writeJSON(w, http.StatusOK, map[string]any{"name": cookName, "photo": imgName, "title": rec.Name})
}

func imgData(i *recipeimport.Image) []byte {
	if i == nil {
		return nil
	}
	return i.Data
}

func writeNew(p string, b []byte) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
	}
	return err
}

// recipeStem: a recipe's title as a file name.
func recipeStem(title string) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case r < 32, strings.ContainsRune(`/\:*?"<>|`, r):
			return ' '
		}
		return r
	}, title)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, ". ")
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimSpace(string(r[:80]))
	}
	if s == "" || fsx.ValidName(s+".cook") != nil {
		s = "Recipe"
	}
	return s
}
