package memory

import "testing"

func BenchmarkStorageOpt20261226f_IsConflictFileName(b *testing.B) {
	names := []string{
		"2026-12-26-architecture-notes.md",
		"m_01945a2b3c4d5e6f7a8b9c0d.md",
		"m_01945a2b3c4d5e6f7a8b9c0d.conflict-macbook.md",
		"2026-12-25-daily-summary.MD",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := names[i&3]
		_ = isConflictFileName(name)
	}
}

func BenchmarkStorageOpt20261226f_HasMarkdownSuffix(b *testing.B) {
	names := []string{
		"2026-12-26-architecture-notes.md",
		"m_01945a2b3c4d5e6f7a8b9c0d.md",
		"README.txt",
		"2026-12-25-daily-summary.MD",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := names[i&3]
		_ = hasMarkdownSuffix(name)
	}
}
