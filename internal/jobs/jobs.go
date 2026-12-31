// Package jobs runs long operations (copy, move, empty trash) in the
// background and broadcasts their progress, plus file-change notices, to
// connected clients.
package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"
)

type Status string

const (
	Queued    Status = "queued"
	Running   Status = "running"
	Done      Status = "done"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

type Job struct {
	ID         string     `json:"id"`
	UserID     int64      `json:"userId"`
	Type       string     `json:"type"`
	Title      string     `json:"title"`
	Status     Status     `json:"status"`
	BytesTotal int64      `json:"bytesTotal"`
	BytesDone  int64      `json:"bytesDone"`
	FilesTotal int64      `json:"filesTotal"`
	FilesDone  int64      `json:"filesDone"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`

	cancel   context.CancelFunc
	lastEmit time.Time
	m        *Manager
}

// Event is sent to clients over /api/events.
type Event struct {
	Type string `json:"type"` // "job" | "fs" | "suggestions" | "players" | "play"
	Job  *Job   `json:"job,omitempty"`
	Disk string `json:"disk,omitempty"`
	Dir  string `json:"dir,omitempty"` // folder whose contents changed

	// "play" is for one page of the person's, which answers by the ID.
	Tab  string `json:"tab,omitempty"`
	ID   int64  `json:"id,omitempty"`
	Play any    `json:"play,omitempty"`
}

type subscriber struct {
	userID  int64
	isAdmin bool
	canSee  func(disk, dir string) bool
	ch      chan Event
}

type Manager struct {
	db    *sql.DB
	sem   chan struct{}
	mu    sync.Mutex
	lanes map[string]chan struct{}
	jobs  map[string]*Job
	subs  map[*subscriber]struct{}
}

func NewManager(db *sql.DB, workers int) *Manager {
	_, err := db.Exec(`UPDATE jobs SET status = 'failed', error = 'interrupted by restart', finished_at = CURRENT_TIMESTAMP
		WHERE status IN ('queued', 'running')`)
	if err != nil {
		slog.Error("jobs: mark interrupted", "err", err)
	}
	return &Manager{db: db, sem: make(chan struct{}, workers), lanes: map[string]chan struct{}{}, jobs: map[string]*Job{}, subs: map[*subscriber]struct{}{}}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Submit queues fn to run in the background and returns a snapshot of the
// new job right away.
func (m *Manager) Submit(userID int64, typ, title string, fn func(ctx context.Context, j *Job) error) Job {
	return m.submit(m.sem, false, userID, typ, title, fn)
}

// SubmitIn is Submit for work that can take hours: those of one lane go one
// at a time, and never in the way of copies. fn is called even if the job was
// cancelled before its turn, with a context that has ended.
func (m *Manager) SubmitIn(lane string, userID int64, typ, title string, fn func(ctx context.Context, j *Job) error) Job {
	m.mu.Lock()
	sem := m.lanes[lane]
	if sem == nil {
		sem = make(chan struct{}, 1)
		m.lanes[lane] = sem
	}
	m.mu.Unlock()
	return m.submit(sem, true, userID, typ, title, fn)
}

func (m *Manager) submit(sem chan struct{}, always bool, userID int64, typ, title string, fn func(ctx context.Context, j *Job) error) Job {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{ID: newID(), UserID: userID, Type: typ, Title: title, Status: Queued, CreatedAt: time.Now().UTC(), cancel: cancel, m: m}
	m.mu.Lock()
	m.jobs[j.ID] = j
	snap := j.snapshot()
	m.mu.Unlock()
	_, err := m.db.Exec(`INSERT INTO jobs(id, user_id, type, status, title, created_at) VALUES (?,?,?,?,?,?)`,
		j.ID, userID, typ, j.Status, title, j.CreatedAt)
	if err != nil {
		slog.Error("jobs: insert", "err", err)
	}
	m.emit(j, true)

	run := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("jobs: panic", "job", j.ID, "panic", r)
				err = errors.New("internal error")
			}
		}()
		return fn(ctx, j)
	}
	go func() {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			if always {
				_ = run()
			}
			m.finish(j, ctx.Err())
			return
		}
		defer func() { <-sem }()
		m.mu.Lock()
		j.Status = Running
		m.mu.Unlock()
		m.emit(j, true)
		m.finish(j, run())
	}()
	return snap
}

func (m *Manager) finish(j *Job, err error) {
	now := time.Now().UTC()
	m.mu.Lock()
	j.FinishedAt = &now
	switch {
	case err == nil:
		j.Status = Done
	case errors.Is(err, context.Canceled):
		j.Status = Cancelled
	default:
		j.Status = Failed
		j.Error = err.Error()
	}
	j.cancel()
	m.mu.Unlock()
	_, dbErr := m.db.Exec(`UPDATE jobs SET status=?, error=?, bytes_total=?, bytes_done=?, files_total=?, files_done=?, finished_at=? WHERE id=?`,
		j.Status, j.Error, j.BytesTotal, j.BytesDone, j.FilesTotal, j.FilesDone, now, j.ID)
	if dbErr != nil {
		slog.Error("jobs: update", "err", dbErr)
	}
	m.emit(j, true)
}

// SetTotals records the size of the work, once it is known.
func (j *Job) SetTotals(files, bytes int64) {
	j.m.mu.Lock()
	j.FilesTotal, j.BytesTotal = files, bytes
	j.m.mu.Unlock()
	j.m.emit(j, true)
}

// Add reports progress; it is safe to call very often (emits ~4 times/second).
func (j *Job) Add(bytes int64, fileDone bool) {
	j.m.mu.Lock()
	j.BytesDone += bytes
	if fileDone {
		j.FilesDone++
	}
	j.m.mu.Unlock()
	j.m.emit(j, false)
}

func (m *Manager) Cancel(id string, userID int64, isAdmin bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok || (!isAdmin && j.UserID != userID) {
		return false
	}
	j.cancel()
	return true
}

// Prune drops the records of jobs that finished more than maxAge ago.
func (m *Manager) Prune(ctx context.Context, maxAge time.Duration) {
	if _, err := m.db.ExecContext(ctx, `DELETE FROM jobs WHERE finished_at IS NOT NULL AND created_at < ?`, time.Now().Add(-maxAge).UTC()); err != nil {
		slog.Warn("jobs: prune", "err", err)
	}
}

// List returns recent jobs visible to the user, newest first. Finished jobs
// older than an hour are dropped from memory.
func (m *Manager) List(userID int64, isAdmin bool) []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	for id, j := range m.jobs {
		if j.FinishedAt != nil && time.Since(*j.FinishedAt) > time.Hour {
			delete(m.jobs, id)
			continue
		}
		if isAdmin || j.UserID == userID {
			out = append(out, j.snapshot())
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.After(out[b].CreatedAt) })
	return out
}

// snapshot copies the exported fields; callers must hold m.mu.
func (j *Job) snapshot() Job {
	return Job{ID: j.ID, UserID: j.UserID, Type: j.Type, Title: j.Title, Status: j.Status,
		BytesTotal: j.BytesTotal, BytesDone: j.BytesDone, FilesTotal: j.FilesTotal, FilesDone: j.FilesDone,
		Error: j.Error, CreatedAt: j.CreatedAt, FinishedAt: j.FinishedAt}
}

func (m *Manager) emit(j *Job, force bool) {
	m.mu.Lock()
	if !force && time.Since(j.lastEmit) < 250*time.Millisecond {
		m.mu.Unlock()
		return
	}
	j.lastEmit = time.Now()
	snap := j.snapshot()
	m.mu.Unlock()
	m.publish(Event{Type: "job", Job: &snap}, snap.UserID)
}

// Tell sends one person's open browsers an event, whoever else is an admin.
func (m *Manager) Tell(user int64, ev Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for s := range m.subs {
		if s.userID != user {
			continue
		}
		select {
		case s.ch <- ev:
		default:
		}
	}
}

// Changed tells clients that the contents of a folder changed.
func (m *Manager) Changed(disk, dir string) {
	m.publish(Event{Type: "fs", Disk: disk, Dir: dir}, -1)
}

// publish sends ev to everyone when owner < 0, else to the owner and admins.
func (m *Manager) publish(ev Event, owner int64) {
	m.mu.Lock()
	subs := make([]*subscriber, 0, len(m.subs))
	for s := range m.subs {
		subs = append(subs, s)
	}
	m.mu.Unlock()
	// Not under the lock: canSee may read the database, and every running
	// copy takes the lock to report its progress.
	for _, s := range subs {
		if owner >= 0 && !s.isAdmin && s.userID != owner {
			continue
		}
		if ev.Disk != "" && !s.isAdmin && !s.canSee(ev.Disk, ev.Dir) {
			continue
		}
		select {
		case s.ch <- ev:
		default: // slow client: drop; it refreshes on reconnect
		}
	}
}

// Subscribe registers a client. canSee filters folder-change events to the
// folders the user may see.
func (m *Manager) Subscribe(userID int64, isAdmin bool, canSee func(disk, dir string) bool) (<-chan Event, func()) {
	s := &subscriber{userID: userID, isAdmin: isAdmin, canSee: canSee, ch: make(chan Event, 64)}
	m.mu.Lock()
	m.subs[s] = struct{}{}
	m.mu.Unlock()
	return s.ch, func() {
		m.mu.Lock()
		delete(m.subs, s)
		m.mu.Unlock()
	}
}
