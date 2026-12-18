package eventlog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func r16BaselineDecodeEntityPayloadJSON(raw []byte) (EntityPayload, error) {
	trimmed := bytes.TrimSpace(raw)
	var j struct {
		EntityID   string          `json:"entityId"`
		ID         string          `json:"id"`
		MsgUID     string          `json:"msgUid"`
		ProjectID  string          `json:"projectId"`
		TaskID     string          `json:"taskId"`
		BotID      string          `json:"botId"`
		OriginHost string          `json:"originHost"`
		RootCommit string          `json:"rootCommit"`
		Deleted    bool            `json:"deleted"`
		Data       json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &j); err != nil {
		return EntityPayload{}, err
	}
	entityID, data := firstNonEmpty(j.EntityID, j.ID, j.MsgUID, j.ProjectID, j.TaskID, j.BotID), raw
	if len(j.Data) > 0 && string(j.Data) != "null" {
		var decoded []byte
		if json.Unmarshal(j.Data, &decoded) == nil {
			data = decoded
		} else {
			data = append([]byte(nil), j.Data...)
		}
	}
	return EntityPayload{
		EntityID:   strings.TrimSpace(entityID),
		OriginHost: strings.TrimSpace(j.OriginHost),
		RootCommit: toLowerTrimmedFast(j.RootCommit),
		Deleted:    j.Deleted,
		Data:       data,
	}, nil
}

func TestR16DecodeEntityPayloadJSONParity(t *testing.T) {
	cases := []string{
		`{"entityId":"bot-1","originHost":"mac-mini","rootCommit":"ABCDEF123456","deleted":false,"data":"aGVsbG8gd29ybGQ="}`,
		`{"msgUid":"msg_123","originHost":"macbook","deleted":true,"data":{"text":"nested","n":42}}`,
		`{"projectId":"proj-1","rootCommit":"DEADBEEF","data":null}`,
		`{"botId":"bot-2","extra":{"nested":[1,2,3]},"deleted":false}`,
		`{"entityId":"escaped\nline","originHost":"host-1","data":"YWJj"}`,
		`{"entityId":"empty-data","data":""}`,
	}
	for i, tc := range cases {
		raw := []byte(tc)
		want, err := r16BaselineDecodeEntityPayloadJSON(raw)
		if err != nil {
			t.Fatalf("case %d baseline err: %v", i, err)
		}
		got, err := DecodeEntityPayload(raw)
		if err != nil {
			t.Fatalf("case %d optimized err: %v", i, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d mismatch:\ngot:  %+v (data=%q)\nwant: %+v (data=%q)", i, got, string(got.Data), want, string(want.Data))
		}
	}
}

func BenchmarkR16DecodeEntityPayloadJSON_BaselineUnmarshal(b *testing.B) {
	raw := []byte(`{"entityId":"msg_01j9abc123def456","originHost":"mac-mini","rootCommit":"0123456789ABCDEF0123456789ABCDEF01234567","deleted":false,"data":"eyJib3RJZCI6ImFzc2lzdGFudCIsInRleHQiOiJoZWxsbyBmcm9tIHBlYmJsZSJ9"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := r16BaselineDecodeEntityPayloadJSON(raw)
		if err != nil || p.EntityID == "" {
			b.Fatal(err)
		}
	}
}

func BenchmarkR16DecodeEntityPayloadJSON_OptimizedFast(b *testing.B) {
	raw := []byte(`{"entityId":"msg_01j9abc123def456","originHost":"mac-mini","rootCommit":"0123456789ABCDEF0123456789ABCDEF01234567","deleted":false,"data":"eyJib3RJZCI6ImFzc2lzdGFudCIsInRleHQiOiJoZWxsbyBmcm9tIHBlYmJsZSJ9"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := DecodeEntityPayload(raw)
		if err != nil || p.EntityID == "" {
			b.Fatal(err)
		}
	}
}
