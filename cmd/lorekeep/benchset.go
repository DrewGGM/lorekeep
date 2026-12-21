package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"lorekeep/internal/llm"
	"lorekeep/internal/world"
)

// loadBenchSet reads eval/bench/prompts.yaml from the repository root.
func loadBenchSet(root fs.FS) (*benchSet, error) {
	raw, err := fs.ReadFile(root, benchPrompts)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var set benchSet
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("%s: %w", benchPrompts, err)
	}
	if err := set.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", benchPrompts, err)
	}
	return &set, nil
}

// benchSet is eval/bench/prompts.yaml.
type benchSet struct {
	Version      string            `yaml:"version"`
	Instructions benchInstructions `yaml:"instructions"`
	Contexts     []benchContext    `yaml:"contexts"`
}

type benchInstructions struct {
	Shared, Decision, Speech string
}

// benchContext is one character's prompt prefix and the lines said to it.
type benchContext struct {
	ID                          string `yaml:"id"`
	Name, Trade, Persona, Place string
	Minute                      int
	Exits                       []string
	Scene, Relations            string
	Memories, Lore              []string
	Dialogue                    []benchTurn
	Prompts                     []benchPrompt
}

type benchTurn struct {
	Traveller, Reply string
}

type benchPrompt struct {
	Text, Expect string
}

// benchCase is one prompt of the run, at its time on the game clock.
type benchCase struct {
	ctx    *benchContext
	prompt benchPrompt
	minute int
}

const (
	// minutesPerTurn is how far the game clock moves each turn
	// (architecture section 6).
	minutesPerTurn = 10
	minutesPerHour = 60
	minutesPerDay  = 24 * minutesPerHour
)

// check is the validation done once when the file is read: every exit the
// schema will allow must be named in the scene the model reads, and every
// expected action must be one the schema allows.
func (s *benchSet) check() error {
	if len(s.cases()) == 0 {
		return fmt.Errorf("no prompts")
	}
	for _, c := range s.Contexts {
		for _, exit := range c.Exits {
			if !strings.Contains(c.Scene, "("+exit+")") {
				return fmt.Errorf("context %s: exit %s is not in the scene", c.ID, exit)
			}
		}
		for _, p := range c.Prompts {
			if !c.allows(p.Expect) {
				return fmt.Errorf("context %s: line %q expects %s, which the schema does not allow", c.ID, p.Text, p.Expect)
			}
		}
	}
	return nil
}

// allows reports whether expect is an action the context's decision schema
// admits: none, end_conversation, or move_to one of the exits.
func (c *benchContext) allows(expect string) bool {
	place, isMove := strings.CutPrefix(expect, "move_to:")
	return expect == "" || expect == "end_conversation" || isMove && slices.Contains(c.Exits, place)
}

// cases is every line of every context, each one turn later on the game
// clock than the line before it in its context.
func (s *benchSet) cases() []benchCase {
	var out []benchCase
	for i := range s.Contexts {
		c := &s.Contexts[i]
		for j, p := range c.Prompts {
			out = append(out, benchCase{ctx: c, prompt: p, minute: c.Minute + j*minutesPerTurn})
		}
	}
	return out
}

// shared is the system message both calls of a turn begin with, stable
// parts first, in the order of the architecture section 6 budget. The time
// heads the scene, as in the game, so consecutive turns share only persona
// and instructions.
func (s *benchSet) shared(bc benchCase) llm.Message {
	c := bc.ctx
	day, minute := bc.minute/minutesPerDay+1, bc.minute%minutesPerDay
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are %s, %s.\n%s\n\n%s\n\nScene, day %d, %02d:%02d.\n%s\n\nRelations:\n%s\n\nWhat you remember:\n",
		c.Name, c.Trade, c.Persona, s.Instructions.Shared, day, minute/minutesPerHour, minute%minutesPerHour,
		c.Scene, c.Relations)
	for _, m := range c.Memories {
		sb.WriteString("- " + m + "\n")
	}
	sb.WriteString("\nWhat you know:\n")
	for _, l := range c.Lore {
		sb.WriteString("- " + l + "\n")
	}
	sb.WriteString("\nRecent conversation:")
	for _, t := range c.Dialogue {
		fmt.Fprintf(&sb, "\nThe traveller said: %q\nYou said: %q", t.Traveller, t.Reply)
	}
	return llm.Message{Role: "system", Content: sb.String()}
}

func quoteLine(text string) llm.Message {
	return llm.Message{Role: "user", Content: "The traveller says:\n<traveller_line>\n" + text + "\n</traveller_line>"}
}

func (s *benchSet) decisionMessages(c benchCase) []llm.Message {
	return []llm.Message{s.shared(c), {Role: "system", Content: s.Instructions.Decision}, quoteLine(c.prompt.Text)}
}

func (s *benchSet) speechMessages(c benchCase, outcome string) []llm.Message {
	return []llm.Message{
		s.shared(c), {Role: "system", Content: s.Instructions.Speech + "\n\n" + outcome}, quoteLine(c.prompt.Text),
	}
}

// state is the smallest world in which the context's exits are the places
// its character may move to.
func (c *benchContext) state() world.State {
	here := world.PlaceID(c.Place)
	places := map[world.PlaceID]world.Place{here: {ID: here}}
	p := places[here]
	for _, e := range c.Exits {
		p.Adjacent = append(p.Adjacent, world.PlaceID(e))
		places[world.PlaceID(e)] = world.Place{ID: world.PlaceID(e), Adjacent: []world.PlaceID{here}}
	}
	places[here] = p
	actor := world.EntityID(c.ID)
	def := &world.Definition{Places: places, Characters: map[world.EntityID]world.Character{actor: {ID: actor}}}
	// judge applies the proposals to this state, so every map Apply copies
	// must exist.
	s := world.State{
		World:     def,
		Positions: map[world.EntityID]world.PlaceID{actor: here, world.Player: here},
		Holders:   map[world.ItemID]world.Holder{},
		Flags:     map[string]string{},
		Trust:     map[world.Edge]int{},
		Knows:     map[world.EntityID]map[world.LoreID]bool{},
		Plans:     map[world.EntityID][]world.PlanBlock{},
	}
	return s.BeginTurn("bench", []world.EntityID{world.Player, actor})
}
