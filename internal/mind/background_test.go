package mind

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"lorekeep/internal/embed"
	"lorekeep/internal/llm"
	"lorekeep/internal/lore"
	"lorekeep/internal/memory"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// backgroundMind is a Mind over the full world with an empty lore index,
// and a session in which the player stands with nell.
func backgroundMind(t *testing.T, e embed.Embedder, inline bool) (*Mind, *session.Session) {
	t.Helper()
	def, _ := fullWorld(t)
	store, sess := openSession(t)
	start := world.NewState(def)
	start.Positions[world.Player] = start.Positions["nell"]
	if err := sess.Tx(context.Background(), func(tx *sql.Tx) error { return SaveState(tx, start, nil, "seed") }); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{World: def, Lore: &lore.Index{Dim: testDim}, Embedder: e, LLM: llm.NewFake(llm.DefaultFakeScript()),
		TraceDB: store.AppDB(), Sessions: store, InlineBackground: inline})
	return m, sess
}

// startBackground runs m's background work until the test ends, and waits
// for it to stop before the session closes.
func startBackground(t *testing.T, m *Mind) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.RunBackground(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// queued is how many jobs of each kind wait.
func queued(m *Mind) (embeds, reflections int) {
	m.bg.mu.Lock()
	defer m.bg.mu.Unlock()
	for _, j := range m.bg.jobs {
		if j.kind == embedJob {
			embeds++
		} else {
			reflections++
		}
	}
	return embeds, reflections
}

// unembedded is how many memories of the session have no vector yet.
func unembedded(t *testing.T, m *Mind, sess *session.Session) int {
	t.Helper()
	var ids []int64
	err := sess.Tx(context.Background(), func(tx *sql.Tx) (err error) {
		ids, err = memory.Unembedded(tx, m.characters)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return len(ids)
}

// eventually fails unless cond holds within a few seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("%s did not happen", what)
}

// A turn queues the embeddings of the memories it left and a reflection
// per character, and returns with all of it still waiting; RunBackground
// then embeds them.
func TestBackgroundEmbedsAfterTheTurn(t *testing.T) {
	m, sess := backgroundMind(t, embed.NewFake(testDim), false)
	in := TurnInput{TurnID: "t-1", CharacterID: "nell", Text: "Good evening."}
	if _, err := m.Turn(context.Background(), sess, in, func(StreamEvent) {}); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	pending := unembedded(t, m, sess)
	if embeds, reflections := queued(m); pending == 0 || embeds != pending || reflections != len(m.characters) {
		t.Errorf("%d memories to embed, %d embeddings and %d reflections queued; want all of them and one per character (%d)",
			pending, embeds, reflections, len(m.characters))
	}
	startBackground(t, m)
	eventually(t, "every memory embedded", func() bool { return unembedded(t, m, sess) == 0 })
}

// A character due to reflect is reflected on in the background.
func TestBackgroundReflectsWhenDue(t *testing.T) {
	e := embed.NewFake(testDim)
	m, sess := backgroundMind(t, e, false)
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		for i := range 8 {
			vec, err := e.Embed(context.Background(), []string{fmt.Sprint(i)})
			if err != nil {
				return err
			}
			if _, err := memory.Append(tx, memory.Memory{Owner: "nell", Kind: memory.KindObservation,
				Text: fmt.Sprintf("Seen %d.", i), Importance: 5, Embedding: vec[0]}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m.EnqueueAfterTurn(sess.ID(), []string{"nell"})
	startBackground(t, m)
	eventually(t, "nell's reflection", func() bool {
		var due bool
		if err := sess.Tx(context.Background(), func(tx *sql.Tx) (err error) {
			due, err = memory.DueForReflection(tx, "nell", 1)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return !due
	})
}

// A session keeps at most 256 embeddings waiting, dropping the oldest, and
// one reflection per character.
func TestBackgroundQueueIsBounded(t *testing.T) {
	b := newBackground()
	for id := range int64(300) {
		b.add(job{kind: embedJob, sess: "s1", memory: id})
	}
	b.add(job{kind: embedJob, sess: "s2", memory: 1})
	b.add(job{kind: reflectJob, sess: "s1", owner: "nell"})
	b.add(job{kind: reflectJob, sess: "s1", owner: "nell"})
	b.add(job{kind: reflectJob, sess: "s1", owner: "sefa"})
	var s1, s2, reflections int
	for _, j := range b.jobs {
		switch {
		case j.kind == reflectJob:
			reflections++
		case j.sess == "s1":
			s1++
			if j.memory < 300-maxPendingEmbeds {
				t.Errorf("memory %d kept, want the oldest dropped", j.memory)
			}
		default:
			s2++
		}
	}
	if s1 != maxPendingEmbeds || s2 != 1 || reflections != 2 {
		t.Errorf("queue holds %d, %d and %d reflections, want %d, 1 and 2", s1, s2, reflections, maxPendingEmbeds)
	}
}

// A failed job is retried after 0.5 s and then 1 s, and dropped after its
// third attempt; one a turn or the scheduler cut short goes back to the
// head as it was.
func TestBackgroundRetriesWithGrowingWaits(t *testing.T) {
	b := newBackground()
	failed := errors.New("model down")
	j := job{kind: embedJob, sess: "s", memory: 1}
	for attempt, wait := range []time.Duration{firstRetryWait, 2 * firstRetryWait} {
		before := time.Now()
		b.requeue(j, failed, nil)
		after := time.Now()
		if len(b.jobs) != 1 || b.jobs[0].attempts != attempt+1 || b.jobs[0].notBefore.Before(before.Add(wait)) ||
			b.jobs[0].notBefore.After(after.Add(wait)) {
			t.Fatalf("after failure %d: %+v, want attempt %d not before %v", attempt+1, b.jobs, attempt+1, wait)
		}
		j, b.jobs = b.jobs[0], nil
	}
	b.requeue(j, failed, nil)
	if len(b.jobs) != 0 {
		t.Errorf("a job that failed %d times was queued again", maxAttempts)
	}
	b.jobs = []job{{kind: reflectJob, sess: "s", owner: "nell"}}
	cut := job{kind: embedJob, sess: "s", memory: 2, attempts: 1}
	b.requeue(cut, context.Canceled, errTurnStarted)
	b.requeue(job{kind: embedJob, sess: "s", memory: 3}, llm.ErrPreempted, nil)
	if len(b.jobs) != 3 || b.jobs[1] != cut || b.jobs[0].memory != 3 {
		t.Errorf("queue %+v, want the cut jobs at the head, unchanged", b.jobs)
	}
}

// blockingEmbedder blocks its first call until it is cancelled.
type blockingEmbedder struct {
	embed.Embedder
	started chan struct{}
	calls   int
}

func (b *blockingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	b.calls++
	if b.calls == 1 {
		close(b.started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return b.Embedder.Embed(ctx, texts)
}

// A turn that starts while a job runs cancels it, and the job runs again
// once the turn is over.
func TestBackgroundRequeuesAJobATurnCancels(t *testing.T) {
	e := &blockingEmbedder{Embedder: embed.NewFake(testDim), started: make(chan struct{})}
	m, sess := backgroundMind(t, e, false)
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		_, err := memory.Append(tx, memory.Memory{Owner: "nell", Kind: memory.KindObservation, Text: "Seen.", Importance: 2})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	m.EnqueueAfterTurn(sess.ID(), []string{"nell"})
	startBackground(t, m)
	<-e.started
	m.bg.turnStarted()
	eventually(t, "the cut job back in the queue", func() bool {
		m.bg.mu.Lock()
		defer m.bg.mu.Unlock()
		return len(m.bg.jobs) > 0 && m.bg.jobs[0].kind == embedJob && m.bg.jobs[0].attempts == 0
	})
	if unembedded(t, m, sess) != 1 {
		t.Fatal("the memory was embedded while the turn ran")
	}
	m.bg.turnEnded()
	eventually(t, "the memory embedded after the turn", func() bool { return unembedded(t, m, sess) == 0 })
}

// No job starts while a turn runs.
func TestBackgroundWaitsForTheTurn(t *testing.T) {
	b := newBackground()
	b.add(job{kind: embedJob, sess: "s", memory: 1})
	b.turnStarted()
	if _, _, ok := b.take(context.Background()); ok {
		t.Error("a job started during a turn")
	}
	b.turnEnded()
	if _, _, ok := b.take(context.Background()); !ok {
		t.Error("the job did not start once the turn was over")
	}
}

// Embeddings run before a reflection, even one a turn has put back at the
// head of the queue.
func TestBackgroundEmbedsBeforeReflecting(t *testing.T) {
	b := newBackground()
	b.add(job{kind: embedJob, sess: "s", memory: 1})
	b.requeue(job{kind: reflectJob, sess: "s", owner: "nell"}, context.Canceled, errTurnStarted)
	if j, _, ok := b.take(context.Background()); !ok || j.kind != embedJob {
		t.Errorf("took %+v, want the embedding first", j)
	}
	if j, _, ok := b.take(context.Background()); !ok || j.kind != reflectJob {
		t.Errorf("took %+v, want the reflection next", j)
	}
}

// With the fake provider the turn does its background work itself before
// done, so nothing is left queued or unembedded.
func TestBackgroundInlineRunsInTheTurn(t *testing.T) {
	m, sess := backgroundMind(t, embed.NewFake(testDim), true)
	in := TurnInput{TurnID: "t-1", CharacterID: "nell", Text: "Good evening."}
	sawDone := false
	_, err := m.Turn(context.Background(), sess, in, func(ev StreamEvent) {
		if ev.Type != eventDone {
			return
		}
		sawDone = true
		if embeds, reflections := queued(m); embeds+reflections != 0 || unembedded(t, m, sess) != 0 {
			t.Errorf("at done: %d embeddings and %d reflections left, %d memories unembedded; want none",
				embeds, reflections, unembedded(t, m, sess))
		}
	})
	if err != nil || !sawDone {
		t.Fatalf("Turn: %v, done %v", err, sawDone)
	}
}

// The job of a session deleted since it was queued is dropped quietly.
func TestBackgroundDropsTheWorkOfADeletedSession(t *testing.T) {
	m, sess := backgroundMind(t, embed.NewFake(testDim), false)
	if err := m.sessions.(*session.Store).Delete(context.Background(), sess.ID()); err != nil {
		t.Fatal(err)
	}
	if err := m.runJob(context.Background(), job{kind: embedJob, sess: sess.ID(), memory: 1}); err != nil {
		t.Errorf("runJob for a deleted session: %v", err)
	}
}
