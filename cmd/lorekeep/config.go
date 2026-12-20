package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"lorekeep/internal/llm"
)

const (
	providerFake         = "fake"
	providerOllama       = "ollama"
	providerOpenAICompat = "openaicompat"
	modeLocal            = "local"
	modeEval             = "eval"
	modePublic           = "public"
	envProvider          = "LOREKEEP_PROVIDER"
	defaultBaseURL       = "http://127.0.0.1:11434"
	// defaultCompatURL is the compatible endpoint of the same local Ollama,
	// so the openaicompat provider runs without a hosted account.
	defaultCompatURL   = defaultBaseURL + "/v1"
	defaultDailyBudget = "1500000"
	hostedConcurrency  = 2
	localConcurrency   = 1
)

// Config is the environment of architecture section 14, validated.
type Config struct {
	Mode, Provider, Model, EmbedModel, BaseURL, DataDir, Addr string
	// APIKey comes only from LOREKEEP_LLM_API_KEY; no flag or request sets
	// it.
	APIKey llm.Secret
}

// loadConfig reads and checks the environment through env, so that an
// invalid value stops the server before it listens.
func loadConfig(env func(string) string) (Config, error) {
	or := func(key, fallback string) string {
		if v := env(key); v != "" {
			return v
		}
		return fallback
	}
	c := Config{
		Mode:       or("LOREKEEP_MODE", modeLocal),
		Provider:   or(envProvider, providerOllama),
		Model:      or("LOREKEEP_MODEL", "qwen3:8b"),
		EmbedModel: or("LOREKEEP_EMBED_MODEL", defaultEmbedModel),
		DataDir:    or("LOREKEEP_DATA_DIR", "data"),
		Addr:       or("LOREKEEP_ADDR", "127.0.0.1:8787"),
		APIKey:     llm.Secret(env("LOREKEEP_LLM_API_KEY")),
	}
	fallbackURL := defaultBaseURL
	if c.Provider == providerOpenAICompat {
		fallbackURL = defaultCompatURL
	}
	c.BaseURL = or("LOREKEEP_LLM_BASE_URL", fallbackURL)
	return c, errors.Join(c.checkMode(), c.checkProvider(), checkBudget(c.Mode, or("LOREKEEP_DAILY_TOKEN_BUDGET", defaultDailyBudget)))
}

// checkMode enforces that eval mode listens only on a loopback address.
func (c Config) checkMode() error {
	switch c.Mode {
	case modeLocal, modeEval, modePublic:
	default:
		return fmt.Errorf("LOREKEEP_MODE %q: want local, eval or public", c.Mode)
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return fmt.Errorf("LOREKEEP_ADDR %q: %w", c.Addr, err)
	}
	if c.Mode == modeEval && !loopback(host) {
		return fmt.Errorf("eval mode needs a loopback address, got %q", c.Addr)
	}
	return nil
}

// checkProvider enforces a provider that exists, a usable URL, a key that
// never travels in clear over the network, and never the fake model in
// public mode.
func (c Config) checkProvider() error {
	switch c.Provider {
	case providerFake:
		if c.Mode == modePublic {
			return errors.New("public mode refuses the fake provider")
		}
		return nil
	case providerOllama, providerOpenAICompat:
		return c.checkURL()
	}
	return fmt.Errorf("LOREKEEP_PROVIDER %q: want fake, ollama or openaicompat", c.Provider)
}

func (c Config) checkURL() error {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		// The value may hold credentials, so the message leaves it out.
		return errors.New("LOREKEEP_LLM_BASE_URL: want an http or https URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("LOREKEEP_LLM_BASE_URL %q: want an http or https URL", u.Redacted())
	}
	if (c.APIKey != "" || u.User != nil) && u.Scheme != "https" && !loopback(u.Hostname()) {
		return errors.New("a key for the provider is set: LOREKEEP_LLM_BASE_URL must be https or a loopback address")
	}
	return nil
}

// checkBudget enforces a whole number of tokens, above zero in public mode,
// where it caps the day (T-067).
func checkBudget(mode, raw string) error {
	n, err := strconv.ParseInt(raw, 10, 64)
	switch {
	case err != nil || n < 0:
		return fmt.Errorf("LOREKEEP_DAILY_TOKEN_BUDGET %q: want a whole number of tokens", raw)
	case n == 0 && mode == modePublic:
		return errors.New("public mode needs a LOREKEEP_DAILY_TOKEN_BUDGET above zero")
	}
	return nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// client is the model the configuration names, with the concurrency its
// provider allows: two generations at once only for a hosted model, one on
// the local GPU (architecture section 6).
func (c Config) client() (llm.Client, int) {
	switch c.Provider {
	case providerFake:
		return llm.NewFake(llm.DefaultFakeScript()), localConcurrency
	case providerOpenAICompat:
		concurrency := hostedConcurrency
		if u, err := url.Parse(c.BaseURL); err == nil && loopback(u.Hostname()) {
			concurrency = localConcurrency
		}
		return llm.NewOpenAICompat(llm.OpenAICompatConfig{BaseURL: c.BaseURL, Model: c.Model, APIKey: c.APIKey}), concurrency
	}
	return llm.NewOllama(llm.OllamaConfig{BaseURL: c.BaseURL, Model: c.Model, NumCtx: ollamaNumCtx}), localConcurrency
}
