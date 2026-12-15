package state

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type PushDevice struct {
	DeviceID               string            `json:"deviceId"`
	Platform               string            `json:"platform"`
	Env                    string            `json:"env"`
	BundleID               string            `json:"bundleId"`
	PushToken              string            `json:"pushToken,omitempty"`
	LiveActivityStartToken string            `json:"liveActivityStartToken,omitempty"`
	ActivityTokens         map[string]string `json:"activityTokens,omitempty"`
	Enabled                bool              `json:"enabled"`
	UpdatedAt              string            `json:"updatedAt"`
}

func (s *Store) UpsertPushDevice(d PushDevice) error {
	if s == nil || s.db == nil {
		return nil
	}
	id := strings.TrimSpace(d.DeviceID)
	if id == "" {
		return errors.New("deviceId is required")
	}
	platform := strings.ToLower(strings.TrimSpace(d.Platform))
	platform = cmp.Or(platform, "ios")
	env := strings.ToLower(strings.TrimSpace(d.Env))
	zzIf(env != "sandbox", func() { env = "production" })
	bundleID, now := strings.TrimSpace(d.BundleID), formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT device_id, platform, env, bundle_id, push_token,
		       live_activity_start_token, activity_tokens_json, enabled, updated_at
		FROM push_devices
		WHERE device_id = ?
	`,
		id,
	)
	existing, scanErr := scanPushDevice(row)
	ok := true
	if errors.Is(scanErr, sql.ErrNoRows) {
		ok = false
	} else if scanErr != nil {
		return scanErr
	}
	tokens := make(map[string]string)
	if ok && len(existing.ActivityTokens) > 0 {
		for k, v := range existing.ActivityTokens {
			tokens[k] = v
		}
	}
	for k, v := range d.ActivityTokens {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" {
			continue
		}
		if v == "" {
			delete(tokens, k)
		} else {
			tokens[k] = v
		}
	}
	pushToken := strings.TrimSpace(d.PushToken)
	zzIf(pushToken == "" && ok, func() { pushToken = existing.PushToken })
	startToken := strings.TrimSpace(d.LiveActivityStartToken)
	zzIf(startToken == "" && ok, func() { startToken = existing.LiveActivityStartToken })
	zzIf(bundleID == "" && ok, func() { bundleID = existing.BundleID })
	tokensJSON, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	enabledInt := zzPick(d.Enabled, 1, 0)
	if _, err := tx.Exec(
		`
		INSERT INTO push_devices(
			device_id, platform, env, bundle_id, push_token,
			live_activity_start_token, activity_tokens_json, enabled, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			platform = excluded.platform,
			env = excluded.env,
			bundle_id = excluded.bundle_id,
			push_token = excluded.push_token,
			live_activity_start_token = excluded.live_activity_start_token,
			activity_tokens_json = excluded.activity_tokens_json,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at
	`,
		id, platform, env, bundleID, pushToken, startToken, string(tokensJSON), enabledInt, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) GetPushDevice(deviceID string) (PushDevice, bool, error) {
	if s == nil || s.reader() == nil {
		return PushDevice{}, false, nil
	}
	row := s.reader().QueryRow(
		`
		SELECT device_id, platform, env, bundle_id, push_token,
		       live_activity_start_token, activity_tokens_json, enabled, updated_at
		FROM push_devices
		WHERE device_id = ?
	`,
		strings.TrimSpace(deviceID),
	)
	d, err := scanPushDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return PushDevice{}, false, nil
	}
	if err != nil {
		return PushDevice{}, false, err
	}
	return d, true, nil
}
func (s *Store) SetPushActivityToken(deviceID, activityKey, token string) error {
	if s == nil || s.db == nil {
		return nil
	}
	id, key := strings.TrimSpace(deviceID), strings.TrimSpace(activityKey)
	if id == "" || key == "" {
		return errors.New("deviceId and activityKey are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT device_id, platform, env, bundle_id, push_token,
		       live_activity_start_token, activity_tokens_json, enabled, updated_at
		FROM push_devices
		WHERE device_id = ?
	`,
		id,
	)
	d, err := scanPushDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("push device not found")
	}
	if err != nil {
		return err
	}
	zzIf(d.ActivityTokens == nil, func() { d.ActivityTokens = make(map[string]string) })
	tok := strings.TrimSpace(token)
	if tok == "" {
		delete(d.ActivityTokens, key)
	} else {
		d.ActivityTokens[key] = tok
	}
	raw, err := json.Marshal(d.ActivityTokens)
	if err != nil {
		return err
	}
	now := formatFixedUTC(time.Now())
	if _, err := tx.Exec(`
		UPDATE push_devices SET activity_tokens_json = ?, updated_at = ? WHERE device_id = ?
	`, string(raw), now, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) DeletePushDevice(deviceID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM push_devices WHERE device_id = ?`, strings.TrimSpace(deviceID))
	return err
}
func (s *Store) ListPushDevices() ([]PushDevice, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT device_id, platform, env, bundle_id, push_token,
		       live_activity_start_token, activity_tokens_json, enabled, updated_at
		FROM push_devices
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushDevice
	for rows.Next() {
		d, err := scanPushDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
func (s *Store) ClearInvalidPushToken(deviceID, field, activityKey string, expectedToken ...string) error {
	if s == nil || s.db == nil {
		return nil
	}
	id := strings.TrimSpace(deviceID)
	if id == "" {
		return nil
	}
	hasExpected, expected := len(expectedToken) > 0, ""
	if hasExpected {
		expected = strings.TrimSpace(expectedToken[0])
		if expected == "" {
			return nil
		}
	}
	now := formatFixedUTC(time.Now())
	switch field {
	case "push":
		if hasExpected {
			_, err := s.db.Exec(`UPDATE push_devices SET push_token = '', updated_at = ? WHERE device_id = ? AND push_token = ?`, now, id, expected)
			return err
		}
		_, err := s.db.Exec(`UPDATE push_devices SET push_token = '', updated_at = ? WHERE device_id = ?`, now, id)
		return err
	case "start":
		if hasExpected {
			_, err := s.db.Exec(`UPDATE push_devices SET live_activity_start_token = '', updated_at = ? WHERE device_id = ? AND live_activity_start_token = ?`, now, id, expected)
			return err
		}
		_, err := s.db.Exec(`UPDATE push_devices SET live_activity_start_token = '', updated_at = ? WHERE device_id = ?`, now, id)
		return err
	case "activity":
		key := strings.TrimSpace(activityKey)
		if key == "" {
			return nil
		}
		if !hasExpected {
			return s.SetPushActivityToken(id, key, "")
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		row := tx.QueryRow(
			`
			SELECT device_id, platform, env, bundle_id, push_token,
			       live_activity_start_token, activity_tokens_json, enabled, updated_at
			FROM push_devices
			WHERE device_id = ?
		`,
			id,
		)
		d, err := scanPushDevice(row)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if cur, ok := d.ActivityTokens[key]; !ok || strings.TrimSpace(cur) != expected {
			return nil
		}
		delete(d.ActivityTokens, key)
		raw, err := json.Marshal(d.ActivityTokens)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			UPDATE push_devices SET activity_tokens_json = ?, updated_at = ? WHERE device_id = ?
		`, string(raw), now, id); err != nil {
			return err
		}
		return tx.Commit()
	default:
		return nil
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPushDevice(r rowScanner) (PushDevice, error) {
	var d PushDevice
	var tokensJSON string
	var enabledInt int
	if err := r.Scan(&d.DeviceID, &d.Platform, &d.Env, &d.BundleID, &d.PushToken, &d.LiveActivityStartToken, &tokensJSON, &enabledInt, &d.UpdatedAt); err != nil {
		return PushDevice{}, err
	}
	d.Enabled, d.ActivityTokens = enabledInt != 0, make(map[string]string)
	zzIf(strings.TrimSpace(tokensJSON) != "", func() { _ = json.Unmarshal([]byte(tokensJSON), &d.ActivityTokens) })
	return d, nil
}
