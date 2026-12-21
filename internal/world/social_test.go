package world

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// socialFixture opens a turn between maren and the player, and gives
// knot_code a reveal condition on maren's trust in the player.
func socialFixture(t *testing.T) State {
	s := fixture().BeginTurn("turn-1", []EntityID{"maren", Player})
	s.World.Reveal = map[LoreID]Predicate{"knot_code": mustParse(t, "trust(self, player) >= 10")}
	return s
}

func TestAdjustTrustBeginTurnOpensAFreshScope(t *testing.T) {
	s := fixture()
	s.Turn.TrustAdjusted = map[EntityID]bool{Player: true}
	got := s.BeginTurn("turn-2", []EntityID{"maren", Player})
	want := TurnScope{ID: "turn-2", Participants: map[EntityID]bool{"maren": true, Player: true}, TrustAdjusted: map[EntityID]bool{}}
	if !reflect.DeepEqual(got.Turn, want) {
		t.Errorf("Turn = %+v, want %+v", got.Turn, want)
	}
}

func TestAdjustTrust(t *testing.T) {
	tests := []struct {
		name  string
		start int
		delta int
		want  int
	}{
		{name: "up by the largest step", start: 10, delta: 10, want: 20},
		{name: "down by the largest step", start: 10, delta: -10, want: 0},
		{name: "clamped at 100", start: 95, delta: 10, want: 100},
		{name: "reaches -100", start: -90, delta: -10, want: -100},
		{name: "clamped at -100 instead of -101", start: -91, delta: -10, want: -100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := socialFixture(t)
			in.Trust[Edge{Src: "maren", Dst: Player}] = tt.start
			before := clone(in)
			got, events, rej := Apply(in, Action{Type: "adjust_trust", Actor: "maren", Target: Player, Delta: tt.delta})
			if rej != nil {
				t.Fatalf("rejected: %+v", *rej)
			}
			if w := got.Trust[Edge{Src: "maren", Dst: Player}]; w != tt.want {
				t.Errorf("trust = %d, want %d", w, tt.want)
			}
			if len(events) != 1 || events[0].Type != "trust_adjusted" || events[0].Payload["to"] != "player" {
				t.Errorf("events = %+v, want one trust_adjusted to the player", events)
			}
			if !reflect.DeepEqual(in.Trust, before.Trust) || len(in.Turn.TrustAdjusted) != 0 {
				t.Error("Apply wrote to its input")
			}
			if err := CheckInvariants(got); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestAdjustTrustRejections(t *testing.T) {
	adjust := func(target EntityID, delta int) Action {
		return Action{Type: "adjust_trust", Actor: "maren", Target: target, Delta: delta}
	}
	tests := []struct {
		name         string
		action       Action
		code         RejectionCode
		precondition string
	}{
		{name: "step of 11", action: adjust(Player, 11), code: "PRECONDITION_FAILED", precondition: "magnitude"},
		{name: "step of -11", action: adjust(Player, -11), code: "PRECONDITION_FAILED", precondition: "magnitude"},
		{name: "step of 0", action: adjust(Player, 0), code: "PRECONDITION_FAILED", precondition: "magnitude"},
		{name: "unknown target", action: adjust("ghost", 5), code: "UNKNOWN_ENTITY"},
		{name: "target not in the turn", action: adjust("nell", 5), code: "PRECONDITION_FAILED", precondition: "participant"},
		{name: "target is the actor", action: adjust("maren", 5), code: "PRECONDITION_FAILED", precondition: "participant"},
		{name: "player adjusts trust", action: Action{Type: "adjust_trust", Actor: Player, Target: "maren", Delta: 5}, code: "NOT_ALLOWED_FOR_ACTOR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, events, rej := Apply(socialFixture(t), tt.action)
			if rej == nil {
				t.Fatalf("applied, want rejection %s", tt.code)
			}
			if rej.Code != tt.code || rej.Precondition != tt.precondition {
				t.Errorf("rejection = %+v, want {%s %s}", *rej, tt.code, tt.precondition)
			}
			if events != nil || !reflect.DeepEqual(got, socialFixture(t)) {
				t.Errorf("rejection changed the state or emitted %v", events)
			}
		})
	}
}

func TestAdjustTrustOncePerRecipientAndTurn(t *testing.T) {
	adjust := Action{Type: "adjust_trust", Actor: "maren", Target: Player, Delta: 5}
	s, _, rej := Apply(socialFixture(t), adjust)
	if rej != nil {
		t.Fatalf("first adjustment rejected: %+v", *rej)
	}
	again, _, rej := Apply(s, adjust)
	if rej == nil || rej.Code != "LIMIT_EXCEEDED" {
		t.Fatalf("second adjustment: rejection = %+v, want LIMIT_EXCEEDED", rej)
	}
	if !reflect.DeepEqual(again, s) {
		t.Error("the refused adjustment changed the state")
	}
	next := s.BeginTurn("turn-2", []EntityID{"maren", Player})
	if _, _, rej := Apply(next, adjust); rej != nil {
		t.Errorf("next turn: rejected %+v, want a new adjustment allowed", *rej)
	}
}

func TestShareFact(t *testing.T) {
	in := socialFixture(t)
	before := clone(in)
	got, events, rej := Apply(in, Action{Type: "share_fact", Actor: "maren", Lore: "knot_code", To: Player})
	if rej != nil {
		t.Fatalf("rejected: %+v", *rej)
	}
	if !got.Knows[Player]["knot_code"] {
		t.Error("the player does not know knot_code after it was shared")
	}
	want := []Event{{Type: "fact_shared", Actor: "maren", Place: "relay_hall", Minute: 720,
		Payload: map[string]string{"lore": "knot_code", "to": "player"}}}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events = %+v, want %+v", events, want)
	}
	if !reflect.DeepEqual(in.Knows, before.Knows) {
		t.Error("Apply wrote to its input")
	}
	if err := CheckInvariants(got); err != nil {
		t.Error(err)
	}
}

func TestShareFactRejections(t *testing.T) {
	share := func(actor EntityID, lore LoreID, to EntityID) Action {
		return Action{Type: "share_fact", Actor: actor, Lore: lore, To: to}
	}
	tests := []struct {
		name         string
		mutate       func(s *State)
		action       Action
		code         RejectionCode
		precondition string
	}{
		{name: "unknown lore", action: share("maren", "forged", Player), code: "UNKNOWN_ENTITY"},
		{name: "unknown recipient", action: share("maren", "knot_code", "ghost"), code: "UNKNOWN_ENTITY"},
		{name: "actor does not know it", mutate: func(s *State) { s.Positions["nell"] = "relay_hall" },
			action: share("nell", "knot_code", Player), code: "PRECONDITION_FAILED", precondition: "knows"},
		{name: "reveal condition not met", mutate: func(s *State) { s.Trust[Edge{Src: "maren", Dst: Player}] = 9 },
			action: share("maren", "knot_code", Player), code: "PRECONDITION_FAILED", precondition: "reveal"},
		{name: "recipient elsewhere", action: share("maren", "knot_code", "nell"), code: "PRECONDITION_FAILED", precondition: "recipient_here"},
		{name: "player shares", action: share(Player, "knot_code", "maren"), code: "NOT_ALLOWED_FOR_ACTOR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := socialFixture(t)
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			before := clone(s)
			got, events, rej := Apply(s, tt.action)
			if rej == nil {
				t.Fatalf("applied, want rejection %s", tt.code)
			}
			if rej.Code != tt.code || rej.Precondition != tt.precondition {
				t.Errorf("rejection = %+v, want {%s %s}", *rej, tt.code, tt.precondition)
			}
			if events != nil || !reflect.DeepEqual(got.Knows, before.Knows) {
				t.Errorf("rejection changed what anyone knows or emitted %v", events)
			}
		})
	}
}

func TestShareFactCanReveal(t *testing.T) {
	tests := []struct {
		name  string
		trust int
		actor EntityID
		want  bool
	}{
		{name: "knower at the threshold", trust: 10, actor: "maren", want: true},
		{name: "knower below the threshold", trust: 9, actor: "maren", want: false},
		{name: "not a knower", trust: 50, actor: "nell", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := socialFixture(t)
			s.Trust[Edge{Src: tt.actor, Dst: Player}] = tt.trust
			if got := CanReveal(s, tt.actor, "knot_code"); got != tt.want {
				t.Errorf("CanReveal = %v, want %v", got, tt.want)
			}
		})
	}
	s := socialFixture(t)
	delete(s.World.Reveal, "knot_code")
	s.Trust[Edge{Src: "maren", Dst: Player}] = -100
	if !CanReveal(s, "maren", "knot_code") {
		t.Error("an entry with no reveal condition is held back")
	}
}

func TestShareFactAttachLore(t *testing.T) {
	def := fixture().World
	def.Lore = map[LoreID]bool{}
	refs := []LoreRef{
		{ID: "gullstep", KnownBy: []EntityID{"nell"}, Reveal: "trust(self, player) >= 15"},
		{ID: "tide_lore", KnownBy: []EntityID{"maren", "nell"}},
	}
	if err := AttachLore(def, refs); err != nil {
		t.Fatalf("AttachLore: %v", err)
	}
	if !def.Lore["gullstep"] || !def.Lore["tide_lore"] {
		t.Errorf("Lore = %v, want both entries", def.Lore)
	}
	if got := def.Reveal["gullstep"].String(); got != "trust(self, player) >= 15" {
		t.Errorf("reveal of gullstep = %q", got)
	}
	if _, ok := def.Reveal["tide_lore"]; ok {
		t.Error("an entry without a condition got one")
	}
	s := NewState(def)
	for who, want := range map[EntityID][]LoreID{"nell": {"gullstep", "tide_lore"}, "maren": {"tide_lore"}} {
		if got := slices.Sorted(maps.Keys(s.Knows[who])); !slices.Equal(got, want) {
			t.Errorf("a new session: %s knows %v, want %v", who, got, want)
		}
	}
}

func TestShareFactAttachLoreRejects(t *testing.T) {
	tests := []struct {
		name string
		refs []LoreRef
		want string
	}{
		{name: "unknown knower", refs: []LoreRef{{ID: "a", KnownBy: []EntityID{"ghost"}}}, want: "unknown character ghost"},
		{name: "bad condition", refs: []LoreRef{{ID: "a", KnownBy: []EntityID{"nell"}, Reveal: "trust(self) > 1"}}, want: "lore a: reveal"},
		{name: "same id twice", refs: []LoreRef{{ID: "a"}, {ID: "a"}}, want: "lore a: defined twice"},
		{name: "id already in the world", refs: []LoreRef{{ID: "knot_code"}}, want: "lore knot_code: defined twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			def := fixture().World
			lore := maps.Clone(def.Lore)
			err := AttachLore(def, tt.refs)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("AttachLore error = %v, want it to mention %q", err, tt.want)
			}
			if !reflect.DeepEqual(def.Lore, lore) || def.Reveal != nil || def.KnownBy != nil {
				t.Error("a failed AttachLore changed the definition")
			}
		})
	}
}

func TestShareFactSchema(t *testing.T) {
	s := socialFixture(t)
	share, ok := branches(parseSchema(t, DecisionSchema(s, "maren")))["share_fact"]
	if !ok {
		t.Fatal("share_fact missing from the schema")
	}
	if ids := share.Properties["lore_id"].Enum; !slices.Equal(ids, []string{"knot_code"}) {
		t.Errorf("share_fact lore_id enum = %v, want the lore maren may reveal", ids)
	}
	s.Trust[Edge{Src: "maren", Dst: Player}] = 0
	if _, ok := branches(parseSchema(t, DecisionSchema(s, "maren")))["share_fact"]; ok {
		t.Error("share_fact offered while the reveal condition fails")
	}
}

func TestAdjustTrustSchema(t *testing.T) {
	adjust, ok := branches(parseSchema(t, DecisionSchema(socialFixture(t), "maren")))["adjust_trust"]
	if !ok {
		t.Fatal("adjust_trust missing from the schema")
	}
	if ids := adjust.Properties["target_id"].Enum; !slices.Equal(ids, []string{"player"}) {
		t.Errorf("adjust_trust target_id enum = %v, want the other participants", ids)
	}
	if got := adjust.Properties["delta"].ranges(); !reflect.DeepEqual(got, [][2]int{{-10, -1}, {1, 10}}) {
		t.Errorf("adjust_trust delta = %v, want -10 to -1 and 1 to 10", got)
	}
	if _, ok := branches(parseSchema(t, DecisionSchema(fixture(), "maren")))["adjust_trust"]; ok {
		t.Error("adjust_trust offered with no turn open")
	}
}
