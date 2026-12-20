package mind

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"lorekeep/internal/embed"
	"lorekeep/internal/llm"
	"lorekeep/internal/memory"
	"lorekeep/internal/session"
)

// The bounds of the background queue (quality-baseline section 4).
const (
	maxPendingEmbeds = 256
	maxAttempts      = 3
	firstRetryWait   = 500 * time.Millisecond
	embedJobTimeout  = 10 * time.Second
	// reflectCallTimeout is the baseline's limit on each model call of a
	// reflection; its embedding calls have embedJobTimeout each.
	reflectCallTimeout = 30 * time.Second
	// idleWait is how long RunBackground sleeps with nothing to do; a new
	// job or the end of a turn wakes it sooner.
	idleWait = time.Minute
)

// The keys of the background work's log lines (quality-baseline section 6).
const (
	logSession = "session_id"
	logOp      = "op"
	logErr     = "err"
)

// errTurnStarted cancels the job in progress when a turn begins.
var errTurnStarted = errors.New("a turn started")

// Sessions finds a session the store has open by its identifier; a deleted
// session is no longer found.
type Sessions interface {
	Opened(id string) (*session.Session, bool)
}

type jobKind int

const (
	embedJob jobKind = iota
	reflectJob
)

func (k jobKind) String() string {
	if k == embedJob {
		return "embed"
	}
	return "reflect"
}

// job is one piece of background work for a session: embedding one memory,
// or reflecting for one character if it is due.
type job struct {
	kind      jobKind
	sess      string
	memory    int64
	owner     string
	attempts  int
	notBefore time.Time
}

func (j job) same(o job) bool {
	return j.kind == o.kind && j.sess == o.sess && j.memory == o.memory && j.owner == o.owner
}

// background is a Mind's queue of background work. RunBackground runs it
// one job at a time, and only while no turn runs.
type background struct {
	mu      sync.Mutex
	jobs    []job
	turns   int
	cancel  context.CancelCauseFunc
	changed chan struct{}
}

func newBackground() *background {
	return &background{changed: make(chan struct{}, 1)}
}

// signal wakes RunBackground to look at the queue again.
func (b *background) signal() {
	select {
	case b.changed <- struct{}{}:
	default:
	}
}

// turnStarted holds the queue for a turn and cancels the job in progress,
// which goes back to the queue (architecture section 6, decision 5).
func (b *background) turnStarted() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.turns++
	if b.cancel != nil {
		b.cancel(errTurnStarted)
	}
}

func (b *background) turnEnded() {
	b.mu.Lock()
	b.turns--
	b.mu.Unlock()
	b.signal()
}

// add queues j unless the same job already waits. A session keeps at most
// maxPendingEmbeds embeddings waiting: past that its oldest is dropped, and
// that memory waits without a vector, out of retrieval, until the next turn
// queues it again. The caller holds b.mu.
func (b *background) add(j job) {
	if slices.ContainsFunc(b.jobs, j.same) {
		return
	}
	if oldest, waiting := b.embedsOf(j.sess); j.kind == embedJob && waiting >= maxPendingEmbeds {
		b.jobs = slices.Delete(b.jobs, oldest, oldest+1)
	}
	b.jobs = append(b.jobs, j)
}

// embedsOf is the position of the oldest embedding queued for session
// sess and how many wait. The caller holds b.mu.
func (b *background) embedsOf(sess string) (oldest, waiting int) {
	oldest = -1
	for i, o := range b.jobs {
		if o.kind == embedJob && o.sess == sess {
			waiting++
			if oldest < 0 {
				oldest = i
			}
		}
	}
	return oldest, waiting
}

// EnqueueAfterTurn queues, for session sessID, the embedding of every memory
// of owners still without a vector, then one reflection per owner, run if
// it is due by then and if the session's arm reflects. It only reads the
// session, so the turn that calls it does not wait for the work.
func (m *Mind) EnqueueAfterTurn(sessID string, owners []string) {
	sess, ok := m.sessions.Opened(sessID)
	if !ok {
		return
	}
	var pending []int64
	err := sess.Tx(context.Background(), func(tx *sql.Tx) (err error) {
		pending, err = memory.Unembedded(tx, owners)
		return err
	})
	if err != nil {
		slog.Error("background: queue", logSession, sessID, logErr, err)
		return
	}
	m.bg.mu.Lock()
	for _, id := range pending {
		m.bg.add(job{kind: embedJob, sess: sessID, memory: id})
	}
	if arm, _ := armOf(sess); arm.reflects() {
		for _, owner := range owners {
			m.bg.add(job{kind: reflectJob, sess: sessID, owner: owner})
		}
	}
	m.bg.mu.Unlock()
	m.bg.signal()
}

// RunBackground runs the queued jobs until ctx ends, one at a time and only
// while no turn runs; a Mind has one. Embeddings go before reflections, so
// a reflection that turns keep cutting short never holds them back. A job a
// turn cancels, or the scheduler preempts, goes back to the queue as it
// was; one that fails is retried after a wait that doubles, up to
// maxAttempts in all, and a memory given up on is queued again by the next
// turn.
func (m *Mind) RunBackground(ctx context.Context) {
	for {
		j, jobCtx, ok := m.bg.next(ctx)
		if !ok {
			return
		}
		err := m.runJob(jobCtx, j)
		m.bg.done(j, err, context.Cause(jobCtx))
	}
}

// next waits for a job that is due while no turn runs, and returns it with
// a context the next turn cancels.
func (b *background) next(ctx context.Context) (job, context.Context, bool) {
	for {
		j, wait, ok := b.take(ctx)
		if ok {
			return j, b.started(ctx), true
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return job{}, nil, false
		case <-b.changed:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// take removes the first due embedding, or else the first due job, or
// says how long until one is due.
func (b *background) take(ctx context.Context) (job, time.Duration, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	wait := idleWait
	if b.turns > 0 || ctx.Err() != nil {
		return job{}, wait, false
	}
	now := time.Now()
	pick := -1
	for i, j := range b.jobs {
		if j.notBefore.After(now) {
			wait = min(wait, j.notBefore.Sub(now))
			continue
		}
		if pick < 0 || j.kind == embedJob && b.jobs[pick].kind != embedJob {
			pick = i
		}
	}
	if pick < 0 {
		return job{}, wait, false
	}
	j := b.jobs[pick]
	b.jobs = slices.Delete(b.jobs, pick, pick+1)
	return j, 0, true
}

// started gives the job taken a context that the next turn cancels.
func (b *background) started(ctx context.Context) context.Context {
	b.mu.Lock()
	defer b.mu.Unlock()
	jobCtx, cancel := context.WithCancelCause(ctx)
	b.cancel = cancel
	if b.turns > 0 {
		// A turn began between take and here.
		cancel(errTurnStarted)
	}
	return jobCtx
}

// done puts j back if a turn cut it short or it failed with attempts left.
func (b *background) done(j job, err, cause error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		b.cancel(nil)
		b.cancel = nil
	}
	b.requeue(j, err, cause)
}

// requeue decides what becomes of j after it ran. The caller holds b.mu.
func (b *background) requeue(j job, err, cause error) {
	switch {
	case err == nil:
	case errors.Is(cause, errTurnStarted) || errors.Is(err, llm.ErrPreempted):
		if !slices.ContainsFunc(b.jobs, j.same) {
			b.jobs = slices.Insert(b.jobs, 0, j)
		}
	case j.attempts+1 < maxAttempts:
		j.attempts++
		j.notBefore = time.Now().Add(firstRetryWait << (j.attempts - 1))
		b.jobs = append(b.jobs, j)
	default:
		slog.Error("background: given up", logSession, j.sess, logOp, j.kind.String(), "attempts", maxAttempts, logErr, err)
	}
}

// drain runs, inline and in order, every job queued for session sessID.
// It is the deterministic mode of the fake provider: a smoke run must
// see the same memories in each prompt, whatever the timing.
func (m *Mind) drain(ctx context.Context, sessID string) {
	for {
		m.bg.mu.Lock()
		i := slices.IndexFunc(m.bg.jobs, func(j job) bool { return j.sess == sessID })
		if i < 0 {
			m.bg.mu.Unlock()
			return
		}
		j := m.bg.jobs[i]
		m.bg.jobs = slices.Delete(m.bg.jobs, i, i+1)
		m.bg.mu.Unlock()
		if err := m.runJob(ctx, j); err != nil {
			slog.Error("background: inline job", logSession, sessID, logOp, j.kind.String(), logErr, err)
		}
	}
}

// runJob does one job against its session, which may have been deleted
// since it was queued.
func (m *Mind) runJob(ctx context.Context, j job) error {
	sess, ok := m.sessions.Opened(j.sess)
	if !ok {
		return nil
	}
	if j.kind == embedJob {
		return m.embedMemory(ctx, sess, j.memory)
	}
	return m.reflectIfDue(ctx, sess, j.owner)
}

func (m *Mind) embedMemory(ctx context.Context, sess *session.Session, id int64) error {
	ctx, cancel := context.WithTimeout(ctx, embedJobTimeout)
	defer cancel()
	var text string
	var found bool
	err := sess.Tx(ctx, func(tx *sql.Tx) (err error) {
		text, found, err = memory.TextToEmbed(tx, id)
		return err
	})
	if err != nil || !found {
		return err
	}
	vecs, err := m.embedder.Embed(ctx, []string{text})
	if err != nil {
		return fmt.Errorf("embed memory %d: %w", id, err)
	}
	return sess.Tx(ctx, func(tx *sql.Tx) error { return memory.SetEmbedding(tx, id, vecs[0]) })
}

func (m *Mind) reflectIfDue(ctx context.Context, sess *session.Session, owner string) error {
	var due bool
	var minute int
	err := sess.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if due, err = memory.DueForReflection(tx, owner, memory.ReflectionThreshold); err != nil || !due {
			return err
		}
		rows, err := session.LoadWorld(tx)
		minute = rows.Minute
		return err
	})
	if err != nil || !due {
		return err
	}
	_, err = memory.Reflect(ctx, sess.Tx, perCall{Client: m.llm, limit: reflectCallTimeout},
		perEmbed{Embedder: m.embedder, limit: embedJobTimeout}, owner, minute)
	return err
}

// perEmbed is an embedder with a time limit on each call.
type perEmbed struct {
	embed.Embedder
	limit time.Duration
}

func (e perEmbed) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, e.limit)
	defer cancel()
	return e.Embedder.Embed(ctx, texts)
}

// perCall is a model with a time limit on each call.
type perCall struct {
	llm.Client
	limit time.Duration
}

func (c perCall) Chat(ctx context.Context, req llm.ChatRequest, onDelta func(string)) (llm.ChatResult, error) {
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	return c.Client.Chat(ctx, req, onDelta)
}
