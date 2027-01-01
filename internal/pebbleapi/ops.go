package pebbleapi

import (
	"bot-hub/internal/node"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type NodeExecRequest struct {
	NodeID, Command, Cwd string
	TimeoutSec           int
}
type NodeFileRequest struct {
	NodeID, Op, Path, Content string
	Append                    bool
}
type DesktopTaskRequest struct {
	Goal, Mode, NodeID, App string
	TimeoutSec              int
	Async                   bool
	Delivery                string
}
type DesktopTakeoverRequest struct {
	Reason, NodeID, App, TaskID, DeviceID string
	TimeoutSec                            int
	Async                                 bool
}
type DesktopTakeoverRevokeRequest struct {
	Instruction string
	TaskID      string
	TakeoverID  string
}
type HealthOptions struct {
	StuckSec       int
	CheckHarnesses *bool
}

func (c *Client) Health(ctx context.Context, opts HealthOptions) ([]byte, error) {
	if err := c.Check(CapBotRead, "health"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/health")
	if opts.CheckHarnesses != nil {
		if *opts.CheckHarnesses {
			qb.Add("checkHarnesses", "1")
		} else {
			qb.Add("checkHarnesses", "0")
		}
	}
	qb.AddInt("stuckSec", opts.StuckSec)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) GetSettings(ctx context.Context, fresh bool) ([]byte, error) {
	if err := c.Check(CapSettingsRead, "settings get"); err != nil {
		return nil, err
	}
	apiPath := "/api/settings"
	if fresh {
		apiPath += "?fresh=1"
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) GetHostSettings(ctx context.Context, peerID string) ([]byte, error) {
	if err := c.Check(CapSettingsRead, "settings get --host"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/host/settings")
	if p := strings.TrimSpace(peerID); p != "" && !strings.EqualFold(p, "local") {
		qb.Add("peerId", p)
	}
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) ListModels(ctx context.Context, harnessName string) ([]byte, error) {
	if err := c.Check(CapSettingsRead, "settings models"); err != nil {
		return nil, err
	}
	targetHarness := strings.TrimSpace(harnessName)
	if targetHarness == "" && c.selfBotID != "" {
		if botBody, err := c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(c.selfBotID), nil); err == nil {
			var botDoc struct {
				Harness string `json:"harness"`
			}
			if json.Unmarshal(botBody, &botDoc) == nil && strings.TrimSpace(botDoc.Harness) != "" {
				targetHarness = strings.TrimSpace(botDoc.Harness)
			}
		}
	}
	if targetHarness == "" {
		if sBody, err := c.DoJSON(ctx, http.MethodGet, "/api/settings", nil); err == nil {
			var sDoc struct {
				DefaultHarness string `json:"defaultHarness"`
			}
			if json.Unmarshal(sBody, &sDoc) == nil && strings.TrimSpace(sDoc.DefaultHarness) != "" {
				targetHarness = strings.TrimSpace(sDoc.DefaultHarness)
			}
		}
	}
	targetHarness = cmp.Or(targetHarness, "opencode")
	qb := newQueryPathBuilder("/api/models")
	qb.Add("harness", targetHarness)
	body, err := c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
	if err != nil {
		return nil, err
	}
	var mDoc struct {
		Models     []string          `json:"models"`
		ModelNames map[string]string `json:"modelNames,omitempty"`
	}
	if err := json.Unmarshal(body, &mDoc); err != nil {
		return body, nil
	}
	zzSet(mDoc.Models == nil, &mDoc.Models, []string{})
	return json.Marshal(struct {
		Harness    string            `json:"harness"`
		Models     []string          `json:"models"`
		ModelNames map[string]string `json:"modelNames,omitempty"`
	}{Harness: targetHarness, Models: mDoc.Models, ModelNames: mDoc.ModelNames})
}
func (c *Client) UpdateSettings(ctx context.Context, payload map[string]any, validate, dryRun bool) ([]byte, error) {
	if dryRun {
		if err := c.Check(CapSettingsRead, "settings set --dry-run"); err != nil {
			return nil, err
		}
	} else {
		if err := c.Check(CapSettingsMutate, "settings set"); err != nil {
			return nil, err
		}
	}
	apiPath := AppendValidateDryRunQuery("/api/settings", validate, dryRun)
	return c.DoJSON(ctx, http.MethodPatch, apiPath, payload)
}
func (c *Client) ListConfigSnapshots(ctx context.Context, limit int) ([]byte, error) {
	if err := c.Check(CapSettingsRead, "settings snapshots"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/config/snapshots")
	if limit > 0 {
		qb.AddInt("limit", limit)
	}
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) CreateConfigSnapshot(ctx context.Context, note string) ([]byte, error) {
	if err := c.Check(CapSettingsMutate, "settings snapshot"); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if n := strings.TrimSpace(note); n != "" {
		payload["note"] = n
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/config/snapshots", payload)
}
func (c *Client) DiffConfigSnapshot(ctx context.Context, rev string) ([]byte, error) {
	if err := c.Check(CapSettingsRead, "settings diff"); err != nil {
		return nil, err
	}
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return nil, errors.New("snapshot rev is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/config/snapshots/"+url.PathEscape(rev)+"/diff", nil)
}
func (c *Client) RollbackConfigSnapshot(ctx context.Context, rev string, dryRun bool, botIDs []string) ([]byte, error) {
	if dryRun {
		if err := c.Check(CapSettingsRead, "settings rollback --dry-run"); err != nil {
			return nil, err
		}
	} else {
		if err := c.Check(CapSettingsMutate, "settings rollback"); err != nil {
			return nil, err
		}
	}
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return nil, errors.New("snapshot rev is required")
	}
	payload := map[string]any{"dryRun": dryRun}
	if len(botIDs) > 0 {
		payload["botIds"] = botIDs
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/config/snapshots/"+url.PathEscape(rev)+"/rollback", payload)
}
func (c *Client) ListRoutines(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapRoutineRead, "routine list"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/routines", nil)
}
func (c *Client) UpsertRoutine(ctx context.Context, botID string, payload map[string]any) ([]byte, error) {
	if err := c.Check(CapRoutineMutate, "routine upsert"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/routines?upsert=1", payload)
}
func (c *Client) DeleteRoutine(ctx context.Context, botID, routineID string) ([]byte, error) {
	if err := c.Check(CapRoutineMutate, "routine delete"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	rid := strings.TrimSpace(routineID)
	if rid == "" {
		return nil, errors.New("routine ID is required")
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/bots/"+url.PathEscape(target)+"/routines/"+url.PathEscape(rid), nil)
}
func (c *Client) RunRoutine(ctx context.Context, botID, routineID string) ([]byte, error) {
	if err := c.Check(CapRoutineMutate, "routine run"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	rid := strings.TrimSpace(routineID)
	if rid == "" {
		return nil, errors.New("routine ID is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/routines/"+url.PathEscape(rid)+"/run", nil)
}
func (c *Client) ListNodes(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapNodeList, "node list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/nodes", nil)
}
func (c *Client) ListDevices(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapNodeList, "list_devices"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/devices", nil)
}
func (c *Client) NodeExec(ctx context.Context, req NodeExecRequest) (string, bool) {
	if err := c.Check(CapNodeExec, "node_exec"); err != nil {
		return err.Error(), true
	}
	if strings.TrimSpace(req.Command) == "" {
		return "command is required", true
	}
	return c.CallNode(ctx, req.NodeID, "exec", map[string]any{"command": req.Command, "cwd": req.Cwd}, req.TimeoutSec)
}
func (c *Client) NodeFile(ctx context.Context, req NodeFileRequest) (string, bool) {
	if err := c.Check(CapNodeFile, "node_file"); err != nil {
		return err.Error(), true
	}
	if strings.TrimSpace(req.Path) == "" {
		return "op and path are required", true
	}
	actionMap := map[string]string{"read": "file_read", "write": "file_write", "list": "file_list"}
	rpcAction := actionMap[strings.TrimSpace(req.Op)]
	if rpcAction == "" {
		return "op must be read, write, or list", true
	}
	return c.CallNode(ctx, req.NodeID, rpcAction, map[string]any{"path": req.Path, "content": req.Content, "append": req.Append}, 0)
}
func (c *Client) CallNode(ctx context.Context, nodeID, action string, args any, timeoutSec int) (string, bool) {
	capKind := CapNodeExec
	switch action {
	case "file_read", "file_write", "file_list":
		capKind = CapNodeFile
	}
	if err := c.Check(capKind, "node "+action); err != nil {
		return err.Error(), true
	}
	targetID, payload := cmp.Or(strings.TrimSpace(nodeID), "_default"), map[string]any{"action": action, "args": args, "timeoutSec": timeoutSec, "botId": c.selfBotID}
	body, err := c.DoJSON(ctx, http.MethodPost, "/api/nodes/"+url.PathEscape(targetID)+"/call", payload)
	if err != nil {
		return err.Error(), true
	}
	var res node.Result
	if err := json.Unmarshal(body, &res); err != nil {
		return PrettyJSON(body), false
	}
	return formatNodeResult(action, &res)
}
func formatNodeResult(action string, res *node.Result) (string, bool) {
	if !res.OK {
		msg := res.Error
		msg = cmp.Or(msg, res.Output)
		msg = cmp.Or(msg, "node command failed")
		return msg, true
	}
	if res.SavedPath != "" {
		if res.Output != "" {
			return fmt.Sprintf("[node:%s saved=%s]\n%s", res.NodeID, res.SavedPath, res.Output), false
		}
		return fmt.Sprintf("[node:%s saved=%s]", res.NodeID, res.SavedPath), false
	}
	if action == "exec" {
		return fmt.Sprintf("[node:%s exit=%d]\n%s", res.NodeID, res.ExitCode, res.Output), false
	}
	if res.Output != "" {
		return res.Output, false
	}
	return "ok", false
}
func (c *Client) DesktopTargets(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapDesktopRead, "desktop targets"); err != nil {
		return nil, err
	}
	apiPath := "/api/desktop/targets"
	if bid := strings.TrimSpace(c.selfBotID); bid != "" {
		apiPath += "?botId=" + url.QueryEscape(bid)
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) DesktopFocus(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapDesktopRead, "desktop focus"); err != nil {
		return nil, err
	}
	apiPath := "/api/desktop/viewer"
	if bid := strings.TrimSpace(c.selfBotID); bid != "" {
		apiPath += "?botId=" + url.QueryEscape(bid)
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) DesktopTask(ctx context.Context, req DesktopTaskRequest) ([]byte, error) {
	if err := c.Check(CapDesktopTask, "desktop_task"); err != nil {
		return nil, err
	}
	if c.selfBotID == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	if strings.TrimSpace(req.Goal) == "" {
		return nil, errors.New("goal is required")
	}
	payload := map[string]any{"botId": c.selfBotID, "nodeId": req.NodeID, "goal": req.Goal, "app": req.App, "timeoutSec": req.TimeoutSec}
	if mode := strings.TrimSpace(req.Mode); mode != "" {
		payload["mode"] = mode
	}
	if req.Async {
		payload["async"] = true
	}
	if delivery := strings.TrimSpace(req.Delivery); delivery != "" {
		payload["delivery"] = delivery
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/task", payload)
}
func (c *Client) DesktopTakeover(ctx context.Context, req DesktopTakeoverRequest) ([]byte, error) {
	if err := c.Check(CapDesktopTakeover, "request_takeover"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Reason) == "" {
		return nil, errors.New("reason is required")
	}
	payload, taskID := map[string]any{"target": req.NodeID, "botId": c.selfBotID, "reason": req.Reason, "app": req.App}, strings.TrimSpace(req.TaskID)
	if taskID = cmp.Or(taskID, c.taskID); taskID != "" {
		payload["taskId"] = taskID
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID = cmp.Or(deviceID, c.deviceID); deviceID != "" {
		payload["deviceId"] = deviceID
	}
	if req.TimeoutSec > 0 {
		payload["timeoutSec"] = req.TimeoutSec
	}
	if req.Async {
		payload["async"] = true
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/takeover/request", payload)
}
func (c *Client) DesktopTakeoverRevoke(ctx context.Context, req DesktopTakeoverRevokeRequest) ([]byte, error) {
	if err := c.Check(CapDesktopTakeoverRevoke, "revoke_takeover"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.taskID) != "" {
		return nil, errors.New("revoke_takeover is restricted to the main bot coordinator and cannot be called from inside a sub-task")
	}
	instruction := strings.TrimSpace(req.Instruction)
	if instruction == "" {
		return nil, errors.New("instruction is required")
	}
	payload := map[string]any{"instruction": instruction}
	if tid := strings.TrimSpace(req.TaskID); tid != "" {
		payload["taskId"] = tid
	}
	if tkID := strings.TrimSpace(req.TakeoverID); tkID != "" {
		payload["takeoverId"] = tkID
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/takeover/revoke", payload)
}
func (c *Client) DesktopSetupRemote(ctx context.Context, target string) ([]byte, error) {
	if err := c.Check(CapDesktopAdmin, "desktop setup"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/setup", map[string]any{"target": strings.TrimSpace(target)})
}
func (c *Client) DesktopPower(ctx context.Context, target, action string) ([]byte, error) {
	if err := c.Check(CapDesktopAdmin, "desktop power"); err != nil {
		return nil, err
	}
	act := strings.TrimSpace(action)
	if act == "" {
		return nil, errors.New("action is required (wake|freeze|stop|keep_awake|allow_sleep)")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/power", map[string]any{"target": strings.TrimSpace(target), "action": act})
}
func (c *Client) DesktopWindowBorrow(ctx context.Context, target, app, windowID string) ([]byte, error) {
	if err := c.Check(CapDesktopTakeover, "desktop window borrow"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(app) == "" && strings.TrimSpace(windowID) == "" {
		return nil, errors.New("app or windowId is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/window/borrow", map[string]any{"target": strings.TrimSpace(target), "app": strings.TrimSpace(app), "windowId": strings.TrimSpace(windowID)})
}
func (c *Client) DesktopWindowReturn(ctx context.Context, target, id string, all bool) ([]byte, error) {
	if err := c.Check(CapDesktopTakeover, "desktop window return"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/desktop/window/return", map[string]any{"target": strings.TrimSpace(target), "id": strings.TrimSpace(id), "all": all})
}
func (c *Client) DesktopWindowBorrowed(ctx context.Context, target string) ([]byte, error) {
	if err := c.Check(CapDesktopTakeover, "desktop window list"); err != nil {
		return nil, err
	}
	apiPath := "/api/desktop/window/borrowed"
	if t := strings.TrimSpace(target); t != "" {
		apiPath += "?target=" + url.QueryEscape(t)
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) PatchUpdateConfig(ctx context.Context, patch any) ([]byte, error) {
	if err := c.Check(CapSettingsMutate, "update config"); err != nil {
		return nil, err
	}
	if err := c.Check(CapUpdate, "update"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/update/config", patch)
}
func (c *Client) GetUpdateStatus(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapUpdate, "update"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/update", nil)
}
func (c *Client) CheckUpdate(ctx context.Context, channel, proxy string) ([]byte, error) {
	if err := c.Check(CapUpdate, "update"); err != nil {
		return nil, err
	}
	body := map[string]any{}
	if ch := strings.TrimSpace(channel); ch != "" {
		body["channel"] = ch
	}
	if p := strings.TrimSpace(proxy); p != "" {
		body["proxy"] = p
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/update/check", body)
}
func (c *Client) ApplyUpdate(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapUpdate, "update"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/update/apply", body)
}
func (c *Client) CancelUpdate(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapUpdate, "update"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/update/cancel", map[string]any{})
}
