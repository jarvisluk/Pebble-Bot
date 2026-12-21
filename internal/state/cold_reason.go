package state

import "strings"

// ColdReason classifies why a turn started cold instead of resuming a warm
// provider/harness session.
type ColdReason string

const (
	ColdReasonNone                  ColdReason = ""
	ColdReasonNewSession            ColdReason = "new_session"
	ColdReasonPoolEnvDigestChanged  ColdReason = "pool_env_digest_changed"
	ColdReasonProcIdleReaped        ColdReason = "proc_idle_reaped"
	ColdReasonResumeFailedFallback  ColdReason = "resume_failed_fallback"
	ColdReasonMissingRuntimeSession ColdReason = "missing_runtime_session"
	ColdReasonAutoRotated           ColdReason = "auto_rotated"
	ColdReasonAutoCompacted         ColdReason = "auto_compacted"
	ColdReasonCrossHostSuperseded   ColdReason = "cross_host_superseded"
	ColdReasonInstructionsUpdated   ColdReason = "instructions_updated"
	ColdReasonModelSwitched         ColdReason = "model_switched"
	ColdReasonHarnessSwitched       ColdReason = "harness_switched"
	ColdReasonContextOverflowReset  ColdReason = "context_overflow_reset"
	ColdReasonProviderTTLExpired    ColdReason = "provider_ttl_expired"
	ColdReasonImplicitCacheMiss     ColdReason = "implicit_cache_miss"
)

func (r ColdReason) String() string {
	return string(r)
}

func NormalizeColdReason(raw string) ColdReason {
	return ColdReason(strings.TrimSpace(raw))
}

// IsExpectedFreshColdStart reports whether a cold reason represents an expected
// fresh runtime start (handoff, switch, rotation, or compaction/overflow reset)
// whose 0% first-step hit rate should still be shown on the message footer while
// being excluded from warm-session cache hit rate evaluation.
// Real resume failures (missing_runtime_session, resume_failed_fallback) are
// intentionally excluded so broken resumes count as 0% hits.
func (r ColdReason) IsExpectedFreshColdStart() bool {
	switch NormalizeColdReason(string(r)) {
	case ColdReasonNewSession,
		ColdReasonAutoRotated,
		ColdReasonAutoCompacted,
		ColdReasonCrossHostSuperseded,
		ColdReasonInstructionsUpdated,
		ColdReasonModelSwitched,
		ColdReasonHarnessSwitched,
		ColdReasonContextOverflowReset:
		return true
	default:
		return false
	}
}
