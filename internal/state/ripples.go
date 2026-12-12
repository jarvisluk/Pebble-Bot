package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	RippleStatusActive    = "active"
	RippleStatusPaused    = "paused"
	RippleStatusCompleted = "completed"
	RippleStatusCancelled = "cancelled"

	RippleAuthorCoordinator = "coordinator"
	RippleAuthorWorker      = "worker"
	RippleAuthorUser        = "user"
	RippleAuthorSystem      = "system"

	RipplePostKindBrief    = "brief"
	RipplePostKindUpdate   = "update"
	RipplePostKindQuestion = "question"
	RipplePostKindReview   = "review"
	RipplePostKindDecision = "decision"
	RipplePostKindSystem   = "system"

	DefaultRippleMaxTurns        = 80
	DefaultRippleStallTimeoutSec = 60
)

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
	TargetBranch       string      `json:"targetBranch,omitempty"`
	TargetWorktreePath string      `json:"targetWorktreePath,omitempty"`
	SetupCmd           string      `json:"setupCmd,omitempty"`
	CoordinatorReadSeq int64       `json:"coordinatorReadSeq,omitempty"`
	MaxTurns           int         `json:"maxTurns"`
	TotalTurns         int         `json:"totalTurns"`
	TotalCostUSD       float64     `json:"totalCostUsd"`
	StallTimeoutSec    int         `json:"stallTimeoutSec,omitempty"`
	CreatedAt          string      `json:"createdAt"`
	UpdatedAt          string      `json:"updatedAt"`
	FinishedAt         string      `json:"finishedAt,omitempty"`
	PostCount          int         `json:"postCount,omitempty"`
	ActiveCount        int         `json:"activeCount,omitempty"`
	WaitingCount       int         `json:"waitingCount,omitempty"`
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
}

type RippleListFilter struct {
	Status string
	Limit  int
}

type RipplePostFilter struct {
	AfterSeq int64
	UpToSeq  int64
	Limit    int
	Member   string
	Latest   bool
}

const rippleSelectCols = `
  id, bot_id, title, goal, status, workdir, device_id, project_id, workspace_id,
  repo_root, target_branch, target_worktree_path, setup_cmd, coordinator_read_seq,
  max_turns, total_turns, total_cost_usd, stall_timeout_sec, created_at, updated_at, finished_at
`

func scanRippleRow(scanner interface{ Scan(...any) error }) (Ripple, error) {
	var r Ripple
	err := scanner.Scan(
		&r.ID,
		&r.BotID,
		&r.Title,
		&r.Goal,
		&r.Status,
		&r.Workdir,
		&r.DeviceID,
		&r.ProjectID,
		&r.WorkspaceID,
		&r.RepoRoot,
		&r.TargetBranch,
		&r.TargetWorktreePath,
		&r.SetupCmd,
		&r.CoordinatorReadSeq,
		&r.MaxTurns,
		&r.TotalTurns,
		&r.TotalCostUSD,
		&r.StallTimeoutSec,
		&r.CreatedAt,
		&r.UpdatedAt,
		&r.FinishedAt,
	)
	if err != nil {
		return Ripple{}, err
	}
	return r, nil
}

func scanRipplePostRow(scanner interface{ Scan(...any) error }) (RipplePost, error) {
	var p RipplePost
	var mentionsJSON, attJSON string
	err := scanner.Scan(
		&p.Seq,
		&p.RippleID,
		&p.BotID,
		&p.AuthorKind,
		&p.AuthorID,
		&p.AuthorAlias,
		&mentionsJSON,
		&p.Kind,
		&p.Body,
		&attJSON,
		&p.Hop,
		&p.CreatedAt,
	)
	if err != nil {
		return RipplePost{}, err
	}
	p.Mentions = decodeStringSliceJSON(mentionsJSON)
	if attJSON != "" && attJSON != "{}" && attJSON != "null" {
		var m map[string]any
		if json.Unmarshal([]byte(attJSON), &m) == nil && len(m) > 0 {
			p.Attachments = m
		}
	}
	return p, nil
}

func (s *Store) CreateRipple(r Ripple) (Ripple, error) {
	if s == nil || s.db == nil {
		return r, errors.New("state store unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(r.ID) == "" {
		r.ID = fmt.Sprintf("rpl_%d_%d", time.Now().UTC().UnixMilli(), s.seq.Add(1))
	}
	if strings.TrimSpace(r.Status) == "" {
		r.Status = RippleStatusActive
	}
	if r.MaxTurns <= 0 {
		r.MaxTurns = DefaultRippleMaxTurns
	}
	if r.StallTimeoutSec <= 0 {
		r.StallTimeoutSec = DefaultRippleStallTimeoutSec
	}
	if strings.TrimSpace(r.CreatedAt) == "" {
		r.CreatedAt = now
	}
	if strings.TrimSpace(r.UpdatedAt) == "" {
		r.UpdatedAt = now
	}
	r.TotalCostUSD = roundCost(r.TotalCostUSD)

	_, err := s.db.Exec(`
		INSERT INTO ripples(`+rippleSelectCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		r.ID, r.BotID, r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID,
		r.RepoRoot, r.TargetBranch, r.TargetWorktreePath, r.SetupCmd, r.CoordinatorReadSeq,
		r.MaxTurns, r.TotalTurns, r.TotalCostUSD, r.StallTimeoutSec, r.CreatedAt, r.UpdatedAt, r.FinishedAt,
	)
	return r, err
}

func (s *Store) GetRipple(rippleID string) (Ripple, bool, error) {
	if s == nil || s.reader() == nil {
		return Ripple{}, false, errors.New("state store unavailable")
	}
	row := s.reader().QueryRow(`SELECT `+rippleSelectCols+` FROM ripples WHERE id = ?`, strings.TrimSpace(rippleID))
	r, err := scanRippleRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Ripple{}, false, nil
	}
	if err != nil {
		return Ripple{}, false, err
	}
	return r, true, nil
}

func (s *Store) UpdateRipple(r Ripple) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	r.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.TotalCostUSD = roundCost(r.TotalCostUSD)
	res, err := s.db.Exec(`
		UPDATE ripples
		SET title = ?, goal = ?, status = ?, workdir = ?, device_id = ?, project_id = ?, workspace_id = ?,
		    repo_root = ?, target_branch = ?, target_worktree_path = ?, setup_cmd = ?,
		    coordinator_read_seq = ?, max_turns = ?, total_turns = ?,
		    total_cost_usd = ?, stall_timeout_sec = ?, updated_at = ?, finished_at = ?
		WHERE id = ?
	`,
		r.Title, r.Goal, r.Status, r.Workdir, r.DeviceID, r.ProjectID, r.WorkspaceID,
		r.RepoRoot, r.TargetBranch, r.TargetWorktreePath, r.SetupCmd,
		r.CoordinatorReadSeq, r.MaxTurns, r.TotalTurns,
		r.TotalCostUSD, r.StallTimeoutSec, r.UpdatedAt, r.FinishedAt, r.ID,
	)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrRippleNotFound
	}
	return nil
}

func (s *Store) IncrementRippleStats(rippleID string, deltaTurns int, deltaCost float64) error {
	if s == nil || s.db == nil || strings.TrimSpace(rippleID) == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`
		UPDATE ripples
		SET total_turns = total_turns + ?,
		    total_cost_usd = ROUND(total_cost_usd + ?, 6),
		    updated_at = ?
		WHERE id = ?
	`, deltaTurns, deltaCost, now, strings.TrimSpace(rippleID))
	return err
}

func (s *Store) ListRipples(botID string, filter RippleListFilter) ([]Ripple, error) {
	if s == nil || s.reader() == nil {
		return []Ripple{}, nil
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	var where []string
	var args []any
	if b := strings.TrimSpace(botID); b != "" {
		where = append(where, "bot_id = ?")
		args = append(args, b)
	}
	if st := strings.TrimSpace(filter.Status); st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, limit)
	rows, err := s.reader().Query(`
		SELECT `+rippleSelectCols+`
		FROM ripples
		`+clause+`
		ORDER BY created_at DESC, rowid DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Ripple{}
	for rows.Next() {
		r, err := scanRippleRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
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
	defer rows.Close()

	out := []Ripple{}
	for rows.Next() {
		r, err := scanRippleRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListRippleMembers(rippleID string) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	rows, err := s.reader().Query(`
		SELECT `+botTaskSelectCols+`
		FROM bot_tasks
		WHERE ripple_id = ?
		ORDER BY created_at ASC, rowid ASC
	`, strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []BotTask{}
	for rows.Next() {
		t, err := scanBotTaskRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetRippleMemberByAlias(rippleID, alias string) (BotTask, bool, error) {
	if s == nil || s.reader() == nil {
		return BotTask{}, false, errors.New("state store unavailable")
	}
	row := s.reader().QueryRow(`
		SELECT `+botTaskSelectCols+`
		FROM bot_tasks
		WHERE ripple_id = ? AND LOWER(alias) = LOWER(?)
		ORDER BY rowid DESC
		LIMIT 1
	`, strings.TrimSpace(rippleID), strings.TrimSpace(alias))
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
	if strings.TrimSpace(p.CreatedAt) == "" {
		p.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(p.AuthorKind) == "" {
		p.AuthorKind = RippleAuthorWorker
	}
	if strings.TrimSpace(p.Kind) == "" {
		p.Kind = RipplePostKindUpdate
	}
	attJSON := "{}"
	if len(p.Attachments) > 0 {
		if b, err := json.Marshal(p.Attachments); err == nil {
			attJSON = string(b)
		}
	}
	res, err := s.db.Exec(`
		INSERT INTO ripple_posts(
			ripple_id, bot_id, author_kind, author_id, author_alias,
			mentions_json, kind, body, attachments_json, hop, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		strings.TrimSpace(p.RippleID),
		strings.TrimSpace(p.BotID),
		p.AuthorKind,
		strings.TrimSpace(p.AuthorID),
		strings.TrimSpace(p.AuthorAlias),
		encodeStringSliceJSON(p.Mentions),
		p.Kind,
		p.Body,
		attJSON,
		p.Hop,
		p.CreatedAt,
	)
	if err != nil {
		return p, err
	}
	seq, _ := res.LastInsertId()
	p.Seq = seq
	_, _ = s.db.Exec(`UPDATE ripples SET updated_at = ? WHERE id = ?`, p.CreatedAt, strings.TrimSpace(p.RippleID))
	return p, nil
}

func (s *Store) ListRipplePosts(rippleID string, filter RipplePostFilter) ([]RipplePost, error) {
	if s == nil || s.reader() == nil {
		return []RipplePost{}, nil
	}
	if filter.UpToSeq > 0 && filter.UpToSeq <= filter.AfterSeq {
		return []RipplePost{}, nil
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	where := "ripple_id = ? AND seq > ?"
	args := []any{strings.TrimSpace(rippleID), filter.AfterSeq}
	if filter.UpToSeq > 0 {
		where += " AND seq <= ?"
		args = append(args, filter.UpToSeq)
	}
	order := "ASC"
	if filter.Latest {
		order = "DESC"
	}
	args = append(args, limit)
	rows, err := s.reader().Query(`
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at
		FROM ripple_posts
		WHERE `+where+`
		ORDER BY seq `+order+`
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	memberFilter := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(filter.Member, "@")))
	out := []RipplePost{}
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
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	if upToSeq > 0 && upToSeq <= afterSeq {
		return 0, nil
	}
	var n int
	var err error
	if upToSeq > 0 {
		err = s.reader().QueryRow(
			`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ? AND seq > ? AND seq <= ?`,
			strings.TrimSpace(rippleID), afterSeq, upToSeq,
		).Scan(&n)
	} else {
		err = s.reader().QueryRow(
			`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ? AND seq > ?`,
			strings.TrimSpace(rippleID), afterSeq,
		).Scan(&n)
	}
	return n, err
}

func (s *Store) CountRipplePosts(rippleID string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ?`, strings.TrimSpace(rippleID)).Scan(&n)
	return n, err
}

func (s *Store) LatestRipplePost(rippleID string) (*RipplePost, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	row := s.reader().QueryRow(`
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at
		FROM ripple_posts
		WHERE ripple_id = ?
		ORDER BY seq DESC
		LIMIT 1
	`, strings.TrimSpace(rippleID))
	p, err := scanRipplePostRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}
