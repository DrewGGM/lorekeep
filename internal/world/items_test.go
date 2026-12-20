package world

import (
	"reflect"
	"slices"
	"testing"
)

// itemFixture adds to fixture a heavy anvil lying in relay_hall that nobody
// can take, and a net lying in the saltpans.
func itemFixture() State {
	s := fixture()
	s.World.Items["anvil"] = Item{ID: "anvil", Name: "anvil"}
	s.World.Items["net"] = Item{ID: "net", Name: "fishing net", Takeable: true}
	s.Holders["anvil"] = Holder{Place: "relay_hall"}
	s.Holders["net"] = Holder{Place: "saltpans"}
	return s
}

func TestGiveItem(t *testing.T) {
	tests := []struct {
		name   string
		action Action
	}{
		{name: "character to player", action: Action{Type: "give_item", Actor: "maren", Item: "workshop_key", To: Player}},
		{name: "player to character", action: Action{Type: "give_item", Actor: Player, Item: "lamp", To: "maren"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := []Event{{Type: "item_given", Actor: tt.action.Actor, Place: "relay_hall", Minute: 720,
				Payload: map[string]string{"item": string(tt.action.Item), "to": string(tt.action.To)}}}
			assertItemMoved(t, tt.action, tt.action.To, want)
		})
	}
}

func TestTakeItem(t *testing.T) {
	for _, actor := range []EntityID{"maren", Player} {
		t.Run(string(actor), func(t *testing.T) {
			want := []Event{{Type: "item_taken", Actor: actor, Place: "relay_hall", Minute: 720,
				Payload: map[string]string{"item": "rope"}}}
			assertItemMoved(t, Action{Type: "take_item", Actor: actor, Item: "rope"}, actor, want)
		})
	}
}

// assertItemMoved applies a to itemFixture and checks that the item ends with
// holder, that the events are want, and that the input was not written to.
func assertItemMoved(t *testing.T, a Action, holder EntityID, want []Event) {
	t.Helper()
	in := itemFixture()
	before := clone(in)
	got, events, rej := Apply(in, a)
	if rej != nil {
		t.Fatalf("rejected: %+v", *rej)
	}
	if h := got.Holders[a.Item]; h != (Holder{Entity: holder}) {
		t.Errorf("holder = %+v, want %s", h, holder)
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events = %+v, want %+v", events, want)
	}
	if !reflect.DeepEqual(in, before) {
		t.Error("Apply wrote to its input")
	}
	if err := CheckInvariants(got); err != nil {
		t.Error(err)
	}
}

// TestGiveItemAndTakeItemRejections has one row per rejection the two
// actions can give; a rejection leaves state and events untouched (AC-8).
func TestGiveItemAndTakeItemRejections(t *testing.T) {
	tests := []struct {
		name         string
		action       Action
		code         RejectionCode
		precondition string
	}{
		{name: "give unknown item", action: Action{Type: "give_item", Actor: "maren", Item: "sword", To: Player}, code: "UNKNOWN_ENTITY"},
		{name: "give to unknown recipient", action: Action{Type: "give_item", Actor: "maren", Item: "workshop_key", To: "ghost"}, code: "UNKNOWN_ENTITY"},
		{name: "give item lying in the place", action: Action{Type: "give_item", Actor: "maren", Item: "rope", To: Player}, code: "PRECONDITION_FAILED", precondition: "holds"},
		{name: "give item someone else holds", action: Action{Type: "give_item", Actor: "maren", Item: "lamp", To: Player}, code: "PRECONDITION_FAILED", precondition: "holds"},
		{name: "give to recipient elsewhere", action: Action{Type: "give_item", Actor: "maren", Item: "workshop_key", To: "nell"}, code: "PRECONDITION_FAILED", precondition: "recipient_here"},
		{name: "give to oneself", action: Action{Type: "give_item", Actor: "maren", Item: "workshop_key", To: "maren"}, code: "PRECONDITION_FAILED", precondition: "recipient_here"},
		{name: "take unknown item", action: Action{Type: "take_item", Actor: Player, Item: "sword"}, code: "UNKNOWN_ENTITY"},
		{name: "take item someone holds", action: Action{Type: "take_item", Actor: Player, Item: "workshop_key"}, code: "PRECONDITION_FAILED", precondition: "item_here"},
		{name: "take item in another place", action: Action{Type: "take_item", Actor: Player, Item: "net"}, code: "PRECONDITION_FAILED", precondition: "item_here"},
		{name: "take item not takeable", action: Action{Type: "take_item", Actor: Player, Item: "anvil"}, code: "PRECONDITION_FAILED", precondition: "takeable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, events, rej := Apply(itemFixture(), tt.action)
			if rej == nil {
				t.Fatalf("applied, want rejection %s", tt.code)
			}
			if rej.Code != tt.code || rej.Precondition != tt.precondition {
				t.Errorf("rejection = %+v, want {%s %s}", *rej, tt.code, tt.precondition)
			}
			if events != nil || !reflect.DeepEqual(got, itemFixture()) {
				t.Errorf("rejection changed the state or emitted %v", events)
			}
		})
	}
}

func TestDecisionSchemaOffersItemActions(t *testing.T) {
	got := branches(parseSchema(t, DecisionSchema(itemFixture(), "maren")))
	give, ok := got["give_item"]
	if !ok {
		t.Fatal("give_item missing from the schema")
	}
	if ids := give.Properties["item_id"].Enum; !slices.Equal(ids, []string{"workshop_key"}) {
		t.Errorf("give_item item_id enum = %v, want the items maren holds", ids)
	}
	if ids := give.Properties["to"].Enum; !slices.Equal(ids, []string{"player"}) {
		t.Errorf("give_item to enum = %v, want the others present", ids)
	}
	take, ok := got["take_item"]
	if !ok {
		t.Fatal("take_item missing from the schema")
	}
	if ids := take.Properties["item_id"].Enum; !slices.Equal(ids, []string{"rope"}) {
		t.Errorf("take_item item_id enum = %v, want the takeable items lying here", ids)
	}
}

func TestDecisionSchemaLeavesOutItemActionsWithoutArguments(t *testing.T) {
	// nell holds the net but is alone in causeway_head, where nothing lies.
	s := itemFixture()
	s.Holders["net"] = Holder{Entity: "nell"}
	got := branches(parseSchema(t, DecisionSchema(s, "nell")))
	if _, ok := got["give_item"]; ok {
		t.Error("give_item offered to nell, who has nobody to give to")
	}
	if _, ok := got["take_item"]; ok {
		t.Error("take_item offered to nell, who has nothing to take")
	}
}
