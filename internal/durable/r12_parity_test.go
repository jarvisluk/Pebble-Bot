package durable

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestR12_FastJSONParity(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 34, 56, 789000000, time.UTC)
	env := leaseEnvelope{
		Lease: Lease{
			TaskID:     "task-1",
			OwnerPeer:  "peer-<1>&\"a\"",
			Epoch:      7,
			AcquiredAt: now,
			ExpiresAt:  now.Add(30 * time.Second),
			Active:     true,
		},
		UpdatedAt: now.Add(5 * time.Second),
	}
	gotLease, err := marshalLeaseEnvelopeFast(env)
	if err != nil {
		t.Fatalf("marshalLeaseEnvelopeFast: %v", err)
	}
	refLease, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("json.Marshal lease: %v", err)
	}
	if !bytes.Equal(gotLease, refLease) {
		t.Fatalf("lease mismatch:\ngot: %s\nref: %s", string(gotLease), string(refLease))
	}
	var decLease leaseEnvelope
	if err := unmarshalLeaseEnvelopeFast(gotLease, &decLease); err != nil {
		t.Fatalf("unmarshalLeaseEnvelopeFast: %v", err)
	}
	if decLease.Lease.TaskID != env.Lease.TaskID ||
		decLease.Lease.OwnerPeer != env.Lease.OwnerPeer ||
		decLease.Lease.Epoch != env.Lease.Epoch ||
		!decLease.Lease.AcquiredAt.Equal(env.Lease.AcquiredAt) ||
		!decLease.Lease.ExpiresAt.Equal(env.Lease.ExpiresAt) ||
		decLease.Lease.Active != env.Lease.Active ||
		!decLease.UpdatedAt.Equal(env.UpdatedAt) {
		t.Fatalf("decoded lease mismatch: got %+v want %+v", decLease, env)
	}

	stepCases := []StepRecord{
		{
			LogSeq:         12,
			TaskID:         "task-1",
			StepSeq:        3,
			EventKind:      EventStepCompleted,
			StepKind:       "tool_call",
			State:          StateRunning,
			Status:         StepStatusDone,
			LeaseEpoch:     2,
			OwnerPeer:      "peer-a",
			IdempotencyKey: "idem-1",
			Payload:        json.RawMessage(`{"ok":true,"n":42}`),
			CreatedAt:      now,
		},
		{
			TaskID:     "task-2",
			EventKind:  EventStepCompleted,
			Status:     StepStatusFailed,
			LeaseEpoch: 1,
			Payload:    json.RawMessage(`{"html":"<a>&b</a>"}`),
			Error:      "boom\n<err>",
			CreatedAt:  now,
		},
	}
	for i, sr := range stepCases {
		got, err := marshalStepRecordFast(sr)
		if err != nil {
			t.Fatalf("case %d marshalStepRecordFast: %v", i, err)
		}
		ref, err := json.Marshal(sr)
		if err != nil {
			t.Fatalf("case %d json.Marshal: %v", i, err)
		}
		if !bytes.Equal(got, ref) {
			t.Fatalf("case %d step mismatch:\ngot: %s\nref: %s", i, string(got), string(ref))
		}
		var dec StepRecord
		if err := unmarshalStepRecordFast(got, &dec); err != nil {
			t.Fatalf("case %d unmarshalStepRecordFast: %v", i, err)
		}
		if dec.TaskID != sr.TaskID || dec.StepSeq != sr.StepSeq || dec.EventKind != sr.EventKind ||
			dec.Status != sr.Status || dec.LeaseEpoch != sr.LeaseEpoch || dec.Error != sr.Error ||
			!dec.CreatedAt.Equal(sr.CreatedAt) {
			t.Fatalf("case %d decoded step mismatch: got %+v want %+v", i, dec, sr)
		}
	}
}
