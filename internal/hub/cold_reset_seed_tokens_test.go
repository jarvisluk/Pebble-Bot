package hub

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEstimateColdResetSeedTokensMatchesEstimateTextTokens(t *testing.T) {
	t.Parallel()

	// Pure ASCII prompt matches estimateTextTokens component sum.
	asciiSeed := strings.Repeat("hello world ", 40)
	asciiMem := "  user prefers concise diffs  "
	asciiPrompt := "fix the scale mismatch"
	gotASCII := estimateColdResetSeedTokens(asciiSeed, asciiMem, asciiPrompt)
	wantASCII := estimateTextTokens(asciiSeed) + estimateTextTokens(strings.TrimSpace(asciiMem)) + estimateTextTokens(asciiPrompt)
	if gotASCII != wantASCII {
		t.Fatalf("ASCII estimateColdResetSeedTokens = %d, want %d", gotASCII, wantASCII)
	}

	// CJK/non-ASCII-heavy prompt must NOT undercount via naive runes/4.
	cjkSeed := strings.Repeat("缓存窗口估算器修复回归测试", 20)
	cjkMem := "用户偏好简洁直接的代码改动与完整验证"
	cjkPrompt := "全部都要修并提交推送到主分支"
	gotCJK := estimateColdResetSeedTokens(cjkSeed, cjkMem, cjkPrompt)
	naiveRuneDiv4 := (utf8.RuneCountInString(cjkSeed) + utf8.RuneCountInString(cjkMem) + utf8.RuneCountInString(cjkPrompt)) / 4
	wantCJK := estimateTextTokens(cjkSeed) + estimateTextTokens(cjkMem) + estimateTextTokens(cjkPrompt)
	if gotCJK != wantCJK {
		t.Fatalf("CJK estimateColdResetSeedTokens = %d, want %d", gotCJK, wantCJK)
	}
	if gotCJK <= naiveRuneDiv4*3 {
		t.Fatalf("CJK estimateColdResetSeedTokens (%d) should be >3x naive runes/4 (%d)", gotCJK, naiveRuneDiv4)
	}
}
