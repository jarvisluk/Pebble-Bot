package eventlog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/blake2b"
)

const (
	EntityTypeBot     = "bot"
	EntityTypeProject = "project"
	EntityTypeMessage = "msg"
	EntityTypeTask    = "task"
)

// EntityPayload is the structured envelope projected by the deterministic
// LWW-Element-Set + tombstone projector for bot.*, project.*, msg.*, and task.* events.
type EntityPayload struct {
	EntityID   string `cbor:"1,keyasint,omitempty" json:"entityId,omitempty"`
	OriginHost string `cbor:"2,keyasint,omitempty" json:"originHost,omitempty"`
	RootCommit string `cbor:"3,keyasint,omitempty" json:"rootCommit,omitempty"`
	Deleted    bool   `cbor:"4,keyasint,omitempty" json:"deleted,omitempty"`
	Data       []byte `cbor:"5,keyasint,omitempty" json:"data,omitempty"`
}

// EncodeEntityPayload encodes p into canonical CBOR bytes suitable for Event.Payload.
func EncodeEntityPayload(p EntityPayload) ([]byte, error) {
	p.EntityID = strings.TrimSpace(p.EntityID)
	p.OriginHost = strings.TrimSpace(p.OriginHost)
	p.RootCommit = strings.ToLower(strings.TrimSpace(p.RootCommit))
	return cborEncMode.Marshal(p)
}

// DecodeEntityPayload decodes an EntityPayload from canonical CBOR bytes,
// falling back to JSON object envelopes when the payload begins with '{'.
func DecodeEntityPayload(raw []byte) (EntityPayload, error) {
	if len(raw) == 0 {
		return EntityPayload{}, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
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
		if err := json.Unmarshal(trimmed, &j); err == nil {
			entityID := firstNonEmpty(j.EntityID, j.ID, j.MsgUID, j.ProjectID, j.TaskID, j.BotID)
			data := raw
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
				RootCommit: strings.ToLower(strings.TrimSpace(j.RootCommit)),
				Deleted:    j.Deleted,
				Data:       data,
			}, nil
		}
	}

	var p EntityPayload
	if err := cborDecMode.Unmarshal(raw, &p); err != nil {
		return EntityPayload{}, err
	}
	p.EntityID = strings.TrimSpace(p.EntityID)
	p.OriginHost = strings.TrimSpace(p.OriginHost)
	p.RootCommit = strings.ToLower(strings.TrimSpace(p.RootCommit))
	return p, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// EntityState is the materialized LWW-Element-Set projection for an entity.
type EntityState struct {
	EntityType string   `json:"entityType"`
	EntityID   string   `json:"entityId"`
	HLC        HLC      `json:"hlc"`
	AuthorPeer [32]byte `json:"authorPeer"`
	EventID    [32]byte `json:"eventId"`
	OriginHost string   `json:"originHost,omitempty"`
	RootCommit string   `json:"rootCommit,omitempty"`
	Deleted    bool     `json:"deleted"`
	Data       []byte   `json:"data,omitempty"`
}

// ProjectConflict records a refused silent merge when two project.* events share
// the same project ID but declare incompatible Git RootCommit hashes.
type ProjectConflict struct {
	ConflictID      string   `json:"conflictId"`
	ProjectID       string   `json:"projectId"`
	ExistingRoot    string   `json:"existingRoot"`
	IncomingRoot    string   `json:"incomingRoot"`
	ExistingEventID [32]byte `json:"existingEventId"`
	IncomingEventID [32]byte `json:"incomingEventId"`
	ExistingAuthor  [32]byte `json:"existingAuthor"`
	IncomingAuthor  [32]byte `json:"incomingAuthor"`
	ExistingOrigin  string   `json:"existingOrigin,omitempty"`
	IncomingOrigin  string   `json:"incomingOrigin,omitempty"`
	IncomingHLC     HLC      `json:"incomingHlc"`
	IncomingData    []byte   `json:"incomingData,omitempty"`
	Resolved        bool     `json:"resolved"`
	CreatedMs       int64    `json:"createdMs"`
}

func projectedEntityType(kind string) (string, bool) {
	switch {
	case strings.HasPrefix(kind, "bot."):
		return EntityTypeBot, true
	case strings.HasPrefix(kind, "project."):
		return EntityTypeProject, true
	case strings.HasPrefix(kind, "msg."):
		return EntityTypeMessage, true
	case strings.HasPrefix(kind, "task."):
		return EntityTypeTask, true
	default:
		return "", false
	}
}

func deriveEntityID(entityType, streamID string) string {
	streamID = strings.TrimSpace(streamID)
	if streamID == "" {
		return ""
	}
	if strings.HasPrefix(streamID, entityType+":") {
		return strings.TrimSpace(strings.TrimPrefix(streamID, entityType+":"))
	}
	if idx := strings.IndexByte(streamID, ':'); idx >= 0 && idx+1 < len(streamID) {
		return strings.TrimSpace(streamID[idx+1:])
	}
	return streamID
}

func deterministicProjectConflictID(projectID, existingRoot, incomingRoot string, incomingEventID [32]byte) string {
	h := blake2b.Sum256([]byte(
		strings.TrimSpace(projectID) + "|" +
			strings.ToLower(strings.TrimSpace(existingRoot)) + "|" +
			strings.ToLower(strings.TrimSpace(incomingRoot)) + "|" +
			hex.EncodeToString(incomingEventID[:]),
	))
	return "prjcf_" + hex.EncodeToString(h[:8])
}

func projectEventTx(ctx context.Context, tx *sql.Tx, ev Event) error {
	entityType, ok := projectedEntityType(ev.Kind)
	if !ok {
		return nil
	}

	payload, err := DecodeEntityPayload(ev.Payload)
	if err != nil {
		// Opaque non-envelope payload: still project using stream-derived entity ID.
		payload = EntityPayload{
			Data: ev.Payload,
		}
	}
	entityID := payload.EntityID
	if entityID == "" {
		entityID = deriveEntityID(entityType, ev.StreamID)
	}
	if entityID == "" {
		return nil
	}
	if strings.HasSuffix(ev.Kind, ".deleted") || strings.HasSuffix(ev.Kind, ".tombstone") {
		payload.Deleted = true
	}
	inRoot := strings.ToLower(strings.TrimSpace(payload.RootCommit))
	inOrigin := strings.TrimSpace(payload.OriginHost)
	inData := payload.Data
	if inData == nil {
		inData = []byte{}
	}

	cur, exists, err := loadEntityTx(ctx, tx, entityType, entityID)
	if err != nil {
		return err
	}

	if !exists {
		delInt := 0
		if payload.Deleted {
			delInt = 1
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO lww_entities(
				entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
				event_id, origin_host, root_commit, deleted, data
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, entityType, entityID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:],
			ev.ID[:], inOrigin, inRoot, delInt, inData)
		return err
	}

	// Enforce RootCommit compatibility on project.* ID collisions (distributed-and-desktop.md §1):
	// never silently merge unrelated Git repositories that share the same project ID.
	if entityType == EntityTypeProject && cur.RootCommit != "" && inRoot != "" && !strings.EqualFold(cur.RootCommit, inRoot) {
		conflictID := deterministicProjectConflictID(entityID, cur.RootCommit, inRoot, ev.ID)
		_, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO project_conflicts(
				conflict_id, project_id, existing_root, incoming_root,
				existing_event_id, incoming_event_id, existing_author, incoming_author,
				existing_origin, incoming_origin, incoming_hlc_ms, incoming_hlc_seq,
				incoming_data, resolved, created_ms
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
		`, conflictID, entityID, cur.RootCommit, inRoot,
			cur.EventID[:], ev.ID[:], cur.AuthorPeer[:], ev.AuthorPeer[:],
			cur.OriginHost, inOrigin, ev.HLC.PhysicalMs, ev.HLC.Logical,
			inData, time.Now().UTC().UnixMilli())
		return err
	}

	// Deterministic LWW-Element-Set merge strictly by total HLC order (hlc_ms, hlc_seq, author_peer).
	cmp := ev.HLC.Compare(cur.HLC)
	if cmp < 0 {
		// Older event cannot overwrite newer state or resurrect a newer tombstone.
		// Backfill missing project RootCommit anchor if the newer event omitted it.
		if entityType == EntityTypeProject && cur.RootCommit == "" && inRoot != "" {
			_, err := tx.ExecContext(ctx, `
				UPDATE lww_entities SET root_commit = ? WHERE entity_type = ? AND entity_id = ?
			`, inRoot, entityType, entityID)
			return err
		}
		return nil
	}
	if cmp == 0 {
		// Remove-biased tie-break if the exact same HLC appears with a tombstone.
		if !(payload.Deleted && !cur.Deleted) {
			return nil
		}
	}

	nextRoot := inRoot
	if entityType == EntityTypeProject && nextRoot == "" && cur.RootCommit != "" {
		nextRoot = cur.RootCommit
	}
	delInt := 0
	if payload.Deleted {
		delInt = 1
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE lww_entities
		SET hlc_ms = ?, hlc_seq = ?, author_peer = ?, event_id = ?,
		    origin_host = ?, root_commit = ?, deleted = ?, data = ?
		WHERE entity_type = ? AND entity_id = ?
	`, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.ID[:],
		inOrigin, nextRoot, delInt, inData, entityType, entityID)
	return err
}

func scanEntityRow(scanner interface{ Scan(...any) error }) (EntityState, error) {
	var (
		st         EntityState
		hlcSeq     int64
		authorRaw  []byte
		eventIDRaw []byte
		deletedInt int
	)
	if err := scanner.Scan(
		&st.EntityType,
		&st.EntityID,
		&st.HLC.PhysicalMs,
		&hlcSeq,
		&authorRaw,
		&eventIDRaw,
		&st.OriginHost,
		&st.RootCommit,
		&deletedInt,
		&st.Data,
	); err != nil {
		return EntityState{}, err
	}
	if len(authorRaw) != 32 || len(eventIDRaw) != 32 {
		return EntityState{}, fmt.Errorf("corrupt projected entity key lengths: author=%d event=%d", len(authorRaw), len(eventIDRaw))
	}
	copy(st.AuthorPeer[:], authorRaw)
	copy(st.EventID[:], eventIDRaw)
	st.HLC.Logical = uint32(hlcSeq)
	st.HLC.Peer = st.AuthorPeer
	st.Deleted = deletedInt != 0
	return st, nil
}

func loadEntityTx(ctx context.Context, tx *sql.Tx, entityType, entityID string) (EntityState, bool, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
		       event_id, origin_host, root_commit, deleted, data
		FROM lww_entities
		WHERE entity_type = ? AND entity_id = ?
	`, entityType, entityID)
	st, err := scanEntityRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return EntityState{}, false, nil
	}
	if err != nil {
		return EntityState{}, false, err
	}
	return st, true, nil
}

// GetEntity returns the current materialized LWW projection (including tombstones)
// for (entityType, entityID).
func (l *Log) GetEntity(ctx context.Context, entityType, entityID string) (EntityState, bool, error) {
	if err := l.ensureOpen(); err != nil {
		return EntityState{}, false, err
	}
	row := l.db.QueryRowContext(ctx, `
		SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
		       event_id, origin_host, root_commit, deleted, data
		FROM lww_entities
		WHERE entity_type = ? AND entity_id = ?
	`, strings.TrimSpace(entityType), strings.TrimSpace(entityID))
	st, err := scanEntityRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return EntityState{}, false, nil
	}
	if err != nil {
		return EntityState{}, false, err
	}
	return st, true, nil
}

// ListEntities lists materialized entities of entityType in deterministic entity_id order.
// Tombstoned entities are excluded unless includeDeleted is true.
func (l *Log) ListEntities(ctx context.Context, entityType string, includeDeleted bool) ([]EntityState, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	query := `
		SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
		       event_id, origin_host, root_commit, deleted, data
		FROM lww_entities
		WHERE entity_type = ?
	`
	if !includeDeleted {
		query += ` AND deleted = 0`
	}
	query += ` ORDER BY entity_id ASC`

	rows, err := l.db.QueryContext(ctx, query, strings.TrimSpace(entityType))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []EntityState{}
	for rows.Next() {
		st, err := scanEntityRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// ListProjectConflicts returns recorded project RootCommit collision conflicts.
func (l *Log) ListProjectConflicts(ctx context.Context, includeResolved bool) ([]ProjectConflict, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	query := `
		SELECT conflict_id, project_id, existing_root, incoming_root,
		       existing_event_id, incoming_event_id, existing_author, incoming_author,
		       existing_origin, incoming_origin, incoming_hlc_ms, incoming_hlc_seq,
		       incoming_data, resolved, created_ms
		FROM project_conflicts
	`
	if !includeResolved {
		query += ` WHERE resolved = 0`
	}
	query += ` ORDER BY project_id ASC, conflict_id ASC`

	rows, err := l.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProjectConflict{}
	for rows.Next() {
		var (
			c              ProjectConflict
			exEv, inEv     []byte
			exAuth, inAuth []byte
			inHLCSeq       int64
			resolvedInt    int
		)
		if err := rows.Scan(
			&c.ConflictID,
			&c.ProjectID,
			&c.ExistingRoot,
			&c.IncomingRoot,
			&exEv,
			&inEv,
			&exAuth,
			&inAuth,
			&c.ExistingOrigin,
			&c.IncomingOrigin,
			&c.IncomingHLC.PhysicalMs,
			&inHLCSeq,
			&c.IncomingData,
			&resolvedInt,
			&c.CreatedMs,
		); err != nil {
			return nil, err
		}
		if len(exEv) != 32 || len(inEv) != 32 || len(exAuth) != 32 || len(inAuth) != 32 {
			return nil, errors.New("corrupt project conflict key length")
		}
		copy(c.ExistingEventID[:], exEv)
		copy(c.IncomingEventID[:], inEv)
		copy(c.ExistingAuthor[:], exAuth)
		copy(c.IncomingAuthor[:], inAuth)
		c.IncomingHLC.Logical = uint32(inHLCSeq)
		c.IncomingHLC.Peer = c.IncomingAuthor
		c.Resolved = resolvedInt != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveProjectConflict marks a recorded project RootCommit conflict as resolved.
func (l *Log) ResolveProjectConflict(ctx context.Context, conflictID string) error {
	if err := l.ensureOpen(); err != nil {
		return err
	}
	res, err := l.db.ExecContext(ctx, `
		UPDATE project_conflicts SET resolved = 1 WHERE conflict_id = ?
	`, strings.TrimSpace(conflictID))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("project conflict %q not found", conflictID)
	}
	return nil
}

// RebuildProjections clears lww_entities and project_conflicts and deterministically
// replays every stored event in canonical total HLC order (hlc_ms, hlc_seq, author_peer, event_id).
func (l *Log) RebuildProjections(ctx context.Context) error {
	if err := l.ensureOpen(); err != nil {
		return err
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM lww_entities`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_conflicts`); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
		FROM events
		ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
	`)
	if err != nil {
		return err
	}
	var all []Event
	for rows.Next() {
		ev, err := scanEventRow(rows)
		if err != nil {
			_ = rows.Close()
			return err
		}
		all = append(all, ev)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for _, ev := range all {
		if err := projectEventTx(ctx, tx, ev); err != nil {
			return err
		}
	}
	return tx.Commit()
}
