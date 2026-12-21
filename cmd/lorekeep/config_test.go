package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestConfigDefaults(t *testing.T) {
	c, err := loadConfig(envMap(nil))
	want := Config{
		Mode: modeLocal, Provider: providerOllama, Model: "qwen3:8b", EmbedModel: defaultEmbedModel,
		BaseURL: defaultBaseURL, DataDir: "data", Addr: "127.0.0.1:8787",
	}
	if err != nil || c != want {
		t.Errorf("loadConfig() = %+v, %v; want %+v", c, err, want)
	}
	c, err = loadConfig(envMap(map[string]string{envProvider: providerOpenAICompat}))
	if err != nil || c.BaseURL != defaultCompatURL {
		t.Errorf("openaicompat BaseURL = %q, %v; want the local compatible endpoint %s", c.BaseURL, err, defaultCompatURL)
	}
}

func TestConfigRejects(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "unknown mode", env: map[string]string{"LOREKEEP_MODE": "prod"}, want: "LOREKEEP_MODE"},
		{name: "unknown provider", env: map[string]string{envProvider: "gemini"}, want: "LOREKEEP_PROVIDER"},
		{name: "address without port", env: map[string]string{"LOREKEEP_ADDR": "127.0.0.1"}, want: "LOREKEEP_ADDR"},
		{name: "eval mode off loopback", env: map[string]string{"LOREKEEP_MODE": modeEval, "LOREKEEP_ADDR": "0.0.0.0:8787"},
			want: "loopback"},
		{name: "eval mode on a host name", env: map[string]string{"LOREKEEP_MODE": modeEval, "LOREKEEP_ADDR": "localhost:8787"},
			want: "loopback"},
		{name: "public mode with the fake model", env: map[string]string{"LOREKEEP_MODE": modePublic, envProvider: providerFake},
			want: "fake"},
		{name: "public mode without a budget", env: map[string]string{"LOREKEEP_MODE": modePublic, "LOREKEEP_DAILY_TOKEN_BUDGET": "0"},
			want: "LOREKEEP_DAILY_TOKEN_BUDGET above zero"},
		{name: "budget that is not a number", env: map[string]string{"LOREKEEP_DAILY_TOKEN_BUDGET": "1.5M"},
			want: "LOREKEEP_DAILY_TOKEN_BUDGET"},
		{name: "negative budget", env: map[string]string{"LOREKEEP_DAILY_TOKEN_BUDGET": "-1"}, want: "LOREKEEP_DAILY_TOKEN_BUDGET"},
		{name: "provider URL without scheme", env: map[string]string{envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "api.example.com/v1"},
			want: "LOREKEEP_LLM_BASE_URL"},
		{name: "credentials in the URL sent in clear", env: map[string]string{
			envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": (&url.URL{
				Scheme: "http", User: url.UserPassword("user", "k-123"), Host: "api.example.com", Path: "/v1",
			}).String(),
		}, want: "https"},
		{name: "key sent in clear off loopback", env: map[string]string{
			envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "http://api.example.com/v1", "LOREKEEP_LLM_API_KEY": "k-123",
		}, want: "https"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadConfig(envMap(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "k-123") {
				t.Errorf("err %q quotes the API key", err)
			}
		})
	}
}

func TestConfigAccepts(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "eval mode on loopback", env: map[string]string{"LOREKEEP_MODE": modeEval, "LOREKEEP_ADDR": "127.0.0.1:0"}},
		{name: "public mode with the default budget", env: map[string]string{"LOREKEEP_MODE": modePublic, "LOREKEEP_ADDR": "0.0.0.0:8787"}},
		{name: "hosted provider over https with a key", env: map[string]string{
			envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "https://api.example.com/v1", "LOREKEEP_LLM_API_KEY": "k-123",
		}},
		{name: "eval mode on IPv6 loopback", env: map[string]string{"LOREKEEP_MODE": modeEval, "LOREKEEP_ADDR": "[::1]:8787"}},
		{name: "key to an IPv6 loopback server", env: map[string]string{
			envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "http://[::1]:8080/v1", "LOREKEEP_LLM_API_KEY": "k-123",
		}},
		{name: "key to a loopback server", env: map[string]string{
			envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "http://127.0.0.1:8080/v1", "LOREKEEP_LLM_API_KEY": "k-123",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadConfig(envMap(tc.env)); err != nil {
				t.Errorf("loadConfig: %v", err)
			}
		})
	}
}

// The key reaches the adapter but no printed form of the configuration.
func TestConfigNeverPrintsTheKey(t *testing.T) {
	c, err := loadConfig(envMap(map[string]string{
		envProvider: providerOpenAICompat, "LOREKEEP_LLM_BASE_URL": "https://api.example.com/v1", "LOREKEEP_LLM_API_KEY": "k-123",
	}))
	if err != nil || string(c.APIKey) != "k-123" {
		t.Fatalf("loadConfig: APIKey %d bytes, %v; want the key from the environment", len(c.APIKey), err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		if out := fmt.Sprintf(verb, c); strings.Contains(out, "k-123") {
			t.Errorf("Sprintf(%q) = %s, prints the key", verb, out)
		}
	}
}

func TestConfigFlagOverridesProvider(t *testing.T) {
	t.Setenv(envProvider, providerOllama)
	if got := envWith(providerFake)(envProvider); got != providerFake {
		t.Errorf("with --provider fake: %q, want fake", got)
	}
	if got := envWith("")(envProvider); got != providerOllama {
		t.Errorf("without the flag: %q, want the environment's ollama", got)
	}
}

// Two generations at once only for a hosted model; the local GPU runs one.
func TestConfigClientConcurrency(t *testing.T) {
	tests := []struct {
		name, provider, url string
		want                int
	}{
		{name: "local Ollama", provider: providerOllama, url: defaultBaseURL, want: 1},
		{name: "compatible endpoint of the local Ollama", provider: providerOpenAICompat, url: defaultCompatURL, want: 1},
		{name: "hosted provider", provider: providerOpenAICompat, url: "https://api.example.com/v1", want: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := (Config{Provider: tc.provider, BaseURL: tc.url}).client(); got != tc.want {
				t.Errorf("concurrency = %d, want %d", got, tc.want)
			}
		})
	}
}
