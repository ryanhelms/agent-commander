package needsyou

import (
	"math"
	"testing"
	"time"
)

func TestWaitDuration(t *testing.T) {
	for _, tc := range []struct{ input, want int }{
		{math.MinInt, 15}, {-1, 15}, {0, 15}, {1, 1}, {15, 15}, {45, 45}, {46, 45}, {math.MaxInt, 45},
	} {
		if got := waitDuration(tc.input); got != time.Duration(tc.want)*time.Second {
			t.Errorf("waitDuration(%d) = %s, want %ds", tc.input, got, tc.want)
		}
	}
}
