package books

import "testing"

func TestWhereIn(t *testing.T) {
	for _, x := range []struct {
		format string
		at     int64
		want   string
	}{{"pdf", 3, "page 3"}, {"cbz", 0, "page 1"}, {"epub", 0, "part 1 of the file"}, {"m4b", 3725, "1:02:05"}, {"mp3", 59, "0:00:59"}} {
		if got := whereIn(x.format, x.at); got != x.want {
			t.Errorf("%s %d: %s, want %s", x.format, x.at, got, x.want)
		}
	}
}
