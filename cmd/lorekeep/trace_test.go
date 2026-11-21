package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"lorekeep/internal/trace"
)

func TestPercentileIsNearestRank(t *testing.T) {
	twenty := make([]int64, 20)
	for i := range twenty {
		twenty[i] = int64(i + 1)
	}
	tests := []struct {
		name   string
		sorted []int64
		p      int
		want   int64
	}{
		{name: "p50 of 1 to 20", sorted: twenty, p: p50, want: 10},
		{name: "p95 of 1 to 20", sorted: twenty, p: p95, want: 19},
		{name: "p95 of one sample", sorted: []int64{7}, p: p95, want: 7},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := percentile(tc.sorted, tc.p); got != tc.want {
				t.Errorf("percentile = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestReportCountsStatusesAndTokens(t *testing.T) {
	var done, failed turnSample
	done.ms[trace.Total], done.status, done.promptTok, done.completionTok = 400, "done", 100, 30
	failed.ms[trace.Total], failed.status, failed.promptTok, failed.completionTok = 200, "failed", 50, 0
	out := report(time.Unix(0, 0), []turnSample{done, failed})
	for _, want := range []string{
		"turns since 1970-01-01T00:00:00Z: 2\n",
		"total         200     400\n",
		"  done 1\n  failed 1\n",
		"tokens per turn: prompt 75.0, completion 15.0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

// A mistyped LOREKEEP_DATA_DIR must fail, not read as a store with no turns.
func TestTraceStatsRefusesADirectoryWithoutAppDB(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOREKEEP_DATA_DIR", dir)
	if err := traceCmd([]string{"stats"}); err == nil || !strings.Contains(err.Error(), "app.db") {
		t.Errorf("traceCmd = %v, want an error naming app.db", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("data directory has %d entries, want it left empty", len(entries))
	}
}
