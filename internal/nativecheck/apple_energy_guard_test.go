package nativecheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	reAppleTimelineAnimationPausedFalse = regexp.MustCompile(`TimelineView\s*\(\s*\.animation\s*\([^)]*paused\s*:\s*false\b`)
	reAppleRepeatForever                = regexp.MustCompile(`\.repeatForever\b`)
)

func isAppleAnimationClockWrapperFile(rel string) bool {
	base := filepath.Base(rel)
	return base == "SharedAnimationClock.swift" ||
		base == "PebbleEnergyBudget.swift" ||
		strings.Contains(base, "SharedAnimationClock") ||
		strings.Contains(base, "PebbleEnergyBudget")
}

func checkAppleNoUnwrappedAnimationTimelineView(rel, src string) []string {
	if isAppleAnimationClockWrapperFile(rel) {
		return nil
	}
	if !strings.Contains(src, "TimelineView") || !strings.Contains(src, ".animation") {
		return nil
	}
	rawLines := strings.Split(src, "\n")
	lines := stripCommentsLineByLine(src)
	var out []string
	for idx, line := range lines {
		if idx < len(rawLines) && strings.Contains(rawLines[idx], "nativecheck:allow") {
			continue
		}
		if reAppleTimelineAnimationPausedFalse.MatchString(line) {
			out = append(out, fmt.Sprintf("%s:%d: direct TimelineView(.animation(..., paused: false)) forbidden outside SharedAnimationClock/PebbleEnergyBudget: %s", rel, idx+1, strings.TrimSpace(line)))
		}
	}
	return out
}

func hasEnergyGateInWindow(lines []string, center, radius int) bool {
	start := center - radius
	if start < 0 {
		start = 0
	}
	end := center + radius
	if end >= len(lines) {
		end = len(lines) - 1
	}
	for i := start; i <= end; i++ {
		l := lines[i]
		if strings.Contains(l, "energyBudget") ||
			strings.Contains(l, "reduceMotion") ||
			strings.Contains(l, "PebbleStageActivityPolicy") {
			return true
		}
	}
	return false
}

func checkAppleRepeatForeverEnergyGated(rel, src string) []string {
	if !strings.Contains(src, ".repeatForever") {
		return nil
	}
	rawLines := strings.Split(src, "\n")
	lines := stripCommentsLineByLine(src)
	var out []string
	for idx, line := range lines {
		if idx < len(rawLines) && strings.Contains(rawLines[idx], "nativecheck:allow") {
			continue
		}
		if !reAppleRepeatForever.MatchString(line) {
			continue
		}
		if !hasEnergyGateInWindow(lines, idx, 35) {
			out = append(out, fmt.Sprintf("%s:%d: .repeatForever must be gated by energyBudget, reduceMotion, or PebbleStageActivityPolicy: %s", rel, idx+1, strings.TrimSpace(line)))
		}
	}
	return out
}

// Known pre-migration files on main awaiting merge of feat/energy-apple-ui.
// Remove each entry once apple-energy-ui migrates it to SharedAnimationClock / gated animations.
var appleEnergyPendingMigrationTimelineView = map[string]bool{
	"apps/apple/Pebble/BotAvatar.swift": true,
}

var appleEnergyPendingMigrationRepeatForever = map[string]bool{
	"apps/apple/Pebble/PebblePermissionDragGuidePanel.swift": true,
}

func TestAppleNoUnwrappedAnimationTimelineView(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	var pending []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		slashRel := filepath.ToSlash(rel)
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		hits := checkAppleNoUnwrappedAnimationTimelineView(slashRel, string(raw))
		if len(hits) == 0 {
			continue
		}
		if appleEnergyPendingMigrationTimelineView[slashRel] {
			pending = append(pending, hits...)
			continue
		}
		violations = append(violations, hits...)
	}
	if len(pending) > 0 {
		t.Logf("pending migration from feat/energy-apple-ui (%d):\n%s", len(pending), strings.Join(pending, "\n"))
	}
	if len(violations) > 0 {
		t.Fatalf("found unwrapped TimelineView(.animation(..., paused: false)) in Apple views:\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleRepeatForeverEnergyGated(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	var pending []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		slashRel := filepath.ToSlash(rel)
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		hits := checkAppleRepeatForeverEnergyGated(slashRel, string(raw))
		if len(hits) == 0 {
			continue
		}
		if appleEnergyPendingMigrationRepeatForever[slashRel] {
			pending = append(pending, hits...)
			continue
		}
		violations = append(violations, hits...)
	}
	if len(pending) > 0 {
		t.Logf("pending migration from feat/energy-apple-ui (%d):\n%s", len(pending), strings.Join(pending, "\n"))
	}
	if len(violations) > 0 {
		t.Fatalf("found ungated .repeatForever animation in Apple views:\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleEnergyGuardMatchers(t *testing.T) {
	t.Parallel()

	// TimelineView negative cases (must flag)
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/BotAvatar.swift",
		"TimelineView(.animation(minimumInterval: cadence, paused: false)) { timeline in\n}\n",
	); len(got) != 1 {
		t.Fatalf("expected direct TimelineView(.animation(..., paused: false)) violation, got %v", got)
	}
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/Chat/SomeView.swift",
		"TimelineView(.animation(minimumInterval: 1.0/30.0, paused: false)) { _ in }\n",
	); len(got) != 1 {
		t.Fatalf("expected business view TimelineView violation, got %v", got)
	}

	// TimelineView positive cases (must allow)
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/SharedAnimationClock.swift",
		"TimelineView(.animation(minimumInterval: interval, paused: false)) { _ in }\n",
	); len(got) != 0 {
		t.Fatalf("expected SharedAnimationClock.swift allowlisted, got %v", got)
	}
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/Energy/PebbleEnergyBudget.swift",
		"TimelineView(.animation(minimumInterval: interval, paused: false)) { _ in }\n",
	); len(got) != 0 {
		t.Fatalf("expected PebbleEnergyBudget.swift allowlisted, got %v", got)
	}
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/Stage/PebbleStageChromeLayout.swift",
		"TimelineView(.animation(minimumInterval: 1.0 / 24.0, paused: isAnimationPaused)) { _ in }\n",
	); len(got) != 0 {
		t.Fatalf("expected dynamic paused parameter allowed, got %v", got)
	}
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/Chat/ChatPromptCards.swift",
		"TimelineView(.periodic(from: .now, by: 15)) { _ in }\n",
	); len(got) != 0 {
		t.Fatalf("expected periodic TimelineView allowed, got %v", got)
	}
	if got := checkAppleNoUnwrappedAnimationTimelineView(
		"apps/apple/Pebble/BotAvatar.swift",
		"TimelineView(.animation(minimumInterval: cadence, paused: false)) { _ in } // nativecheck:allow\n",
	); len(got) != 0 {
		t.Fatalf("expected nativecheck:allow opt-in allowed, got %v", got)
	}

	// repeatForever negative case (must flag)
	if got := checkAppleRepeatForeverEnergyGated(
		"apps/apple/Pebble/FooView.swift",
		"Circle()\n  .animation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true), value: pulse)\n",
	); len(got) != 1 {
		t.Fatalf("expected ungated .repeatForever violation, got %v", got)
	}

	// repeatForever positive cases (must allow)
	if got := checkAppleRepeatForeverEnergyGated(
		"apps/apple/Pebble/FooView.swift",
		"if !reduceMotion {\n  Circle().animation(.easeInOut(duration: 1.0).repeatForever(autoreverses: true), value: pulse)\n}\n",
	); len(got) != 0 {
		t.Fatalf("expected reduceMotion-gated .repeatForever allowed, got %v", got)
	}
	if got := checkAppleRepeatForeverEnergyGated(
		"apps/apple/Pebble/FooView.swift",
		"let active = energyBudget.allowsAmbient\nCircle().animation(active ? .linear(duration: 1).repeatForever() : nil, value: active)\n",
	); len(got) != 0 {
		t.Fatalf("expected energyBudget-gated .repeatForever allowed, got %v", got)
	}
	if got := checkAppleRepeatForeverEnergyGated(
		"apps/apple/Pebble/FooView.swift",
		"let active = PebbleStageActivityPolicy.shouldAnimate(visible: true)\nCircle().animation(active ? .linear(duration: 1).repeatForever() : nil, value: active)\n",
	); len(got) != 0 {
		t.Fatalf("expected PebbleStageActivityPolicy-gated .repeatForever allowed, got %v", got)
	}
	if got := checkAppleRepeatForeverEnergyGated(
		"apps/apple/Pebble/FooView.swift",
		"Circle().animation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true), value: pulse) // nativecheck:allow\n",
	); len(got) != 0 {
		t.Fatalf("expected nativecheck:allow opt-in allowed, got %v", got)
	}
}
