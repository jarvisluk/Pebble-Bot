package push

// PushLoc carries structured, client-localizable alert keys and positional
// arguments alongside the English fallback text in APSAlert. Older clients
// ignore this field and render APSAlert directly; updated clients resolve the
// keys in the user's active locale across all supported languages.
type PushLoc struct {
	TitleKey     string   `json:"titleKey,omitempty"`
	TitleArgs    []string `json:"titleArgs,omitempty"`
	SubtitleKey  string   `json:"subtitleKey,omitempty"`
	SubtitleArgs []string `json:"subtitleArgs,omitempty"`
	BodyKey      string   `json:"bodyKey,omitempty"`
	BodyArgs     []string `json:"bodyArgs,omitempty"`
}

// IsEmpty reports whether PushLoc has no localization keys configured.
func (l *PushLoc) IsEmpty() bool {
	if l == nil {
		return true
	}
	return l.TitleKey == "" && l.SubtitleKey == "" && l.BodyKey == ""
}

// Clone returns a deep copy of PushLoc, or nil when empty.
func (l *PushLoc) Clone() *PushLoc {
	if l.IsEmpty() {
		return nil
	}
	return &PushLoc{
		TitleKey:     l.TitleKey,
		TitleArgs:    cloneStrings(l.TitleArgs),
		SubtitleKey:  l.SubtitleKey,
		SubtitleArgs: cloneStrings(l.SubtitleArgs),
		BodyKey:      l.BodyKey,
		BodyArgs:     cloneStrings(l.BodyArgs),
	}
}

// LocKeySpec documents a push localization key and its required argument count.
// Used by internal/i18ncheck to enforce parity across Go, Apple, Android, and Web.
type LocKeySpec struct {
	Key  string
	Args int
}

const (
	// Project sync diverged
	LocKeyProjectDivergedTitle             = "push_project_diverged_title"
	LocKeyProjectDivergedBodyBranch        = "push_project_diverged_body_branch"
	LocKeyProjectDivergedBodyBranchPeers   = "push_project_diverged_body_branch_peers"
	LocKeyProjectDivergedBodyBranches      = "push_project_diverged_body_branches"
	LocKeyProjectDivergedBodyBranchesPeers = "push_project_diverged_body_branches_peers"

	// Project sync failed
	LocKeyProjectSyncFailedTitle       = "push_project_sync_failed_title"
	LocKeyProjectSyncFailedBodyDefault = "push_project_sync_failed_body_default"

	// Remote desktop takeover
	LocKeyTakeoverTitle              = "push_takeover_title"
	LocKeyTakeoverSubtitle           = "push_takeover_subtitle"
	LocKeyTakeoverSubtitleTarget     = "push_takeover_subtitle_target"
	LocKeyTakeoverSubtitleTask       = "push_takeover_subtitle_task"
	LocKeyTakeoverSubtitleTaskTarget = "push_takeover_subtitle_task_target"
	LocKeyTakeoverBodyDefault        = "push_takeover_body_default"

	// Question / secret / approval
	LocKeyQuestionTitle       = "push_question_title"
	LocKeyQuestionBodyDefault = "push_question_body_default"
	LocKeySecretTitle         = "push_secret_title"
	LocKeySecretBodyDefault   = "push_secret_body_default"
	LocKeyApprovalTitle       = "push_approval_title"
	LocKeyApprovalBodyDefault = "push_approval_body_default"

	// Task paused due to quota
	LocKeyTaskPausedQuotaTitle           = "push_task_paused_quota_title"
	LocKeyTaskPausedQuotaBodyLimit       = "push_task_paused_quota_body_limit"
	LocKeyTaskPausedQuotaBodyDetailLimit = "push_task_paused_quota_body_detail_limit"

	// Mesh join request
	LocKeyMeshJoinRequestTitle        = "push_mesh_join_request_title"
	LocKeyMeshJoinRequestBody         = "push_mesh_join_request_body"
	LocKeyMeshJoinRequestBodyCode     = "push_mesh_join_request_body_code"
	LocKeyMeshJoinRequestBodyAnon     = "push_mesh_join_request_body_anon"
	LocKeyMeshJoinRequestBodyAnonCode = "push_mesh_join_request_body_anon_code"

	// System alerts
	LocKeySystemFileConflictTitleOne    = "push_system_file_conflict_title_one"
	LocKeySystemFileConflictTitle       = "push_system_file_conflict_title"
	LocKeySystemFileConflictBodyDefault = "push_system_file_conflict_body_default"
	LocKeySystemVaultConflictTitleOne   = "push_system_vault_conflict_title_one"
	LocKeySystemVaultConflictTitle      = "push_system_vault_conflict_title"
	LocKeySystemVaultConflictBodyDefault = "push_system_vault_conflict_body_default"
	LocKeySystemUpdateRollbackTitle     = "push_system_update_rollback_title"
	LocKeySystemUpdateRollbackBody      = "push_system_update_rollback_body"
	LocKeySystemUpdateRollbackBodyPrev  = "push_system_update_rollback_body_prev"
	LocKeyPrimaryHostOfflineTitle       = "push_primary_host_offline_title"
	LocKeyPrimaryHostOfflineBody        = "push_primary_host_offline_body"

	// Quota alerts
	LocKeyQuotaWarnTitle      = "push_quota_warn_title"
	LocKeyQuotaWarnBody       = "push_quota_warn_body"
	LocKeyQuotaCriticalTitle  = "push_quota_critical_title"
	LocKeyQuotaCriticalBody   = "push_quota_critical_body"
	LocKeyQuotaResetTitle     = "push_quota_reset_title"
	LocKeyQuotaResetBody      = "push_quota_reset_body"
	LocKeyQuotaResetSoonTitle = "push_quota_reset_soon_title"
	LocKeyQuotaResetSoonBody  = "push_quota_reset_soon_body"
	LocKeyQuotaBurnFastTitle  = "push_quota_burn_fast_title"
	LocKeyQuotaBurnFastBody   = "push_quota_burn_fast_body"
	LocKeyQuotaTestTitle      = "push_quota_test_title"
	LocKeyQuotaTestBody       = "push_quota_test_body"

	// Auth expired (folded)
	LocKeyAuthExpiredTitleBot   = "push_auth_expired_title_bot"
	LocKeyAuthExpiredTitleHost  = "push_auth_expired_title_host"
	LocKeyAuthExpiredBodyLocal  = "push_auth_expired_body_local"
	LocKeyAuthExpiredBodyHost   = "push_auth_expired_body_host"

	// Bot message / card / task / routine fallbacks and sanitized error categories
	LocKeyBotMessageBodyDefault    = "push_bot_message_body_default"
	LocKeyCardBodyDefault          = "push_card_body_default"
	LocKeyTaskCompletedBodyDefault = "push_task_completed_body_default"
	LocKeyTaskFailedBodyDefault    = "push_task_failed_body_default"
	LocKeyRoutineErrorBodyDefault  = "push_routine_error_body_default"
	LocKeyErrorAuthRequired        = "push_error_auth_required"
	LocKeyErrorUsageLimit          = "push_error_usage_limit"
	LocKeyErrorTimeout             = "push_error_timeout"
	LocKeyErrorHostOffline         = "push_error_host_offline"
	LocKeyErrorUpstreamTask        = "push_error_upstream_task"
)

// AllLocKeySpecs returns every push localization key and its expected argument count.
func AllLocKeySpecs() []LocKeySpec {
	return []LocKeySpec{
		{Key: LocKeyProjectDivergedTitle, Args: 1},
		{Key: LocKeyProjectDivergedBodyBranch, Args: 1},
		{Key: LocKeyProjectDivergedBodyBranchPeers, Args: 2},
		{Key: LocKeyProjectDivergedBodyBranches, Args: 1},
		{Key: LocKeyProjectDivergedBodyBranchesPeers, Args: 2},

		{Key: LocKeyProjectSyncFailedTitle, Args: 1},
		{Key: LocKeyProjectSyncFailedBodyDefault, Args: 0},

		{Key: LocKeyTakeoverTitle, Args: 0},
		{Key: LocKeyTakeoverSubtitle, Args: 0},
		{Key: LocKeyTakeoverSubtitleTarget, Args: 1},
		{Key: LocKeyTakeoverSubtitleTask, Args: 1},
		{Key: LocKeyTakeoverSubtitleTaskTarget, Args: 2},
		{Key: LocKeyTakeoverBodyDefault, Args: 0},

		{Key: LocKeyQuestionTitle, Args: 1},
		{Key: LocKeyQuestionBodyDefault, Args: 0},
		{Key: LocKeySecretTitle, Args: 1},
		{Key: LocKeySecretBodyDefault, Args: 0},
		{Key: LocKeyApprovalTitle, Args: 1},
		{Key: LocKeyApprovalBodyDefault, Args: 0},

		{Key: LocKeyTaskPausedQuotaTitle, Args: 1},
		{Key: LocKeyTaskPausedQuotaBodyLimit, Args: 0},
		{Key: LocKeyTaskPausedQuotaBodyDetailLimit, Args: 1},

		{Key: LocKeyMeshJoinRequestTitle, Args: 0},
		{Key: LocKeyMeshJoinRequestBody, Args: 1},
		{Key: LocKeyMeshJoinRequestBodyCode, Args: 2},
		{Key: LocKeyMeshJoinRequestBodyAnon, Args: 0},
		{Key: LocKeyMeshJoinRequestBodyAnonCode, Args: 1},

		{Key: LocKeySystemFileConflictTitleOne, Args: 0},
		{Key: LocKeySystemFileConflictTitle, Args: 1},
		{Key: LocKeySystemFileConflictBodyDefault, Args: 0},
		{Key: LocKeySystemVaultConflictTitleOne, Args: 0},
		{Key: LocKeySystemVaultConflictTitle, Args: 1},
		{Key: LocKeySystemVaultConflictBodyDefault, Args: 0},
		{Key: LocKeySystemUpdateRollbackTitle, Args: 0},
		{Key: LocKeySystemUpdateRollbackBody, Args: 2},
		{Key: LocKeySystemUpdateRollbackBodyPrev, Args: 1},
		{Key: LocKeyPrimaryHostOfflineTitle, Args: 1},
		{Key: LocKeyPrimaryHostOfflineBody, Args: 1},

		{Key: LocKeyQuotaWarnTitle, Args: 1},
		{Key: LocKeyQuotaWarnBody, Args: 2},
		{Key: LocKeyQuotaCriticalTitle, Args: 1},
		{Key: LocKeyQuotaCriticalBody, Args: 2},
		{Key: LocKeyQuotaResetTitle, Args: 1},
		{Key: LocKeyQuotaResetBody, Args: 2},
		{Key: LocKeyQuotaResetSoonTitle, Args: 1},
		{Key: LocKeyQuotaResetSoonBody, Args: 3},
		{Key: LocKeyQuotaBurnFastTitle, Args: 1},
		{Key: LocKeyQuotaBurnFastBody, Args: 4},
		{Key: LocKeyQuotaTestTitle, Args: 0},
		{Key: LocKeyQuotaTestBody, Args: 0},

		{Key: LocKeyAuthExpiredTitleBot, Args: 1},
		{Key: LocKeyAuthExpiredTitleHost, Args: 1},
		{Key: LocKeyAuthExpiredBodyLocal, Args: 2},
		{Key: LocKeyAuthExpiredBodyHost, Args: 3},

		{Key: LocKeyBotMessageBodyDefault, Args: 0},
		{Key: LocKeyCardBodyDefault, Args: 0},
		{Key: LocKeyTaskCompletedBodyDefault, Args: 0},
		{Key: LocKeyTaskFailedBodyDefault, Args: 0},
		{Key: LocKeyRoutineErrorBodyDefault, Args: 0},
		{Key: LocKeyErrorAuthRequired, Args: 0},
		{Key: LocKeyErrorUsageLimit, Args: 0},
		{Key: LocKeyErrorTimeout, Args: 0},
		{Key: LocKeyErrorHostOffline, Args: 0},
		{Key: LocKeyErrorUpstreamTask, Args: 0},
	}
}
