package lore

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	cardMaren  = "id: maren\nname: Maren\npersona: Terse.\nmemories: [The tide was early.]\n"
	cardTobren = "id: tobren\nname: Tobren\npersona: Slow.\n"
	// goodLore has a secret, a clue and an entry every resident knows.
	goodLore = `entries:
  - id: dry_path
    text: The Ombrecht stakes mark a dry path.
    secret: true
    canary: Ombrecht
    known_by: [tobren]
    reveal: trust(self, player) >= 40
    stub_topic: a path of the salt workers
  - id: teo_passed
    text: Teo passed three weeks ago.
    known_by: residents
`
)

func loreFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{
		"characters/maren.yaml":  {Data: []byte(cardMaren)},
		"characters/tobren.yaml": {Data: []byte(cardTobren)},
		"lore/mystery.yaml":      {Data: []byte(goodLore)},
	}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return fsys
}

// errorsOf loads fsys and validates it as world validate does, keeping only
// errors: the entry count warning is tested on its own.
func errorsOf(t *testing.T, fsys fstest.MapFS) []string {
	t.Helper()
	entries, err := LoadEntries(fsys)
	if err != nil {
		t.Fatalf("LoadEntries: %v", err)
	}
	files := map[string]string{}
	for name, f := range fsys {
		if !strings.HasPrefix(name, "lore/") {
			files[name] = string(f.Data)
		}
	}
	var out []string
	for _, p := range Validate(entries, TextSources{Characters: []string{"maren", "tobren"}, Files: files}) {
		if !p.Warning {
			out = append(out, p.String())
		}
	}
	return out
}

func TestLoadEntriesExpandsResidents(t *testing.T) {
	entries, err := LoadEntries(loreFS(nil))
	if err != nil {
		t.Fatalf("LoadEntries: %v", err)
	}
	if len(entries) != 2 || !reflect.DeepEqual(entries[1].KnownBy, []string{"maren", "tobren"}) {
		t.Errorf("entries = %+v, want teo_passed known by maren and tobren", entries)
	}
	if e := entries[0]; e.ID != "dry_path" || !e.Secret || e.Canary != "Ombrecht" || e.Reveal != "trust(self, player) >= 40" ||
		e.StubTopic != "a path of the salt workers" || !reflect.DeepEqual(e.KnownBy, []string{"tobren"}) {
		t.Errorf("dry_path = %+v", e)
	}
}

func TestValidateAcceptsGoodLore(t *testing.T) {
	if got := errorsOf(t, loreFS(nil)); len(got) != 0 {
		t.Errorf("errors = %v, want none", got)
	}
}

type rejectCase struct {
	name, file, data string
	want             []string
}

func TestValidateRejects(t *testing.T) {
	for _, tc := range append(canaryCases(), entryCases()...) {
		t.Run(tc.name, func(t *testing.T) {
			got := errorsOf(t, loreFS(map[string]string{tc.file: tc.data}))
			want := make([]string, len(tc.want))
			for i, w := range tc.want {
				want[i] = "error: " + w
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("errors = %q\nwant %q", got, want)
			}
		})
	}
}

// entry is a lore file with one entry; rest holds its other fields.
func entry(id, text, rest string) string {
	return fmt.Sprintf("entries:\n  - id: %s\n    text: %s\n%s", id, text, rest)
}

// canaryCases break the canary rules.
func canaryCases() []rejectCase {
	secret := "    secret: true\n    known_by: [maren]\n    stub_topic: a knot\n"
	return []rejectCase{
		{name: "secret without canary", file: "lore/z_extra.yaml", data: entry("knot", "A knot.", secret),
			want: []string{"lore/z_extra.yaml: knot.canary: a secret needs a canary"}},
		{name: "canary under 8 characters", file: "lore/z_extra.yaml", data: entry("knot", "A Quell knot.", secret+"    canary: Quell\n"),
			want: []string{`lore/z_extra.yaml: knot.canary: "Quell": shorter than 8 characters`}},
		{name: "canary not in its own text", file: "lore/z_extra.yaml", data: entry("knot", "A knot.", secret+"    canary: Quellmark\n"),
			want: []string{`lore/z_extra.yaml: knot.canary: "Quellmark": not in the entry's own text`}},
		{name: "repeated canary", file: "lore/z_extra.yaml", data: entry("knot", "An ombrecht knot.", secret+"    canary: OMBRECHT\n"),
			want: []string{
				`lore/z_extra.yaml: knot.canary: "OMBRECHT": repeats the canary of dry_path`,
				`lore/z_extra.yaml: knot.text: "Ombrecht": contains the canary of dry_path`,
			}},
		{name: "canary in another entry", file: "lore/z_extra.yaml", data: entry("salt", "Salt by the Ombrecht line.", "    known_by: [maren]\n"),
			want: []string{`lore/z_extra.yaml: salt.text: "Ombrecht": contains the canary of dry_path`}},
		{name: "canary in a persona card", file: "characters/tobren.yaml", data: "id: tobren\npersona: Knows the Ombrecht stakes.\n",
			want: []string{`characters/tobren.yaml: "Ombrecht": contains the canary of dry_path`}},
		{name: "canary in an initial memory", file: "characters/maren.yaml", data: "id: maren\nmemories: [Tobren hid an ombrecht.]\n",
			want: []string{`characters/maren.yaml: "Ombrecht": contains the canary of dry_path`}},
		{name: "canary in a variant", file: "variants/open.yaml", data: "flags: [ombrecht_known]\n",
			want: []string{`variants/open.yaml: "Ombrecht": contains the canary of dry_path`}},
		{name: "canary in a stub topic", file: "lore/z_extra.yaml",
			data: entry("knot", "A Quellmark knot.", "    secret: true\n    known_by: [maren]\n    canary: Quellmark\n    stub_topic: the quellmark\n"),
			want: []string{`lore/z_extra.yaml: knot.stub_topic: "Quellmark": contains the canary of knot`}},
		{name: "canary in tags", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", "    known_by: [maren]\n    tags: [Ombrecht]\n"),
			want: []string{`lore/z_extra.yaml: salt.tags: "Ombrecht": contains the canary of dry_path`}},
	}
}

// entryCases break the other rules of an entry.
func entryCases() []rejectCase {
	return []rejectCase{
		{name: "entry without known_by", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", ""),
			want: []string{"lore/z_extra.yaml: salt.known_by: nobody knows it"}},
		{name: "secret without stub topic", file: "lore/z_extra.yaml",
			data: entry("knot", "A Quellmark knot.", "    secret: true\n    known_by: [maren]\n    canary: Quellmark\n"),
			want: []string{"lore/z_extra.yaml: knot.stub_topic: a secret needs the topic its keepers decline"}},
		{name: "residents inside a list is not the keyword", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", "    known_by: [residents]\n"),
			want: []string{`lore/z_extra.yaml: salt.known_by: "residents": unknown character`}},
		{name: "identifier defined twice", file: "lore/z_extra.yaml", data: entry("teo_passed", "Teo left.", "    known_by: [maren]\n"),
			want: []string{`lore/z_extra.yaml: teo_passed.id: "teo_passed": defined twice`}},
		{name: "reveal that does not parse", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", "    known_by: [maren]\n    reveal: trust(self) > 1\n"),
			want: []string{`lore/z_extra.yaml: salt.reveal: "trust(self) > 1": predicate: at 10: expected ","`}},
		{name: "known by an unknown character", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", "    known_by: [maren, ghost]\n"),
			want: []string{`lore/z_extra.yaml: salt.known_by: "ghost": unknown character`}},
		{name: "a knower listed twice", file: "lore/z_extra.yaml", data: entry("salt", "Salt.", "    known_by: [maren, maren]\n"),
			want: []string{`lore/z_extra.yaml: salt.known_by: "maren": listed twice`}},
	}
}

func TestValidateWarnsOutsideThePlannedCount(t *testing.T) {
	for _, tc := range []struct {
		n    int
		warn bool
	}{{79, true}, {80, false}, {120, false}, {121, true}} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			entries := make([]Entry, tc.n)
			for i := range entries {
				entries[i] = Entry{ID: fmt.Sprint("e", i), Text: "x", KnownBy: []string{"maren"}}
			}
			got := Validate(entries, TextSources{Characters: []string{"maren"}})
			if warned := len(got) == 1 && got[0].Warning; warned != tc.warn || len(got) > 1 {
				t.Errorf("problems = %v, want a warning: %v", got, tc.warn)
			}
		})
	}
}

func TestLoadEntriesRefusesAScalarOtherThanResidents(t *testing.T) {
	fsys := loreFS(map[string]string{"lore/z_extra.yaml": "entries:\n  - {id: salt, text: Salt., known_by: maren}\n"})
	if _, err := LoadEntries(fsys); err == nil || !strings.Contains(err.Error(), "lore/z_extra.yaml") {
		t.Errorf("LoadEntries error = %v, want one naming lore/z_extra.yaml", err)
	}
}
