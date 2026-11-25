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
