package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"bot-hub/internal/pebbleapi"
)

type healthIssueDTO struct {
	Severity string `json:"severity"`
	Kind     string `json:"kind"`
	Code     string `json:"code"`
	BotID    string `json:"botId,omitempty"`
	TargetID string `json:"targetId,omitempty"`
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
}

type healthReportDTO struct {
	Healthy bool             `json:"healthy"`
	Issues  []healthIssueDTO `json:"issues"`
}

func runHealthCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("health", stderr, &co)
	onlyIssues := fs.Bool("only-issues", false, "print nothing when healthy, or deterministic sorted issue lines when unhealthy")
	jsonOut := fs.Bool("json", false, "print full structured health report JSON (default)")
	stuckSec := fs.Int("stuck-sec", 0, "threshold in seconds for stuck busy lanes and tasks (default 900, min 60)")
	noHarnesses := fs.Bool("no-harnesses", false, "skip harness installation and authentication checks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *stuckSec < 0 {
		return errors.New("--stuck-sec must be >= 0")
	}

	opts := pebbleapi.HealthOptions{
		StuckSec: *stuckSec,
	}
	if *noHarnesses {
		v := false
		opts.CheckHarnesses = &v
	}

	c := resolveClient(co, cwd)
	body, err := c.Health(ctx, opts)
	if err != nil {
		return err
	}

	if !*onlyIssues {
		return writeJSONOut(stdout, body)
	}

	var report healthReportDTO
	if err := json.Unmarshal(body, &report); err != nil {
		return fmt.Errorf("parse health report: %w", err)
	}
	if report.Healthy && len(report.Issues) == 0 {
		return nil
	}
	if len(report.Issues) == 0 {
		return nil
	}

	sortHealthIssueDTOs(report.Issues)
	if *jsonOut {
		raw, err := json.Marshal(report.Issues)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	}
	for _, iss := range report.Issues {
		if _, err := fmt.Fprintln(stdout, formatHealthIssueLine(iss)); err != nil {
			return err
		}
	}
	return nil
}

func healthIssueSeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "error":
		return 0
	case "warn":
		return 1
	default:
		return 2
	}
}

func sortHealthIssueDTOs(issues []healthIssueDTO) {
	sort.Slice(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		if ra, rb := healthIssueSeverityRank(a.Severity), healthIssueSeverityRank(b.Severity); ra != rb {
			return ra < rb
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.BotID != b.BotID {
			return a.BotID < b.BotID
		}
		if a.TargetID != b.TargetID {
			return a.TargetID < b.TargetID
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
}

func formatHealthIssueLine(iss healthIssueDTO) string {
	var b strings.Builder
	sev := strings.TrimSpace(iss.Severity)
	if sev == "" {
		sev = "error"
	}
	b.WriteByte('[')
	b.WriteString(sev)
	b.WriteString("] ")
	code := strings.TrimSpace(iss.Code)
	if code == "" {
		code = strings.TrimSpace(iss.Kind)
	}
	b.WriteString(code)
	if botID := strings.TrimSpace(iss.BotID); botID != "" {
		b.WriteString(" bot=")
		b.WriteString(botID)
	}
	if targetID := strings.TrimSpace(iss.TargetID); targetID != "" {
		b.WriteString(" target=")
		b.WriteString(targetID)
	}
	if msg := strings.Join(strings.Fields(strings.TrimSpace(iss.Message)), " "); msg != "" {
		b.WriteString(": ")
		b.WriteString(msg)
	}
	return b.String()
}
