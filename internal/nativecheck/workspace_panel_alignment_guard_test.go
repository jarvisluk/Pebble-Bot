package nativecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePanelAlignmentGuards(t *testing.T) {
	root := repoRoot(t)

	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}

	// Apple Workspace Panel: all sections share WorkspacePanelMetrics and trailing icon alignment.
	appleDetail := read("apps/apple/Pebble/BotDetailView.swift")
	appleRoutines := read("apps/apple/Pebble/Bots/RoutinesSection.swift")
	appleTasks := read("apps/apple/Pebble/Chat/BotTasksView.swift")
	appleBotInfo := read("apps/apple/Pebble/Bots/BotInfoSheet.swift")

	if !strings.Contains(appleDetail, "enum WorkspacePanelMetrics") {
		t.Errorf("BotDetailView.swift must define WorkspacePanelMetrics single source of truth")
	}
	if strings.Contains(appleDetail, ".padding(.horizontal, 4)") {
		t.Errorf("BotDetailView.swift must not regress to 4pt header/empty padding in pinnedArtifactsSection")
	}
	if !strings.Contains(appleDetail, ".hubTouchTarget(alignment: .trailing)") {
		t.Errorf("BotDetailView.swift unpin button must align trailing glyph via .hubTouchTarget(alignment: .trailing)")
	}
	if !strings.Contains(appleRoutines, ".hubTouchTarget(alignment: .trailing)") {
		t.Errorf("RoutinesSection.swift header add button must align trailing glyph via .hubTouchTarget(alignment: .trailing)")
	}
	if !strings.Contains(appleRoutines, ".padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)") {
		t.Errorf("RoutinesSection.swift must use WorkspacePanelMetrics.cardHorizontalPadding for headers, rows, and dividers")
	}
	if !strings.Contains(appleTasks, ".hubTouchTarget(alignment: .trailing)") {
		t.Errorf("BotTasksView.swift header refresh button must align trailing glyph via .hubTouchTarget(alignment: .trailing)")
	}
	if !strings.Contains(appleTasks, ".padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)") {
		t.Errorf("BotTasksView.swift must use WorkspacePanelMetrics.cardHorizontalPadding for headers, empty states, and dividers")
	}
	if strings.Contains(appleBotInfo, ".listRowBackground(Color.clear)") {
		t.Errorf("BotInfoSheet.swift must use .hubChromelessFormRow() instead of .listRowBackground(Color.clear) to prevent double card padding")
	}

	// Android Workspace Panel: all sections share WorkspacePanelMetrics and avoid double-padded CardDivider.
	androidComponents := read("apps/android/app/src/main/java/ai/pebble/android/ui/theme/Components.kt")
	androidDetail := read("apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotDetailScreen.kt")
	androidArtifacts := read("apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotPinnedArtifactsSection.kt")
	androidRoutines := read("apps/android/app/src/main/java/ai/pebble/android/ui/bots/RoutinesSection.kt")
	androidTasks := read("apps/android/app/src/main/java/ai/pebble/android/ui/chat/TaskStripComponents.kt")

	if !strings.Contains(androidComponents, "object WorkspacePanelMetrics") {
		t.Errorf("Components.kt must define WorkspacePanelMetrics")
	}
	if !strings.Contains(androidDetail, "WorkspacePanelMetrics.cardHorizontalPadding") {
		t.Errorf("BotDetailScreen.kt must use WorkspacePanelMetrics.cardHorizontalPadding across summary and context cards")
	}
	if !strings.Contains(androidArtifacts, "WorkspacePanelMetrics.trailingIconButtonEndPadding(16.dp)") {
		t.Errorf("BotPinnedArtifactsSection.kt pinned artifact row must align trailing Close IconButton via trailingIconButtonEndPadding(16.dp)")
	}
	appleArtifacts := read("apps/apple/Pebble/Bots/BotPinnedArtifactsSection.swift")
	if !strings.Contains(appleArtifacts, ".hubTouchTarget(alignment: .trailing)") {
		t.Errorf("BotPinnedArtifactsSection.swift unpin button must align trailing glyph via .hubTouchTarget(alignment: .trailing)")
	}
	if !strings.Contains(androidRoutines, "endPadding = WorkspacePanelMetrics.trailingIconButtonEndPadding(20.dp)") {
		t.Errorf("RoutinesSection.kt header must align trailing Add IconButton via trailingIconButtonEndPadding(20.dp)")
	}
	if strings.Contains(androidRoutines, "SectionCard {\n        Column(modifier = Modifier.padding(14.dp)") {
		t.Errorf("RoutinesSection.kt must not wrap CardDivider() inside a 14.dp padded Column (causes 30.dp double-indented dividers)")
	}
	if !strings.Contains(androidTasks, "endPadding = WorkspacePanelMetrics.trailingIconButtonEndPadding(18.dp)") {
		t.Errorf("TaskStripComponents.kt BotTasksBlock header must align trailing Refresh IconButton via trailingIconButtonEndPadding(18.dp)")
	}
	if strings.Contains(androidTasks, "SectionCard {\n        Column(modifier = Modifier.padding(14.dp)") {
		t.Errorf("TaskStripComponents.kt BotTasksBlock must not wrap CardDivider() inside a 14.dp padded Column (causes 30.dp double-indented dividers)")
	}
}
