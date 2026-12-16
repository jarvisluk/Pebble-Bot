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
	ColdReasonModelSwitched         ColdReason = "model_switched"
	ColdReasonHarnessSwitched       ColdReason = "harness_switched"
	ColdReasonContextOverflowReset  ColdReason = "context_overflow_reset"
	ColdReasonProviderTTLExpired    ColdReason = "provider_ttl_expired"
)

func (r ColdReason) String() string {
	return string(r)
}

func NormalizeColdReason(raw string) ColdReason {
	return ColdReason(strings.TrimSpace(raw))
}
