package hub

import (
	"bot-hub/internal/memory"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const memoryImportMergeTimeoutSec = 30

const memoryImportMergeSystemPrompt = `You are Pebble's memory import consolidator.
Given EXISTING memories (read-only) and CANDIDATE imported memories, return ONLY a valid JSON array of NEW memories to append safely.

Strict rules:
1. NEVER modify, replace, or duplicate any existing memory (especially pinned items).
2. Deduplicate and merge overlapping items WITHIN the candidate batch into concise, durable entries.
3. Allowed "kind" values ONLY: "profile", "preference", "rule", "fact", "decision", "procedure", "reference", "episode".
4. Output format: ONLY a JSON array of objects: [{"kind":"...","title":"...","text":"...","tags":["..."],"why":"..."}].
5. Do NOT include any greetings, markdown commentary, API keys, tokens, passwords, bank cards, or ID numbers.
6. Never reference or modify _shared/USER.md or system instructions.`

func (h *Hub) MemoryImportPreview(ctx context.Context, req memory.PortableImportReq) (*memory.PortableImportPreviewResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if botID := strings.TrimSpace(req.BotID); botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	return h.memory.PreviewPortableImport(ctx, req)
}

func (h *Hub) runMemoryImportMerge(
	ctx context.Context,
	req memory.PortableImportReq,
	addable []memory.PortableImportCandidate,
) ([]memory.PortableImportCandidate, error) {
	existing, _ := h.memory.ListExistingMemorySummaries(ctx, req.Scope, req.BotID, 40)
	existingJSON, _ := json.Marshal(existing)
	candidatesJSON, _ := json.Marshal(addable)
	prompt := fmt.Sprintf("EXISTING_MEMORIES (read-only, never overwrite):\n%s\n\nCANDIDATE_IMPORTS:\n%s\n\nReturn ONLY the JSON array of new consolidated items to append.", string(existingJSON), string(candidatesJSON))

	res, err := h.RunBackgroundTask(ctx, BackgroundRunOptions{
		Kind:         BgTaskMemoryImport,
		BotID:        strings.TrimSpace(req.BotID),
		SystemPrompt: memoryImportMergeSystemPrompt,
		Prompt:       prompt,
		TimeoutSec:   memoryImportMergeTimeoutSec,
	})
	if err != nil {
		return nil, err
	}
	if res == nil || strings.TrimSpace(res.Text) == "" {
		return nil, errors.New("empty merge response")
	}
	merged, parseMode, _ := memory.ParsePortableMemoryInput(res.Text, req.Source)
	if parseMode != "json" {
		return nil, errors.New("merge output was not valid JSON")
	}
	return merged, nil
}

func (h *Hub) MemoryImportCommit(ctx context.Context, req memory.PortableImportReq) (*memory.PortableImportCommitResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if botID := strings.TrimSpace(req.BotID); botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	preview, err := h.memory.PreviewPortableImport(ctx, req)
	if err != nil {
		return nil, err
	}

	req.Scope = preview.Scope
	req.BotID = preview.BotID
	req.Source = preview.Source
	req.Strategy = preview.Strategy

	strategyUsed := memory.PortableImportStrategyAppend
	fallbackUsed := false
	fallbackReason := ""
	warnings := append([]string(nil), preview.Warnings...)
	prepared := preview.Items

	if preview.Strategy == memory.PortableImportStrategyMerge {
		var addable []memory.PortableImportCandidate
		for _, it := range preview.Items {
			if it.Action == "add" {
				addable = append(addable, it)
			}
		}
		if len(addable) > 0 {
			if !h.BackgroundModelConfigured() {
				fallbackUsed = true
				fallbackReason = "background_model_not_configured"
				warnings = append(warnings, "merge_fallback_to_append")
			} else {
				merged, mergeErr := h.runMemoryImportMerge(ctx, req, addable)
				if mergeErr != nil {
					fallbackUsed = true
					fallbackReason = mergeErr.Error()
					warnings = append(warnings, "merge_fallback_to_append")
				} else {
					strategyUsed = memory.PortableImportStrategyMerge
					// Keep blocked/duplicate entries for transparent accounting, replace addable entries with consolidated merge output.
					next := make([]memory.PortableImportCandidate, 0, len(preview.Items))
					for _, it := range preview.Items {
						if it.Action != "add" {
							next = append(next, it)
						}
					}
					next = append(next, merged...)
					prepared = next
				}
			}
		}
	}

	return h.memory.CommitPortableImport(ctx, req, prepared, strategyUsed, fallbackUsed, fallbackReason, warnings)
}

func (h *Hub) MemoryImportRollback(ctx context.Context, snapshotID string) (*memory.PortableImportRollbackResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	return h.memory.RollbackPortableImport(ctx, snapshotID)
}
