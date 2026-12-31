package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSyncedRoutineScriptsPreserveExecutableAndConvergeHeterogeneous(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable bit checks require Unix")
	}

	// Node A (new): has per-bot script, shared script, and a media file.
	dirA := t.TempDir()
	dirB := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(dirA, "state", "sessions.json"))
	tbMust(t, err)
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(dirB, "state", "sessions.json"))
	tbMust(t, err)
	defer storeB.Close()

	cfgA := &config.HubConfig{
		ProjectRoot: dirA,
		SharedDir:   filepath.Join(dirA, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "flint", Name: "Flint", Workspace: filepath.Join(dirA, "workspaces", "flint")}},
	}
	cfgB := &config.HubConfig{
		ProjectRoot: dirB,
		SharedDir:   filepath.Join(dirB, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "flint", Name: "Flint", Workspace: filepath.Join(dirB, "workspaces", "flint")}},
	}
	tbMust(t, RebuildWorkspaceGlue(cfgA))
	tbMust(t, RebuildWorkspaceGlue(cfgB))

	botScriptRel := "workspaces/flint/scripts/ci_watch.sh"
	sharedScriptRel := "workspaces/_shared/scripts/shared_ci.py"
	mediaRel := config.DefaultMediaRelDir + "/img_test.png"

	tbMust(t, os.MkdirAll(filepath.Join(dirA, config.DefaultMediaRelDir), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dirA, botScriptRel), []byte("#!/bin/sh\necho bot-ok\n"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dirA, sharedScriptRel), []byte("#!/usr/bin/env python3\nprint('shared-ok')\n"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dirA, mediaRel), []byte("#!/bin/sh\nfake-media-payload\n"), 0o755))

	// Build manifest on Node A and check MarshalManifestJSON parity with encoding/json.
	mA, err := BuildManifestWithStore(dirA, "host-a", storeA, true)
	tbMust(t, err)
	gotFastJSON, err := MarshalManifestJSON(mA)
	tbMust(t, err)
	wantStdJSON, err := json.Marshal(mA)
	tbMust(t, err)
	tbFailIf(t, string(gotFastJSON) != string(wantStdJSON), "MarshalManifestJSON diverged from encoding/json:\ngot:  %s\nwant: %s", gotFastJSON, wantStdJSON)

	// Verify Executable flag is set on workspace scripts and NEVER on media files.
	byPath := make(map[string]FileEntry, len(mA.Files))
	for _, f := range mA.Files {
		byPath[f.Path] = f
	}
	tbFailIf(t, !byPath[botScriptRel].Executable, "expected %s Executable=true", botScriptRel)
	tbFailIf(t, !byPath[sharedScriptRel].Executable, "expected %s Executable=true", sharedScriptRel)
	tbFailIf(t, byPath[mediaRel].Executable, "expected media file %s Executable=false", mediaRel)

	// Simulate heterogeneous old-node -> new-node sync: strip Executable field from manifest entries
	// (matching a pre-upgrade peer) and run 4 consecutive reconciliation rounds.
	var oldPeerManifest Manifest
	tbMust(t, json.Unmarshal(gotFastJSON, &oldPeerManifest))
	for i := range oldPeerManifest.Files {
		oldPeerManifest.Files[i].Executable = false
	}

	syncRound := func(round int) (synced int, fetched int) {
		var items []RemoteFileApplyItem
		mB, bErr := BuildManifestWithStore(dirB, "host-b", storeB, true)
		tbMust(t, bErr)
		bMap := make(map[string]FileEntry, len(mB.Files))
		for _, f := range mB.Files {
			bMap[f.Path] = f
		}
		for _, rf := range oldPeerManifest.Files {
			if lf, ok := bMap[rf.Path]; ok && lf.SHA256 == rf.SHA256 {
				if ord := lf.VC.Compare(rf.VC); ord == VCEqual || ord == VCAfter {
					continue
				}
			}
			data, _, rErr := ReadSyncedFile(dirA, rf.Path)
			tbMust(t, rErr)
			fetched++
			items = append(items, RemoteFileApplyItem{Entry: rf, Data: data, VerifiedSHA256: rf.SHA256})
		}
		sCount, conflicts, aErr := ApplyRemoteFileEntriesBatch(dirB, "host-b", storeB, items)
		tbMust(t, aErr)
		tbFailIf(t, len(conflicts) != 0, "round %d unexpected conflicts: %v", round, conflicts)
		return sCount, fetched
	}

	// Round 1 pulls the 3 newly authored files (plus any initial VC merge for mirrored workspace glue).
	s1, f1 := syncRound(1)
	tbFailIf(t, s1 != 3 || f1 < 3, "round 1 expected synced=3 fetched>=3, got synced=%d fetched=%d", s1, f1)

	// Verify executable permissions restored on Node B for synced scripts (even from old peer!)
	// and media file stayed non-executable (0o644).
	for _, rel := range []string{botScriptRel, sharedScriptRel} {
		fi, statErr := os.Stat(filepath.Join(dirB, rel))
		tbMust(t, statErr)
		tbFailIf(t, fi.Mode()&0o111 == 0, "expected %s on Node B to be executable, mode=%o", rel, fi.Mode().Perm())
	}
	// Verify _shared symlink makes _shared/scripts/shared_ci.py reachable from flint workspace.
	viaShared := filepath.Join(dirB, "workspaces", "flint", "_shared", "scripts", "shared_ci.py")
	fiShared, err := os.Stat(viaShared)
	tbMust(t, err)
	tbFailIf(t, fiShared.Mode()&0o111 == 0, "expected %s via _shared symlink to be executable", viaShared)

	fiMedia, err := os.Stat(filepath.Join(dirB, mediaRel))
	tbMust(t, err)
	tbFailIf(t, fiMedia.Mode()&0o111 != 0, "expected media file on Node B to stay non-executable, mode=%o", fiMedia.Mode().Perm())

	// Rounds 2, 3, 4: strict zero-pull, zero-write convergence between old & new nodes.
	for round := 2; round <= 4; round++ {
		sn, fn := syncRound(round)
		tbFailIf(t, sn != 0 || fn != 0, "round %d failed heterogeneous convergence: synced=%d fetched=%d (want 0, 0)", round, sn, fn)
	}
}
