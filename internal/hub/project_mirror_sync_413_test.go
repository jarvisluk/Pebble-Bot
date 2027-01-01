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
	key := "proj-big"
	digestA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	err413 := errors.New("RPC failed; HTTP 413 Request Entity Too Large")

	if h.shouldSuppressPush413(key, digestA, t0) {
		t.Fatal("expected initial push not to be suppressed")
	}

	// Attempt 1 -> 5m backoff.
	h.recordPush413Failure(key, key, digestA, t0, err413)
	if !h.shouldSuppressPush413(key, digestA, t0.Add(4*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 5m backoff after 1st 413")
	}
	if h.shouldSuppressPush413(key, digestA, t0.Add(5*time.Minute)) {
		t.Fatal("expected retry allowed after 5m backoff")
	}

	// Attempt 2 -> 30m backoff.
	t1 := t0.Add(5 * time.Minute)
	h.recordPush413Failure(key, key, digestA, t1, err413)
	if !h.shouldSuppressPush413(key, digestA, t1.Add(29*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 30m backoff after 2nd 413")
	}
	if h.shouldSuppressPush413(key, digestA, t1.Add(30*time.Minute)) {
		t.Fatal("expected retry allowed after 30m backoff")
	}

	// Attempt 3 -> suppressed until digest changes.
	t2 := t1.Add(30 * time.Minute)
	h.recordPush413Failure(key, key, digestA, t2, err413)
	if !h.shouldSuppressPush413(key, digestA, t2.Add(24*time.Hour)) {
		t.Fatal("expected indefinite suppression for same digest after 3rd 413")
	}

	// Digest change -> immediately lifts suppression and clears state.
	if h.shouldSuppressPush413(key, digestB, t2.Add(time.Second)) {
		t.Fatal("expected suppression reset when digest changes")
	}

	// Explicit clear after success.
	h.recordPush413Failure(key, key, digestB, t2.Add(2*time.Second), err413)
	h.clearPush413Backoff(key)
	if h.shouldSuppressPush413(key, digestB, t2.Add(3*time.Second)) {
		t.Fatal("expected clearPush413Backoff to lift suppression")
	}
}
