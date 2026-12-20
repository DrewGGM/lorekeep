// Command lorekeep runs the lorekeep server and its maintenance subcommands.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"lorekeep/internal/api"
	"lorekeep/internal/embed"
	"lorekeep/internal/llm"
	"lorekeep/internal/lore"
	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const (
	usage          = "usage: lorekeep version | serve [--provider fake|ollama] [--smoke] | trace stats [--since <duration>] | bench (--model <tag> | --from-lock <path>) [--check] [--out <dir>] | world validate <dir> [--strict] | world build <dir> [--provider fake|ollama] [--out <file>]"
	providerFake   = "fake"
	providerOllama = "ollama"
	defaultBaseURL = "http://127.0.0.1:11434"
	// ollamaNumCtx is the local context size that architecture section 6
	// budgets for: 2,250 prompt tokens plus both replies, with room to spare.
	ollamaNumCtx = 4096
	// webDist is where `pnpm -C web build` leaves the client.
	webDist           = "web/dist"
	modeEval          = "eval"
	modePublic        = "public"
	readHeaderTimeout = 5 * time.Second
	// readTimeout bounds headers and body together, so a client cannot hold
	// a connection by trickling its 8 KB body. There is no WriteTimeout: it
	// would cut the turn stream.
	readTimeout     = 10 * time.Second
	idleTimeout     = 60 * time.Second
	shutdownTimeout = 10 * time.Second
	// smokeTimeout bounds the whole smoke turn, well inside the 120 s the
	// install job allows.
	smokeTimeout = 60 * time.Second
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "version":
		// Always present: the binary is built in module mode.
		info, _ := debug.ReadBuildInfo()
		fmt.Println("lorekeep", info.Main.Version, info.GoVersion)
	case "serve":
		err = serve(os.Args[2:])
	case "trace":
		err = traceCmd(os.Args[2:])
	case "bench":
		err = benchCmd(os.Args[2:])
	case "world":
		err = worldCmd(os.Args[2:], os.Stdout)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "lorekeep:", err)
		os.Exit(1)
	}
}

// config is the environment of architecture section 14 that serve reads.
type config struct {
	mode, addr, dataDir, provider, model, baseURL string
}

// serve runs the API and the web client until SIGINT or SIGTERM, reading
// the world and its lore from ./worlddata and the world index from the data
// folder, which it builds first when missing or stale; with --smoke it plays
// one turn against itself and exits instead. The openaicompat provider
// arrives with T-041.
func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	provider := flags.String("provider", envOr("LOREKEEP_PROVIDER", providerOllama),
		"model provider: fake or ollama (openaicompat not yet); defaults to LOREKEEP_PROVIDER")
	smoke := flags.Bool("smoke", false, "play one turn against the started server, then exit")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg := config{
		mode:     envOr("LOREKEEP_MODE", "local"),
		addr:     envOr("LOREKEEP_ADDR", "127.0.0.1:8787"),
		dataDir:  envOr("LOREKEEP_DATA_DIR", "data"),
		provider: *provider,
		model:    envOr("LOREKEEP_MODEL", "qwen3:8b"),
		baseURL:  envOr("LOREKEEP_LLM_BASE_URL", defaultBaseURL),
	}
	if err := cfg.check(); err != nil {
		return err
	}
	def, entries, err := loadWorld("worlddata")
	if err != nil {
		return err
	}
	e, err := embedder(cfg.provider)
	if err != nil {
		return err
	}
	idx, err := loadIndex(cfg.dataDir, def, entries, e)
	if err != nil {
		return err
	}
	store, err := session.OpenStore(cfg.dataDir)
	if err != nil {
		return err
	}
	m := mind.New(mind.Deps{
		World: def, Lore: idx, Embedder: e, LLM: llm.NewScheduler(cfg.client(), 1), TraceDB: store.AppDB(),
		Sessions: store, InlineBackground: cfg.provider == providerFake,
	})
	handler := api.WithClient(api.New(api.Deps{Store: store, World: def, Mode: cfg.mode, Provider: cfg.provider, Mind: m}),
		os.DirFS(webDist))
	run := listen
	if *smoke {
		run = smokeServe
	}
	err = withBackground(m, func() error { return run(cfg.addr, handler) })
	return errors.Join(err, store.Close())
}

// withBackground runs m's background work while serve runs, and stops it,
// waiting for the job in progress, before the sessions close under it.
func withBackground(m *mind.Mind, serve func() error) error {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.RunBackground(ctx); close(done) }()
	err := serve()
	stop()
	<-done
	return err
}

// loadIndex is the world index in dataDir, built first if it has to be,
// and says on the standard output what it did.
func loadIndex(dataDir string, def *world.Definition, entries []lore.Entry, e embed.Embedder) (*lore.Index, error) {
	path := filepath.Join(dataDir, worldIndexFile)
	idx, why, err := worldIndex(path, def, entries, e)
	if why != "" {
		fmt.Printf("lorekeep: built the world index %s: %s\n", path, why)
	}
	if err != nil {
		return nil, err
	}
	fmt.Printf("lorekeep: world index of %d lore entries embedded with %s\n", len(idx.Entries), idx.Model)
	return idx, nil
}

// worldIndex reads the world index at path, first building it with e when
// it is missing, unreadable, built from other world files or embedded with
// another model, and then says why it built it. A fresh data folder, as
// task up, the smoke suite and the browser test start with, then serves at
// once, and an index left by older world files is never used.
func worldIndex(path string, def *world.Definition, entries []lore.Entry, e embed.Embedder) (*lore.Index, string, error) {
	idx, err := readIndex(path, def.ContentHash)
	var why string
	switch {
	case err == nil && idx.Model == e.Model():
		return idx, "", nil
	case err == nil:
		why = fmt.Sprintf("it was embedded with %s, the provider embeds with %s", idx.Model, e.Model())
	case errors.Is(err, fs.ErrNotExist):
		why = "there was none"
	default:
		why = err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	if err := writeIndex(ctx, path, entries, e, def.ContentHash); err != nil {
		return nil, why, err
	}
	idx, err = readIndex(path, def.ContentHash)
	return idx, why, err
}

// readIndex loads the whole index at path into memory and closes it.
func readIndex(path, contentHash string) (*lore.Index, error) {
	db, err := session.OpenWorldIndex(path)
	if err != nil {
		return nil, err
	}
	idx, err := lore.OpenIndex(db, contentHash)
	return idx, errors.Join(err, db.Close())
}

// check enforces the startup rules of architecture section 14: eval mode
// only on a loopback address, a provider that exists with a usable URL, and
// never the fake model in public mode.
func (c config) check() error {
	switch c.mode {
	case "local", modeEval, modePublic:
	default:
		return fmt.Errorf("LOREKEEP_MODE %q: want local, eval or public", c.mode)
	}
	if err := c.checkProvider(); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(c.addr)
	if err != nil {
		return fmt.Errorf("LOREKEEP_ADDR %q: %w", c.addr, err)
	}
	if ip := net.ParseIP(host); c.mode == modeEval && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("eval mode needs a loopback address, got %q", c.addr)
	}
	return nil
}

func (c config) checkProvider() error {
	switch c.provider {
	case providerFake:
		if c.mode == modePublic {
			return errors.New("public mode refuses the fake provider")
		}
	case providerOllama:
		if u, err := url.Parse(c.baseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("LOREKEEP_LLM_BASE_URL %q: want an http or https URL", c.baseURL)
		}
	default:
		return fmt.Errorf("provider %q is not available yet: use fake or ollama", c.provider)
	}
	return nil
}

// client is the model the configuration names; check has validated it.
func (c config) client() llm.Client {
	if c.provider == providerFake {
		return llm.NewFake(llm.DefaultFakeScript())
	}
	return llm.NewOllama(llm.OllamaConfig{BaseURL: c.baseURL, Model: c.model, NumCtx: ollamaNumCtx})
}

// listen serves h on addr until an interrupt, then lets running turns finish.
func listen(addr string, h http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := newServer(h)
	srv.Addr = addr
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	fmt.Println("lorekeep: serving http://" + addr)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, IdleTimeout: idleTimeout}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// smokeServe starts h on addr, plays one turn with the first character in
// sight, deletes the session again and stops: the installability check of
// architecture section 2 (FF-14). It fails unless the stream reaches done.
func smokeServe(addr string, h http.Handler) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := newServer(h)
	go func() { _ = srv.Serve(ln) }()
	ctx, cancel := context.WithTimeout(context.Background(), smokeTimeout)
	defer cancel()
	err = playOneTurn(ctx, "http://"+ln.Addr().String())
	if err == nil {
		fmt.Println("lorekeep: smoke turn done")
	}
	return errors.Join(err, srv.Shutdown(ctx))
}

type smokeSession struct {
	SessionID string `json:"session_id"`
	Token     string `json:"token"`
	State     struct {
		Characters []struct {
			ID string `json:"id"`
		} `json:"characters"`
	} `json:"state"`
}

func playOneTurn(ctx context.Context, base string) error {
	var sess smokeSession
	if err := smokeCall(ctx, http.MethodPost, base+"/v1/sessions", "", nil, &sess); err != nil {
		return err
	}
	if len(sess.State.Characters) == 0 {
		return errors.New("smoke: no character in the starting place")
	}
	body, err := json.Marshal(map[string]string{
		"turn_id": newUUID(), "character_id": sess.State.Characters[0].ID, "text": "Good evening.",
	})
	if err != nil {
		return err
	}
	sessURL := base + "/v1/sessions/" + sess.SessionID
	var stream bytes.Buffer
	if err := smokeCall(ctx, http.MethodPost, sessURL+"/turns", sess.Token, body, &stream); err != nil {
		return err
	}
	if !bytes.Contains(stream.Bytes(), []byte("\nevent: done\n")) {
		return fmt.Errorf("smoke: turn stream ended without done: %q", stream.String())
	}
	return smokeCall(ctx, http.MethodDelete, sessURL, sess.Token, nil, nil)
}

// smokeCall sends one request and fails on any status but 2xx. A *bytes.Buffer
// out receives the raw body; any other non-nil out is decoded from JSON.
func smokeCall(ctx context.Context, method, url, token string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("smoke: %s %s: HTTP %d", method, url, res.StatusCode)
	}
	switch out := out.(type) {
	case nil:
		return nil
	case *bytes.Buffer:
		_, err = out.ReadFrom(res.Body)
	default:
		err = json.NewDecoder(res.Body).Decode(out)
	}
	return err
}

// newUUID returns a random version 4 UUID, the turn_id format.
func newUUID() string {
	var b [16]byte
	// Since Go 1.24 Read never returns an error: it crashes the program.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
