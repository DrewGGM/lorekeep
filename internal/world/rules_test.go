package world

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func mustParse(t *testing.T, src string) Predicate {
	t.Helper()
	p, err := ParsePredicate(src)
	if err != nil {
		t.Fatalf("ParsePredicate(%q): %v", src, err)
	}
	return p
}

func TestPredicateParsesTheGrammar(t *testing.T) {
	tests := []struct{ name, src, printed string }{
		{name: "trust with variables", src: "trust(actor, recipient) >= 40", printed: "trust(actor, recipient) >= 40"},
		{name: "trust with ids and a negative bound", src: "trust(maren,player)<-5", printed: "trust(maren, player) < -5"},
		{name: "flag", src: "flag(string_fragment_shown)", printed: "flag(string_fragment_shown)"},
		{name: "holds", src: "holds(player, workshop_key)", printed: "holds(player, workshop_key)"},
		{name: "tide", src: "tide(low)", printed: "tide(low)"},
		{name: "conjunction across lines", src: "trust(actor, recipient) >= 60 and\n\tflag(string_fragment_shown)",
			printed: "trust(actor, recipient) >= 60 and flag(string_fragment_shown)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustParse(t, tt.src).String(); got != tt.printed {
				t.Errorf("ParsePredicate(%q).String() = %q, want %q", tt.src, got, tt.printed)
			}
		})
	}
}

func TestPredicateRejectsWithPosition(t *testing.T) {
	tests := []struct {
		name, src string
		pos       int
	}{
		{name: "empty", src: "", pos: 0},
		{name: "unknown term", src: "rumour(maren)", pos: 0},
		{name: "or", src: "flag(x) or flag(y)", pos: 8},
		{name: "trailing and", src: "flag(x) and", pos: 11},
		{name: "trust with one argument", src: "trust(actor) >= 4", pos: 11},
		{name: "unknown comparison", src: "trust(actor, player) => 4", pos: 21},
		{name: "bound is not a number", src: "trust(actor, player) >= forty", pos: 24},
		{name: "unknown tide", src: "tide(middle)", pos: 5},
		{name: "upper case identifier", src: "holds(player, Key)", pos: 14},
		{name: "unclosed", src: "flag(x", pos: 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParsePredicate(tt.src)
			var perr *parseError
			if !errors.As(err, &perr) {
				t.Fatalf("ParsePredicate(%q) error = %v, want a parse error", tt.src, err)
			}
			if perr.Pos != tt.pos || !strings.Contains(err.Error(), fmt.Sprintf("at %d", tt.pos)) {
				t.Errorf("ParsePredicate(%q) = %v, want the error at %d", tt.src, err, tt.pos)
			}
		})
	}
}

func TestPredicateEval(t *testing.T) {
	s := fixture()
	s.Flags["bell_rung"] = flagSet
	s.Minute = 7 * 60 // day 1, 07:00: block 1, low water
	maren := Bindings{Self: "maren", Actor: "maren", Recipient: Player}
	tests := []struct {
		src  string
		b    Bindings
		want bool
	}{
		{src: "trust(actor, recipient) >= 10", b: maren, want: true},
		{src: "trust(actor, recipient) > 10", b: maren, want: false},
		{src: "trust(self, player) == 10", b: maren, want: true},
		{src: "trust(recipient, actor) != 0", b: maren, want: false},
		{src: "trust(maren, nell) <= 0", b: maren, want: true},
		{src: "trust(self, player) < 11", b: maren, want: true},
		{src: "trust(self, player) < 10", b: maren, want: false},
		{src: "trust(recipient, player) < 5", b: Bindings{}, want: false},
		{src: "flag(bell_rung)", b: maren, want: true},
		{src: "flag(truth_told)", b: maren, want: false},
		{src: "holds(actor, workshop_key)", b: maren, want: true},
		{src: "holds(recipient, workshop_key)", b: maren, want: false},
		{src: "holds(player, lamp)", b: maren, want: true},
		{src: "holds(recipient, no_such_item)", b: Bindings{}, want: false},
		{src: "tide(low)", b: maren, want: true},
		{src: "tide(high)", b: maren, want: false},
		{src: "flag(bell_rung) and holds(player, lamp) and tide(low)", b: maren, want: true},
		{src: "flag(bell_rung) and tide(high)", b: maren, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			if got := mustParse(t, tt.src).Eval(s, tt.b); got != tt.want {
				t.Errorf("%s = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestPredicateTideFollowsTheBlocks(t *testing.T) {
	low := mustParse(t, "tide(low)")
	for hour, want := range map[int]bool{0: false, 5: false, 6: true, 11: true, 12: false, 18: true, 23: true, 24: false, 30: true} {
		t.Run(fmt.Sprintf("hour %d", hour), func(t *testing.T) {
			s := fixture()
			s.Minute = hour * 60
			if got := low.Eval(s, Bindings{}); got != want {
				t.Errorf("tide(low) at hour %d = %v, want %v", hour, got, want)
			}
		})
	}
}

// TestPredicateRoundTrip is Parse(Print(p)) == p for any predicate.
func TestPredicateRoundTrip(t *testing.T) {
	ident := rapid.StringMatching(`[a-z][a-z0-9_]{0,8}`)
	entity := rapid.OneOf(rapid.SampledFrom([]string{"self", "actor", "recipient", "player"}), ident)
	genTerm := rapid.Custom(func(t *rapid.T) term {
		switch rapid.IntRange(0, 3).Draw(t, "kind") {
		case 0:
			return term{kind: termTrust, a: entity.Draw(t, "a"), b: entity.Draw(t, "b"),
				op: rapid.SampledFrom(comparisons).Draw(t, "op"), n: rapid.IntRange(-100, 100).Draw(t, "n")}
		case 1:
			return term{kind: termFlag, a: ident.Draw(t, "flag")}
		case 2:
			return term{kind: termHolds, a: entity.Draw(t, "e"), b: ident.Draw(t, "item")}
		default:
			return term{kind: termTide, a: rapid.SampledFrom([]string{"low", "high"}).Draw(t, "tide")}
		}
	})
	rapid.Check(t, func(t *rapid.T) {
		p := Predicate{terms: rapid.SliceOfN(genTerm, 1, 4).Draw(t, "terms")}
		got, err := ParsePredicate(p.String())
		if err != nil {
			t.Fatalf("ParsePredicate(%q): %v", p.String(), err)
		}
		if !reflect.DeepEqual(got, p) {
			t.Fatalf("round trip of %q gave %q", p.String(), got.String())
		}
	})
}

// giveRuleFixture gives maren's workshop_key the rule of the world bible.
func giveRuleFixture(t *testing.T) State {
	s := itemFixture()
	s.World.Rules.Give = map[ItemID]Predicate{"workshop_key": mustParse(t, "trust(actor, recipient) >= 40")}
	s.World.Rules.Give["lamp"] = mustParse(t, "flag(never_set)")
	return s
}

func TestGiveRule(t *testing.T) {
	give := Action{Type: "give_item", Actor: "maren", Item: "workshop_key", To: Player}

	// AC-9: trust 10 against a rule of >= 40.
	s := giveRuleFixture(t)
	got, events, rej := Apply(s, give)
	if rej == nil || rej.Code != "PRECONDITION_FAILED" || rej.Precondition != "give_rule" {
		t.Fatalf("rejection = %+v, want PRECONDITION_FAILED give_rule", rej)
	}
	if events != nil || !reflect.DeepEqual(got, giveRuleFixture(t)) {
		t.Errorf("rejection changed the state or emitted %v", events)
	}

	s.Trust[Edge{Src: "maren", Dst: Player}] = 40
	if _, _, rej := Apply(s, give); rej != nil {
		t.Errorf("trust 40: rejected %+v, want the key given", *rej)
	}
}

func TestGiveRuleDoesNotBindThePlayer(t *testing.T) {
	_, _, rej := Apply(giveRuleFixture(t), Action{Type: "give_item", Actor: Player, Item: "lamp", To: "maren"})
	if rej != nil {
		t.Errorf("player giving the lamp: rejected %+v; delivery rules bind characters only", *rej)
	}
}

// triggerFixture has the string_fragment trigger of the world bible: the
// player giving it to maren or ilse sets string_fragment_shown.
func triggerFixture() State {
	s := itemFixture()
	s.World.Items["string_fragment"] = Item{ID: "string_fragment", Name: "piece of string", Takeable: true}
	s.Holders["string_fragment"] = Holder{Entity: Player}
	s.World.Rules.Triggers = []Trigger{{
		Event: "item_given", Item: "string_fragment", Actor: Player,
		To: []EntityID{"maren", "ilse"}, SetFlag: "string_fragment_shown",
	}}
	return s
}

func TestTriggerSetsFlagOnMatchingEvent(t *testing.T) {
	in := triggerFixture()
	got, _, rej := Apply(in, Action{Type: "give_item", Actor: Player, Item: "string_fragment", To: "maren"})
	if rej != nil {
		t.Fatalf("rejected: %+v", *rej)
	}
	if got.Flags["string_fragment_shown"] != flagSet {
		t.Errorf("flags = %v, want string_fragment_shown set", got.Flags)
	}
	if len(in.Flags) != 0 {
		t.Errorf("Apply wrote the flag to its input: %v", in.Flags)
	}
	if !mustParse(t, "flag(string_fragment_shown)").Eval(got, Bindings{}) {
		t.Error("flag(string_fragment_shown) is false after the trigger")
	}
}

func TestTriggerIgnoresOtherEvents(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(s *State)
		action   Action
		rejected bool
	}{
		{name: "other item", action: Action{Type: "give_item", Actor: Player, Item: "lamp", To: "maren"}},
		{name: "other recipient", mutate: func(s *State) { s.Positions["nell"] = "relay_hall" },
			action: Action{Type: "give_item", Actor: Player, Item: "string_fragment", To: "nell"}},
		{name: "other actor", mutate: func(s *State) {
			s.Positions["nell"] = "relay_hall"
			s.Holders["string_fragment"] = Holder{Entity: "nell"}
		}, action: Action{Type: "give_item", Actor: "nell", Item: "string_fragment", To: "maren"}},
		{name: "other event", mutate: func(s *State) { s.Holders["string_fragment"] = Holder{Place: "relay_hall"} },
			action: Action{Type: "take_item", Actor: Player, Item: "string_fragment"}},
		{name: "rejected action", mutate: func(s *State) { s.Positions["maren"] = "causeway_head" },
			action: Action{Type: "give_item", Actor: Player, Item: "string_fragment", To: "maren"}, rejected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := triggerFixture()
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			got, _, rej := Apply(s, tt.action)
			if (rej != nil) != tt.rejected {
				t.Fatalf("rejection = %+v, want rejected %v", rej, tt.rejected)
			}
			if len(got.Flags) != 0 {
				t.Errorf("flags = %v, want none", got.Flags)
			}
		})
	}
}

// No action emits a lore event yet, so the lore field of a trigger is
// checked on a bare event.
func TestTriggerMatchesLore(t *testing.T) {
	tr := Trigger{Event: "fact_shared", Lore: "ilse_original_message", To: []EntityID{Player}, SetFlag: "truth_told"}
	event := func(lore string) Event {
		return Event{Type: "fact_shared", Actor: "ilse", Payload: map[string]string{"lore": lore, "to": "player"}}
	}
	if !tr.matches(event("ilse_original_message")) {
		t.Error("trigger does not match its lore")
	}
	if tr.matches(event("knot_code")) {
		t.Error("trigger matches other lore")
	}
}
