package mind

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"lorekeep/internal/embed"
	"lorekeep/internal/llm"
	"lorekeep/internal/lore"
	"lorekeep/internal/memory"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const armStreamLen = 12

// armSession is a session of arm whose start has the player with nell, who
// remembers armStreamLen observations, newest last, and one reflection.
func armSession(t *testing.T, def *world.Definition, e embed.Embedder, arm string) (*session.Store, *session.Session) {
	t.Helper()
	store, err := session.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, _, err := store.Create(context.Background(), session.CreateOpts{
		Mode: "eval", WorldHash: "w", Arm: []byte(`{"memory":"` + arm + `","boundary":"K2","action_format":"F1","variant":"default"}`),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	start := world.NewState(def)
	start.Positions[world.Player] = start.Positions["nell"]
	err = sess.Tx(context.Background(), func(tx *sql.Tx) error {
		if err := SaveState(tx, start, nil, "seed"); err != nil {
			return err
		}
		return seedStream(tx, e, start.Minute)
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, sess
}

func seedStream(tx *sql.Tx, e embed.Embedder, now int) error {
	add := func(kind memory.Kind, text string, importance, minute int) error {
		vecs, err := e.Embed(context.Background(), []string{text})
		if err != nil {
			return err
		}
		_, err = memory.Append(tx, memory.Memory{Owner: "nell", Kind: kind, Text: text, Importance: importance,
			CreatedMinute: minute, LastAccessMinute: minute, Embedding: vecs[0]})
		return err
	}
	for i := range armStreamLen {
		text := fmt.Sprintf("Observation %02d: a gull circled the jetty %d times.", i, i+1)
		if err := add(memory.KindObservation, text, 1+i%9, now-(armStreamLen-i)*30); err != nil {
			return err
		}
	}
	return add(memory.KindReflection, "Reflection: the traveller asks about the bell.", 8, now-1)
}

// armTurn plays one turn in a session of arm and returns the decision prompt
// and the mind, whose queue holds what the turn left for the background.
func armTurn(t *testing.T, arm string) (string, *Mind) {
	t.Helper()
	def, _ := fullWorld(t)
	e := embed.NewFake(testDim)
	store, sess := armSession(t, def, e, arm)
	rec := &recordingLLM{Client: llm.NewFake(llm.DefaultFakeScript())}
	m := New(Deps{World: def, Lore: &lore.Index{Dim: testDim}, Embedder: e, LLM: rec, TraceDB: store.AppDB(), Sessions: store})
	in := TurnInput{TurnID: "t-1", CharacterID: "nell", Text: line}
	if _, err := m.Turn(context.Background(), sess, in, func(StreamEvent) {}); err != nil {
		t.Fatalf("%s: Turn: %v", arm, err)
	}
	return rec.reqs[0].Messages[0].Content, m
}

// memoryBlock splits a prompt into its memory section and the rest.
func memoryBlock(prompt string) (block, rest string) {
	start := strings.Index(prompt, memoriesHeader)
	if start < 0 {
		return "", prompt
	}
	end := strings.Index(prompt[start:], memoriesFooter) + start + len(memoriesFooter)
	block = prompt[start:end]
	// The section and the separator before it, which goes with it.
	return block, strings.Replace(prompt, sectionSep+block, "", 1)
}

// Every arm plays the same turn over the same stream; B0 to B4 differ only
// in the memory section, and only B4 and B5 queue reflections.
func TestMemoryArms(t *testing.T) {
	blocks := map[string]string{}
	var base string
	for _, arm := range []string{"B0", "B1", "B2", "B3", "B4", "B5"} {
		prompt, m := armTurn(t, arm)
		block, rest := memoryBlock(prompt)
		blocks[arm] = block
		if arm == "B0" {
			base = rest
		}
		if rest != base && arm != "B5" {
			t.Errorf("%s changes more than the memory section:\n%s\nwant, around it:\n%s", arm, rest, base)
		}
		_, reflections := queued(m)
		if reflects := arm == "B4" || arm == "B5"; (reflections > 0) != reflects {
			t.Errorf("%s queued %d reflections; want them only with B4 and B5", arm, reflections)
		}
	}
	checkMemoryBlocks(t, blocks)
}

func checkMemoryBlocks(t *testing.T, blocks map[string]string) {
	t.Helper()
	lines := func(b string) int { return strings.Count(b, "\n- ") }
	switch {
	case blocks["B0"] != "":
		t.Errorf("B0 has memories:\n%s", blocks["B0"])
	case !strings.Contains(blocks["B1"], fmt.Sprintf("Observation %02d", armStreamLen-1)) || strings.Contains(blocks["B1"], "Reflection"):
		t.Errorf("B1 must hold the newest observations and no reflection:\n%s", blocks["B1"])
	case lines(blocks["B1"]) <= maxMemories:
		t.Errorf("B1 holds %d memories; it fills its 700 tokens past the 8 of the ranked arms:\n%s", lines(blocks["B1"]), blocks["B1"])
	case lines(blocks["B2"]) != maxMemories || lines(blocks["B3"]) != maxMemories || blocks["B3"] != blocks["B4"]:
		t.Errorf("B2, B3 and B4 must hold 8 memories each, B3 the same as B4:\n%s\n%s\n%s", blocks["B2"], blocks["B3"], blocks["B4"])
	case blocks["B2"] == blocks["B3"]:
		t.Errorf("B2 ranks on relevance alone, so it must differ from B3:\n%s", blocks["B2"])
	case lines(blocks["B5"]) != armStreamLen+1:
		t.Errorf("B5 holds %d memories, want the whole stream of %d:\n%s", lines(blocks["B5"]), armStreamLen+1, blocks["B5"])
	}
}

// A filler turn runs the whole cycle but the model: the line is perceived
// and remembered, the decision is empty, the speech is the given reply, the
// clock moves, the background gets its work and the trace says filler.
func TestFiller(t *testing.T) {
	def, _ := fullWorld(t)
	e := embed.NewFake(testDim)
	store, sess := armSession(t, def, e, "B4")
	rec := &recordingLLM{Client: llm.NewFake(llm.DefaultFakeScript())}
	m := New(Deps{World: def, Lore: &lore.Index{Dim: testDim}, Embedder: e, LLM: rec, TraceDB: store.AppDB(), Sessions: store})
	var events []StreamEvent
	in := TurnInput{TurnID: "t-1", CharacterID: "nell", Text: line, FillerReply: "Aye, the tide turns soon."}
	res, err := m.Turn(context.Background(), sess, in, func(ev StreamEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if len(rec.reqs) != 0 || res.Speech != in.FillerReply || len(res.Decision.Applied)+len(res.Decision.Rejected) != 0 {
		t.Errorf("%d model calls, speech %q, decision %+v; want none, the filler reply and an empty decision",
			len(rec.reqs), res.Speech, res.Decision)
	}
	var names []string
	for _, ev := range events {
		names = append(names, ev.Type)
	}
	if got := strings.Join(names, " "); got != "decision speech.delta state done" {
		t.Errorf("events %q, want decision speech.delta state done", got)
	}
	checkFillerState(t, def, sess)
	checkFillerLeftNoReads(t, sess, in)
	var filler bool
	if err := store.AppDB().QueryRow(`SELECT filler FROM trace WHERE turn_id = 't-1'`).Scan(&filler); err != nil || !filler {
		t.Errorf("trace filler = %t, %v; want it marked", filler, err)
	}
	if embeds, _ := queued(m); embeds == 0 {
		t.Error("the filler turn queued no embedding for the background")
	}
}

// checkFillerState fails unless the clock moved one turn and nell
// remembers more than the seeded stream.
func checkFillerState(t *testing.T, def *world.Definition, sess *session.Session) {
	t.Helper()
	var minute, stream int
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		s, err := LoadState(tx, def)
		minute = s.Minute
		if err != nil {
			return err
		}
		mems, err := memory.Load(tx, "nell")
		stream = len(mems)
		return err
	})
	if err != nil || minute != def.Start.Minute+turnMinutes || stream <= armStreamLen+1 {
		t.Errorf("minute %d, %d memories, %v; want minute %d and the line remembered", minute, stream, err, def.Start.Minute+turnMinutes)
	}
}

// checkFillerLeftNoReads fails unless the filler turn left every memory
// unread and saved its reply as the turn's speech, which a replay returns.
func checkFillerLeftNoReads(t *testing.T, sess *session.Session, in TurnInput) {
	t.Helper()
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		mems, err := memory.Load(tx, "nell")
		if err != nil {
			return err
		}
		for _, m := range mems {
			if m.LastAccessMinute != m.CreatedMinute {
				t.Errorf("memory %d read at minute %d by a filler turn", m.ID, m.LastAccessMinute)
			}
		}
		row, _, err := session.GetTurn(tx, in.TurnID)
		if err == nil && row.Speech != in.FillerReply {
			t.Errorf("saved speech %q, want the filler reply", row.Speech)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
