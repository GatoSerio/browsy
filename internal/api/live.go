package api

// Live editing: several people edit one text file at the same time, through
// @codemirror/collab. Browsy is the central authority: it takes changes in
// order, sends them to everyone in the file (long polling), shows where the
// others are, and saves the text a moment after typing stops.
//
// A session lives in memory while someone has the file open. The file on
// disk is the truth between sessions: a change made to it from outside
// (network drive, Nextcloud apps, another program) restarts the session from
// the file when nothing is unsaved, and is kept in Versions when something is.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/collab"
)

// liveTimes are how long things take; tests make them short.
type liveTimes struct {
	tick         time.Duration // how often each session looks after itself
	saveDelay    time.Duration // save after this long without typing...
	saveMax      time.Duration // ...or at least this often while typing goes on
	clientTTL    time.Duration // an editor that stopped asking for changes is gone
	pollWait     time.Duration // longest a pull waits for news
	outsideCheck time.Duration // how often an unchanged session checks the file
	versionEvery time.Duration // an old version is kept at most this often
	giveUp       time.Duration // with no one left, stop retrying a failed save
}

var defaultLiveTimes = liveTimes{
	tick:         500 * time.Millisecond,
	saveDelay:    2 * time.Second,
	saveMax:      10 * time.Second,
	clientTTL:    60 * time.Second,
	pollWait:     25 * time.Second,
	outsideCheck: 3 * time.Second,
	versionEvery: 10 * time.Minute,
	giveUp:       2 * time.Minute,
}

type liveDocs struct {
	mu      sync.Mutex
	byID    map[string]*liveDoc
	byFile  map[string]*liveDoc // disk + "\x00" + path
	times   liveTimes
	closing chan struct{} // closed when the server shuts down
}

func (l *liveDocs) init() {
	if l.byID == nil {
		l.byID = map[string]*liveDoc{}
		l.byFile = map[string]*liveDoc{}
		l.closing = make(chan struct{})
		if l.times == (liveTimes{}) {
			l.times = defaultLiveTimes
		}
	}
}

type liveClient struct {
	user     *auth.User // who they are here; a guest on a link has a negative ID
	guest    string     // a guest's name ("" with an account)
	canWrite bool
	seen     time.Time
	anchor   int
	head     int
	at       int // the version anchor and head are in; -1: no cursor yet
}

type liveDoc struct {
	s                    *Server
	id                   string
	key                  string
	disk, rel, root, abs string
	times                liveTimes

	saveMu sync.Mutex // one save at a time; guards etag, keptAt, audited
	etag   string     // of the file as last read or written here
	keptAt time.Time
	// when each editor's edits were last put in the activity log and Recent
	audited map[string]time.Time

	mu          sync.Mutex
	doc         *collab.Doc
	clients     map[string]*liveClient
	left        map[string]bool // clients that said goodbye: a late pull doesn't bring them back
	dirty       bool
	dirtySince  time.Time
	lastChange  time.Time
	saveNow     bool
	editor      *auth.User // whose account the latest change goes under
	editorGuest string     // the guest who made it, through a link
	rev         int        // bumped when people, cursors or the save status change
	status      string     // "" (all saved), "error"
	note        string     // shown to everyone in the file
	failedSince time.Time
	lastOutside time.Time
	ended       bool // everyone must open the file again
	wake        chan struct{}
}

var liveClientID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// errNotLive: the file can be edited, but not live (the old editor is used).
var errNotLive = errors.New("this file can't be edited live")

// notify wakes everyone waiting for news. d.mu is held.
func (d *liveDoc) notify() {
	close(d.wake)
	d.wake = make(chan struct{})
}

// ---- opening ----

type livePerson struct {
	Client   string `json:"client"`
	UserID   int64  `json:"userId"`
	Name     string `json:"name"`
	Avatar   int64  `json:"avatar,omitempty"`
	CanWrite bool   `json:"canWrite"`
	Guest    bool   `json:"guest,omitempty"`
	Anchor   *int   `json:"anchor,omitempty"`
	Head     *int   `json:"head,omitempty"`
}

// stateLocked is what every answer carries besides the changes. d.mu is held.
func (d *liveDoc) stateLocked(m map[string]any) map[string]any {
	people := []livePerson{}
	for id, c := range d.clients {
		p := livePerson{Client: id, UserID: c.user.ID, Name: c.user.Username, Avatar: c.user.Avatar, CanWrite: c.canWrite, Guest: c.guest != ""}
		if c.at >= 0 {
			a, ok1 := d.doc.MapPos(c.anchor, c.at, -1)
			h, ok2 := d.doc.MapPos(c.head, c.at, -1)
			if ok1 && ok2 {
				p.Anchor, p.Head = &a, &h
			}
		}
		people = append(people, p)
	}
	sort.Slice(people, func(i, j int) bool { return people[i].Client < people[j].Client })
	m["version"] = d.doc.Version()
	m["rev"] = d.rev
	m["people"] = people
	m["status"] = d.status
	m["note"] = d.note
	m["unsaved"] = d.dirty
	return m
}

// liveWho is who asks, and what they may do with a session's file: someone
// signed in, or a guest on an edit link (liveguest.go).
type liveWho struct {
	person *auth.User // who they are in the session
	editor *auth.User // whose account their saves go under
	guest  string     // a guest's name
	access func(d *liveDoc) Access
}

func (s *Server) liveAccount(r *http.Request) liveWho {
	u := userFrom(r)
	return liveWho{person: u, editor: u, access: func(d *liveDoc) Access { return s.accessAt(u, d.disk, d.rel) }}
}

type liveOpenReq struct {
	Disk   string `json:"disk"`
	Path   string `json:"path"`
	Client string `json:"client"`
}

func (s *Server) liveOpen(w http.ResponseWriter, r *http.Request) {
	var req liveOpenReq
	if !readJSON(w, r, &req) {
		return
	}
	root, abs, ok := s.resolve(w, r, req.Disk, req.Path, Read)
	if !ok {
		return
	}
	rel := relTo(root, abs)
	if rel == "" {
		fail(w, http.StatusBadRequest, "invalid path")
		return
	}
	who := s.liveAccount(r)
	s.liveOpenAs(w, who, req.Disk, rel, root, abs, req.Client, nil)
	s.addRecent(who.person, req.Disk, rel, "opened")
}

// liveOpenAs joins who to the session for a file (starting it if needed).
// extra goes in the answer too.
func (s *Server) liveOpenAs(w http.ResponseWriter, who liveWho, disk, rel, root, abs, client string, extra map[string]any) {
	if !liveClientID.MatchString(client) {
		fail(w, http.StatusBadRequest, "invalid client")
		return
	}
	d, err := s.liveFor(disk, rel, root, abs)
	if err != nil {
		var le *liveErr
		switch {
		case errors.Is(err, errNotLive):
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": err.Error(), "live": false})
		case errors.As(err, &le):
			fail(w, le.status, le.msg)
		default:
			failErr(w, err)
		}
		return
	}
	a := who.access(d)
	if a < Read {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	canWrite := a == Write
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.clients[client]; c != nil && c.user.ID != who.person.ID {
		fail(w, http.StatusBadRequest, "invalid client")
		return
	}
	d.clients[client] = &liveClient{user: who.person, guest: who.guest, canWrite: canWrite, seen: time.Now(), at: -1}
	delete(d.left, client)
	d.rev++
	d.notify()
	out := d.stateLocked(map[string]any{"session": d.id, "doc": d.doc.String(), "canWrite": canWrite})
	for k, v := range extra {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
}

// liveFor returns the session for a file, starting one if there is none.
func (s *Server) liveFor(disk, rel, root, abs string) (*liveDoc, error) {
	key := disk + "\x00" + rel
	s.live.mu.Lock()
	s.live.init()
	if d := s.live.byFile[key]; d != nil {
		s.live.mu.Unlock()
		return d, nil
	}
	s.live.mu.Unlock()

	text, etag, err := readLiveText(abs)
	if err != nil {
		return nil, err
	}
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	if d := s.live.byFile[key]; d != nil { // someone else was quicker
		return d, nil
	}
	doc := collab.NewDoc(text)
	doc.MaxLen = maxEditSize
	d := &liveDoc{
		s: s, id: randomID() + randomID(), key: key, disk: disk, rel: rel, root: root, abs: abs,
		times: s.live.times, etag: etag, audited: map[string]time.Time{},
		doc: doc, clients: map[string]*liveClient{}, left: map[string]bool{}, wake: make(chan struct{}), lastOutside: time.Now(),
	}
	s.live.byID[d.id] = d
	s.live.byFile[key] = d
	go d.run(s.live.closing)
	return d, nil
}

// readLiveText reads a file for live editing: plain UTF-8 text, at most
// maxEditSize. Other text files open in the old editor.
func readLiveText(abs string) (text, etag string, err error) {
	f, err := os.Open(abs)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", errNotLive
	}
	if info.Size() > maxEditSize {
		return "", "", &liveErr{http.StatusRequestEntityTooLarge, "too big to edit here (over 2 MB)"}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxEditSize+1))
	if err != nil {
		return "", "", err
	}
	if !looksText(b) {
		return "", "", &liveErr{http.StatusUnsupportedMediaType, "not a text file"}
	}
	if !utf8.Valid(b) {
		return "", "", errNotLive // saving it back as UTF-8 would change bytes nobody touched
	}
	return string(b), fileETag(info), nil
}

// liveSession finds the session a request names, and who's access to its
// file. It answers (and returns nil) when there is none or no access.
func (s *Server) liveSession(w http.ResponseWriter, who liveWho, id string, need Access) (*liveDoc, bool) {
	s.live.mu.Lock()
	s.live.init()
	d := s.live.byID[id]
	s.live.mu.Unlock()
	if d == nil {
		writeJSON(w, http.StatusOK, map[string]any{"reset": true}) // ended: open the file again
		return nil, false
	}
	a := who.access(d)
	if a < need {
		msg := "you can't open this file any more"
		if need == Write && a >= Read {
			msg = "you can't change this file"
		}
		fail(w, http.StatusForbidden, msg)
		return nil, false
	}
	return d, a == Write
}

// ---- pulling changes ----

func (s *Server) livePull(w http.ResponseWriter, r *http.Request) {
	s.livePullAs(w, r, s.liveAccount(r))
}

func (s *Server) livePullAs(w http.ResponseWriter, r *http.Request, who liveWho) {
	q := r.URL.Query()
	d, canWrite := s.liveSession(w, who, q.Get("session"), Read)
	if d == nil {
		return
	}
	client := q.Get("client")
	version, err1 := strconv.Atoi(q.Get("version"))
	rev, err2 := strconv.Atoi(q.Get("rev"))
	if err1 != nil || err2 != nil || !liveClientID.MatchString(client) {
		fail(w, http.StatusBadRequest, "invalid pull")
		return
	}
	u := who.person
	timeout := time.NewTimer(d.times.pollWait)
	defer timeout.Stop()
	d.mu.Lock()
	for {
		c := d.clients[client]
		if c == nil && d.left[client] {
			d.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"left": true})
			return
		}
		if c == nil || c.user.ID != u.ID {
			// Gone for a while (a sleeping laptop): back in, if the id is theirs to take.
			if c != nil {
				d.mu.Unlock()
				fail(w, http.StatusBadRequest, "invalid client")
				return
			}
			c = &liveClient{user: u, guest: who.guest, at: -1}
			d.clients[client] = c
			d.rev++
			d.notify()
		}
		c.seen = time.Now()
		if c.canWrite != canWrite {
			c.canWrite = canWrite
			d.rev++
			d.notify()
		}
		ups, ok := d.doc.Since(version)
		if d.ended || !ok {
			d.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"reset": true})
			return
		}
		if len(ups) > 0 || rev != d.rev {
			out := d.stateLocked(map[string]any{"updates": ups, "canWrite": canWrite})
			d.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		wake := d.wake
		d.mu.Unlock()
		select {
		case <-wake:
		case <-timeout.C:
			d.mu.Lock()
			out := d.stateLocked(map[string]any{"updates": []collab.Update{}, "canWrite": canWrite})
			d.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		case <-s.live.closing:
			writeJSON(w, http.StatusOK, map[string]any{"updates": []collab.Update{}, "closing": true})
			return
		case <-r.Context().Done():
			return
		}
		d.mu.Lock()
	}
}

// ---- pushing changes ----

type livePushReq struct {
	Session string          `json:"session"`
	Client  string          `json:"client"`
	Version int             `json:"version"`
	Updates []collab.Update `json:"updates"`
	Anchor  *int            `json:"anchor"` // where the sender's cursor is after the updates
	Head    *int            `json:"head"`
}

func (s *Server) livePush(w http.ResponseWriter, r *http.Request) {
	s.livePushAs(w, r, s.liveAccount(r))
}

func (s *Server) livePushAs(w http.ResponseWriter, r *http.Request, who liveWho) {
	r.Body = http.MaxBytesReader(w, r.Body, 4*maxEditSize)
	var req livePushReq
	if !readJSON(w, r, &req) {
		return
	}
	d, _ := s.liveSession(w, who, req.Session, Write)
	if d == nil {
		return
	}
	u := who.person
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.clients[req.Client]
	if c == nil || c.user.ID != u.ID {
		fail(w, http.StatusBadRequest, "invalid client")
		return
	}
	if d.ended {
		writeJSON(w, http.StatusOK, map[string]any{"reset": true})
		return
	}
	ok, err := d.doc.Push(req.Version, req.Updates)
	if err != nil {
		msg := "these changes don't fit the file"
		if errors.Is(err, collab.ErrTooLong) {
			msg = "too big to save here (over 2 MB)"
		}
		fail(w, http.StatusBadRequest, msg)
		return
	}
	if ok && len(req.Updates) > 0 {
		now := time.Now()
		if !d.dirty {
			d.dirty, d.dirtySince = true, now
		}
		d.lastChange = now
		d.editor, d.editorGuest = who.editor, who.guest
		if req.Anchor != nil && req.Head != nil {
			c.anchor, c.head, c.at = *req.Anchor, *req.Head, d.doc.Version()
		}
		d.rev++
		d.notify()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
}

// ---- cursors, leaving, saving now ----

type liveCursorReq struct {
	Session string `json:"session"`
	Client  string `json:"client"`
	Version int    `json:"version"`
	Anchor  int    `json:"anchor"`
	Head    int    `json:"head"`
}

func (s *Server) liveCursor(w http.ResponseWriter, r *http.Request) {
	s.liveCursorAs(w, r, s.liveAccount(r))
}

func (s *Server) liveCursorAs(w http.ResponseWriter, r *http.Request, who liveWho) {
	var req liveCursorReq
	if !readJSON(w, r, &req) {
		return
	}
	d, _ := s.liveSession(w, who, req.Session, Read)
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.clients[req.Client]; c != nil && c.user.ID == who.person.ID && req.Anchor >= 0 && req.Head >= 0 {
		if _, ok := d.doc.Since(req.Version); ok {
			c.anchor, c.head, c.at = req.Anchor, req.Head, req.Version
			c.seen = time.Now()
			d.rev++
			d.notify()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type liveLeaveReq struct {
	Session string `json:"session"`
	Client  string `json:"client"`
}

func (s *Server) liveLeave(w http.ResponseWriter, r *http.Request) {
	s.liveLeaveAs(w, r, s.liveAccount(r))
}

func (s *Server) liveLeaveAs(w http.ResponseWriter, r *http.Request, who liveWho) {
	var req liveLeaveReq
	if !readJSON(w, r, &req) {
		return
	}
	s.live.mu.Lock()
	s.live.init()
	d := s.live.byID[req.Session]
	s.live.mu.Unlock()
	if d != nil {
		d.mu.Lock()
		if c := d.clients[req.Client]; c != nil && c.user.ID == who.person.ID {
			delete(d.clients, req.Client)
			d.left[req.Client] = true
			d.saveNow = d.saveNow || len(d.clients) == 0
			d.rev++
			d.notify()
		}
		d.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// liveSave saves now (Ctrl+S) and says how it went.
func (s *Server) liveSave(w http.ResponseWriter, r *http.Request) {
	s.liveSaveAs(w, r, s.liveAccount(r))
}

func (s *Server) liveSaveAs(w http.ResponseWriter, r *http.Request, who liveWho) {
	var req liveLeaveReq
	if !readJSON(w, r, &req) {
		return
	}
	d, _ := s.liveSession(w, who, req.Session, Write)
	if d == nil {
		return
	}
	d.save()
	d.mu.Lock()
	defer d.mu.Unlock()
	writeJSON(w, http.StatusOK, d.stateLocked(map[string]any{}))
}

// ---- looking after a session ----

func (d *liveDoc) run(closing <-chan struct{}) {
	t := time.NewTicker(d.times.tick)
	defer t.Stop()
	for {
		select {
		case <-closing:
			return
		case <-t.C:
		}
		if d.tick() {
			return
		}
	}
}

// tick drops editors who left without saying, saves when it's time,
// notices changes made to the file from outside, and ends the session when
// no one is left and everything is saved. It reports whether it ended.
func (d *liveDoc) tick() (ended bool) {
	now := time.Now()
	d.mu.Lock()
	for id, c := range d.clients {
		if now.Sub(c.seen) > d.times.clientTTL {
			delete(d.clients, id)
			d.rev++
			d.notify()
		}
	}
	due := d.dirty && (d.saveNow || now.Sub(d.lastChange) >= d.times.saveDelay || now.Sub(d.dirtySince) >= d.times.saveMax)
	alone := len(d.clients) == 0
	checkOutside := !d.dirty && !alone && now.Sub(d.lastOutside) >= d.times.outsideCheck
	if checkOutside {
		d.lastOutside = now
	}
	if alone && d.dirty && d.status == "error" && now.Sub(d.failedSince) > d.times.giveUp {
		slog.Warn("live edit: giving up saving", "disk", d.disk, "path", d.rel, "note", d.note)
		d.dirty = false
	}
	if alone && !d.dirty {
		d.mu.Unlock()
		d.end()
		return true
	}
	d.mu.Unlock()

	if due {
		d.save()
	}
	if checkOutside && d.changedOutside() {
		d.mu.Lock()
		quiet := !d.dirty // nothing was typed meanwhile
		d.mu.Unlock()
		if quiet {
			d.end() // everyone opens the file again, with its new contents
			return true
		}
	}
	return false
}

// changedOutside says whether the file is no longer what was last read or
// written here.
func (d *liveDoc) changedOutside() bool {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	info, err := os.Lstat(d.abs)
	return err != nil || fileETag(info) != d.etag
}

// end closes the session: everyone in it is told to open the file again.
func (d *liveDoc) end() {
	d.s.live.mu.Lock()
	if d.s.live.byID[d.id] == d {
		delete(d.s.live.byID, d.id)
	}
	if d.s.live.byFile[d.key] == d {
		delete(d.s.live.byFile, d.key)
	}
	d.s.live.mu.Unlock()
	d.mu.Lock()
	d.ended = true
	d.notify()
	d.mu.Unlock()
}

// save writes the text to the file if anything is unsaved.
func (d *liveDoc) save() {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	d.mu.Lock()
	if !d.dirty {
		d.saveNow = false
		d.mu.Unlock()
		return
	}
	text, version, editor, guest := d.doc.String(), d.doc.Version(), d.editor, d.editorGuest
	d.mu.Unlock()

	outside, err := d.write(text, editor, guest)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.saveNow = false
	if err != nil {
		if d.status != "error" {
			d.failedSince = time.Now()
		}
		d.status, d.note = "error", "Not saved: "+err.Error()
	} else {
		d.dirty = d.doc.Version() != version // typed while saving: save again soon
		if d.dirty {
			d.dirtySince = time.Now()
		}
		d.status, d.note = "", ""
		if outside {
			d.note = "The file was also changed outside this editor. That version is kept in Versions."
		}
	}
	d.rev++
	d.notify()
}

// write puts text in the file, for editor (or a guest on their link). d.saveMu
// is held. outside reports that the file had been changed by something else
// since this session last read or wrote it (that version is kept).
func (d *liveDoc) write(text string, editor *auth.User, guest string) (outside bool, err error) {
	if len(text) > maxEditSize {
		return false, errors.New("too big to save here (over 2 MB)")
	}
	info, err := os.Lstat(d.abs)
	if err != nil {
		return false, errors.New("the file was moved or deleted, so the changes here can't be saved to it. Copy them before closing")
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("not a regular file any more")
	}
	outside = fileETag(info) != d.etag
	ctx := context.Background()
	if err := d.s.checkWrite(ctx, editor, d.disk, d.rel, int64(len(text))); err != nil {
		return false, err
	}
	undo := func() {}
	now := time.Now()
	if outside || now.Sub(d.keptAt) >= d.times.versionEvery {
		undo = d.s.keepVersion(editor.ID, d.disk, d.abs)
		d.keptAt = now
	}
	if err := writeFileAtomic(d.root, d.abs, []byte(text), info.Mode().Perm()); err != nil {
		undo()
		return false, err
	}
	if info, err = os.Stat(d.abs); err == nil {
		d.etag = fileETag(info)
	}
	// The activity log and Recent hear about each editor every few minutes,
	// not every few seconds.
	key := strconv.FormatInt(editor.ID, 10) + "|" + guest
	if now.Sub(d.audited[key]) >= d.times.versionEvery {
		d.audited[key] = now
		detail := map[string]any{"size": len(text), "live": true}
		if guest != "" {
			detail["guest"] = guest // through their edit link
		} else {
			d.s.addRecent(editor, d.disk, d.rel, "edited")
		}
		d.s.auditAs(editor, "edit", d.disk, d.rel, detail)
	}
	d.s.changed(d.disk, path.Dir("/" + d.rel)[1:])
	return outside, nil
}

// LiveShutdown saves every live session; for when the server stops.
func (s *Server) LiveShutdown() {
	s.live.mu.Lock()
	s.live.init()
	close(s.live.closing)
	docs := make([]*liveDoc, 0, len(s.live.byID))
	for _, d := range s.live.byID {
		docs = append(docs, d)
	}
	s.live.mu.Unlock()
	for _, d := range docs {
		d.save()
	}
}

// liveErr is an error with the HTTP status to answer it with.
type liveErr struct {
	status int
	msg    string
}

func (e *liveErr) Error() string { return e.msg }
