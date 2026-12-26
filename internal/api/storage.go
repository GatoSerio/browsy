package api

import (
	"net/http"
)

// diskCategories is what a whole disk holds by category (videos, photos,
// music, documents, archives, backups, other), from the index. Files inside
// scheduled-copy destinations on this disk count as backups.
func (s *Server) diskCategories(w http.ResponseWriter, r *http.Request) {
	disk, ok := s.readDisk(w, r)
	if !ok {
		return
	}
	// Totals over the whole disk: only for people who can read all of it.
	if !s.checkTree(w, r, disk, "", Read) {
		return
	}
	var roots []string
	rows, err := s.DB.QueryContext(r.Context(), `SELECT dst_path FROM copy_jobs WHERE dst_disk = ?`, disk)
	if err != nil {
		failErr(w, err)
		return
	}
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			roots = append(roots, p)
		}
	}
	rows.Close()
	c, err := s.Index.DiskCategories(r.Context(), disk, roots)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}
