package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lorekeep/internal/session"
	"lorekeep/internal/trace"
)

const (
	traceUsage = "usage: lorekeep trace stats [--since <duration>]"
	// maxSamples bounds how many recent turns one report reads.
	maxSamples = 100_000
	p50, p95   = 50, 95
	percent    = 100
)

// turnSample is what trace stats reads from one trace row.
type turnSample struct {
	ms                       [trace.Total + 1]int64
	status                   string
	promptTok, completionTok int64
}

// traceCmd runs `trace stats`: per-stage latency percentiles, turns per
// status and tokens per turn over the trace rows of app.db in
// LOREKEEP_DATA_DIR (quality baseline section 6), filler turns left out.
func traceCmd(args []string) error {
	if len(args) == 0 || args[0] != "stats" {
		return errors.New(traceUsage)
	}
	flags := flag.NewFlagSet("trace stats", flag.ContinueOnError)
	since := flags.Duration("since", 24*time.Hour, "how far back to look")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	dir := envOr("LOREKEEP_DATA_DIR", "data")
	// OpenStore creates a missing store, so a mistyped directory would
	// otherwise report zero turns.
	if _, err := os.Stat(filepath.Join(dir, "app.db")); err != nil {
		return fmt.Errorf("trace stats: no app.db in %s: %w", dir, err)
	}
	store, err := session.OpenStore(dir)
	if err != nil {
		return err
	}
	from := time.Now().Add(-*since)
	samples, err := loadSamples(context.Background(), store, from)
	if err != nil {
		return errors.Join(err, store.Close())
	}
	fmt.Print(report(from, samples))
	return store.Close()
}

func loadSamples(ctx context.Context, store *session.Store, from time.Time) ([]turnSample, error) {
	rows, err := store.AppDB().QueryContext(ctx, `SELECT
		t_guard_ms, t_embed_ms, t_retrieve_ms, t_decide_ms, t_engine_ms, t_ttft_ms, t_speak_ms, t_total_ms,
		status, prompt_tokens_decide + prompt_tokens_speak, completion_tokens_decide + completion_tokens_speak
		FROM trace WHERE created_at >= ? AND filler = 0 ORDER BY created_at DESC LIMIT ?`, from.Unix(), maxSamples)
	if err != nil {
		return nil, fmt.Errorf("read trace: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []turnSample
	for rows.Next() {
		var s turnSample
		err := rows.Scan(&s.ms[trace.Guard], &s.ms[trace.Embed], &s.ms[trace.Retrieve], &s.ms[trace.Decide],
			&s.ms[trace.Engine], &s.ms[trace.TTFT], &s.ms[trace.Speak], &s.ms[trace.Total],
			&s.status, &s.promptTok, &s.completionTok)
		if err != nil {
			return nil, fmt.Errorf("read trace: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read trace: %w", err)
	}
	return out, nil
}

func report(from time.Time, samples []turnSample) string {
	var b strings.Builder
	fmt.Fprintf(&b, "turns since %s: %d\n", from.UTC().Format(time.RFC3339), len(samples))
	if len(samples) == 0 {
		return b.String()
	}
	fmt.Fprintf(&b, "\n%-9s %7s %7s\n", "stage", "p50 ms", "p95 ms")
	for st := trace.Guard; st <= trace.Total; st++ {
		vals := make([]int64, len(samples))
		for i, s := range samples {
			vals[i] = s.ms[st]
		}
		slices.Sort(vals)
		fmt.Fprintf(&b, "%-9s %7d %7d\n", st, percentile(vals, p50), percentile(vals, p95))
	}
	statuses := map[string]int{}
	var promptTok, completionTok int64
	for _, s := range samples {
		statuses[s.status]++
		promptTok += s.promptTok
		completionTok += s.completionTok
	}
	b.WriteString("\nstatus\n")
	for _, st := range slices.Sorted(maps.Keys(statuses)) {
		fmt.Fprintf(&b, "  %s %d\n", st, statuses[st])
	}
	n := float64(len(samples))
	fmt.Fprintf(&b, "\ntokens per turn: prompt %.1f, completion %.1f\n", float64(promptTok)/n, float64(completionTok)/n)
	return b.String()
}

// percentile is the nearest-rank p-th percentile of sorted, which is not
// empty: an observed sample, never an interpolation.
func percentile(sorted []int64, p int) int64 {
	rank := (p*len(sorted) + percent - 1) / percent
	return sorted[max(rank-1, 0)]
}
