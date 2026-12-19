package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateConfigSchemaAndUnknownFields(t *testing.T) {
	t.Parallel()

	// 1. Valid config with $schema produces zero warnings and zero veto.
	validRaw := []byte(`{"$schema":"https://pebble.local/schema.json","schemaVersion":1,"bots":[{"id":"ops","schedules":[{"id":"s1","name":"Check","everyMinutes":5,"prompt":"hi"}]}]}`)
	var cfg HubConfig
	if err := json.Unmarshal(validRaw, &cfg); err != nil {
		t.Fatalf("unmarshal valid: %v", err)
	}
	if warnings, veto := ValidateConfigSchemaAndUnknownFields(validRaw, &cfg); len(warnings) != 0 || veto != "" {
		t.Fatalf("expected clean validation, got warnings=%v veto=%q", warnings, veto)
	}

	// 2. Unknown top-level key warns without veto.
	warnRaw := []byte(`{"schemaVersion":1,"legacyNote":"old","bots":[]}`)
	var warnCfg HubConfig
	_ = json.Unmarshal(warnRaw, &warnCfg)
	if warnings, veto := ValidateConfigSchemaAndUnknownFields(warnRaw, &warnCfg); len(warnings) != 1 || veto != "" {
		t.Fatalf("expected 1 warning and no veto, got warnings=%v veto=%q", warnings, veto)
	}

	// 3. Newer schemaVersion vetoes.
	newSchemaRaw := []byte(`{"schemaVersion":99,"bots":[]}`)
	var newSchemaCfg HubConfig
	_ = json.Unmarshal(newSchemaRaw, &newSchemaCfg)
	if _, veto := ValidateConfigSchemaAndUnknownFields(newSchemaRaw, &newSchemaCfg); !strings.Contains(veto, "schema_version_too_new") {
		t.Fatalf("expected schema_version_too_new veto, got %q", veto)
	}

	// 4. Unknown schedule field vetoes.
	unknownSchedRaw := []byte(`{"schemaVersion":1,"bots":[{"id":"ops","schedules":[{"id":"s1","name":"Future","everyMinutes":5,"prompt":"hi","futureTriggerRule":"solar"}]}]}`)
	var unknownSchedCfg HubConfig
	_ = json.Unmarshal(unknownSchedRaw, &unknownSchedCfg)
	if _, veto := ValidateConfigSchemaAndUnknownFields(unknownSchedRaw, &unknownSchedCfg); !strings.Contains(veto, "unknown_schedule_field") {
		t.Fatalf("expected unknown_schedule_field veto, got %q", veto)
	}
}
