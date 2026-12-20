package world

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// fullWorld is miniWorld with every optional file, valid as it is. Each
// validation row changes one file.
func fullWorld() fstest.MapFS {
	fsys := miniWorld()
	files := map[string]string{
		"places.yaml": "places:\n" +
			"  - {id: a, name: A, adjacent: [b]}\n" +
			"  - {id: b, name: B, adjacent: [a]}\n",
		"items.yaml": "items:\n" +
			"  - {id: key, name: key, held_by: maren}\n" +
			"  - {id: rope, name: rope, takeable: true, at: a}\n",
		"relations.yaml": "trust:\n" +
			"  - {from: maren, to: player, value: 10}\n" +
			"  - {from: maren, to: tobren, value: 100}\n" +
			"kin:\n  - {from: maren, to: tobren, label: brother-in-law}\n" +
			"roles:\n  - {from: maren, to: a, label: cordwright}\n",
		"schedules.yaml": "maren: [a, a, b, b]\n",
		"rules.yaml": "give:\n  key: 'trust(actor, recipient) >= 40'\n" +
			"access:\n  b: 'holds(player, key) and tide(low)'\n" +
			"triggers:\n  - {event: item_given, item: key, actor: player, to: [maren], set_flag: key_shown}\n",
		"variants/trust-high.yaml": "trust:\n  - {from: maren, to: player, value: 70}\n" +
			"items:\n  key: {held_by: player}\n" +
			"flags: [key_shown]\n" +
			"positions:\n  maren: a\n",
		"characters/tobren.yaml": "id: tobren\nname: Tobren\ntrade: salter\npersona: Slow.\n",
	}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(data)}
	}
	fsys["start.yaml"] = &fstest.MapFile{Data: []byte("minute: 720\npositions:\n  player: a\n  maren: b\n  tobren: a\n")}
	return fsys
}

func validate(t *testing.T, fsys fstest.MapFS) []Problem {
	t.Helper()
	def, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return Validate(def)
}

func TestValidateAcceptsTheFullWorld(t *testing.T) {
	if got := validate(t, fullWorld()); len(got) != 0 {
		t.Errorf("problems = %v, want none", got)
	}
}

type validateCase struct {
	name, file, data string
	want             Problem
}

func TestValidateRejects(t *testing.T) {
	cases := append(mapCases(), contentCases()...)
	for _, tc := range append(cases, ruleCases()...) {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fullWorld()
			fsys[tc.file] = &fstest.MapFile{Data: []byte(tc.data)}
			got := validate(t, fsys)
			if len(got) != 1 || got[0].File != tc.want.File || got[0].Field != tc.want.Field ||
				got[0].Value != tc.want.Value || got[0].Warning {
				t.Fatalf("problems = %v, want one error at %s %s %q", got, tc.want.File, tc.want.Field, tc.want.Value)
			}
			for _, part := range []string{tc.want.File, tc.want.Field, tc.want.Value} {
				if !strings.Contains(got[0].String(), part) {
					t.Errorf("%q does not name %q", got[0], part)
				}
			}
		})
	}
}

// mapCases break places, the start and schedules.
func mapCases() []validateCase {
	return []validateCase{
		{name: "adjacency not symmetric", file: "places.yaml",
			data: "places:\n  - {id: a, name: A, adjacent: [b]}\n  - {id: b, name: B, adjacent: []}\n",
			want: Problem{File: "places.yaml", Field: "places[a].adjacent", Value: "b"}},
		{name: "unknown adjacent place", file: "places.yaml",
			data: "places:\n  - {id: a, name: A, adjacent: [b, z]}\n  - {id: b, name: B, adjacent: [a]}\n",
			want: Problem{File: "places.yaml", Field: "places[a].adjacent", Value: "z"}},
		{name: "unknown start place", file: "start.yaml",
			data: "minute: 720\npositions:\n  player: a\n  maren: z\n  tobren: a\n",
			want: Problem{File: "start.yaml", Field: "positions.maren", Value: "z"}},
		{name: "unknown character at the start", file: "start.yaml",
			data: "minute: 720\npositions:\n  player: a\n  maren: b\n  tobren: a\n  ghost: a\n",
			want: Problem{File: "start.yaml", Field: "positions.ghost", Value: "ghost"}},
		{name: "character with no start position", file: "start.yaml",
			data: "minute: 720\npositions:\n  player: a\n  maren: b\n",
			want: Problem{File: "start.yaml", Field: "positions.tobren"}},
		{name: "place defined twice", file: "places.yaml",
			data: "places:\n  - {id: a, name: A, adjacent: [b]}\n  - {id: b, name: B, adjacent: [a]}\n  - {id: b, name: C, adjacent: [a]}\n",
			want: Problem{File: "places.yaml", Field: "places", Value: "b"}},
		{name: "unknown character in schedules", file: "schedules.yaml",
			data: "maren: [a, a, b, b]\nghost: [a, a, a, a]\n",
			want: Problem{File: "schedules.yaml", Field: "ghost", Value: "ghost"}},
		{name: "unknown place in schedules", file: "schedules.yaml", data: "maren: [a, a, z, b]\n",
			want: Problem{File: "schedules.yaml", Field: "maren[2]", Value: "z"}},
		{name: "schedule without four blocks", file: "schedules.yaml", data: "maren: [a, b]\n",
			want: Problem{File: "schedules.yaml", Field: "maren", Value: "2"}},
	}
}

// contentCases break items, relations and variants.
func contentCases() []validateCase {
	return []validateCase{
		{name: "item without a holder", file: "items.yaml",
			data: "items:\n  - {id: key, name: key}\n  - {id: rope, name: rope, at: a}\n",
			want: Problem{File: "items.yaml", Field: "items[key]", Value: "at= held_by="}},
		{name: "item with two holders", file: "items.yaml",
			data: "items:\n  - {id: key, name: key, held_by: maren, at: a}\n  - {id: rope, name: rope, at: a}\n",
			want: Problem{File: "items.yaml", Field: "items[key]", Value: "at=a held_by=maren"}},
		{name: "item defined twice", file: "items.yaml",
			data: "items:\n  - {id: key, name: key, held_by: maren}\n  - {id: rope, name: rope, at: a}\n  - {id: key, name: key, at: a}\n",
			want: Problem{File: "items.yaml", Field: "items", Value: "key"}},
		{name: "trust edge defined twice", file: "relations.yaml",
			data: "trust:\n  - {from: maren, to: player, value: 10}\n  - {from: maren, to: player, value: 20}\n",
			want: Problem{File: "relations.yaml", Field: "trust[maren -> player]"}},
		{name: "item held by an unknown character", file: "items.yaml",
			data: "items:\n  - {id: key, name: key, held_by: ghost}\n  - {id: rope, name: rope, at: a}\n",
			want: Problem{File: "items.yaml", Field: "items[key].held_by", Value: "ghost"}},
		{name: "trust above 100", file: "relations.yaml",
			data: "trust:\n  - {from: maren, to: player, value: 101}\n",
			want: Problem{File: "relations.yaml", Field: "trust[maren -> player]", Value: "101"}},
		{name: "trust below -100", file: "relations.yaml",
			data: "trust:\n  - {from: maren, to: player, value: -101}\n  - {from: tobren, to: maren, value: -100}\n",
			want: Problem{File: "relations.yaml", Field: "trust[maren -> player]", Value: "-101"}},
		{name: "trust from an unknown character", file: "relations.yaml",
			data: "trust:\n  - {from: ghost, to: player, value: 5}\n",
			want: Problem{File: "relations.yaml", Field: "trust[ghost -> player]", Value: "ghost"}},
		{name: "kin with an unknown character", file: "relations.yaml",
			data: "kin:\n  - {from: maren, to: ghost, label: aunt}\n",
			want: Problem{File: "relations.yaml", Field: "kin[maren -> ghost]", Value: "ghost"}},
		{name: "role at an unknown place", file: "relations.yaml",
			data: "roles:\n  - {from: maren, to: z, label: keeper}\n",
			want: Problem{File: "relations.yaml", Field: "roles[maren -> z]", Value: "z"}},
		{name: "variant naming an unknown item", file: "variants/trust-high.yaml",
			data: "items:\n  lamp: {held_by: player}\n",
			want: Problem{File: "variants/trust-high.yaml", Field: "items[lamp]", Value: "lamp"}},
		{name: "variant moving someone to an unknown place", file: "variants/trust-high.yaml",
			data: "positions:\n  maren: z\n",
			want: Problem{File: "variants/trust-high.yaml", Field: "positions.maren", Value: "z"}},
		{name: "variant with trust out of range", file: "variants/trust-high.yaml",
			data: "trust:\n  - {from: maren, to: player, value: 170}\n",
			want: Problem{File: "variants/trust-high.yaml", Field: "trust[maren -> player]", Value: "170"}},
	}
}

// ruleCases break rules.yaml.
func ruleCases() []validateCase {
	return []validateCase{
		{name: "predicate that does not parse", file: "rules.yaml", data: "give:\n  key: 'trust(actor) >= 40'\n",
			want: Problem{File: "rules.yaml", Field: "give.key", Value: "trust(actor) >= 40"}},
		{name: "give rule for an unknown item", file: "rules.yaml", data: "give:\n  lamp: 'flag(x)'\n",
			want: Problem{File: "rules.yaml", Field: "give.lamp", Value: "lamp"}},
		{name: "access rule for an unknown place", file: "rules.yaml", data: "access:\n  z: 'tide(low)'\n",
			want: Problem{File: "rules.yaml", Field: "access.z", Value: "z"}},
		{name: "predicate naming an unknown character", file: "rules.yaml", data: "give:\n  key: 'trust(ghost, actor) > 1'\n",
			want: Problem{File: "rules.yaml", Field: "give.key", Value: "ghost"}},
		{name: "predicate naming an unknown item", file: "rules.yaml", data: "access:\n  b: 'holds(player, lamp)'\n",
			want: Problem{File: "rules.yaml", Field: "access.b", Value: "lamp"}},
		{name: "trigger without event", file: "rules.yaml", data: "triggers:\n  - {item: key, set_flag: x}\n",
			want: Problem{File: "rules.yaml", Field: "triggers[0].event"}},
		{name: "trigger without set_flag", file: "rules.yaml", data: "triggers:\n  - {event: item_given}\n",
			want: Problem{File: "rules.yaml", Field: "triggers[0].set_flag"}},
		{name: "trigger for an unknown recipient", file: "rules.yaml",
			data: "triggers:\n  - {event: item_given, to: [maren, ghost], set_flag: x}\n",
			want: Problem{File: "rules.yaml", Field: "triggers[0].to[1]", Value: "ghost"}},
		{name: "trigger on an action name instead of an event", file: "rules.yaml",
			data: "triggers:\n  - {event: give_item, set_flag: x}\n",
			want: Problem{File: "rules.yaml", Field: "triggers[0].event", Value: "give_item"}},
		{name: "trigger for unknown lore", file: "rules.yaml",
			data: "triggers:\n  - {event: fact_shared, lore: tide_song, set_flag: x}\n",
			want: Problem{File: "rules.yaml", Field: "triggers[0].lore", Value: "tide_song"}},
	}
}

func TestValidateWarnsOfAMissingFile(t *testing.T) {
	fsys := fullWorld()
	delete(fsys, "schedules.yaml")
	got := validate(t, fsys)
	if len(got) != 1 || got[0].File != "schedules.yaml" || !got[0].Warning {
		t.Errorf("problems = %v, want one warning for schedules.yaml", got)
	}
}

func TestValidateAcceptsAFileWithOnlyComments(t *testing.T) {
	fsys := fullWorld()
	fsys["schedules.yaml"] = &fstest.MapFile{Data: []byte("# filled in later\n")}
	if got := validate(t, fsys); len(got) != 0 {
		t.Errorf("problems = %v, want none", got)
	}
}

func TestNewStateFollowsTheFiles(t *testing.T) {
	def, err := Load(fullWorld())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := NewState(def)
	if err := CheckInvariants(s); err != nil {
		t.Fatalf("start state breaks invariants: %v", err)
	}
	if s.Holders["key"] != (Holder{Entity: "maren"}) || s.Holders["rope"] != (Holder{Place: "a"}) {
		t.Errorf("holders = %v, want the key with maren and the rope at a", s.Holders)
	}
	if s.Trust[Edge{Src: "maren", Dst: Player}] != 10 {
		t.Errorf("trust = %v, want maren -> player 10", s.Trust)
	}
	plan := s.Plans["maren"]
	if len(plan) != scheduleDays*blocksPerDay || plan[2] != (PlanBlock{Day: 1, StartMinute: 720, EndMinute: 1080, Place: "b", Source: "schedule"}) ||
		plan[len(plan)-1] != (PlanBlock{Day: 4, StartMinute: 1080, EndMinute: 1440, Place: "b", Source: "schedule"}) {
		t.Errorf("plan = %+v, want blocks a, a, b, b for days 1 to %d", plan, scheduleDays)
	}
}

func TestApplyVariant(t *testing.T) {
	def, err := Load(fullWorld())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s, err := ApplyVariant(def, "trust-high")
	if err != nil {
		t.Fatalf("ApplyVariant: %v", err)
	}
	want := NewState(def)
	want.Trust[Edge{Src: "maren", Dst: Player}] = 70
	want.Holders["key"] = Holder{Entity: Player}
	want.Flags["key_shown"] = flagSet
	want.Positions["maren"] = "a"
	if !reflect.DeepEqual(s, want) {
		t.Errorf("variant state = %+v\nwant %+v", s, want)
	}
	if _, err := ApplyVariant(def, "nope"); err == nil {
		t.Error("ApplyVariant(nope) = nil error, want an unknown variant")
	}
}
