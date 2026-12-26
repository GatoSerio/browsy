package health

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/mounter"
)

// fakeHelper plays browsy-mounter: it manages the disks in its map, each
// answering with a smartctl fixture.
type fakeHelper struct {
	disks map[string]string // disk → fixture; "sat:" prefix = only works with -d sat
	calls []string
	err   error
}

func (h *fakeHelper) Smart(_ context.Context, disk, op, devType string) (*mounter.SmartResult, error) {
	h.calls = append(h.calls, disk+" "+op+" "+devType)
	if h.err != nil {
		return nil, h.err
	}
	fixture, ok := h.disks[disk]
	if !ok {
		return nil, &mounter.APIError{Code: 404, Msg: "no such disk in the helper's config"}
	}
	if sat, found := strings.CutPrefix(fixture, "sat:"); found {
		fixture = "unsupported.json"
		if devType == "sat" {
			fixture = sat
		}
	}
	b, err := os.ReadFile(filepath.Join("testdata", fixture))
	return &mounter.SmartResult{Device: "/dev/sdb", Output: string(b)}, err
}

// The helper's disks are read through it: Browsy needs no device node
// (none is found here) and runs no smartctl of its own.
func TestSmartThroughHelper(t *testing.T) {
	m, fd, _, _ := setup(t)
	m.blockFor = func(string) (*Block, error) { return &Block{Name: "sdb", Model: "From sysfs"}, nil } // no Node
	h := &fakeHelper{disks: map[string]string{"media": "sat:ata_ok.json"}}
	m.Helper = h
	ctx := context.Background()

	r := m.Check(ctx, "media", 55)
	if r.Status != OK || r.Device != "/dev/sdb" || r.Model == "" {
		t.Fatalf("report: %s %q %q", r.Status, r.Device, r.Note)
	}
	if len(fd.calls) != 0 {
		t.Fatalf("ran smartctl in the container: %v", fd.calls)
	}
	// Automatic first, then sat; sat is remembered.
	m.Check(ctx, "media", 55)
	if got := strings.Join(h.calls, ","); got != "media info ,media info sat,media info sat" {
		t.Fatalf("helper calls: %s", got)
	}

	msg, err := m.SelfTest(ctx, "media", "short")
	if err != nil || !strings.Contains(msg, "short") || h.calls[len(h.calls)-1] != "media short sat" {
		t.Fatalf("self-test: %q %v %v", msg, err, h.calls)
	}
	if _, err := m.SelfTest(ctx, "media", "-s on"); err == nil {
		t.Fatal("bad self-test kind accepted")
	}

	// A helper error is reported, not hidden by a direct attempt.
	h.err = &mounter.APIError{Code: 422, Msg: "smartctl: timed out"}
	if r := m.Check(ctx, "media", 55); r.Status != Unknown || !strings.Contains(r.Note, "timed out") || len(fd.calls) != 0 {
		t.Fatalf("helper error: %s %q", r.Status, r.Note)
	}
}

// Disks the helper doesn't manage (or no helper installed) are read
// directly, as before.
func TestSmartHelperFallback(t *testing.T) {
	for _, err := range []error{nil, mounter.ErrNoHelper} {
		m, fd, _, _ := setup(t)
		m.Helper = &fakeHelper{disks: map[string]string{"other": "ata_ok.json"}, err: err}
		r := m.Check(context.Background(), "media", 55)
		if r.Status != OK || len(fd.calls) != 1 || r.Device != "/dev/sdb" {
			t.Fatalf("%v: %s, %d direct calls", err, r.Status, len(fd.calls))
		}
		if !errors.Is(&mounter.APIError{Code: 404}, mounter.ErrUnknownDisk) {
			t.Fatal("404 is not 'unknown disk'")
		}
	}
	// Neither the helper nor a device node: say how to fix it.
	m, _, _, _ := setup(t)
	m.Helper = &fakeHelper{}
	m.blockFor = func(string) (*Block, error) { return &Block{Name: "sdb"}, nil }
	if r := m.Check(context.Background(), "media", 55); r.Status != NoAccess {
		t.Fatalf("no access: %s %q", r.Status, r.Note)
	}
}
