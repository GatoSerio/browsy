package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// ---- A small JPEG with EXIF: when, and optionally where ----

type tiffEntry struct {
	tag, typ uint16
	count    uint32
	data     []byte
}

// ifd lays out one IFD at off (little endian), its long values after it.
func ifd(off uint32, entries []tiffEntry, next uint32) []byte {
	head := 2 + 12*len(entries) + 4
	var b, extra []byte
	b = binary.LittleEndian.AppendUint16(b, uint16(len(entries)))
	for _, e := range entries {
		b = binary.LittleEndian.AppendUint16(b, e.tag)
		b = binary.LittleEndian.AppendUint16(b, e.typ)
		b = binary.LittleEndian.AppendUint32(b, e.count)
		if len(e.data) <= 4 {
			v := make([]byte, 4)
			copy(v, e.data)
			b = append(b, v...)
		} else {
			b = binary.LittleEndian.AppendUint32(b, off+uint32(head+len(extra)))
			extra = append(extra, e.data...)
		}
	}
	b = binary.LittleEndian.AppendUint32(b, next)
	return append(b, extra...)
}

func rationals(v float64) []byte {
	v = math.Abs(v)
	d := math.Floor(v)
	m := math.Floor((v - d) * 60)
	s := ((v-d)*60 - m) * 60
	var b []byte
	for _, x := range [][2]uint32{{uint32(d), 1}, {uint32(m), 1}, {uint32(math.Round(s * 10000)), 10000}} {
		b = binary.LittleEndian.AppendUint32(b, x[0])
		b = binary.LittleEndian.AppendUint32(b, x[1])
	}
	return b
}

func exifJPEG(taken string, lat, lon *float64) []byte {
	// TIFF header, IFD0 at 8 with pointers to the Exif and GPS IFDs.
	ifd0Len := uint32(2 + 12*2 + 4)
	exifAt := 8 + ifd0Len
	exif := ifd(exifAt, []tiffEntry{{0x9003, 2, 20, append([]byte(taken), 0)}}, 0)
	gpsAt := exifAt + uint32(len(exif))
	var gps []byte
	if lat != nil {
		ns, ew := "N", "E"
		if *lat < 0 {
			ns = "S"
		}
		if *lon < 0 {
			ew = "W"
		}
		gps = ifd(gpsAt, []tiffEntry{
			{1, 2, 2, []byte(ns + "\x00")}, {2, 5, 3, rationals(*lat)},
			{3, 2, 2, []byte(ew + "\x00")}, {4, 5, 3, rationals(*lon)},
		}, 0)
	} else {
		gps = ifd(gpsAt, nil, 0)
	}
	le := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	tiff := append([]byte("II*\x00"), le(8)...)
	tiff = append(tiff, ifd(8, []tiffEntry{{0x8769, 4, 1, le(exifAt)}, {0x8825, 4, 1, le(gpsAt)}}, 0)...)
	tiff = append(append(tiff, exif...), gps...)
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	var out []byte
	out = append(out, 0xFF, 0xD8, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(app1)+2))
	out = append(out, app1...)
	return append(out, 0xFF, 0xD9)
}

func fp(v float64) *float64 { return &v }

type timelineResp struct {
	Photos []struct {
		Name, Taken string
		Exact       bool
		Lat, Lon    *float64
	}
	Events []struct {
		From, To     string
		Start, Count int
		Days         []struct {
			Date         string
			Start, Count int
		}
	}
	More    bool
	Pending int
}

func TestPhotoTimeline(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	put := func(p string, b []byte) { writeFile(t, filepath.Join(media, filepath.FromSlash(p)), b) }
	// A trip over two days (one night between photos), then a day out a
	// week later, a photo that doesn't say when it was taken, and others
	// that aren't photos or are out of the way.
	put("Photos/Trip/a.jpg", exifJPEG("2024:05:01 10:00:00", fp(41.1475), fp(-8.6100)))
	put("Photos/Trip/b.jpg", exifJPEG("2024:05:01 18:30:00", nil, nil))
	put("Photos/Trip/c.JPG", exifJPEG("2024:05:02 09:15:00", fp(38.7223), fp(-9.1393)))
	put("Photos/Beach/d.jpg", exifJPEG("2024:05:10 15:00:00", nil, nil))
	put("Photos/old.jpg", []byte("\xFF\xD8\xFF\xD9"))
	old := time.Date(2020, 1, 2, 23, 30, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(media, "Photos", "old.jpg"), old, old)
	put("Photos/icon.svg", []byte("<svg/>"))
	put("Photos/notes.txt", []byte("no"))
	put("Photos/.thumbnails/x.jpg", exifJPEG("2024:06:01 10:00:00", nil, nil))
	put("Photos/Private/secret.jpg", exifJPEG("2024:07:01 10:00:00", fp(1), fp(1)))
	put("Elsewhere/e.jpg", exifJPEG("2024:08:01 10:00:00", nil, nil))
	if err := srvOf(e).Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}

	var tl timelineResp
	json.Unmarshal(admin.ok("GET", "/api/fs/photos?"+q("media", "Photos")+"&tz=60", nil, 200), &tl)
	var names []string
	for _, p := range tl.Photos {
		names = append(names, p.Name)
	}
	want := []string{"Private/secret.jpg", "Beach/d.jpg", "Trip/c.JPG", "Trip/b.jpg", "Trip/a.jpg", "old.jpg"}
	if len(names) != len(want) {
		t.Fatalf("photos %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("photos %v, want %v", names, want)
		}
	}
	if tl.Pending != 0 || tl.More {
		t.Fatalf("pending %d more %v", tl.Pending, tl.More)
	}
	// The photo that doesn't say: its file's time, in the asker's time zone.
	last := tl.Photos[5]
	if last.Exact || last.Taken != "2020-01-03T00:30:00" {
		t.Fatalf("file time: %+v", last)
	}
	if a := tl.Photos[4]; !a.Exact || a.Taken != "2024-05-01T10:00:00" || a.Lat == nil || math.Abs(*a.Lat-41.1475) > 1e-4 || math.Abs(*a.Lon+8.61) > 1e-4 {
		t.Fatalf("a.jpg: %+v", a)
	}
	// Events: July, the beach, the trip's two days together, 2020.
	if len(tl.Events) != 4 {
		t.Fatalf("events %+v", tl.Events)
	}
	trip := tl.Events[2]
	if trip.Start != 2 || trip.Count != 3 || len(trip.Days) != 2 || trip.Days[0].Date != "2024-05-02" || trip.Days[0].Count != 1 || trip.Days[1].Date != "2024-05-01" || trip.Days[1].Count != 2 || trip.Days[1].Start != 3 {
		t.Fatalf("trip: %+v", trip)
	}
	if trip.From != "2024-05-01T10:00:00" || trip.To != "2024-05-02T09:15:00" {
		t.Fatalf("trip span: %+v", trip)
	}

	// What was read is kept, and asked again comes from there.
	var n int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM photo_meta`).Scan(&n)
	if n != 6 {
		t.Fatalf("cached %d", n)
	}
	srvOf(e).DB.Exec(`UPDATE photo_meta SET taken = '2001-01-01T00:00:00' WHERE path = 'Photos/Beach/d.jpg'`)
	tl = timelineResp{}
	json.Unmarshal(admin.ok("GET", "/api/fs/photos?"+q("media", "Photos/Beach"), nil, 200), &tl)
	if len(tl.Photos) != 1 || tl.Photos[0].Name != "d.jpg" || tl.Photos[0].Taken != "2001-01-01T00:00:00" {
		t.Fatalf("cached: %+v", tl.Photos)
	}
	// A changed file is read again.
	put("Photos/Beach/d.jpg", exifJPEG("2024:05:11 15:00:00", nil, nil))
	later := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(media, "Photos", "Beach", "d.jpg"), later, later)
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	tl = timelineResp{}
	json.Unmarshal(admin.ok("GET", "/api/fs/photos?"+q("media", "Photos/Beach"), nil, 200), &tl)
	if tl.Photos[0].Taken != "2024-05-11T15:00:00" {
		t.Fatalf("changed: %+v", tl.Photos)
	}
	admin.ok("GET", "/api/fs/photos?"+q("media", "Photos/Trip/a.jpg"), nil, 400)
	admin.ok("GET", "/api/fs/photos?"+q("media", "escape"), nil, 400) // a link out of the disk
}

func TestPhotoTimelinePermissions(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	put := func(p string) {
		writeFile(t, filepath.Join(media, filepath.FromSlash(p)), exifJPEG("2024:05:01 10:00:00", fp(41), fp(-8)))
	}
	put("Family/a.jpg")
	put("Family/Closed/secret.jpg")
	put("Family/Closed/Deeper/secret2.jpg")
	put("Other/b.jpg")
	writeFile(t, filepath.Join(e.disks, "private", "p.jpg"), exifJPEG("2024:05:01 10:00:00", nil, nil))
	// A symlink inside an open folder that leads into a closed one.
	os.Symlink(filepath.Join(media, "Family", "Closed", "secret.jpg"), filepath.Join(media, "Family", "link.jpg"))
	for _, d := range []string{"media", "private"} {
		srvOf(e).Index.ScanDisk(context.Background(), d)
	}

	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Family", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Family/Closed", "access": "none"}, 200)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)

	var tl timelineResp
	json.Unmarshal(c.ok("GET", "/api/fs/photos?"+q("media", "Family"), nil, 200), &tl)
	for _, p := range tl.Photos {
		if p.Name != "a.jpg" && p.Name != "link.jpg" {
			t.Fatalf("kid sees %q", p.Name)
		}
		// The link is listed (it is in an open folder) but nothing is read
		// through it: no date or place from the closed photo.
		if p.Name == "link.jpg" && (p.Exact || p.Lat != nil) {
			t.Fatalf("read through a link into a closed folder: %+v", p)
		}
	}
	if len(tl.Photos) == 0 {
		t.Fatal("kid sees nothing")
	}
	for _, where := range [][2]string{{"media", "Family/Closed"}, {"media", "Family/Closed/Deeper"}, {"media", "Other"}, {"media", ""}, {"private", ""}} {
		if code, _ := c.do("GET", "/api/fs/photos?"+q(where[0], where[1]), nil); code != 403 && code != 404 {
			t.Fatalf("kid asked for %v: %d", where, code)
		}
	}
	e.client().ok("GET", "/api/fs/photos?"+q("media", "Family"), nil, 401)

	// The admin sees them all, the link included.
	tl = timelineResp{}
	json.Unmarshal(admin.ok("GET", "/api/fs/photos?"+q("media", ""), nil, 200), &tl)
	if len(tl.Photos) != 5 {
		t.Fatalf("admin: %+v", tl.Photos)
	}
}

func TestChaptersEndpoint(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	// Nero chapters in a minimal MP4.
	box := func(typ string, body ...[]byte) []byte {
		b := bytes.Join(body, nil)
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(b))), typ...), b...)
	}
	chpl := []byte{1, 0, 0, 0, 0, 0, 0, 0, 2}
	for _, c := range []struct {
		at    uint64
		title string
	}{{0, "Prologue"}, {600_000_000, "One"}} {
		chpl = binary.BigEndian.AppendUint64(chpl, c.at)
		chpl = append(append(chpl, byte(len(c.title))), c.title...)
	}
	mvhd := box("mvhd", binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(make([]byte, 12), 1000), 120000))
	m4b := append(box("ftyp", []byte("M4B \x00\x00\x00\x00")), box("moov", mvhd, box("udta", box("chpl", chpl)))...)
	writeFile(t, filepath.Join(e.disks, "media", "Books", "book.m4b"), m4b)
	writeFile(t, filepath.Join(e.disks, "media", "Books", "notes.txt"), []byte("hello"))

	type resp struct {
		Duration float64
		Chapters []struct {
			Start, End float64
			Title      string
		}
	}
	var got resp
	json.Unmarshal(admin.ok("GET", "/api/fs/chapters?"+q("media", "Books/book.m4b"), nil, 200), &got)
	if got.Duration != 120 || len(got.Chapters) != 2 || got.Chapters[1].Title != "One" || got.Chapters[1].Start != 60 || got.Chapters[1].End != 120 {
		t.Fatalf("chapters: %+v", got)
	}
	if out := string(admin.ok("GET", "/api/fs/chapters?"+q("media", "Books/notes.txt"), nil, 200)); out != "{\"chapters\":[]}\n" {
		t.Fatalf("not a film: %q", out)
	}
	admin.ok("GET", "/api/fs/chapters?"+q("media", "Books/missing.m4b"), nil, 404)
	admin.ok("GET", "/api/fs/chapters?"+q("media", "escape/secret.txt"), nil, 400)

	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Books/book.m4b"}, 201), &sh)
	json.Unmarshal(e.client().ok("GET", "/api/s/"+sh.Token+"/chapters", nil, 200), &got)
	if len(got.Chapters) != 2 {
		t.Fatalf("shared: %+v", got)
	}
}

// Without ffmpeg there are no frames, and the answer says so plainly.
func TestFramesWithoutFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "film.mp4"), []byte("\x00\x00\x00\x18ftypmp42 not really a film"))
	code, out := admin.do("GET", "/api/fs/frames?"+q("media", "film.mp4"), nil)
	if code != 404 || !bytes.Contains(out, []byte("no frames")) {
		t.Fatalf("frames: %d %s", code, out)
	}
	admin.ok("GET", "/api/fs/frames?"+q("media", "missing.mp4"), nil, 404)
	e.client().ok("GET", "/api/fs/frames?"+q("media", "film.mp4"), nil, 401)
}

func TestFramesWithFFmpeg(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg here")
	}
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	film := filepath.Join(e.disks, "media", "film.mp4")
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x90:rate=10", "-pix_fmt", "yuv420p", film).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg can't make a test film: %v %s", err, out)
	}
	out := admin.ok("GET", "/api/fs/frames?"+q("media", "film.mp4"), nil, 200)
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 192*10 || b.Dy() != 108 {
		t.Fatalf("strip %v", b)
	}
	// A playlist dressed up as a film is never handed to ffmpeg.
	writeFile(t, filepath.Join(e.disks, "media", "list.mp4"), []byte("#EXTM3U\nfile:///etc/passwd\n"))
	admin.ok("GET", "/api/fs/frames?"+q("media", "list.mp4"), nil, 404)
}
