package agent

import "testing"

func TestTokenCost(t *testing.T) {
	prices := map[string]Price{"m": {Input: 4, Cached: 1, Output: 8}}
	got, ok := (Tokens{Prompt: 1_000_000, Cached: 250_000, Completion: 500_000}).Cost(prices, "m")
	if !ok || got != 7.25 {
		t.Fatalf("cost = %v, %v", got, ok)
	}
	if _, ok := (Tokens{}).Cost(prices, "unknown"); ok {
		t.Fatal("unknown model reported a price")
	}
	got, _ = (Tokens{Prompt: 10, Cached: 20}).Cost(prices, "m")
	if got != 0.00001 {
		t.Fatalf("cached tokens exceed prompt: %v", got)
	}
}

func TestDefaultPricesAndLookup(t *testing.T) {
	cases := []struct {
		model string
		want  Price
		ok    bool
	}{
		{"gemini-3.5-flash-lite", Price{Input: 0.30, Cached: 0.03, Output: 2.50}, true},
		{"gpt-4.1-nano", Price{Input: 0.10, Cached: 0.025, Output: 0.40}, true},
		{"unknown-model", Price{}, false},
	}
	for _, tc := range cases {
		got, ok := PriceForModel(tc.model)
		if ok != tc.ok || got != tc.want {
			t.Errorf("PriceForModel(%q) = (%+v, %v), want (%+v, %v)", tc.model, got, ok, tc.want, tc.ok)
		}
	}
	cost, ok := (Tokens{Prompt: 1_000_000, Cached: 100_000, Completion: 200_000}).Cost(DefaultPrices, "gemini-3.5-flash-lite")
	if !ok {
		t.Fatal("expected known cost for gemini-3.5-flash-lite")
	}
	// (900_000*0.30 + 100_000*0.03 + 200_000*2.50) / 1e6 = 0.27 + 0.003 + 0.50 = 0.773
	if diff := cost - 0.773; diff < -1e-12 || diff > 1e-12 {
		t.Fatalf("cost = %v, want 0.773", cost)
	}
}
