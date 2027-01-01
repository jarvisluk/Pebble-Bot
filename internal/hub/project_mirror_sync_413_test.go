package hub

import (
	"bot-hub/internal/project"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestIsPayloadTooLargeError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"sentinel", project.ErrPayloadTooLarge, true},
		{"wrapped sentinel", fmt.Errorf("push failed: %w", project.ErrPayloadTooLarge), true},
		{"error code", &project.Error{Code: project.ErrCodePayloadTooLarge, Message: "too big"}, true},
		{"git returned 413", errors.New("error: RPC failed; HTTP 413 curl 22 The requested URL returned error: 413"), true},
		{"request entity too large", errors.New("413 Request Entity Too Large"), true},
		{"payload too large text", errors.New("payload too large"), true},
		{"exceeds max size", errors.New("request body exceeds maximum allowed size"), true},
		{"standalone 413", errors.New("server replied with status: 413"), true},
		{"sha containing 413", errors.New("commit deadbeef413cafe1234 rejected"), false},
		{"not found 404", errors.New("HTTP 404 not found"), false},
		{"internal 500", errors.New("HTTP 500 internal server error"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPayloadTooLargeError(tc.err); got != tc.want {
				t.Fatalf("isPayloadTooLargeError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestPush413BackoffAndDigestReset(t *testing.T) {
	h := &Hub{}
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	key := push413PeerKey("https://peer-a.example.com", "proj-big")
	otherPeerKey := push413PeerKey("https://peer-b.example.com", "proj-big")
	digestA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	digestC := "cccccccccccccccccccccccccccccccccccccccc"
	err413 := errors.New("RPC failed; HTTP 413 Request Entity Too Large")

	if h.shouldSuppressPush413(key, digestA, t0) {
		t.Fatal("expected initial push not to be suppressed")
	}

	// Attempt 1 -> 5m backoff. Unrelated digest changes must NOT reset backoff.
	h.recordPush413Failure(key, "proj-big", digestA, t0, err413)
	if !h.shouldSuppressPush413(key, digestA, t0.Add(4*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 5m backoff after 1st 413")
	}
	if !h.shouldSuppressPush413(key, digestB, t0.Add(2*time.Minute)) {
		t.Fatal("expected unrelated digest change NOT to reset 5m backoff")
	}
	// Separate peer for the same project must NOT be affected.
	if h.shouldSuppressPush413(otherPeerKey, digestA, t0.Add(2*time.Minute)) {
		t.Fatal("expected backoff to be scoped per (peer, projectID)")
	}
	if h.shouldSuppressPush413(key, digestB, t0.Add(5*time.Minute)) {
		t.Fatal("expected retry allowed after 5m backoff")
	}

	// Attempt 2 with a different digest -> MUST escalate to 30m (not reset to 1/5m).
	t1 := t0.Add(5 * time.Minute)
	h.recordPush413Failure(key, "proj-big", digestB, t1, err413)
	if !h.shouldSuppressPush413(key, digestC, t1.Add(29*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 30m backoff even when digest changes")
	}
	if h.shouldSuppressPush413(key, digestC, t1.Add(30*time.Minute)) {
		t.Fatal("expected retry allowed after 30m backoff")
	}

	// Attempt 3 -> suppressed.
	t2 := t1.Add(30 * time.Minute)
	h.recordPush413Failure(key, "proj-big", digestC, t2, err413)
	if !h.shouldSuppressPush413(key, digestC, t2.Add(24*time.Hour)) {
		t.Fatal("expected indefinite suppression for same digest after 3rd 413")
	}
	// Unrelated digest change inside reset window must stay suppressed.
	if !h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter-time.Second)) {
		t.Fatal("expected unrelated digest change within reset window to stay suppressed")
	}
	// After reset window elapses with a changed digest, allow a probe retry.
	if h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter)) {
		t.Fatal("expected probe retry allowed after reset window when digest changed")
	}

	// Explicit clear after success lifts suppression and resets attempt counter.
	h.recordPush413Failure(key, "proj-big", digestA, t2.Add(push413ResetAfter+time.Second), err413)
	h.clearPush413Backoff(key)
	if h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter+2*time.Second)) {
		t.Fatal("expected clearPush413Backoff to lift suppression")
	}
}
