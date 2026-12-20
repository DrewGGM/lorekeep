package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeWorld writes a two-place world with no optional files and no lore,
// which validates with five warnings.
func writeWorld(t *testing.T, startPlace string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"places.yaml": "places:\n  - {id: a, name: A, adjacent: [b]}\n  - {id: b, name: B, adjacent: [a]}\n",
		"start.yaml":  "minute: 720\npositions:\n  player: " + startPlace + "\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestWorldValidateExitAndStrict(t *testing.T) {
	valid, broken := writeWorld(t, "a"), writeWorld(t, "z")
	tests := []struct {
		name    string
		args    []string
		fails   bool
		printed string
	}{
		{name: "warnings only", args: []string{"validate", valid}, printed: "is valid, 5 warnings"},
		{name: "warnings with --strict", args: []string{"validate", valid, "--strict"}, fails: true, printed: "warning: items.yaml"},
		{name: "--strict before the directory", args: []string{"validate", "--strict", valid}, fails: true},
		{name: "an error", args: []string{"validate", broken}, fails: true, printed: `error: start.yaml: positions.player: "z"`},
		{name: "no directory", args: []string{"validate"}, fails: true},
		{name: "unknown flag", args: []string{"validate", valid, "--fast"}, fails: true},
		{name: "unknown subcommand", args: []string{"build", valid}, fails: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := worldCmd(tc.args, &out)
			if (err != nil) != tc.fails {
				t.Fatalf("worldCmd error = %v, want failure %v", err, tc.fails)
			}
			if !strings.Contains(out.String(), tc.printed) {
				t.Errorf("output %q lacks %q", out.String(), tc.printed)
			}
		})
	}
}

func TestWorldValidateChecksTheLore(t *testing.T) {
	dir := writeWorld(t, "a")
	lore := "entries:\n  - {id: knot, text: A knot., secret: true, known_by: [maren], stub_topic: a knot}\n"
	if err := os.MkdirAll(filepath.Join(dir, "lore"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lore", "mystery.yaml"), []byte(lore), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := worldCmd([]string{"validate", dir}, &out)
	for _, want := range []string{"knot.canary: a secret needs a canary", `knot.known_by: "maren": unknown character`} {
		if strings.Count(out.String(), want) != 1 {
			t.Errorf("output %q does not have %q once", out.String(), want)
		}
	}
	if strings.Contains(out.String(), "error: lore:") {
		t.Errorf("output %q repeats a lore problem from AttachLore", out.String())
	}
	if err == nil {
		t.Error("worldCmd = nil error, want the lore errors to fail it")
	}
}
