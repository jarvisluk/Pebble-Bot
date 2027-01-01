package eventlog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/blake2b"
	"strings"
	"time"
)

const (
	EntityTypeBot             = "bot"
	EntityTypeProject         = "project"
	EntityTypeMessage         = "msg"
	EntityTypeTask            = "task"
	EntityTypeCompactionBlock = "compaction_block"
)

type EntityPayload struct {
	EntityID   string `cbor:"1,keyasint,omitempty" json:"entityId,omitempty"`
	OriginHost string `cbor:"2,keyasint,omitempty" json:"originHost,omitempty"`
	RootCommit string `cbor:"3,keyasint,omitempty" json:"rootCommit,omitempty"`
	Deleted    bool   `cbor:"4,keyasint,omitempty" json:"deleted,omitempty"`
	Data       []byte `cbor:"5,keyasint,omitempty" json:"data,omitempty"`
}

func toLowerTrimmedFast(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func EncodeEntityPayload(p EntityPayload) ([]byte, error) {
	entityID := strings.TrimSpace(p.EntityID)
	originHost := strings.TrimSpace(p.OriginHost)
	rootCommit := toLowerTrimmedFast(p.RootCommit)
	var count byte
	size := 1
	if entityID != "" {
		count++
		size += 1 + 5 + len(entityID)
	}
	if originHost != "" {
		count++
		size += 1 + 5 + len(originHost)
	}
	if rootCommit != "" {
		count++
		size += 1 + 5 + len(rootCommit)
	}
	if p.Deleted {
		count++
		size += 2
	}
	if len(p.Data) > 0 {
		count++
		size += 1 + 5 + len(p.Data)
	}
	buf := make([]byte, 0, size)
	buf = append(buf, 0xa0|count)
	if entityID != "" {
		buf = append(buf, 1)
		buf = appendCBORHead(buf, 0x60, uint64(len(entityID)))
		buf = append(buf, entityID...)
	}
	if originHost != "" {
		buf = append(buf, 2)
		buf = appendCBORHead(buf, 0x60, uint64(len(originHost)))
		buf = append(buf, originHost...)
	}
	if rootCommit != "" {
		buf = append(buf, 3)
		buf = appendCBORHead(buf, 0x60, uint64(len(rootCommit)))
		buf = append(buf, rootCommit...)
	}
	if p.Deleted {
		buf = append(buf, 4, 0xf5)
	}
	if len(p.Data) > 0 {
		buf = append(buf, 5)
		buf = appendCBORHead(buf, 0x40, uint64(len(p.Data)))
		buf = append(buf, p.Data...)
	}
	return buf, nil
}

func readCBORHeadFast(buf []byte, pos int) (major byte, val uint64, next int, ok bool) {
	if pos >= len(buf) {
		return 0, 0, pos, false
	}
	b := buf[pos]
	major = b & 0xe0
	ai := b & 0x1f
	pos++
	switch {
	case ai < 24:
		return major, uint64(ai), pos, true
	case ai == 24:
		if pos+1 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(buf[pos]), pos + 1, true
	case ai == 25:
		if pos+2 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(buf[pos])<<8 | uint64(buf[pos+1]), pos + 2, true
	case ai == 26:
		if pos+4 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(buf[pos])<<24 | uint64(buf[pos+1])<<16 | uint64(buf[pos+2])<<8 | uint64(buf[pos+3]), pos + 4, true
	case ai == 27:
		if pos+8 > len(buf) {
			return 0, 0, pos, false
		}
		v := uint64(buf[pos])<<56 | uint64(buf[pos+1])<<48 | uint64(buf[pos+2])<<40 | uint64(buf[pos+3])<<32 |
			uint64(buf[pos+4])<<24 | uint64(buf[pos+5])<<16 | uint64(buf[pos+6])<<8 | uint64(buf[pos+7])
		return major, v, pos + 8, true
	default:
		return 0, 0, pos, false
	}
}

func decodeFastEntityPayloadCBOR(raw []byte, p *EntityPayload) bool {
	if len(raw) == 0 || raw[0] < 0xa0 || raw[0] > 0xb7 {
		return false
	}
	count := int(raw[0] & 0x1f)
	pos := 1
	for i := 0; i < count; i++ {
		if pos >= len(raw) {
			return false
		}
		key := raw[pos]
		pos++
		switch key {
		case 1, 2, 3:
			major, slen, next, ok := readCBORHeadFast(raw, pos)
			if !ok || major != 0x60 || slen > uint64(len(raw)-next) {
				return false
			}
			end := next + int(slen)
			s := string(raw[next:end])
			switch key {
			case 1:
				p.EntityID = strings.TrimSpace(s)
			case 2:
				p.OriginHost = strings.TrimSpace(s)
			case 3:
				p.RootCommit = toLowerTrimmedFast(s)
			}
			pos = end
		case 4:
			if pos >= len(raw) {
				return false
			}
			switch raw[pos] {
			case 0xf4:
				p.Deleted = false
			case 0xf5:
				p.Deleted = true
			default:
				return false
			}
			pos++
		case 5:
			major, blen, next, ok := readCBORHeadFast(raw, pos)
			if !ok || major != 0x40 || blen > uint64(len(raw)-next) {
				return false
			}
			end := next + int(blen)
			if blen > 0 {
				cp := make([]byte, int(blen))
				copy(cp, raw[next:end])
				p.Data = cp
			}
			pos = end
		default:
			return false
		}
	}
	return pos == len(raw)
}

func DecodeEntityPayload(raw []byte) (EntityPayload, error) {
	if len(raw) == 0 {
		return EntityPayload{}, nil
	}
	// Fast CBOR path: canonical CBOR maps start with 0xa0..0xb7 (never '{' = 0x7b or ASCII whitespace).
	if raw[0] >= 0xa0 && raw[0] <= 0xb7 {
		var p EntityPayload
		if decodeFastEntityPayloadCBOR(raw, &p) {
			return p, nil
		}
	}
	// Check for legacy JSON object payload.
	firstNonWS := 0
	for firstNonWS < len(raw) && (raw[firstNonWS] == ' ' || raw[firstNonWS] == '\t' || raw[firstNonWS] == '\r' || raw[firstNonWS] == '\n') {
		firstNonWS++
	}
	if firstNonWS < len(raw) && raw[firstNonWS] == '{' {
		trimmed := bytes.TrimSpace(raw[firstNonWS:])
		if p, ok := decodeFastEntityPayloadJSON(trimmed, raw); ok {
			return p, nil
		}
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
			entityID, data := firstNonEmpty(j.EntityID, j.ID, j.MsgUID, j.ProjectID, j.TaskID, j.BotID), raw
			if len(j.Data) > 0 && string(j.Data) != "null" {
				var decoded []byte
				if json.Unmarshal(j.Data, &decoded) == nil {
					data = decoded
				} else {
					data = append([]byte(nil), j.Data...)
				}
			}
			return EntityPayload{EntityID: strings.TrimSpace(entityID), OriginHost: strings.TrimSpace(j.OriginHost), RootCommit: toLowerTrimmedFast(j.RootCommit), Deleted: j.Deleted, Data: data}, nil
		}
	}
	var p EntityPayload
	if err := cborDecMode.Unmarshal(raw, &p); err != nil {
		return EntityPayload{}, err
	}
	p.EntityID = strings.TrimSpace(p.EntityID)
	p.OriginHost = strings.TrimSpace(p.OriginHost)
	p.RootCommit = toLowerTrimmedFast(p.RootCommit)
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

// decodeFastEntityPayloadJSON decodes standard JSON entity payloads without
// reflection. Returns false on any escape sequence or complex/malformed syntax
// so DecodeEntityPayload falls back to encoding/json with exact parity.
func decodeFastEntityPayloadJSON(trimmed, rawFull []byte) (EntityPayload, bool) {
	n := len(trimmed)
	if n < 2 || trimmed[0] != '{' || trimmed[n-1] != '}' {
		return EntityPayload{}, false
	}
	i := 1
	end := n - 1
	skipWS := func() {
		for i < end && (trimmed[i] == ' ' || trimmed[i] == '\t' || trimmed[i] == '\r' || trimmed[i] == '\n') {
			i++
		}
	}
	readSimpleString := func() ([]byte, bool) {
		if i >= end || trimmed[i] != '"' {
			return nil, false
		}
		i++
		start := i
		for i < end {
			c := trimmed[i]
			if c == '"' {
				s := trimmed[start:i]
				i++
				return s, true
			}
			if c == '\\' || c < 0x20 {
				return nil, false
			}
			i++
		}
		return nil, false
	}
	skipValue := func() (int, int, bool) {
		valStart := i
		if i >= end {
			return 0, 0, false
		}
		c := trimmed[i]
		switch c {
		case '"':
			i++
			for i < end {
				ch := trimmed[i]
				if ch == '\\' {
					i += 2
					continue
				}
				if ch == '"' {
					i++
					return valStart, i, true
				}
				if ch < 0x20 {
					return 0, 0, false
				}
				i++
			}
			return 0, 0, false
		case '{', '[':
			depth := 1
			i++
			for i < end && depth > 0 {
				ch := trimmed[i]
				switch ch {
				case '"':
					i++
					for i < end {
						sc := trimmed[i]
						if sc == '\\' {
							i += 2
							continue
						}
						if sc == '"' {
							i++
							break
						}
						if sc < 0x20 {
							return 0, 0, false
						}
						i++
					}
				case '{', '[':
					depth++
					i++
				case '}', ']':
					depth--
					i++
				default:
					i++
				}
			}
			if depth != 0 {
				return 0, 0, false
			}
			return valStart, i, true
		default:
			for i < end && trimmed[i] != ',' && trimmed[i] != '}' && trimmed[i] != ' ' && trimmed[i] != '\t' && trimmed[i] != '\r' && trimmed[i] != '\n' {
				i++
			}
			if i == valStart {
				return 0, 0, false
			}
			return valStart, i, true
		}
	}

	var (
		entityID, id, msgUID, projectID, taskID, botID string
		originHost, rootCommit                         string
		deleted                                        bool
		dataRaw                                        []byte
		dataIsString                                   bool
	)
	skipWS()
	if i < end {
		for {
			skipWS()
			keyBytes, ok := readSimpleString()
			if !ok {
				return EntityPayload{}, false
			}
			skipWS()
			if i >= end || trimmed[i] != ':' {
				return EntityPayload{}, false
			}
			i++
			skipWS()
			if i >= end {
				return EntityPayload{}, false
			}
			switch string(keyBytes) {
			case "entityId":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					entityID = string(v)
				}
			case "id":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					id = string(v)
				}
			case "msgUid":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					msgUID = string(v)
				}
			case "projectId":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					projectID = string(v)
				}
			case "taskId":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					taskID = string(v)
				}
			case "botId":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					botID = string(v)
				}
			case "originHost":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					originHost = string(v)
				}
			case "rootCommit":
				if trimmed[i] == 'n' && i+4 <= end && string(trimmed[i:i+4]) == "null" {
					i += 4
				} else {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					rootCommit = string(v)
				}
			case "deleted":
				if i+4 <= end && string(trimmed[i:i+4]) == "true" {
					deleted = true
					i += 4
				} else if i+5 <= end && string(trimmed[i:i+5]) == "false" {
					deleted = false
					i += 5
				} else if i+4 <= end && string(trimmed[i:i+4]) == "null" {
					deleted = false
					i += 4
				} else {
					return EntityPayload{}, false
				}
			case "data":
				if trimmed[i] == '"' {
					v, ok := readSimpleString()
					if !ok {
						return EntityPayload{}, false
					}
					dataRaw = v
					dataIsString = true
				} else {
					vs, ve, ok := skipValue()
					if !ok {
						return EntityPayload{}, false
					}
					dataRaw = trimmed[vs:ve]
					dataIsString = false
				}
			default:
				if _, _, ok := skipValue(); !ok {
					return EntityPayload{}, false
				}
			}
			skipWS()
			if i == end {
				break
			}
			if trimmed[i] != ',' {
				return EntityPayload{}, false
			}
			i++
		}
	}

	resolvedID := firstNonEmpty(entityID, id, msgUID, projectID, taskID, botID)
	data := rawFull
	if dataIsString {
		if len(dataRaw) == 0 {
			data = []byte{}
		} else {
			dec := make([]byte, base64.StdEncoding.DecodedLen(len(dataRaw)))
			dn, err := base64.StdEncoding.Decode(dec, dataRaw)
			if err != nil {
				return EntityPayload{}, false
			}
			data = dec[:dn]
		}
	} else if len(dataRaw) > 0 && string(dataRaw) != "null" {
		if dataRaw[0] == '{' || dataRaw[0] == '[' {
			if !json.Valid(dataRaw) {
				return EntityPayload{}, false
			}
		}
		data = append([]byte(nil), dataRaw...)
	}
	return EntityPayload{
		EntityID:   strings.TrimSpace(resolvedID),
		OriginHost: strings.TrimSpace(originHost),
		RootCommit: toLowerTrimmedFast(rootCommit),
		Deleted:    deleted,
		Data:       data,
	}, true
}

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
	case strings.HasPrefix(kind, "compaction_block."):
		return EntityTypeCompactionBlock, true
	default:
		return "", false
	}
}
func deriveEntityID(entityType, streamID string) string {
	if streamID = strings.TrimSpace(streamID); streamID == "" {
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
	h := blake2b.Sum256([]byte(strings.TrimSpace(projectID) + "|" + strings.ToLower(strings.TrimSpace(existingRoot)) + "|" + strings.ToLower(strings.TrimSpace(incomingRoot)) + "|" + hex.EncodeToString(incomingEventID[:])))
	return "prjcf_" + hex.EncodeToString(h[:8])
}
func copyIfAliased(data, src []byte) []byte {
	if len(data) > 0 && len(src) > 0 && &data[0] == &src[0] {
		cp := make([]byte, len(data))
		copy(cp, data)
		return cp
	}
	return data
}

func projectEventTx(ctx context.Context, tx *sql.Tx, ev Event) (bool, error) {
	entityType, ok := projectedEntityType(ev.Kind)
	if !ok {
		return false, nil
	}
	payload, err := DecodeEntityPayload(ev.Payload)
	if err != nil {
		payload = EntityPayload{Data: ev.Payload}
	}
	entityID := payload.EntityID
	if entityID == "" {
		entityID = deriveEntityID(entityType, ev.StreamID)
	}
	if entityID == "" {
		return false, nil
	}
	if strings.HasSuffix(ev.Kind, ".deleted") || strings.HasSuffix(ev.Kind, ".tombstone") {
		payload.Deleted = true
	}
	inRoot, inOrigin, inData := payload.RootCommit, payload.OriginHost, payload.Data
	if inData == nil {
		inData = []byte{}
	}
	cur, exists, err := loadEntityTx(ctx, tx, entityType, entityID)
	if err != nil {
		return false, err
	}
	if !exists {
		delInt := zzPick(payload.Deleted, 1, 0)
		_, err := tx.ExecContext(
			ctx,
			`
			INSERT INTO lww_entities(
				entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
				event_id, origin_host, root_commit, deleted, data
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			entityType, entityID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.ID[:], inOrigin, inRoot, delInt, inData,
		)
		return err == nil, err
	}
	if entityType == EntityTypeProject && cur.RootCommit != "" && inRoot != "" && !strings.EqualFold(cur.RootCommit, inRoot) {
		conflictID := deterministicProjectConflictID(entityID, cur.RootCommit, inRoot, ev.ID)
		_, err := tx.ExecContext(
			ctx,
			`
			INSERT OR IGNORE INTO project_conflicts(
				conflict_id, project_id, existing_root, incoming_root,
				existing_event_id, incoming_event_id, existing_author, incoming_author,
				existing_origin, incoming_origin, incoming_hlc_ms, incoming_hlc_seq,
				incoming_data, resolved, created_ms
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
		`,
			conflictID, entityID, cur.RootCommit, inRoot, cur.EventID[:], ev.ID[:], cur.AuthorPeer[:], ev.AuthorPeer[:], cur.OriginHost, inOrigin, ev.HLC.PhysicalMs, ev.HLC.Logical, inData, time.Now().UTC().UnixMilli(),
		)
		return false, err
	}
	cmp := ev.HLC.Compare(cur.HLC)
	if cmp < 0 {
		if entityType == EntityTypeProject && cur.RootCommit == "" && inRoot != "" {
			_, err := tx.ExecContext(ctx, `
				UPDATE lww_entities SET root_commit = ? WHERE entity_type = ? AND entity_id = ?
			`, inRoot, entityType, entityID)
			return err == nil, err
		}
		return false, nil
	}
	if cmp == 0 {
		if !(payload.Deleted && !cur.Deleted) {
			return false, nil
		}
	}
	nextRoot := inRoot
	if entityType == EntityTypeProject && nextRoot == "" && cur.RootCommit != "" {
		nextRoot = cur.RootCommit
	}
	delInt := zzPick(payload.Deleted, 1, 0)
	_, err = tx.ExecContext(
		ctx,
		`
		UPDATE lww_entities
		SET hlc_ms = ?, hlc_seq = ?, author_peer = ?, event_id = ?,
		    origin_host = ?, root_commit = ?, deleted = ?, data = ?
		WHERE entity_type = ? AND entity_id = ?
	`,
		ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.ID[:], inOrigin, nextRoot, delInt, inData, entityType, entityID,
	)
	return err == nil, err
}
func scanEntityRow(scanner interface{ Scan(...any) error }) (EntityState, error) {
	var st EntityState
	var hlcSeq int64
	var authorRaw, eventIDRaw []byte
	var deletedInt int
	if err := scanner.Scan(&st.EntityType, &st.EntityID, &st.HLC.PhysicalMs, &hlcSeq, &authorRaw, &eventIDRaw, &st.OriginHost, &st.RootCommit, &deletedInt, &st.Data); err != nil {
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
	row := tx.QueryRowContext(
		ctx,
		`
		SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
		       event_id, origin_host, root_commit, deleted, data
		FROM lww_entities
		WHERE entity_type = ? AND entity_id = ?
	`,
		entityType, entityID,
	)
	st, err := scanEntityRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return EntityState{}, false, nil
	}
	if err != nil {
		return EntityState{}, false, err
	}
	return st, true, nil
}

type entityKey struct {
	entityType string
	entityID   string
}

type cachedEntityState struct {
	state  EntityState
	exists bool
	inDB   bool
	dirty  bool
}

type batchProjector struct {
	tx               *sql.Tx
	assumeEmpty      bool
	deferConflicts   bool
	pendingConflicts []ProjectConflict
	cache            map[entityKey]*cachedEntityState
	order            []entityKey
	selectStmt       *sql.Stmt
	insertStmt       *sql.Stmt
	updateStmt       *sql.Stmt
	conflictStmt     *sql.Stmt
}

func newBatchProjector(tx *sql.Tx, assumeEmpty bool) *batchProjector {
	return newBatchProjectorWithCap(tx, assumeEmpty, 32)
}

func newBatchProjectorWithCap(tx *sql.Tx, assumeEmpty bool, capHint int) *batchProjector {
	if capHint < 32 {
		capHint = 32
	}
	return &batchProjector{
		tx:          tx,
		assumeEmpty: assumeEmpty,
		cache:       make(map[entityKey]*cachedEntityState, capHint),
		order:       make([]entityKey, 0, capHint),
	}
}

func (bp *batchProjector) Close() {
	if bp.selectStmt != nil {
		_ = bp.selectStmt.Close()
		bp.selectStmt = nil
	}
	if bp.insertStmt != nil {
		_ = bp.insertStmt.Close()
		bp.insertStmt = nil
	}
	if bp.updateStmt != nil {
		_ = bp.updateStmt.Close()
		bp.updateStmt = nil
	}
	if bp.conflictStmt != nil {
		_ = bp.conflictStmt.Close()
		bp.conflictStmt = nil
	}
}

func (bp *batchProjector) getOrLoad(ctx context.Context, key entityKey) (*cachedEntityState, error) {
	if ent, ok := bp.cache[key]; ok {
		return ent, nil
	}
	ent := &cachedEntityState{}
	if !bp.assumeEmpty {
		if bp.selectStmt == nil {
			st, err := bp.tx.PrepareContext(ctx, `
				SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
				       event_id, origin_host, root_commit, deleted, data
				FROM lww_entities
				WHERE entity_type = ? AND entity_id = ?
			`)
			if err != nil {
				return nil, err
			}
			bp.selectStmt = st
		}
		st, err := scanEntityRow(bp.selectStmt.QueryRowContext(ctx, key.entityType, key.entityID))
		if err == nil {
			ent.state = st
			ent.exists = true
			ent.inDB = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	bp.cache[key] = ent
	bp.order = append(bp.order, key)
	return ent, nil
}

func (bp *batchProjector) project(ctx context.Context, ev Event) (bool, error) {
	entityType, ok := projectedEntityType(ev.Kind)
	if !ok {
		return false, nil
	}
	payload, err := DecodeEntityPayload(ev.Payload)
	if err != nil {
		payload = EntityPayload{Data: ev.Payload}
	}
	entityID := payload.EntityID
	if entityID == "" {
		entityID = deriveEntityID(entityType, ev.StreamID)
	}
	if entityID == "" {
		return false, nil
	}
	if strings.HasSuffix(ev.Kind, ".deleted") || strings.HasSuffix(ev.Kind, ".tombstone") {
		payload.Deleted = true
	}
	inRoot := payload.RootCommit
	inOrigin := payload.OriginHost
	inData := payload.Data
	if inData == nil {
		inData = []byte{}
	}
	key := entityKey{entityType: entityType, entityID: entityID}
	ent, err := bp.getOrLoad(ctx, key)
	if err != nil {
		return false, err
	}
	if !ent.exists {
		ent.state = EntityState{
			EntityType: entityType,
			EntityID:   entityID,
			HLC:        ev.HLC,
			AuthorPeer: ev.AuthorPeer,
			EventID:    ev.ID,
			OriginHost: inOrigin,
			RootCommit: inRoot,
			Deleted:    payload.Deleted,
			Data:       copyIfAliased(inData, ev.Payload),
		}
		ent.exists = true
		ent.dirty = true
		return true, nil
	}
	cur := ent.state
	if entityType == EntityTypeProject && cur.RootCommit != "" && inRoot != "" && !strings.EqualFold(cur.RootCommit, inRoot) {
		conflictID := deterministicProjectConflictID(entityID, cur.RootCommit, inRoot, ev.ID)
		if bp.deferConflicts {
			bp.pendingConflicts = append(bp.pendingConflicts, ProjectConflict{
				ConflictID:      conflictID,
				ProjectID:       entityID,
				ExistingRoot:    cur.RootCommit,
				IncomingRoot:    inRoot,
				ExistingEventID: cur.EventID,
				IncomingEventID: ev.ID,
				ExistingAuthor:  cur.AuthorPeer,
				IncomingAuthor:  ev.AuthorPeer,
				ExistingOrigin:  cur.OriginHost,
				IncomingOrigin:  inOrigin,
				IncomingHLC:     ev.HLC,
				IncomingData:    append([]byte(nil), inData...),
				CreatedMs:       time.Now().UTC().UnixMilli(),
			})
			return false, nil
		}
		if bp.conflictStmt == nil {
			st, err := bp.tx.PrepareContext(ctx, `
				INSERT OR IGNORE INTO project_conflicts(
					conflict_id, project_id, existing_root, incoming_root,
					existing_event_id, incoming_event_id, existing_author, incoming_author,
					existing_origin, incoming_origin, incoming_hlc_ms, incoming_hlc_seq,
					incoming_data, resolved, created_ms
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
			`)
			if err != nil {
				return false, err
			}
			bp.conflictStmt = st
		}
		_, err := bp.conflictStmt.ExecContext(
			ctx,
			conflictID, entityID, cur.RootCommit, inRoot,
			cur.EventID[:], ev.ID[:], cur.AuthorPeer[:], ev.AuthorPeer[:],
			cur.OriginHost, inOrigin, ev.HLC.PhysicalMs, ev.HLC.Logical,
			inData, time.Now().UTC().UnixMilli(),
		)
		return false, err
	}
	cmp := ev.HLC.Compare(cur.HLC)
	if cmp < 0 {
		if entityType == EntityTypeProject && cur.RootCommit == "" && inRoot != "" {
			ent.state.RootCommit = inRoot
			ent.dirty = true
			return true, nil
		}
		return false, nil
	}
	if cmp == 0 {
		if !(payload.Deleted && !cur.Deleted) {
			return false, nil
		}
	}
	nextRoot := inRoot
	if entityType == EntityTypeProject && nextRoot == "" && cur.RootCommit != "" {
		nextRoot = cur.RootCommit
	}
	ent.state = EntityState{
		EntityType: entityType,
		EntityID:   entityID,
		HLC:        ev.HLC,
		AuthorPeer: ev.AuthorPeer,
		EventID:    ev.ID,
		OriginHost: inOrigin,
		RootCommit: nextRoot,
		Deleted:    payload.Deleted,
		Data:       copyIfAliased(inData, ev.Payload),
	}
	ent.dirty = true
	return true, nil
}

func (bp *batchProjector) flush(ctx context.Context) error {
	if len(bp.pendingConflicts) > 0 {
		if bp.conflictStmt == nil {
			st, err := bp.tx.PrepareContext(ctx, `
				INSERT OR IGNORE INTO project_conflicts(
					conflict_id, project_id, existing_root, incoming_root,
					existing_event_id, incoming_event_id, existing_author, incoming_author,
					existing_origin, incoming_origin, incoming_hlc_ms, incoming_hlc_seq,
					incoming_data, resolved, created_ms
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
			`)
			if err != nil {
				return err
			}
			bp.conflictStmt = st
		}
		for i := range bp.pendingConflicts {
			c := &bp.pendingConflicts[i]
			if _, err := bp.conflictStmt.ExecContext(
				ctx,
				c.ConflictID, c.ProjectID, c.ExistingRoot, c.IncomingRoot,
				c.ExistingEventID[:], c.IncomingEventID[:], c.ExistingAuthor[:], c.IncomingAuthor[:],
				c.ExistingOrigin, c.IncomingOrigin, c.IncomingHLC.PhysicalMs, c.IncomingHLC.Logical,
				c.IncomingData, c.CreatedMs,
			); err != nil {
				return err
			}
		}
		bp.pendingConflicts = nil
	}
	for _, key := range bp.order {
		ent := bp.cache[key]
		if ent == nil || !ent.dirty || !ent.exists {
			continue
		}
		st := ent.state
		delInt := zzPick(st.Deleted, 1, 0)
		data := st.Data
		if data == nil {
			data = []byte{}
		}
		if !ent.inDB {
			if bp.insertStmt == nil {
				stmt, err := bp.tx.PrepareContext(ctx, `
					INSERT INTO lww_entities(
						entity_type, entity_id, hlc_ms, hlc_seq, author_peer,
						event_id, origin_host, root_commit, deleted, data
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				`)
				if err != nil {
					return err
				}
				bp.insertStmt = stmt
			}
			if _, err := bp.insertStmt.ExecContext(
				ctx,
				st.EntityType, st.EntityID, st.HLC.PhysicalMs, st.HLC.Logical, st.AuthorPeer[:],
				st.EventID[:], st.OriginHost, st.RootCommit, delInt, data,
			); err != nil {
				return err
			}
			ent.inDB = true
		} else {
			if bp.updateStmt == nil {
				stmt, err := bp.tx.PrepareContext(ctx, `
					UPDATE lww_entities
					SET hlc_ms = ?, hlc_seq = ?, author_peer = ?, event_id = ?,
					    origin_host = ?, root_commit = ?, deleted = ?, data = ?
					WHERE entity_type = ? AND entity_id = ?
				`)
				if err != nil {
					return err
				}
				bp.updateStmt = stmt
			}
			if _, err := bp.updateStmt.ExecContext(
				ctx,
				st.HLC.PhysicalMs, st.HLC.Logical, st.AuthorPeer[:], st.EventID[:],
				st.OriginHost, st.RootCommit, delInt, data, st.EntityType, st.EntityID,
			); err != nil {
				return err
			}
		}
		ent.dirty = false
	}
	return nil
}

func cloneEntityState(st EntityState) EntityState {
	if len(st.Data) > 0 {
		cp := make([]byte, len(st.Data))
		copy(cp, st.Data)
		st.Data = cp
	}
	return st
}

func cloneEntityStateSlice(in []EntityState) []EntityState {
	out := make([]EntityState, len(in))
	if len(in) == 0 {
		return out
	}
	copy(out, in)
	totalBytes := 0
	for i := range in {
		totalBytes += len(in[i].Data)
	}
	if totalBytes > 0 {
		slab := make([]byte, totalBytes)
		off := 0
		for i := range out {
			if n := len(in[i].Data); n > 0 {
				copy(slab[off:off+n], in[i].Data)
				out[i].Data = slab[off : off+n]
				off += n
			}
		}
	}
	return out
}

func (l *Log) GetEntity(ctx context.Context, entityType, entityID string) (EntityState, bool, error) {
	if err := l.ensureOpen(); err != nil {
		return EntityState{}, false, err
	}
	eType, eID := strings.TrimSpace(entityType), strings.TrimSpace(entityID)
	key := entityKey{entityType: eType, entityID: eID}
	l.entityCacheMu.RLock()
	gen := l.entityCacheGen
	if l.entityByKey != nil {
		if entry, hit := l.entityByKey[key]; hit {
			l.entityCacheMu.RUnlock()
			if !entry.ok {
				return EntityState{}, false, nil
			}
			return cloneEntityState(entry.state), true, nil
		}
	}
	l.entityCacheMu.RUnlock()
	var row *sql.Row
	if l.readStmts.getEntity != nil {
		row = l.readStmts.getEntity.QueryRowContext(ctx, eType, eID)
	} else {
		row = l.reader().QueryRowContext(ctx, sqlSelectEntityCols+` WHERE entity_type = ? AND entity_id = ?`, eType, eID)
	}
	st, err := scanEntityRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		l.entityCacheMu.Lock()
		if l.entityCacheGen == gen {
			if l.entityByKey == nil {
				l.entityByKey = make(map[entityKey]cachedEntityLookup)
			}
			l.entityByKey[key] = cachedEntityLookup{}
		}
		l.entityCacheMu.Unlock()
		return EntityState{}, false, nil
	}
	if err != nil {
		return EntityState{}, false, err
	}
	cached := cloneEntityState(st)
	l.entityCacheMu.Lock()
	if l.entityCacheGen == gen {
		if l.entityByKey == nil {
			l.entityByKey = make(map[entityKey]cachedEntityLookup)
		}
		l.entityByKey[key] = cachedEntityLookup{state: cached, ok: true}
	}
	l.entityCacheMu.Unlock()
	return st, true, nil
}
func (l *Log) ListEntities(ctx context.Context, entityType string, includeDeleted bool) ([]EntityState, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	eType := strings.TrimSpace(entityType)
	l.entityCacheMu.RLock()
	gen := l.entityCacheGen
	var cacheMap map[string][]EntityState
	if includeDeleted {
		cacheMap = l.entityListAll
	} else {
		cacheMap = l.entityListLive
	}
	if cacheMap != nil {
		if cached, hit := cacheMap[eType]; hit {
			l.entityCacheMu.RUnlock()
			return cloneEntityStateSlice(cached), nil
		}
	}
	l.entityCacheMu.RUnlock()
	var (
		rows *sql.Rows
		err  error
	)
	if includeDeleted && l.readStmts.listEntitiesAll != nil {
		rows, err = l.readStmts.listEntitiesAll.QueryContext(ctx, eType)
	} else if !includeDeleted && l.readStmts.listEntitiesLive != nil {
		rows, err = l.readStmts.listEntitiesLive.QueryContext(ctx, eType)
	} else {
		query := sqlSelectEntityCols + ` WHERE entity_type = ?`
		if !includeDeleted {
			query += ` AND deleted = 0`
		}
		query += ` ORDER BY entity_id ASC`
		rows, err = l.reader().QueryContext(ctx, query, eType)
	}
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
	if err := rows.Err(); err != nil {
		return out, err
	}
	snapshot := cloneEntityStateSlice(out)
	l.entityCacheMu.Lock()
	if l.entityCacheGen == gen {
		if includeDeleted {
			if l.entityListAll == nil {
				l.entityListAll = make(map[string][]EntityState)
			}
			l.entityListAll[eType] = snapshot
		} else {
			if l.entityListLive == nil {
				l.entityListLive = make(map[string][]EntityState)
			}
			l.entityListLive[eType] = snapshot
		}
	}
	l.entityCacheMu.Unlock()
	return out, nil
}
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
	zzIf(!includeResolved, func() { query += ` WHERE resolved = 0` })
	query += ` ORDER BY project_id ASC, conflict_id ASC`
	rows, err := l.reader().QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectConflict{}
	var exEv, inEv, exAuth, inAuth sql.RawBytes
	for rows.Next() {
		var c ProjectConflict
		var inHLCSeq int64
		var resolvedInt int
		if err := rows.Scan(&c.ConflictID, &c.ProjectID, &c.ExistingRoot, &c.IncomingRoot, &exEv, &inEv, &exAuth, &inAuth, &c.ExistingOrigin, &c.IncomingOrigin, &c.IncomingHLC.PhysicalMs, &inHLCSeq, &c.IncomingData, &resolvedInt, &c.CreatedMs); err != nil {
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
	rows, err := tx.QueryContext(
		ctx,
		`
		SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload
		FROM events
		WHERE kind LIKE 'bot.%'
		   OR kind LIKE 'project.%'
		   OR kind LIKE 'msg.%'
		   OR kind LIKE 'task.%'
		   OR kind LIKE 'compaction_block.%'
		ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
	`,
	)
	if err != nil {
		return err
	}
	bp := newBatchProjectorWithCap(tx, true, 64)
	bp.deferConflicts = true
	defer bp.Close()
	var (
		ev           Event
		idBytes      sql.RawBytes
		peerBytes    sql.RawBytes
		payloadBytes sql.RawBytes
		hlcSeq       int64
	)
	for rows.Next() {
		if err := rows.Scan(&idBytes, &ev.StreamID, &ev.HLC.PhysicalMs, &hlcSeq, &peerBytes, &ev.Kind, &payloadBytes); err != nil {
			_ = rows.Close()
			return err
		}
		if len(idBytes) != 32 || len(peerBytes) != 32 {
			_ = rows.Close()
			return fmt.Errorf("corrupt event key lengths: id=%d peer=%d", len(idBytes), len(peerBytes))
		}
		copy(ev.ID[:], idBytes)
		copy(ev.AuthorPeer[:], peerBytes)
		ev.HLC.Logical = uint32(hlcSeq)
		ev.HLC.Peer = ev.AuthorPeer
		ev.Payload = payloadBytes
		if _, err := bp.project(ctx, ev); err != nil {
			_ = rows.Close()
			return err
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if err := bp.flush(ctx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	l.invalidateEntityCache()
	return nil
}
