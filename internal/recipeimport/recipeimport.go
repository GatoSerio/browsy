// Package recipeimport reads a recipe from a web page (the schema.org Recipe
// that most recipe sites embed as JSON-LD) and writes it as Cooklang.
//
// Fetching is guarded: only http and https, only public addresses (checked
// on every connection, redirects included, so a name that resolves to the
// home network is refused), a time limit and a size limit.
package recipeimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	MaxPage  = 5 << 20
	MaxImage = 8 << 20
)

var (
	ErrNoRecipe = errors.New("No recipe was found on that page.")
	ErrBlocked  = errors.New("That link leads to a private or local address, which Browsy does not fetch.")
	ErrURL      = errors.New("Give a link that starts with http:// or https://.")
)

// Fetcher fetches pages and images. AllowPrivate is for tests only.
type Fetcher struct {
	Client       *http.Client
	AllowPrivate bool
}

// blockedNets: addresses a server must never be made to fetch from.
var blockedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "::/128", "::1/128", "64:ff9b::/96", "100::/64", "2001:db8::/32",
		"fc00::/7", "fe80::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether an address is on the public internet.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() {
		return false
	}
	for _, p := range blockedNets {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// New makes a Fetcher whose connections may only reach public addresses.
func New() *Fetcher {
	f := &Fetcher{}
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		if f.AllowPrivate {
			return nil
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrBlocked
		}
		a, err := netip.ParseAddr(host)
		if err != nil || !Public(a) {
			return ErrBlocked
		}
		return nil
	}}
	f.Client = &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil, // a proxy would be the address checked, not the site
			DialContext:           d.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return ErrURL
			}
			return nil
		},
	}
	return f
}

// CheckURL accepts an absolute http(s) URL without credentials.
func CheckURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, ErrURL
	}
	return u, nil
}

func (f *Fetcher) get(ctx context.Context, u *url.URL, accept string, max int64) ([]byte, string, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", nil, ErrURL
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Browsy recipe import)")
	res, err := f.Client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return nil, "", nil, ErrBlocked
		}
		return nil, "", nil, fmt.Errorf("could not fetch the page: %w", unwrapURLError(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", nil, fmt.Errorf("the site answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, "", nil, fmt.Errorf("could not read the page: %w", err)
	}
	if int64(len(b)) > max {
		return nil, "", nil, errors.New("the page is too large")
	}
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return b, ct, res.Request.URL, nil
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Image is a recipe's photo.
type Image struct {
	Data []byte
	Ext  string // ".jpg", ".png" or ".webp"
}

// Fetch reads the recipe at raw.
func (f *Fetcher) Fetch(ctx context.Context, raw string) (*Recipe, error) {
	u, err := CheckURL(raw)
	if err != nil {
		return nil, err
	}
	b, ct, final, err := f.get(ctx, u, "text/html,application/xhtml+xml,application/ld+json;q=0.9,*/*;q=0.5", MaxPage)
	if err != nil {
		return nil, err
	}
	var r *Recipe
	if ct == "application/ld+json" || ct == "application/json" {
		r = fromJSON(b)
	} else {
		r = FromHTML(string(b))
	}
	if r == nil {
		return nil, ErrNoRecipe
	}
	if r.URL == "" {
		r.URL = final.String()
	}
	if r.Image != "" {
		if iu, err := final.Parse(r.Image); err == nil {
			r.Image = iu.String()
		}
	}
	return r, nil
}

// FetchImage downloads the recipe's photo; nil when there is none it can use.
func (f *Fetcher) FetchImage(ctx context.Context, raw string) *Image {
	u, err := CheckURL(raw)
	if err != nil {
		return nil
	}
	b, ct, _, err := f.get(ctx, u, "image/webp,image/jpeg,image/png;q=0.9", MaxImage)
	if err != nil {
		return nil
	}
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(b)
	}
	switch ct {
	case "image/jpeg", "image/jpg":
		return &Image{b, ".jpg"}
	case "image/png":
		return &Image{b, ".png"}
	case "image/webp":
		return &Image{b, ".webp"}
	}
	return nil
}

// ---------- Reading schema.org Recipe ----------

// Recipe is what is kept of a schema.org Recipe.
type Recipe struct {
	Name         string
	Description  string
	Yield        string
	Prep         string // "20 min"
	Cook         string
	Total        string
	Tags         []string
	Author       string
	URL          string
	Image        string
	Ingredients  []string
	Instructions []Section
}

// Section is a run of steps, named or not.
type Section struct {
	Name  string
	Steps []string
}

var ldRE = regexp.MustCompile(`(?is)<script[^>]*type\s*=\s*["']?application/ld\+json["']?[^>]*>(.*?)</script>`)

// FromHTML finds a Recipe in a page's JSON-LD.
func FromHTML(page string) *Recipe {
	for _, m := range ldRE.FindAllStringSubmatch(page, 20) {
		body := strings.TrimSpace(m[1])
		body = strings.TrimPrefix(body, "<!--")
		body = strings.TrimSuffix(body, "-->")
		if r := fromJSON([]byte(body)); r != nil {
			return r
		}
	}
	return nil
}

func fromJSON(b []byte) *Recipe {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	obj := findRecipe(v, 0)
	if obj == nil {
		return nil
	}
	r := &Recipe{
		Name:        clean(str(obj["name"])),
		Description: clean(str(obj["description"])),
		Yield:       yield(obj["recipeYield"]),
		Prep:        duration(str(obj["prepTime"])),
		Cook:        duration(str(obj["cookTime"])),
		Total:       duration(str(obj["totalTime"])),
		Author:      clean(name(obj["author"])),
		URL:         str(obj["url"]),
		Image:       image(obj["image"]),
	}
	for _, s := range strs(obj["recipeIngredient"]) {
		if s = clean(s); s != "" {
			r.Ingredients = append(r.Ingredients, s)
		}
	}
	if len(r.Ingredients) == 0 {
		for _, s := range strs(obj["ingredients"]) {
			if s = clean(s); s != "" {
				r.Ingredients = append(r.Ingredients, s)
			}
		}
	}
	r.Instructions = instructions(obj["recipeInstructions"])
	seen := map[string]bool{}
	for _, key := range []string{"recipeCategory", "recipeCuisine", "keywords"} {
		for _, t := range strs(obj[key]) {
			for _, p := range strings.Split(t, ",") {
				p = clean(p)
				if p != "" && len(p) <= 40 && !seen[strings.ToLower(p)] && len(r.Tags) < 12 {
					seen[strings.ToLower(p)] = true
					r.Tags = append(r.Tags, p)
				}
			}
		}
	}
	if r.Name == "" && len(r.Ingredients) == 0 && len(r.Instructions) == 0 {
		return nil
	}
	return r
}

func isRecipe(m map[string]any) bool {
	switch t := m["@type"].(type) {
	case string:
		return strings.EqualFold(t, "Recipe") || strings.HasSuffix(t, "/Recipe")
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && (strings.EqualFold(s, "Recipe") || strings.HasSuffix(s, "/Recipe")) {
				return true
			}
		}
	}
	return false
}

// findRecipe looks through arrays, @graph and mainEntity for a Recipe.
func findRecipe(v any, depth int) map[string]any {
	if depth > 6 {
		return nil
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if r := findRecipe(e, depth+1); r != nil {
				return r
			}
		}
	case map[string]any:
		if isRecipe(x) {
			return x
		}
		for _, k := range []string{"@graph", "mainEntity", "mainEntityOfPage", "itemListElement", "item"} {
			if e, ok := x[k]; ok {
				if r := findRecipe(e, depth+1); r != nil {
					return r
				}
			}
		}
	}
	return nil
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		if len(x) > 0 {
			return str(x[0])
		}
	case map[string]any:
		if s := str(x["@value"]); s != "" {
			return s
		}
		return str(x["text"])
	}
	return ""
}

func strs(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			if s := str(e); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	if s := str(v); s != "" {
		return []string{s}
	}
	return nil
}

func name(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var names []string
		for _, e := range x {
			if n := name(e); n != "" {
				names = append(names, n)
			}
		}
		return strings.Join(names, ", ")
	case map[string]any:
		return str(x["name"])
	}
	return ""
}

func image(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		for _, e := range x {
			if s := image(e); s != "" {
				return s
			}
		}
	case map[string]any:
		if s := str(x["url"]); s != "" {
			return s
		}
		return str(x["contentUrl"])
	}
	return ""
}

func yield(v any) string {
	// Often ["4", "4 servings"]: the one with words says more.
	all := strs(v)
	best := ""
	for _, s := range all {
		s = clean(s)
		if s == "" {
			continue
		}
		if best == "" || (len(s) > len(best) && len(s) < 40 && strings.ContainsAny(s, "0123456789")) {
			best = s
		}
	}
	return best
}

var isoDur = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+(?:\.\d+)?)H)?(?:(\d+(?:\.\d+)?)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// duration turns ISO 8601 (PT1H30M) into "1 h 30 min"; "" when it says nothing.
func duration(s string) string {
	m := isoDur.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(s)))
	if m == nil {
		return ""
	}
	f := func(x string) float64 { v, _ := strconv.ParseFloat(x, 64); return v }
	min := int(f(m[1])*1440 + f(m[2])*60 + f(m[3]) + f(m[4])/60 + 0.5)
	if min <= 0 {
		return ""
	}
	h, rest := min/60, min%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d min", rest)
	case rest == 0:
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, rest)
}

func instructions(v any) []Section {
	var out []Section
	cur := Section{}
	flush := func() {
		if len(cur.Steps) > 0 || cur.Name != "" {
			out = append(out, cur)
		}
		cur = Section{}
	}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 5 {
			return
		}
		switch x := v.(type) {
		case string:
			// One string: steps are its lines (or the HTML's paragraphs).
			for _, s := range splitSteps(x) {
				cur.Steps = append(cur.Steps, s)
			}
		case []any:
			for _, e := range x {
				walk(e, depth+1)
			}
		case map[string]any:
			t := str(x["@type"])
			if t == "HowToSection" || x["itemListElement"] != nil && t != "HowToStep" {
				flush()
				cur.Name = clean(str(x["name"]))
				walk(x["itemListElement"], depth+1)
				flush()
				return
			}
			s := clean(str(x["text"]))
			if s == "" {
				s = clean(str(x["name"]))
			}
			if s != "" {
				cur.Steps = append(cur.Steps, s)
			}
		}
	}
	walk(v, 0)
	flush()
	return out
}

var (
	tagRE   = regexp.MustCompile(`(?s)<[^>]*>`)
	blockRE = regexp.MustCompile(`(?i)<\s*(br|/p|/li|/div|/h\d)\s*/?>`)
	spaceRE = regexp.MustCompile(`[ \t\f\v\x{00a0}]+`)
	numRE   = regexp.MustCompile(`^\s*(?:\d{1,2}[.)]|step \d+[:.]?)\s+`)
)

func splitSteps(s string) []string {
	s = blockRE.ReplaceAllString(s, "\n")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = numRE.ReplaceAllString(clean(line), "")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// clean takes out HTML tags and entities and gathers up white space.
func clean(s string) string {
	s = tagRE.ReplaceAllString(s, " ")
	s = html.UnescapeString(html.UnescapeString(s))
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(spaceRE.ReplaceAllString(s, " "))
}
