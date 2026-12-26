package state

import "testing"

func BenchmarkStorageOpt20261226f_CountMediaJSONItems(b *testing.B) {
	sample := `[{"kind":"image","url":"https://example.com/a.png","caption":"hello, world"},{"kind":"file","name":"report.pdf","meta":{"pages":12,"tags":["a","b"]}},{"kind":"image","url":"https://example.com/b.png","caption":"quoted \"brace }\" inside"}]`
	b.Run("ThreeItems", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if n := countMediaJSONItems(sample); n != 3 {
				b.Fatalf("got %d, want 3", n)
			}
		}
	})
	b.Run("Empty", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if n := countMediaJSONItems("[]"); n != 0 {
				b.Fatalf("got %d, want 0", n)
			}
		}
	})
}
