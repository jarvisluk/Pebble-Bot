package hub

import (
	"bot-hub/internal/harness"
	"context"
	"strings"
)

// HarnessQuotas returns quota snapshots for all registered harnesses (or a single harness when kind is non-empty).
func (h *Hub) HarnessQuotas(ctx context.Context, kind string, forceRefresh bool) []harness.HarnessQuota {
	kind = strings.TrimSpace(kind)
	if kind != "" {
		item, err := h.registry.Get(kind)
		if err != nil {
			return []harness.HarnessQuota{{
				HarnessID: kind,
				Label:     kind,
				Installed: false,
				Status:    "not_installed",
				ErrorCode: "not_installed",
			}}
		}
		return []harness.HarnessQuota{harness.QueryHarnessQuota(ctx, item.Kind(), item.Label(), forceRefresh)}
	}
	return harness.QueryAllHarnessQuotas(ctx, h.registry, forceRefresh)
}
