package collab

import (
	"encoding/json"
	"testing"
)

// The cases were made with @codemirror/state: ChangeSet.toJSON(), apply()
// and mapPos() on "héllo 😀 world\nline two" (23 UTF-16 units: the emoji is 2).
const start = "héllo 😀 world\nline two"

func TestChangesLikeCodeMirror(t *testing.T) {
	for _, c := range []struct {
		name, json, result string
		map7, map2         [2]int
	}{
		{"insert", `[5,[0," there"],18]`, "héllo there 😀 world\nline two", [2]int{13, 13}, [2]int{2, 2}},
		{"delete", `[[2],21]`, "llo 😀 world\nline two", [2]int{5, 5}, [2]int{0, 0}},
		{"replace", `[6,[2,"A","B"],15,[0,"!"]]`, "héllo A\nB world\nline two!", [2]int{6, 9}, [2]int{2, 2}},
	} {
		ch, err := ParseChanges(json.RawMessage(c.json))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		d := NewDoc(start)
		if ok, err := d.Push(0, []Update{{ClientID: "a", Changes: json.RawMessage(c.json)}}); !ok || err != nil {
			t.Fatalf("%s: push %v %v", c.name, ok, err)
		}
		if d.String() != c.result || d.Version() != 1 {
			t.Fatalf("%s: %q v%d", c.name, d.String(), d.Version())
		}
		for _, m := range []struct {
			pos  int
			want [2]int
		}{{7, c.map7}, {2, c.map2}} {
			if got := [2]int{ch.MapPos(m.pos, -1), ch.MapPos(m.pos, 1)}; got != m.want {
				t.Fatalf("%s: map %d = %v, want %v", c.name, m.pos, got, m.want)
			}
		}
	}
}

func TestPushAndCatchUp(t *testing.T) {
	d := NewDoc("ab")
	// Against an old version: refused, nothing changes.
	if ok, err := d.Push(1, []Update{{Changes: json.RawMessage(`[2,[0,"x"]]`)}}); ok || err != nil {
		t.Fatalf("stale push = %v %v", ok, err)
	}
	// Changes that don't cover the text are an error, and change nothing.
	for _, bad := range []string{`[3,[0,"x"]]`, `[1]`, `[-1,3]`, `[["x"]]`, `{"a":1}`, `[1,[0,3]]`} {
		if ok, err := d.Push(0, []Update{{Changes: json.RawMessage(bad)}}); ok || err == nil {
			t.Fatalf("bad %s = %v %v", bad, ok, err)
		}
	}
	// Two in one push, the second after the first.
	if ok, err := d.Push(0, []Update{{ClientID: "a", Changes: json.RawMessage(`[2,[0,"c"]]`)}, {ClientID: "a", Changes: json.RawMessage(`[[1],2]`)}}); !ok || err != nil {
		t.Fatalf("push = %v %v", ok, err)
	}
	if d.String() != "bc" || d.Version() != 2 {
		t.Fatalf("doc %q v%d", d.String(), d.Version())
	}
	if ups, ok := d.Since(1); !ok || len(ups) != 1 || ups[0].ClientID != "a" {
		t.Fatalf("since 1 = %v %v", ups, ok)
	}
	if _, ok := d.Since(3); ok {
		t.Fatal("since a future version")
	}
	// A cursor at "b" (1) in version 0 is at 0 now.
	if p, ok := d.MapPos(1, 0, -1); !ok || p != 0 {
		t.Fatalf("map = %d %v", p, ok)
	}
	d.MaxLen = 3
	if _, err := d.Push(2, []Update{{Changes: json.RawMessage(`[2,[0,"xy"]]`)}}); err != ErrTooLong {
		t.Fatalf("too long = %v", err)
	}
}

func TestOldUpdatesForgotten(t *testing.T) {
	d := NewDoc("")
	for i := 0; i < keep+10; i++ {
		d.Push(i, []Update{{Changes: json.RawMessage(`[0,[0,"x"]]`)}})
		d.text = d.text[:0] // keep it short; only the count matters here
	}
	if _, ok := d.Since(5); ok {
		t.Fatal("updates older than keep are still there")
	}
	if ups, ok := d.Since(d.Version() - 3); !ok || len(ups) != 3 {
		t.Fatalf("recent = %d %v", len(ups), ok)
	}
}
