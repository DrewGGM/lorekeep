package world

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Rules are the story conditions of worlddata/rules.yaml (world bible §8).
// Only the engine evaluates them.
type Rules struct {
	// Give holds the delivery rule of an item, checked when a character
	// gives it; the player gives without conditions.
	Give map[ItemID]Predicate
	// Access holds the condition to enter a place. The player must meet
	// all of it; a character only its tide terms, since characters have
	// no locks (Q-5, Q-21).
	Access   map[PlaceID]Predicate
	Triggers []Trigger
}

// Trigger sets SetFlag when an applied event of type Event matches it. Both
// are required; the other fields match anything when empty, and To matches
// when the event's recipient is any of its entities.
type Trigger struct {
	Event   EventType
	Item    ItemID
	Actor   EntityID
	To      []EntityID
	Lore    LoreID
	SetFlag string
}

// Bindings are the values of the variables a predicate may name. player is
// always Player. A term that names an unset variable is false.
type Bindings struct {
	Self, Actor, Recipient EntityID
}

// Predicate is a conjunction of terms in the closed grammar:
//
//	trust(a, b) <op> n | flag(x) | holds(e, i) | tide(low|high), joined by "and"
//
// where a, b and e are a variable (self, actor, recipient, player) or an
// entity identifier, and <op> is one of >=, >, <=, <, ==, !=.
type Predicate struct {
	terms []term
}

type termKind uint8

const (
	termTrust termKind = iota + 1
	termFlag
	termHolds
	termTide
)

// term is one condition. For trust, a and b are the entities; for flag, a
// is the flag; for holds, a is the entity and b the item; for tide, a is
// low or high.
type term struct {
	kind termKind
	a, b string
	op   string
	n    int
}

const (
	varSelf      = "self"
	varActor     = "actor"
	varRecipient = "recipient"
	varPlayer    = "player"
	tideLow      = "low"
	tideHigh     = "high"
	flagSet      = "true"
	payloadLore  = "lore"
	preGiveRule  = "give_rule"

	minutesPerDay   = 24 * 60
	minutesPerBlock = 6 * 60
)

var comparisons = []string{">=", ">", "<=", "<", "==", "!="}

// parseError is a predicate that is not in the grammar. Pos is the byte
// offset in the source of the token that does not fit.
type parseError struct {
	Pos int
	Msg string
}

func (e *parseError) Error() string {
	return fmt.Sprintf("predicate: at %d: %s", e.Pos, e.Msg)
}

// ParsePredicate reads src in the closed grammar of Predicate.
func ParsePredicate(src string) (Predicate, error) {
	p := &parser{src: src}
	var terms []term
	for {
		t, err := p.term()
		if err != nil {
			return Predicate{}, err
		}
		terms = append(terms, t)
		p.space()
		if p.pos == len(src) {
			return Predicate{terms: terms}, nil
		}
		if start := p.pos; p.ident() != "and" {
			p.pos = start
			return Predicate{}, p.fail(`expected "and" or the end`)
		}
	}
}

type parser struct {
	src string
	pos int
}

func (p *parser) fail(msg string) error { return &parseError{Pos: p.pos, Msg: msg} }

func (p *parser) space() {
	for p.pos < len(p.src) && strings.IndexByte(" \t\n", p.src[p.pos]) >= 0 {
		p.pos++
	}
}

// ident skips leading space and reads an identifier, [a-z][a-z0-9_]*; it
// returns "" when none follows.
func (p *parser) ident() string {
	p.space()
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c >= 'a' && c <= 'z' || p.pos > start && (c >= '0' && c <= '9' || c == '_') {
			p.pos++
			continue
		}
		break
	}
	return p.src[start:p.pos]
}

func (p *parser) expect(punct string) error {
	p.space()
	if !strings.HasPrefix(p.src[p.pos:], punct) {
		return p.fail(fmt.Sprintf("expected %q", punct))
	}
	p.pos += len(punct)
	return nil
}

// args reads "(x)" or "(x, y)", n identifiers.
func (p *parser) args(n int) ([]string, error) {
	if err := p.expect("("); err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for i := range n {
		if i > 0 {
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
		id := p.ident()
		if id == "" {
			return nil, p.fail("expected an identifier")
		}
		out = append(out, id)
	}
	return out, p.expect(")")
}

func (p *parser) term() (term, error) {
	p.space()
	start := p.pos
	switch p.ident() {
	case "trust":
		return p.trust()
	case "flag":
		args, err := p.args(1)
		if err != nil {
			return term{}, err
		}
		return term{kind: termFlag, a: args[0]}, nil
	case "holds":
		args, err := p.args(2)
		if err != nil {
			return term{}, err
		}
		return term{kind: termHolds, a: args[0], b: args[1]}, nil
	case "tide":
		return p.tide()
	}
	p.pos = start
	return term{}, p.fail("expected trust, flag, holds or tide")
}

func (p *parser) tide() (term, error) {
	if err := p.expect("("); err != nil {
		return term{}, err
	}
	p.space()
	arg := p.pos
	if level := p.ident(); level == tideLow || level == tideHigh {
		return term{kind: termTide, a: level}, p.expect(")")
	}
	p.pos = arg
	return term{}, p.fail("tide takes low or high")
}

func (p *parser) trust() (term, error) {
	args, err := p.args(2)
	if err != nil {
		return term{}, err
	}
	p.space()
	op := ""
	for _, c := range comparisons {
		if strings.HasPrefix(p.src[p.pos:], c) {
			op = c
			break
		}
	}
	if op == "" {
		return term{}, p.fail("expected a comparison")
	}
	p.pos += len(op)
	n, err := p.integer()
	if err != nil {
		return term{}, err
	}
	return term{kind: termTrust, a: args[0], b: args[1], op: op, n: n}, nil
}

func (p *parser) integer() (int, error) {
	p.space()
	start := p.pos
	if p.pos < len(p.src) && p.src[p.pos] == '-' {
		p.pos++
	}
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		p.pos++
	}
	n, err := strconv.Atoi(p.src[start:p.pos])
	if err != nil {
		p.pos = start
		return 0, p.fail("expected an integer")
	}
	return n, nil
}

// String prints p so that ParsePredicate reads it back to the same value.
func (p Predicate) String() string {
	parts := make([]string, len(p.terms))
	for i, t := range p.terms {
		switch t.kind {
		case termTrust:
			parts[i] = fmt.Sprintf("trust(%s, %s) %s %d", t.a, t.b, t.op, t.n)
		case termFlag:
			parts[i] = fmt.Sprintf("flag(%s)", t.a)
		case termHolds:
			parts[i] = fmt.Sprintf("holds(%s, %s)", t.a, t.b)
		case termTide:
			parts[i] = fmt.Sprintf("tide(%s)", t.a)
		}
	}
	return strings.Join(parts, " and ")
}

// Eval reports whether every term of p holds in s.
func (p Predicate) Eval(s State, b Bindings) bool {
	for _, t := range p.terms {
		if !t.eval(s, b) {
			return false
		}
	}
	return true
}

func (t term) eval(s State, b Bindings) bool {
	switch t.kind {
	case termTrust:
		src, dst := b.resolve(t.a), b.resolve(t.b)
		return src != "" && dst != "" && compare(s.Trust[Edge{Src: src, Dst: dst}], t.op, t.n)
	case termFlag:
		_, ok := s.Flags[t.a]
		return ok
	case termHolds:
		e := b.resolve(t.a)
		return e != "" && s.Holders[ItemID(t.b)] == Holder{Entity: e}
	case termTide:
		return (t.a == tideLow) == lowTide(s.Minute)
	}
	return false
}

func (b Bindings) resolve(name string) EntityID {
	switch name {
	case varSelf:
		return b.Self
	case varActor:
		return b.Actor
	case varRecipient:
		return b.Recipient
	case varPlayer:
		return Player
	}
	return EntityID(name)
}

func compare(v int, op string, n int) bool {
	switch op {
	case ">=":
		return v >= n
	case ">":
		return v > n
	case "<=":
		return v <= n
	case "<":
		return v < n
	case "==":
		return v == n
	case "!=":
		return v != n
	}
	return false
}

// lowTide reports whether minute falls in a low-water block: the day has
// four tide blocks of six hours, and blocks 1 and 3 are low water (world
// bible §3).
func lowTide(minute int) bool {
	block := minute % minutesPerDay / minutesPerBlock
	return block%2 == 1
}

// applyTriggers sets the flag of every trigger an event matches. It is the
// only place that writes flags during play; ApplyVariant sets a variant's
// flags before the session starts.
func applyTriggers(s State, events []Event) State {
	cloned := false
	for _, e := range events {
		for _, t := range s.World.Rules.Triggers {
			if !t.matches(e) {
				continue
			}
			if !cloned {
				flags := make(map[string]string, len(s.Flags)+1)
				maps.Copy(flags, s.Flags)
				s.Flags = flags
				cloned = true
			}
			s.Flags[t.SetFlag] = flagSet
		}
	}
	return s
}

func (t Trigger) matches(e Event) bool {
	return t.Event == e.Type &&
		(t.Item == "" || string(t.Item) == e.Payload[payloadItem]) &&
		(t.Actor == "" || t.Actor == e.Actor) &&
		(len(t.To) == 0 || slices.Contains(t.To, EntityID(e.Payload[payloadTo]))) &&
		(t.Lore == "" || string(t.Lore) == e.Payload[payloadLore])
}
