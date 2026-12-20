package download

import "testing"

func TestEvalHealth(t *testing.T) {
	const gb = int64(1_000_000_000)
	cases := []struct {
		name            string
		missing, probed int
		content, par2   int64
		wantOK          bool
	}{
		{"all present", 0, 64, 100 * gb, 10 * gb, true},
		{"few gaps within par2 budget", 5, 64, 100 * gb, 10 * gb, true}, // ~8% missing, 10% repair
		{"missing beyond par2 budget", 12, 64, 100 * gb, 5 * gb, false}, // ~19% missing, 5% repair
		{"no par2, small noise tolerated", 3, 64, 100 * gb, 0, true},    // ~4.7% < 8% floor
		{"no par2, clearly broken", 20, 64, 100 * gb, 0, false},         // ~31% missing
		{"wholesale miss is provider-down not verdict", 64, 64, 100 * gb, 5 * gb, true},
		{"too few samples is inconclusive", 8, 8, 100 * gb, 0, true},
		{"generous par2 covers heavy loss", 12, 64, 100 * gb, 30 * gb, true}, // ~19% < 30%+margin
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := evalHealth(c.missing, c.probed, c.content, c.par2)
			if h.OK != c.wantOK {
				t.Fatalf("OK=%v want %v (missing=%.3f repair=%.3f)", h.OK, c.wantOK, h.MissingPct, h.RepairPct)
			}
		})
	}
}
