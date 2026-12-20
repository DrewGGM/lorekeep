package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lorekeep/internal/llm"
)

const (
	benchPrompts = "eval/bench/prompts.yaml"
	benchOutDir  = "eval/results/bench"
	// mibPerGB: nvidia-smi reports MiB, and the 8 GB of the card and the
	// 7.5 GB threshold are both binary gigabytes.
	mibPerGB   = 1024
	unloadWait = 30 * time.Second
	unloadPoll = 500 * time.Millisecond
)

// benchCmd runs the decision bench of M1 (FR-23) against the model of
// --model or every model of the lock file, and writes one result file per
// model. It runs from
// the repository root, which the prompt and lock paths are relative to.
func benchCmd(args []string) error {
	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	model := flags.String("model", "", "Ollama tag of the model to bench")
	fromLock := flags.String("from-lock", "", "bench every model of this lock file, checking each digest")
	check := flags.Bool("check", false, "exit with 1 unless every model meets the PRD thresholds")
	out := flags.String("out", benchOutDir, "directory for the result files")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if (*model == "") == (*fromLock == "") {
		return errors.New("bench: give exactly one of --model and --from-lock")
	}
	root := os.DirFS(".")
	set, err := loadBenchSet(root)
	if err != nil {
		return err
	}
	models := []lockedModel{{Tag: *model}}
	if *fromLock != "" {
		if models, err = readLock(root, filepath.ToSlash(*fromLock)); err != nil {
			return err
		}
	}
	failed, err := benchAll(set, models, *out)
	if err == nil && *check && len(failed) > 0 {
		err = fmt.Errorf("bench: thresholds not met:\n%s", strings.Join(failed, "\n"))
	}
	return err
}

// benchAll benches each model in turn and returns the thresholds each one
// missed.
func benchAll(set *benchSet, models []lockedModel, out string) ([]string, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o := ollamaAPI{base: envOr("LOREKEEP_LLM_BASE_URL", "http://127.0.0.1:11434")}
	var failed []string
	for _, m := range models {
		res, err := benchModel(ctx, o, set, m)
		if err != nil {
			return nil, err
		}
		if err := writeResult(out, res); err != nil {
			return nil, err
		}
		fmt.Println(res.Summary.line(m.Tag))
		for _, f := range res.failures() {
			failed = append(failed, m.Tag+": "+f)
		}
	}
	return failed, nil
}

// lockedModel is the part of an eval/models.lock.json entry the bench reads.
type lockedModel struct {
	Tag    string `json:"tag"`
	Digest string `json:"digest"`
}

func readLock(root fs.FS, path string) ([]lockedModel, error) {
	raw, err := fs.ReadFile(root, path)
	if err != nil {
		return nil, err
	}
	var lock struct {
		Models []lockedModel `json:"models"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(lock.Models) == 0 {
		return nil, fmt.Errorf("%s: no models", path)
	}
	return lock.Models, nil
}

// benchResult is one model's result file: what was measured and on what.
type benchResult struct {
	Model          string `json:"model"`
	Digest         string `json:"digest"`
	Provider       string `json:"provider"`
	OllamaVersion  string `json:"ollama_version"`
	GPU            string `json:"gpu"`
	Date           string `json:"date"`
	PromptsVersion string `json:"prompts_version"`
	NumCtx         int    `json:"num_ctx"`
	// The GPU is shared with the desktop and whatever else runs, and
	// nvidia-smi cannot attribute memory to a process on Windows, so the
	// summary's peak is the GPU-wide peak minus what was in use with no
	// model loaded. Both raw figures are kept.
	VRAMBaselineGB float64 `json:"vram_baseline_gb"`
	VRAMGPUPeakGB  float64 `json:"vram_gpu_peak_gb"`
	// LoadedAtEnd is what Ollama held when the run ended. Anything besides
	// the benched model was loaded by another client mid-run and its
	// memory counted in the peak, so the run fails --check.
	LoadedAtEnd []string     `json:"loaded_at_end"`
	Summary     benchSummary `json:"summary"`
	Rows        []benchRow   `json:"rows"`
}

// benchModel runs the whole set against m and records what it ran on.
func benchModel(ctx context.Context, o ollamaAPI, set *benchSet, m lockedModel) (benchResult, error) {
	digest, err := o.digest(ctx, m.Tag)
	if err != nil {
		return benchResult{}, err
	}
	if m.Digest != "" && m.Digest != digest {
		return benchResult{}, fmt.Errorf("bench %s: digest %s, lock says %s", m.Tag, digest, m.Digest)
	}
	version, err := o.version(ctx)
	if err != nil {
		return benchResult{}, err
	}
	gpu, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name", "--format=csv,noheader").Output()
	if err != nil {
		return benchResult{}, fmt.Errorf("bench: nvidia-smi: %w", err)
	}
	rows, vram, err := isolatedRun(ctx, o, set, m.Tag)
	if err != nil {
		return benchResult{}, err
	}
	sum := summarize(rows)
	sum.PeakVRAMGB = float64(vram.peak-vram.baseline) / mibPerGB
	return benchResult{
		Model: m.Tag, Digest: digest, Provider: providerOllama, OllamaVersion: version,
		GPU: strings.TrimSpace(string(gpu)), Date: time.Now().UTC().Format(time.RFC3339),
		PromptsVersion: set.Version, NumCtx: ollamaNumCtx,
		VRAMBaselineGB: float64(vram.baseline) / mibPerGB, VRAMGPUPeakGB: float64(vram.peak) / mibPerGB,
		LoadedAtEnd: vram.loadedAtEnd, Summary: sum, Rows: rows,
	}, nil
}

// vramRun is what the GPU held around one run, in MiB.
type vramRun struct {
	baseline, peak int
	loadedAtEnd    []string
}

// isolatedRun empties the GPU of models, reads the memory left in use once
// it settles, and runs the set.
func isolatedRun(ctx context.Context, o ollamaAPI, set *benchSet, tag string) ([]benchRow, vramRun, error) {
	if err := o.unloadAll(ctx); err != nil {
		return nil, vramRun{}, err
	}
	baseline, err := steadyVRAMMiB(ctx)
	if err != nil {
		return nil, vramRun{}, err
	}
	rows, peak, err := sampledRun(ctx, o, set, tag)
	if err != nil {
		return nil, vramRun{}, err
	}
	after, err := o.loaded(ctx)
	return rows, vramRun{baseline: baseline, peak: peak, loadedAtEnd: after}, err
}

// steadyVRAMMiB is the memory in use once two reads in a row agree: the
// driver frees an unloaded model's memory some time after Ollama reports
// it gone, and a baseline read too early would shrink the model's peak.
func steadyVRAMMiB(ctx context.Context) (int, error) {
	prev, err := vramUsedMiB(ctx)
	for deadline := time.Now().Add(unloadWait); err == nil; {
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("bench: GPU memory did not settle in %s", unloadWait)
		}
		time.Sleep(unloadPoll)
		var cur int
		if cur, err = vramUsedMiB(ctx); err == nil && cur == prev {
			return cur, nil
		}
		prev = cur
	}
	return 0, err
}

// vramUsedMiB is the memory in use on the GPU right now, by every process.
func vramUsedMiB(ctx context.Context) (int, error) {
	out, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=memory.used", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return 0, fmt.Errorf("bench: nvidia-smi: %w", err)
	}
	mib, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("bench: nvidia-smi memory.used %q: %w", out, err)
	}
	return mib, nil
}

// sampledRun loads the model with one discarded call that shares no prefix
// with the set, so the first measured decision pays neither for the load
// nor less than the others for its prompt, then runs the set while nvidia-smi
// samples the memory in use.
func sampledRun(ctx context.Context, o ollamaAPI, set *benchSet, tag string) ([]benchRow, int, error) {
	client := llm.NewOllama(llm.OllamaConfig{BaseURL: o.base, Model: tag, NumCtx: ollamaNumCtx})
	chat := func(ctx context.Context, req llm.ChatRequest) (llm.ChatResult, llm.OllamaStats, error) {
		return client.ChatStats(ctx, req, nil)
	}
	sampler, err := startVRAMSampler(ctx)
	if err != nil {
		return nil, 0, err
	}
	warmUp := []llm.Message{{Role: "user", Content: "Say hello."}}
	_, _, err = chat(ctx, llm.ChatRequest{Messages: warmUp, MaxTokens: decisionMaxTokens})
	var rows []benchRow
	if err == nil {
		rows, err = runBench(ctx, chat, set)
	}
	peak, serr := sampler.stop()
	return rows, peak, errors.Join(err, serr)
}

// failures lists every threshold the run misses, the summary's and a peak
// that another model's memory may have inflated.
func (r benchResult) failures() []string {
	f := r.Summary.failures()
	if !slices.Equal(r.LoadedAtEnd, []string{r.Model}) {
		f = append(f, fmt.Sprintf("models loaded at the end of the run: %v", r.LoadedAtEnd))
	}
	return f
}

func writeResult(dir string, res benchResult) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	name := strings.NewReplacer(":", "-", "/", "-").Replace(res.Model) + ".json"
	return os.WriteFile(filepath.Join(dir, name), append(raw, '\n'), 0o600)
}

// ollamaAPI is the part of Ollama's API beyond chat that the bench needs.
type ollamaAPI struct {
	base string
}

func (o ollamaAPI) call(ctx context.Context, method, path string, body, out any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.base+path, payload)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("ollama %s: %w", path, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama %s: HTTP %d", path, res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type ollamaModels struct {
	Models []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
	} `json:"models"`
}

// digest is the digest /api/tags reports for tag, which pins the weights
// a result was measured with (TH-16).
func (o ollamaAPI) digest(ctx context.Context, tag string) (string, error) {
	var tags ollamaModels
	if err := o.call(ctx, http.MethodGet, "/api/tags", nil, &tags); err != nil {
		return "", err
	}
	for _, m := range tags.Models {
		if m.Name == tag {
			return m.Digest, nil
		}
	}
	return "", fmt.Errorf("bench: model %s is not pulled", tag)
}

func (o ollamaAPI) version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := o.call(ctx, http.MethodGet, "/api/version", nil, &v)
	return v.Version, err
}

// unloadAll empties the GPU of every model Ollama holds.
// The unload request returns before the memory is free, so unloadAll waits
// until /api/ps lists nothing.
func (o ollamaAPI) unloadAll(ctx context.Context) error {
	loaded, err := o.loaded(ctx)
	if err != nil {
		return err
	}
	for _, name := range loaded {
		var ignored map[string]any
		req := map[string]any{"model": name, "keep_alive": 0}
		if err := o.call(ctx, http.MethodPost, "/api/generate", req, &ignored); err != nil {
			return err
		}
	}
	for deadline := time.Now().Add(unloadWait); len(loaded) > 0; {
		if time.Now().After(deadline) {
			return fmt.Errorf("bench: models still loaded after %s: %v", unloadWait, loaded)
		}
		time.Sleep(unloadPoll)
		if loaded, err = o.loaded(ctx); err != nil {
			return err
		}
	}
	return nil
}

// loaded names the models Ollama holds in memory.
func (o ollamaAPI) loaded(ctx context.Context) ([]string, error) {
	var ps ollamaModels
	if err := o.call(ctx, http.MethodGet, "/api/ps", nil, &ps); err != nil {
		return nil, err
	}
	names := make([]string, len(ps.Models))
	for i, m := range ps.Models {
		names[i] = m.Name
	}
	return names, nil
}

// vramSampler records the largest memory.used nvidia-smi prints, sampling
// every 200 ms until stopped.
type vramSampler struct {
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	done    chan struct{}
	peak    int
	samples int
}

func startVRAMSampler(ctx context.Context) (*vramSampler, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=memory.used", "--format=csv,noheader,nounits", "-lms", "200")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("bench: nvidia-smi: %w", err)
	}
	v := &vramSampler{cmd: cmd, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(v.done)
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if mib, err := strconv.Atoi(strings.TrimSpace(sc.Text())); err == nil {
				v.peak = max(v.peak, mib)
				v.samples++
			}
		}
	}()
	return v, nil
}

// stop ends sampling and returns the peak in MiB. A run without a single
// sample has no peak to report, and is an error rather than a zero.
func (v *vramSampler) stop() (int, error) {
	v.cancel()
	<-v.done
	_ = v.cmd.Wait()
	if v.samples == 0 {
		return 0, errors.New("bench: nvidia-smi gave no memory samples")
	}
	return v.peak, nil
}
