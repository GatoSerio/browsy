package index

import (
	"path/filepath"
	"strings"
)

var kinds = map[string]string{}

func init() {
	add := func(kind, list string) {
		for _, e := range strings.Fields(list) {
			kinds[e] = kind
		}
	}
	// Keep in step with web/src/lib/format.ts.
	add("image", "jpg jpeg png gif webp avif bmp svg ico heic heif tif tiff cr2 cr3 nef arw dng raf orf rw2")
	add("video", "mp4 m4v webm mov mkv ogv avi wmv mpg mpeg ts m2ts 3gp")
	add("audio", "mp3 m4a m4b mka aac wav flac ogg oga opus wma")
	add("pdf", "pdf")
	add("document", "doc docx docm xls xlsx xlsm ppt pptx pptm odt ods odp rtf epub cbz cbr")
	add("archive", "zip rar 7z tar gz tgz bz2 xz zst iso dmg")
	add("text", "txt md markdown mdx log csv tsv json jsonl json5 jsonc geojson webmanifest ipynb xml plist csproj vbproj fsproj props targets xsd xsl xslt rss atom kml gpx yml yaml toml ini cfg conf properties env editorconfig gitattributes gitignore dockerignore npmrc babelrc eslintrc prettierrc lock sh bash zsh ps1 psm1 bat cmd makefile mk dockerfile containerfile cmake gradle py pyw js mjs cjs ts tsx mts cts jsx vue svelte astro go rs java kt kts scala sc groovy dart swift c h cpp hpp cc cxx hh cs rb php lua r pl pm hs clj cljs edn lisp el scm rkt jl f90 f95 vb vbs pas erl ex exs elm cr d tcl fs fsx ml mli v sv vhd vhdl html htm css scss sass less sql graphql gql proto tf hcl nix diff patch feature srt vtt ass lrc nfo rst adoc asciidoc org tex sty cls bib eml m3u m3u8 pls cue cook vcf vcard ics ical ifb")
}

// Text files known by their whole name (Makefile, Dockerfile, README…).
var textNames = map[string]bool{}

func init() {
	for _, n := range strings.Fields("readme license makefile dockerfile containerfile gemfile rakefile procfile vagrantfile jenkinsfile caddyfile justfile brewfile") {
		textNames[n] = true
	}
}

// Kind classifies a file by its extension, or for a few files by their name.
func Kind(name string, isDir bool) string {
	if isDir {
		return "folder"
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if ext == "" {
		if textNames[strings.ToLower(name)] {
			return "text"
		}
		return "other"
	}
	if k, ok := kinds[ext]; ok {
		return k
	}
	return "other"
}
