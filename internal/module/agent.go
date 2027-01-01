package module

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
)

// What an AI agent may do in a module, for a person who let it in (MCP). It
// never has more rights than they do.

// Tool is one thing an agent can ask for. It either reads, or changes what is
// the person's own and easy to put back (a playlist). The rest it suggests
// (Host.Suggest).
type Tool struct {
	Name   string // "find": agents see music_find
	Title  string // for people, in English
	About  string // for the agent
	Args   Schema
	Writes bool
	// Area is a part of the module that a key has to be let into by itself, as
	// it shows more of the person than the rest. Empty for the module's own.
	Area  string
	Looks bool // answers with pictures (Seen): only for keys that may have them
	Finds bool // takes a text and a limit: part of searching everywhere
	// Lately is what this tool tells of what is new or was used last, by what
	// that is ("added") with the arguments to ask for it.
	Lately map[string]Schema
	// Do gets the arguments as they came. What a Refused error says is told to
	// the agent; others are only logged.
	Do func(r *http.Request, args json.RawMessage) (any, error)
}

// Seen is an answer with pictures, from a tool that Looks.
type Seen struct {
	Told     any
	Pictures [][]byte // in the order Told says
}

// NoPicture is why Host.Picture has none.
const NoPicture = Refused("there is no picture of this")

// Kept is a ResponseWriter that keeps the answer, to use a handler's work
// for an agent.
type Kept struct {
	Code int
	Body bytes.Buffer
	head http.Header
}

func (k *Kept) Header() http.Header {
	if k.head == nil {
		k.head = http.Header{}
	}
	return k.head
}

func (k *Kept) WriteHeader(code int) {
	if k.Code == 0 {
		k.Code = code
	}
}

func (k *Kept) Write(b []byte) (int, error) {
	k.WriteHeader(http.StatusOK)
	return k.Body.Write(b)
}

// Why is what a handler refused with; nil if it didn't.
func (k *Kept) Why() error {
	if k.Code < 400 {
		return nil
	}
	var said struct{ Error string }
	if json.Unmarshal(k.Body.Bytes(), &said) != nil || said.Error == "" {
		said.Error = "that didn't work"
	}
	return Refused(said.Error)
}

// Schema says in JSON Schema what a tool's arguments are like.
type Schema = map[string]any

// Object is one of a tool's arguments, or all of them.
func Object(props Schema, required ...string) Schema {
	o := Schema{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

func Text(about string) Schema { return Schema{"type": "string", "description": about} }

func Number(about string) Schema {
	return Schema{"type": "integer", "minimum": 0, "description": about}
}

func OneOf(about string, of ...string) Schema {
	return Schema{"type": "string", "enum": of, "description": about}
}

func List(of Schema, about string) Schema {
	return Schema{"type": "array", "items": of, "description": about}
}

// Names are the keys of m, for OneOf.
func Names[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// Page is the arguments for a part of a longer list.
func Page(more Schema) Schema {
	p := Schema{
		"limit":  Schema{"type": "integer", "minimum": 1, "maximum": MostTold, "description": "How many, 50 unless you say."},
		"offset": Number("Leave out this many first, to see more."),
	}
	maps.Copy(p, more)
	return p
}

// MostTold is how many things one answer has.
const MostTold = 200

// HowMany is a Page's limit.
func HowMany(asked int) int {
	if asked <= 0 {
		return 50
	}
	return min(asked, MostTold)
}

// Told is a page of things, of which one more than limit was looked for.
func Told[T any](what string, list []T, limit int) map[string]any {
	return map[string]any{what: list[:min(len(list), limit)], "more": len(list) > limit}
}

// Args reads a tool's arguments, and refuses those it doesn't have.
func Args(b json.RawMessage, v any) error {
	if len(b) == 0 {
		return nil
	}
	if err := strictly(b, v); err != nil {
		return Refused("the arguments aren't right: " + err.Error())
	}
	return nil
}

// Suggested is one thing an agent would change. The person sees it all, can
// open or play the file, and says yes or no.
type Suggested struct {
	Key     string   `json:"key"`  // the thing, as the module knows it
	Name    string   `json:"name"` // as people do
	By      string   `json:"by,omitempty"`
	Disk    string   `json:"disk"` // its file
	Path    string   `json:"path"`
	Why     string   `json:"why,omitempty"`
	Changes []Change `json:"changes"`
	Was     string   `json:"-"` // what Do gave when it failed halfway, for the next go
}

type Change struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Suggests is a kind of suggestion. Both are called in the background, as the
// person, with the rights they have then. Do first looks whether the thing
// still is as the agent saw it; what it returns is given to Undo, also when it
// failed after doing a part.
type Suggests struct {
	Do   func(r *http.Request, s Suggested) (was string, err error)
	Undo func(r *http.Request, s Suggested, was string) error
}

// NotSuggested is why one of the things wasn't put on the person's list.
type NotSuggested struct {
	Key string `json:"id"`
	Why string `json:"why"`
}

func strictly(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
