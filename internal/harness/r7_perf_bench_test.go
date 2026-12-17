package harness

import "testing"

func BenchmarkR7LookupModelPricingNormalized(b *testing.B) {
	models := []string{
		"anthropic/claude-opus-4-6-20260521-thinking",
		"openrouter/openai/gpt-5.4-high",
		"google/gemini-3.1-pro-preview",
		"anthropic/claude-sonnet-4-5-20250929-non-thinking",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := models[i&3]
		if _, ok := LookupModelPricing(m); !ok {
			b.Fatalf("expected pricing for %s", m)
		}
	}
}

func BenchmarkR7LookupModelPricingPrefixFallback(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := LookupModelPricing("openai/gpt-5.4-custom-snapshot"); !ok {
			b.Fatal("expected pricing")
		}
	}
}
