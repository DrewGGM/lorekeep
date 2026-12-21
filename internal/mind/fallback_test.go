package mind

import (
	"math"
	"testing"

	"lorekeep/internal/world"
)

func TestFallbackLine(t *testing.T) {
	c := world.Character{Fallbacks: []string{"a", "b", "c"}}
	tests := []struct {
		seed int64
		seq  int
		want string
	}{
		{0, 1, "b"}, {0, 3, "a"}, {7, 1, "c"}, {-1, 1, "a"}, {-5, 0, "b"},
		// The sum wraps to the lowest int64, which still picks the same line every time.
		{math.MaxInt64, 1, "b"},
	}
	for _, tc := range tests {
		if got := fallbackLine(c, tc.seed, tc.seq); got != tc.want {
			t.Errorf("fallbackLine(seed %d, turn %d) = %q, want %q", tc.seed, tc.seq, got, tc.want)
		}
	}
	if got := fallbackLine(world.Character{}, 3, 2); got != defaultFallback {
		t.Errorf("fallbackLine of a card without lines = %q, want %q", got, defaultFallback)
	}
}
