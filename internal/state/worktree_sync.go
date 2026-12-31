package state

const (
	WorktreeSyncStateSynced         = "synced"
	WorktreeSyncStateOfflineReplica = "offline_replica"
	WorktreeSyncStateTakenOver      = "taken_over"
	WorktreeSyncStateUnavailable    = "unavailable"

	WorktreeSyncSourceLive                 = "live"
	WorktreeSyncSourceSyncedMirror         = "synced_mirror"
	WorktreeSyncSourceSyncedReplica        = "synced_replica"
	WorktreeSyncSourceMaterializedTakeover = "materialized_takeover"

	WorktreeSyncWarningOfflineUnsyncedTail = "worktree_offline_unsynced_tail"
)

// WorktreeSyncStatus reports cross-host worktree replication and offline failover
// metadata so callers and UI views can distinguish live worktrees from synced
// failover replicas and warn about the brief pre-disconnect unsynced window.
type WorktreeSyncStatus struct {
	State               string `json:"state,omitempty"`
	Source              string `json:"source,omitempty"`
	OriginHostID        string `json:"originHostId,omitempty"`
	OriginHostName      string `json:"originHostName,omitempty"`
	OriginOffline       bool   `json:"originOffline,omitempty"`
	SyncedAt            string `json:"syncedAt,omitempty"`
	HeadSHA             string `json:"headSha,omitempty"`
	SnapshotSHA         string `json:"snapshotSha,omitempty"`
	HasUncommittedWIP   bool   `json:"hasUncommittedWip,omitempty"`
	MayHaveUnsyncedTail bool   `json:"mayHaveUnsyncedTail,omitempty"`
	WarningCode         string `json:"warningCode,omitempty"`
	Warning             string `json:"warning,omitempty"`
}

func CloneWorktreeSyncStatus(src *WorktreeSyncStatus) *WorktreeSyncStatus {
	if src == nil {
		return nil
	}
	cp := *src
	return &cp
}
