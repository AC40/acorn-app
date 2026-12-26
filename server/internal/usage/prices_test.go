package usage

import "testing"

func TestEstimateCallLongPrompt(t *testing.T) {
	l := builtIn(t)
	for _, c := range []struct {
		model                  string
		in, out, read, write   int64
		wantOne, wantSummedUSD float64
	}{
		{"claude-opus-5-6", 1e6, 1e6, 1e6, 1e6, 4 + 20 + 0.20 + 5, 4 + 20 + 0.20 + 5},
		{"claude-haiku-5-5", 50_000, 1e6, 0, 50_000, 0.005 + 0.50 + 0.00625, 0.005 + 0.50 + 0.00625},
		// The cached part counts for the length of the prompt.
		{"claude-haiku-5-5", 1, 1e6, 200_000, 0, 0.0000005 + 2.50 + 0.01, 0.0000001 + 0.50 + 0.002},
	} {
		one, _ := l.EstimateCall(c.model, c.in, c.out, c.read, c.write)
		sum, _ := l.estimate(c.model, c.in, c.out, c.read, c.write)
		if !near(one, c.wantOne) || !near(sum, c.wantSummedUSD) {
			t.Errorf("%s: %v %v, want %v %v", c.model, one, sum, c.wantOne, c.wantSummedUSD)
		}
	}
}
