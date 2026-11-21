// Command lorekeep runs the lorekeep server and its maintenance subcommands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"lorekeep/internal/api"
	"lorekeep/internal/llm"
	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const (
	usage             = "usage: lorekeep version | serve --provider fake | trace stats [--since <duration>]"
	providerFake      = "fake"
	modeEval          = "eval"
	modePublic        = "public"
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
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
	mode, addr, dataDir, provider string
}

// serve runs the API until SIGINT or SIGTERM, reading the world from
// ./worlddata. Only the fake provider exists so far; Ollama arrives with T-014.
func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	provider := flags.String("provider", "ollama", "model provider (only fake so far)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg := config{
		mode:     envOr("LOREKEEP_MODE", "local"),
		addr:     envOr("LOREKEEP_ADDR", "127.0.0.1:8787"),
		dataDir:  envOr("LOREKEEP_DATA_DIR", "data"),
		provider: *provider,
	}
	if err := cfg.check(); err != nil {
		return err
	}
	def, err := world.Load(os.DirFS("worlddata"))
	if err != nil {
		return err
	}
	store, err := session.OpenStore(cfg.dataDir)
	if err != nil {
		return err
	}
	handler := api.New(api.Deps{
		Store: store, World: def, Mode: cfg.mode, Provider: cfg.provider,
		Mind: mind.New(mind.Deps{World: def, LLM: llm.NewFake(llm.DefaultFakeScript()), TraceDB: store.AppDB()}),
	})
	return errors.Join(listen(cfg.addr, handler), store.Close())
}

// check enforces the startup rules of architecture section 14: eval mode
// only on a loopback address, and never the fake model in public mode.
func (c config) check() error {
	switch c.mode {
	case "local", modeEval, modePublic:
	default:
		return fmt.Errorf("LOREKEEP_MODE %q: want local, eval or public", c.mode)
	}
	if c.provider != providerFake {
		return fmt.Errorf("provider %q is not available yet: use --provider fake", c.provider)
	}
	if c.mode == modePublic {
		return errors.New("public mode refuses the fake provider")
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

// listen serves h on addr until an interrupt, then lets running turns finish.
func listen(addr string, h http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: readHeaderTimeout}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
