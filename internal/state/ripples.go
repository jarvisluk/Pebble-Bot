package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const RippleStatusActive, RippleStatusPaused, RippleStatusCompleted, RippleStatusCancelled, RippleAuthorCoordinator, RippleAuthorWorker, RippleAuthorUser, RippleAuthorSystem, RipplePostKindBrief, RipplePostKindUpdate, RipplePostKindQuestion, RipplePostKindReview = "active", "paused", "completed", "cancelled", "coordinator", "worker", "user", "system", "brief", "update", "question", "review"
const RipplePostKindDecision, RipplePostKindSystem, DefaultRippleMaxTurns, DefaultRippleStallTimeoutSec = "decision", "system", 80, 60

var ErrRippleNotFound = errors.New("ripple not found")

func IsRippleTerminalStatus(status string) bool {
	switch status {
	case RippleStatusCompleted, RippleStatusCancelled:
		return true
	default:
		return false
	}
}

type Ripple struct {
	ID                 string      `json:"id"`
	BotID              string      `json:"botId"`
	Title              string      `json:"title"`
	Goal               string      `json:"goal"`
	Status             string      `json:"status"`
	Workdir            string      `json:"workdir,omitempty"`
	DeviceID           string      `json:"deviceId,omitempty"`
	ProjectID          string      `json:"projectId,omitempty"`
	WorkspaceID        string      `json:"workspaceId,omitempty"`
	RepoRoot           string      `json:"repoRoot,omitempty"`
	BaseRef            string      `json:"baseRef,omitempty"`
	TargetBranch       string      `json:"targetBranch,omitempty"`
	TargetWorktreePath string      `json:"targetWorktreePath,omitempty"`
	LandToMain         bool        `json:"landToMain,omitempty"`
	SetupCmd           string      `json:"setupCmd,omitempty"`
	CoordinatorReadSeq int64       `json:"coordinatorReadSeq,omitempty"`
	MaxTurns           int         `json:"maxTurns"`
	TotalTurns         int         `json:"totalTurns"`
	TotalCostUSD       float64     `json:"totalCostUsd"`
	StallTimeoutSec    int         `json:"stallTimeoutSec,omitempty"`
	CreatedAt          string      `json:"createdAt"`
	UpdatedAt          string      `json:"updatedAt"`
	FinishedAt         string      `json:"finishedAt,omitempty"`
	OriginHost         string      `json:"originHost,omitempty"`
	PostCount          int         `json:"postCount,omitempty"`
	ActiveCount        int         `json:"activeCount,omitempty"`
	WaitingCount       int         `json:"waitingCount,omitempty"`
	WaitingDepsCount   int         `json:"waitingDepsCount,omitempty"`
	PausedCount        int         `json:"pausedCount,omitempty"`
	RetiredCount       int         `json:"retiredCount,omitempty"`
	LatestPost         *RipplePost `json:"latestPost,omitempty"`
	Members            []BotTask   `json:"members,omitempty"`
}
type RipplePost struct {
	Seq         int64          `json:"seq"`
	RippleID    string         `json:"rippleId"`
	BotID       string         `json:"botId"`
	AuthorKind  string         `json:"authorKind"`
	AuthorID    string         `json:"authorId,omitempty"`
	AuthorAlias string         `json:"authorAlias"`
	Mentions    []string       `json:"mentions,omitempty"`
	Kind        string         `json:"kind"`
	Body        string         `json:"body"`
	Attachments map[string]any `json:"attachments,omitempty"`
	Hop         int            `json:"hop,omitempty"`
	CreatedAt   string         `json:"createdAt"`
	OriginHost  string         `json:"originHost,omitempty"`
	PostUID     string         `json:"postUid,omitempty"`
}
type RippleListFilter struct {
	Status string
	Limit  int
}
type RipplePostFilter struct {
	AfterSeq, UpToSeq int64
	Limit             int
	Member            string
	Latest            bool
}

const rippleSelectCols = `
  id, bot_id, title, goal, status, workdir, device_id, project_id, workspace_id,
  repo_root, base_ref, target_branch, target_worktree_path, land_to_main, setup_cmd, coordinator_read_seq,
  max_turns, total_turns, total_cost_usd, stall_timeout_sec, created_at, updated_at, finished_at, origin_host
`

func scanRippleRow(scanner rowScanner) (Ripple, error) {
	var r Ripple
	var landToMain int
	if err := scanner.Scan(&r.ID, &r.BotID, &r.Title, &r.Goal, &r.Status, &r.Workdir, &r.DeviceID, &r.ProjectID, &r.WorkspaceID, &r.RepoRoot, &r.BaseRef, &r.TargetBranch, &r.TargetWorktreePath, &landToMain, &r.SetupCmd, &r.CoordinatorReadSeq, &r.MaxTurns, &r.TotalTurns, &r.TotalCostUSD, &r.StallTimeoutSec, &r.CreatedAt, &r.UpdatedAt, &r.FinishedAt, &r.OriginHost); err != nil {
		return Ripple{}, err
	}
	r.LandToMain = landToMain != 0
	return r, nil
}
func scanRipplePostRow(scanner rowScanner) (RipplePost, error) {
	var p RipplePost
	var mentionsJSON, attJSON string
	if err := scanner.Scan(&p.Seq, &p.RippleID, &p.BotID, &p.AuthorKind, &p.AuthorID, &p.AuthorAlias, &mentionsJSON, &p.Kind, &p.Body, &attJSON, &p.Hop, &p.CreatedAt, &p.OriginHost, &p.PostUID); err != nil {
		return RipplePost{}, err
	}
	if p.Mentions = decodeStringSliceJSON(mentionsJSON); attJSON != "" && attJSON != "{}" && attJSON != "null" {
		var m map[string]any
		zzIf(json.Unmarshal([]byte(attJSON), &m) == nil && len(m) > 0, func() { p.Attachments = m })
	}
	return p, nil
}
func (s *Store) CreateRipple(r Ripple) (Ripple, error) {
	if s == nil || s.db == nil {
		return r, errors.New("state store unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	zzIf(strings.TrimSpace(r.ID) == "", func() { r.ID = fmt.Sprintf("rpl_%d_%d", time.Now().UTC().UnixMilli(), s.seq.Add(1)) })
	zzIf(strings.TrimSpace(r.Status) == "", func() { r.Status = RippleStatusActive })
	zzIf(r.MaxTurns <= 0, func() { r.MaxTurns = DefaultRippleMaxTurns })
	zzIf(r.StallTimeoutSec <= 0, func() { r.StallTimeoutSec = DefaultRippleStallTimeoutSec })
	zzIf(strings.TrimSpace(r.CreatedAt) == "", func() { r.CreatedAt = now })
	zzIf(strings.TrimSpace(r.UpdatedAt) == "", func() { r.UpdatedAt = now })
	r.TotalCostUSD = roundCost(r.TotalCostUSD)
	r.OriginHost = strings.TrimSpace(r.OriginHost)
	var err error
	if st := s.getLazyStmt(lazyStmtCreateRipple); st != nil {
		_, err = st.Exec(
			r.ID, r.BotID, r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID, r.RepoRoot, r.BaseRef, r.TargetBranch, r.TargetWorktreePath, boolToInt(r.LandToMain), r.SetupCmd, r.CoordinatorReadSeq, r.MaxTurns, r.TotalTurns, r.TotalCostUSD, r.StallTimeoutSec, r.CreatedAt, r.UpdatedAt, r.FinishedAt, r.OriginHost,
		)
	} else {
		_, err = s.db.Exec(
			`
		INSERT INTO ripples(`+rippleSelectCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
			r.ID, r.BotID, r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID, r.RepoRoot, r.BaseRef, r.TargetBranch, r.TargetWorktreePath, boolToInt(r.LandToMain), r.SetupCmd, r.CoordinatorReadSeq, r.MaxTurns, r.TotalTurns, r.TotalCostUSD, r.StallTimeoutSec, r.CreatedAt, r.UpdatedAt, r.FinishedAt, r.OriginHost,
		)
	}
	if err == nil {
		s.rippleByIDCache.bump()
		s.rippleListCache.bump()
	}
	return r, err
}
func (s *Store) GetRipple(rippleID string) (Ripple, bool, error) {
	if s == nil || s.reader() == nil {
		return Ripple{}, false, errors.New("state store unavailable")
	}
	rid := strings.TrimSpace(rippleID)
	if cached, ver, hit := s.rippleByIDCache.get(rid); hit {
		return cached.val, cached.ok, nil
	} else {
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtGetRipple); st != nil {
			row = st.QueryRow(rid)
		} else {
			row = s.reader().QueryRow(`SELECT `+rippleSelectCols+` FROM ripples WHERE id = ?`, rid)
		}
		r, err := scanRippleRow(row)
		if errors.Is(err, sql.ErrNoRows) {
			s.rippleByIDCache.put(rid, ver, optVal[Ripple]{}, 256)
			return Ripple{}, false, nil
		}
		if err != nil {
			return Ripple{}, false, err
		}
		s.rippleByIDCache.put(rid, ver, optVal[Ripple]{val: r, ok: true}, 256)
		return r, true, nil
	}
}
func (s *Store) UpdateRipple(r Ripple) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	r.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.TotalCostUSD = roundCost(r.TotalCostUSD)
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateRipple); st != nil {
		res, err = st.Exec(
			r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID, r.RepoRoot, r.BaseRef, r.TargetBranch, r.TargetWorktreePath, boolToInt(r.LandToMain), r.SetupCmd, r.CoordinatorReadSeq, r.MaxTurns, r.TotalTurns, r.TotalCostUSD, r.StallTimeoutSec, r.UpdatedAt, r.FinishedAt, r.ID,
		)
	} else {
		res, err = s.db.Exec(
			`
			UPDATE ripples
			SET title = ?, goal = ?, status = ?, workdir = ?, device_id = ?, project_id = ?, workspace_id = ?,
			    repo_root = ?, base_ref = ?, target_branch = ?, target_worktree_path = ?, land_to_main = ?, setup_cmd = ?,
			    coordinator_read_seq = ?, max_turns = ?, total_turns = ?,
			    total_cost_usd = ?, stall_timeout_sec = ?, updated_at = ?, finished_at = ?
			WHERE id = ?
		`,
			r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID, r.RepoRoot, r.BaseRef, r.TargetBranch, r.TargetWorktreePath, boolToInt(r.LandToMain), r.SetupCmd, r.CoordinatorReadSeq, r.MaxTurns, r.TotalTurns, r.TotalCostUSD, r.StallTimeoutSec, r.UpdatedAt, r.FinishedAt, r.ID,
		)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrRippleNotFound
	}
	s.rippleByIDCache.bump()
	s.rippleListCache.bump()
	return nil
}
func (s *Store) DeleteRipple(rippleID string) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	rid := strings.TrimSpace(rippleID)
	if rid == "" {
		return nil
	}
	_, _ = s.db.Exec(`DELETE FROM ripple_posts WHERE ripple_id = ?`, rid)
	_, err := s.db.Exec(`DELETE FROM ripples WHERE id = ?`, rid)
	if err == nil {
		s.rippleByIDCache.bump()
		s.rippleListCache.bump()
		s.ripplePostCountCache.bump()
		s.rippleLatestPostCache.bump()
		s.rippleMembersCache.bump()
	}
	return err
}
func (s *Store) IncrementRippleStats(rippleID string, deltaTurns int, deltaCost float64) error {
	if s == nil || s.db == nil || strings.TrimSpace(rippleID) == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var err error
	if st := s.getLazyStmt(lazyStmtIncrementRippleStats); st != nil {
		_, err = st.Exec(deltaTurns, deltaCost, now, strings.TrimSpace(rippleID))
	} else {
		_, err = s.db.Exec(
			`
			UPDATE ripples
			SET total_turns = total_turns + ?,
			    total_cost_usd = ROUND(total_cost_usd + ?, 6),
			    updated_at = ?
			WHERE id = ?
		`,
			deltaTurns, deltaCost, now, strings.TrimSpace(rippleID),
		)
	}
	if err == nil {
		s.rippleByIDCache.bump()
		s.rippleListCache.bump()
	}
	return err
}
func (s *Store) ListRipples(botID string, filter RippleListFilter) ([]Ripple, error) {
	if s == nil || s.reader() == nil {
		return []Ripple{}, nil
	}
	limit := filter.Limit
	zzIf(limit <= 0, func() { limit = 30 })
	limit = min(limit, 200)
	b := strings.TrimSpace(botID)
	st := strings.TrimSpace(filter.Status)
	key := rippleListCacheKey{botID: b, status: st, limit: limit}
	cached, ver, hit := s.rippleListCache.get(key)
	if hit {
		if len(cached) == 0 {
			return []Ripple{}, nil
		}
		out := make([]Ripple, len(cached))
		copy(out, cached)
		return out, nil
	}
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case b != "" && st != "":
		if ps := s.getLazyStmt(lazyStmtListRipplesByBotStatus); ps != nil {
			rows, err = ps.Query(b, st, limit)
		} else {
			rows, err = s.reader().Query(`SELECT `+rippleSelectCols+` FROM ripples WHERE bot_id = ? AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, b, st, limit)
		}
	case b != "":
		if ps := s.getLazyStmt(lazyStmtListRipplesByBot); ps != nil {
			rows, err = ps.Query(b, limit)
		} else {
			rows, err = s.reader().Query(`SELECT `+rippleSelectCols+` FROM ripples WHERE bot_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, b, limit)
		}
	case st != "":
		if ps := s.getLazyStmt(lazyStmtListRipplesByStatus); ps != nil {
			rows, err = ps.Query(st, limit)
		} else {
			rows, err = s.reader().Query(`SELECT `+rippleSelectCols+` FROM ripples WHERE status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, st, limit)
		}
	default:
		if ps := s.getLazyStmt(lazyStmtListRipplesAll); ps != nil {
			rows, err = ps.Query(limit)
		} else {
			rows, err = s.reader().Query(`SELECT `+rippleSelectCols+` FROM ripples ORDER BY created_at DESC, rowid DESC LIMIT ?`, limit)
		}
	}
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, scanRippleRow, 8)
	if err != nil {
		return nil, err
	}
	s.rippleListCache.put(key, ver, cloneRipples(out), 128)
	return out, nil
}
func (s *Store) ListRipplesWithTargetWorktree() ([]Ripple, error) {
	if s == nil || s.reader() == nil {
		return []Ripple{}, nil
	}
	rows, err := s.reader().Query(`
		SELECT ` + rippleSelectCols + `
		FROM ripples
		WHERE target_branch != '' OR target_worktree_path != ''
		ORDER BY created_at DESC, rowid DESC
	`)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanRippleRow, 8)
}
func (s *Store) ListRippleMembers(rippleID string) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	rid := strings.TrimSpace(rippleID)
	cached, ver, hit := s.rippleMembersCache.get(rid)
	if hit {
		return cloneBotTasks(cached), nil
	}
	var (
		rows *sql.Rows
		err  error
	)
	if st := s.getLazyStmt(lazyStmtListRippleMembers); st != nil {
		rows, err = st.Query(rid)
	} else {
		rows, err = s.reader().Query(
			`
			SELECT `+botTaskSelectCols+`
			FROM bot_tasks
			WHERE ripple_id = ?
			ORDER BY created_at ASC, rowid ASC
		`,
			rid,
		)
	}
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, scanBotTaskRow, 8)
	if err != nil {
		return nil, err
	}
	s.rippleMembersCache.put(rid, ver, cloneBotTasks(out), 128)
	return out, nil
}
func (s *Store) GetRippleMemberByAlias(rippleID, alias string) (BotTask, bool, error) {
	if s == nil || s.reader() == nil {
		return BotTask{}, false, errors.New("state store unavailable")
	}
	rid, al := strings.TrimSpace(rippleID), strings.TrimSpace(alias)
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetRippleMemberByAlias); st != nil {
		row = st.QueryRow(rid, al)
	} else {
		row = s.reader().QueryRow(
			`
			SELECT `+botTaskSelectCols+`
			FROM bot_tasks
			WHERE ripple_id = ? AND LOWER(alias) = LOWER(?)
			ORDER BY rowid DESC
			LIMIT 1
		`,
			rid, al,
		)
	}
	t, err := scanBotTaskRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return BotTask{}, false, nil
	}
	if err != nil {
		return BotTask{}, false, err
	}
	return t, true, nil
}
func (s *Store) AppendRipplePost(p RipplePost) (RipplePost, error) {
	if s == nil || s.db == nil {
		return p, errors.New("state store unavailable")
	}
	zzIf(strings.TrimSpace(p.CreatedAt) == "", func() { p.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano) })
	zzIf(strings.TrimSpace(p.AuthorKind) == "", func() { p.AuthorKind = RippleAuthorWorker })
	zzIf(strings.TrimSpace(p.Kind) == "", func() { p.Kind = RipplePostKindUpdate })
	attJSON := "{}"
	if len(p.Attachments) > 0 {
		if b, err := json.Marshal(p.Attachments); err == nil {
			attJSON = string(b)
		}
	}
	rid := strings.TrimSpace(p.RippleID)
	p.OriginHost = strings.TrimSpace(p.OriginHost)
	if strings.TrimSpace(p.PostUID) == "" {
		p.PostUID = formatTimedSeqID("rpost_", s.seq.Add(1))
	}
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtInsertRipplePost); st != nil {
		res, err = st.Exec(
			rid, strings.TrimSpace(p.BotID), p.AuthorKind, strings.TrimSpace(p.AuthorID), strings.TrimSpace(p.AuthorAlias), encodeStringSliceJSON(p.Mentions), p.Kind, p.Body, attJSON, p.Hop, p.CreatedAt, p.OriginHost, p.PostUID,
		)
	} else {
		res, err = s.db.Exec(
			`
			INSERT INTO ripple_posts(
				ripple_id, bot_id, author_kind, author_id, author_alias,
				mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			rid, strings.TrimSpace(p.BotID), p.AuthorKind, strings.TrimSpace(p.AuthorID), strings.TrimSpace(p.AuthorAlias), encodeStringSliceJSON(p.Mentions), p.Kind, p.Body, attJSON, p.Hop, p.CreatedAt, p.OriginHost, p.PostUID,
		)
	}
	if err != nil {
		return p, err
	}
	seq, _ := res.LastInsertId()
	p.Seq = seq
	if st := s.getLazyStmt(lazyStmtTouchRippleUpdatedAt); st != nil {
		_, _ = st.Exec(p.CreatedAt, rid)
	} else {
		_, _ = s.db.Exec(`UPDATE ripples SET updated_at = ? WHERE id = ?`, p.CreatedAt, rid)
	}
	s.rippleByIDCache.bump()
	s.rippleListCache.bump()
	s.ripplePostCountCache.bump()
	s.rippleLatestPostCache.bump()
	return p, nil
}
func (s *Store) ListRipplePosts(rippleID string, filter RipplePostFilter) ([]RipplePost, error) {
	if s == nil || s.reader() == nil || filter.UpToSeq > 0 && filter.UpToSeq <= filter.AfterSeq {
		return []RipplePost{}, nil
	}
	limit := filter.Limit
	zzIf(limit <= 0, func() { limit = 200 })
	limit = min(limit, 1000)
	rid := strings.TrimSpace(rippleID)
	var (
		rows *sql.Rows
		err  error
	)
	var st *sql.Stmt
	if filter.UpToSeq <= 0 {
		if !filter.Latest {
			st = s.getLazyStmt(lazyStmtListRipplePostsAsc)
		} else {
			st = s.getLazyStmt(lazyStmtListRipplePostsDesc)
		}
	}
	if st != nil {
		rows, err = st.Query(rid, filter.AfterSeq, limit)
	} else {
		where, args := "ripple_id = ? AND seq > ?", []any{rid, filter.AfterSeq}
		if filter.UpToSeq > 0 {
			where += " AND seq <= ?"
			args = append(args, filter.UpToSeq)
		}
		order := zzPick(filter.Latest, "DESC", "ASC")
		args = append(args, limit)
		rows, err = s.reader().Query(
			`
			SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
			       mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
			FROM ripple_posts
			WHERE `+where+`
			ORDER BY seq `+order+`
			LIMIT ?
		`,
			args...,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	memberFilter := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(filter.Member, "@")))
	out := make([]RipplePost, 0, min(limit, 64))
	for rows.Next() {
		p, err := scanRipplePostRow(rows)
		if err != nil {
			return nil, err
		}
		if memberFilter != "" {
			matched := strings.EqualFold(p.AuthorAlias, memberFilter)
			if !matched {
				for _, m := range p.Mentions {
					if strings.EqualFold(m, memberFilter) || strings.EqualFold(m, "all") {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if filter.Latest && len(out) > 1 {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}
func (s *Store) CountRipplePostsInRange(rippleID string, afterSeq, upToSeq int64) (int, error) {
	if s == nil || s.reader() == nil || upToSeq > 0 && upToSeq <= afterSeq {
		return 0, nil
	}
	var n int
	var err error
	if upToSeq > 0 {
		err = s.reader().QueryRow(`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ? AND seq > ? AND seq <= ?`, strings.TrimSpace(rippleID), afterSeq, upToSeq).Scan(&n)
	} else {
		err = s.reader().QueryRow(`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ? AND seq > ?`, strings.TrimSpace(rippleID), afterSeq).Scan(&n)
	}
	return n, err
}
func (s *Store) CountRipplePosts(rippleID string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	rid := strings.TrimSpace(rippleID)
	if cached, ver, hit := s.ripplePostCountCache.get(rid); hit {
		return cached, nil
	} else {
		var n int
		var err error
		if st := s.getLazyStmt(lazyStmtCountRipplePosts); st != nil {
			err = st.QueryRow(rid).Scan(&n)
		} else {
			err = s.reader().QueryRow(`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ?`, rid).Scan(&n)
		}
		if err != nil {
			return n, err
		}
		s.ripplePostCountCache.put(rid, ver, n, 256)
		return n, nil
	}
}
func (s *Store) LatestRipplePost(rippleID string) (*RipplePost, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rid := strings.TrimSpace(rippleID)
	if cached, ver, hit := s.rippleLatestPostCache.get(rid); hit {
		return cloneRipplePost(cached), nil
	} else {
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtLatestRipplePost); st != nil {
			row = st.QueryRow(rid)
		} else {
			row = s.reader().QueryRow(
				`
				SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
				       mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
				FROM ripple_posts
				WHERE ripple_id = ?
				ORDER BY seq DESC
				LIMIT 1
			`,
				rid,
			)
		}
		p, err := scanRipplePostRow(row)
		if errors.Is(err, sql.ErrNoRows) {
			s.rippleLatestPostCache.put(rid, ver, nil, 256)
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		s.rippleLatestPostCache.put(rid, ver, cloneRipplePost(&p), 256)
		return &p, nil
	}
}
