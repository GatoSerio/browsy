package books

import (
	"reflect"
	"strings"
	"testing"
)

func TestReadEntries(t *testing.T) {
	// As the English one lays them out.
	en := `<div class="mw-parser-output"><div class="mw-heading mw-heading2"><h2 id="English">English</h2></div>
<h3>Etymology 1</h3><p>From Old English.</p><h3>Pronunciation</h3><ul><li>IPA</li></ul>
<h4>Noun</h4><p><strong>grave</strong></p><ol>
<li>An excavation in the earth as a place of <a href="/wiki/burial">burial</a>.<dl><dd><i>He dug a grave.</i></dd></dl><ul><li>1856, a quotation</li></ul></li>
<li><style>.x{}</style><span class="ib-content">(by extension)</span> Any place of interment.<sup>[1]</sup><span class="nyms">Synonym: tomb</span></li><li class="mw-empty-elt"></li></ol>
<h4>Translations</h4><table><tr><td><ol><li>no</li></ol></td></tr></table>
<h2>French</h2><h3>Adjective</h3><ol><li>serious</li></ol>
<h2>Portuguese</h2><h3>Verb</h3><ol><li><span class="form-of-definition use-with-mention">inflection of <span class="form-of-definition-link"><i lang="pt"><a href="#">gravar</a></i></span>:</span><ol><li>first-person</li></ol></li></ol>
<h2>Empty</h2><p>x</p></div>`
	got, err := readEntries([]byte(en))
	want := []entry{
		{Language: "English", Senses: []sense{{"Noun", []string{"An excavation in the earth as a place of burial.", "(by extension) Any place of interment."}}}},
		{Language: "French", Senses: []sense{{"Adjective", []string{"serious"}}}},
		{Language: "Portuguese", Senses: []sense{{"Verb", []string{"inflection of gravar"}}}, Base: "gravar"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v\n%+v", err, got)
	}
	// The Portuguese one has the languages in h1.
	pt := `<h1>Português</h1><h2>Substantivo</h2><p>ca.sas</p><ol><li>plural de <b>casa</b></li></ol>
<h2>Forma verbal</h2><ol><li>segunda pessoa do singular do presente do verbo <a>casar</a>.</li></ol>`
	got, _ = readEntries([]byte(pt))
	if len(got) != 1 || got[0].Language != "Português" || len(got[0].Senses) != 2 || got[0].Base != "casa" {
		t.Fatalf("%+v", got)
	}
	for _, x := range []string{"", "<p>nothing</p>", "<ol><li>no heading</li></ol>", strings.Repeat("<div>", 5000) + "<h2>a</h2><ol><li>b"} {
		readEntries([]byte(x))
	}
	for s, base := range map[string]string{
		"terceira pessoa do singular do presente do verbo fazer": "fazer", "feminino de gato": "gato",
		"plural": "", "edifício destinado a habitação de pessoas": "", "relativo ao plural de algo e tal": "",
	} {
		b := ""
		if m := formRe.FindStringSubmatch(s); m != nil {
			b = m[1]
		}
		if b != base {
			t.Errorf("%q: %q", s, b)
		}
	}
}
