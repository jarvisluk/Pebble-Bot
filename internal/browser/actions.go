package browser

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type OpenResult struct {
	Session  string `json:"session"`
	TargetID string `json:"targetId"`
	URL      string `json:"url"`
	Title    string `json:"title"`
}
type SnapshotOptions struct {
	InteractiveOnly, Compact bool
	MaxNodes                 int
}
type SnapshotResult struct {
	Session  string              `json:"session"`
	TargetID string              `json:"targetId"`
	URL      string              `json:"url"`
	Title    string              `json:"title"`
	Tree     string              `json:"tree"`
	RefCount int                 `json:"refCount"`
	Refs     map[string]RefEntry `json:"refs"`
}
type ScreenshotResult struct {
	Path       string `json:"path,omitempty"`
	Bytes      int    `json:"bytes"`
	DataBase64 string `json:"dataBase64,omitempty"`
}

func Open(ctx context.Context, opts Options, targetURL string) (*OpenResult, error) {
	u := strings.TrimSpace(targetURL)
	if u == "" {
		return nil, errors.New("url is required")
	}
	zzSet(!strings.Contains(u, "://") && !strings.HasPrefix(u, "about:") && !strings.HasPrefix(u, "data:"), &u, "https://"+u)
	st, cli, err := EnsureSession(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	_ = cli.Call(ctx, "Page.enable", nil, nil)
	loadCh, unsub := cli.Subscribe("Page.loadEventFired")
	defer unsub()
	var navResp struct {
		FrameID   string `json:"frameId"`
		ErrorText string `json:"errorText"`
	}
	if err := cli.Call(ctx, "Page.navigate", map[string]any{"url": u}, &navResp); err != nil {
		return nil, err
	}
	if navResp.ErrorText != "" {
		return nil, fmt.Errorf("navigation failed: %s", navResp.ErrorText)
	}
	waitTimer := time.NewTimer(8 * time.Second)
	defer waitTimer.Stop()
	select {
	case <-loadCh:
	case <-waitTimer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	curURL, title := pageURLAndTitle(ctx, cli)
	st.Refs = nil
	_ = SaveSessionState(opts.StateDir, st)
	return &OpenResult{Session: st.Session, TargetID: st.TargetID, URL: curURL, Title: title}, nil
}

type axValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}
type axNode struct {
	NodeID           string   `json:"nodeId"`
	Ignored          bool     `json:"ignored"`
	Role             *axValue `json:"role"`
	Name             *axValue `json:"name"`
	Value            *axValue `json:"value"`
	BackendDOMNodeID int64    `json:"backendDOMNodeId"`
	ChildIDs         []string `json:"childIds"`
}

func isInteractiveAXRole(role string) bool {
	switch role {
	case "button", "link", "textbox", "searchbox", "combobox", "listbox", "option",
		"checkbox", "radio", "switch", "tab", "menuitem", "menuitemcheckbox",
		"menuitemradio", "slider", "spinbutton", "treeitem":
		return true
	default:
		return false
	}
}

func isStructuralAXRole(role string) bool {
	switch role {
	case "heading", "navigation", "main", "dialog", "alert", "form", "region", "article", "banner":
		return true
	default:
		return false
	}
}

var axRefTable [257]string

func init() {
	for i := 1; i < len(axRefTable); i++ {
		axRefTable[i] = "@e" + strconv.Itoa(i)
	}
}

func axValString(v *axValue) string {
	if v == nil || v.Value == nil {
		return ""
	}
	switch x := v.Value.(type) {
	case string:
		return strings.TrimSpace(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}
func Snapshot(ctx context.Context, opts Options, sopts SnapshotOptions) (*SnapshotResult, error) {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	_ = cli.Call(ctx, "Accessibility.enable", nil, nil)
	var treeResp struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := cli.Call(ctx, "Accessibility.getFullAXTree", nil, &treeResp); err != nil {
		return nil, err
	}
	curURL, title := pageURLAndTitle(ctx, cli)
	tree, refs := formatAXTree(treeResp.Nodes, title, curURL, sopts)
	st.Refs = refs
	_ = SaveSessionState(opts.StateDir, st)
	return &SnapshotResult{Session: st.Session, TargetID: st.TargetID, URL: curURL, Title: title, Tree: tree, RefCount: len(refs), Refs: refs}, nil
}
const axIndentSpaces = "            " // 6 levels * 2 spaces

func asciiLowerFast(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func formatAXTree(nodes []axNode, title, curURL string, sopts SnapshotOptions) (string, map[string]RefEntry) {
	maxNodes := sopts.MaxNodes
	zzSet(maxNodes <= 0, &maxNodes, 250)
	byID := make(map[string]*axNode, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		byID[n.NodeID] = n
	}
	refsCap := len(nodes)
	if refsCap > maxNodes {
		refsCap = maxNodes
	}
	refs := make(map[string]RefEntry, refsCap)
	var b strings.Builder
	b.Grow(len(title) + len(curURL) + 16 + refsCap*48)
	b.WriteString("Page: ")
	b.WriteString(title)
	b.WriteString(" (")
	b.WriteString(curURL)
	b.WriteByte(')')
	var scratch [256]byte
	refSeq, emitted := 0, 0
	var walk func(nodeID string, depth int)
	if walk = func(nodeID string, depth int) {
		if emitted >= maxNodes {
			return
		}
		n := byID[nodeID]
		if n == nil {
			return
		}
		nextDepth := depth
		if !n.Ignored {
			role := asciiLowerFast(axValString(n.Role))
			isInteractive := n.BackendDOMNodeID > 0 && isInteractiveAXRole(role)
			if isInteractive {
				name, val := axValString(n.Name), axValString(n.Value)
				refSeq++
				var ref string
				if refSeq < len(axRefTable) {
					ref = axRefTable[refSeq]
				} else {
					refBuf := append(scratch[:0], '@', 'e')
					refBuf = strconv.AppendInt(refBuf, int64(refSeq), 10)
					ref = string(refBuf)
				}
				refs[ref] = RefEntry{Ref: ref, BackendDOMNodeID: n.BackendDOMNodeID, Role: role, Name: name, Value: val}
				b.WriteByte('\n')
				if !sopts.Compact && depth > 0 {
					b.WriteString(axIndentSpaces[:minInt(depth, 6)*2])
				}
				b.WriteString(ref)
				b.WriteString(" [")
				b.WriteString(role)
				b.WriteByte(']')
				if name != "" {
					b.WriteByte(' ')
					b.Write(strconv.AppendQuote(scratch[:0], truncateStr(name, 120)))
				}
				if val != "" && val != name {
					b.WriteString(" value=")
					b.Write(strconv.AppendQuote(scratch[:0], truncateStr(val, 80)))
				}
				emitted++
				nextDepth = depth + 1
			} else if !sopts.InteractiveOnly && (isStructuralAXRole(role) || (role == "statictext" && !sopts.Compact)) {
				if name := axValString(n.Name); name != "" {
					b.WriteByte('\n')
					if !sopts.Compact && depth > 0 {
						b.WriteString(axIndentSpaces[:minInt(depth, 6)*2])
					}
					b.WriteByte('[')
					b.WriteString(role)
					b.WriteString("] ")
					b.Write(strconv.AppendQuote(scratch[:0], truncateStr(name, 120)))
					emitted++
					nextDepth = depth + 1
				}
			}
		}
		for _, cid := range n.ChildIDs {
			if emitted >= maxNodes {
				break
			}
			walk(cid, nextDepth)
		}
	}; len(nodes) > 0 {
		walk(nodes[0].NodeID, 0)
	}
	return b.String(), refs
}
func resolveNodeObjectID(ctx context.Context, cli *CDPClient, st *SessionState, target string) (objectID string, backendNodeID int64, err error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", 0, errors.New("target ref or selector is required")
	}
	refKey := t
	if !strings.HasPrefix(refKey, "@") && strings.HasPrefix(refKey, "e") {
		if _, exists := st.Refs["@"+refKey]; exists {
			refKey = "@" + refKey
		}
	}
	if entry, ok := st.Refs[refKey]; ok && entry.BackendDOMNodeID > 0 {
		var resolved struct {
			Object struct {
				ObjectID string `json:"objectId"`
			} `json:"object"`
		}
		if err := cli.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": entry.BackendDOMNodeID}, &resolved); err != nil {
			return "", 0, fmt.Errorf("resolve ref %s: %w", refKey, err)
		}
		if resolved.Object.ObjectID == "" {
			return "", 0, fmt.Errorf("ref %s is stale; run 'pebble browser snapshot' again", refKey)
		}
		var conn struct {
			Result struct {
				Value bool `json:"value"`
			} `json:"result"`
		}
		if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            resolved.Object.ObjectID,
			"returnByValue":       true,
			"functionDeclaration": `function() { return this.isConnected !== false; }`,
		}, &conn); err == nil && !conn.Result.Value {
			return "", 0, fmt.Errorf("ref %s is stale; run 'pebble browser snapshot' again", refKey)
		}
		return resolved.Object.ObjectID, entry.BackendDOMNodeID, nil
	}
	if strings.HasPrefix(t, "@") {
		return "", 0, fmt.Errorf("unknown ref %s; run 'pebble browser snapshot' first", t)
	}
	var doc struct {
		Root struct {
			NodeID int64 `json:"nodeId"`
		} `json:"root"`
	}
	if err := cli.Call(ctx, "DOM.getDocument", map[string]any{"depth": 1}, &doc); err != nil {
		return "", 0, err
	}
	var q struct {
		NodeID int64 `json:"nodeId"`
	}
	if err := cli.Call(ctx, "DOM.querySelector", map[string]any{"nodeId": doc.Root.NodeID, "selector": t}, &q); err != nil {
		return "", 0, err
	}
	if q.NodeID == 0 {
		return "", 0, fmt.Errorf("selector %q matched no element", t)
	}
	var desc struct {
		Node struct {
			BackendNodeID int64 `json:"backendNodeId"`
		} `json:"node"`
	}
	_ = cli.Call(ctx, "DOM.describeNode", map[string]any{"nodeId": q.NodeID}, &desc)
	var resolved struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if err := cli.Call(ctx, "DOM.resolveNode", map[string]any{"nodeId": q.NodeID}, &resolved); err != nil {
		return "", 0, err
	}
	return resolved.Object.ObjectID, desc.Node.BackendNodeID, nil
}
func elementCenter(ctx context.Context, cli *CDPClient, objectID string, backendNodeID int64) (float64, float64, error) {
	if objectID != "" {
		_ = cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objectID, "functionDeclaration": `function() { if (this.scrollIntoView) this.scrollIntoView({block:"center",inline:"center"}); }`}, nil)
	}
	if backendNodeID > 0 {
		var box struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if err := cli.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": backendNodeID}, &box); err == nil && len(box.Model.Content) >= 8 {
			x, y := (box.Model.Content[0]+box.Model.Content[2]+box.Model.Content[4]+box.Model.Content[6])/4.0, (box.Model.Content[1]+box.Model.Content[3]+box.Model.Content[5]+box.Model.Content[7])/4.0
			return x, y, nil
		}
	}
	if objectID != "" {
		var rectResp struct {
			Result struct {
				Value struct {
					X float64 `json:"x"`
					Y float64 `json:"y"`
					W float64 `json:"w"`
					H float64 `json:"h"`
				} `json:"value"`
			} `json:"result"`
		}
		if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objectID, "returnByValue": true, "functionDeclaration": `function() { const r = this.getBoundingClientRect(); return {x: r.left + r.width/2, y: r.top + r.height/2, w: r.width, h: r.height}; }`}, &rectResp); err == nil && (rectResp.Result.Value.W > 0 || rectResp.Result.Value.H > 0) {
			return rectResp.Result.Value.X, rectResp.Result.Value.Y, nil
		}
	}
	return 0, 0, errors.New("could not compute element bounding box")
}
func Click(ctx context.Context, opts Options, target string, clickCount int) error {
	zzSet(clickCount <= 0, &clickCount, 1)
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	objID, backendID, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	x, y, err := elementCenter(ctx, cli, objID, backendID)
	if err != nil {
		return cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "functionDeclaration": `function() { this.click(); }`}, nil)
	}
	if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil); err != nil {
		return err
	}
	for i := 1; i <= clickCount; i++ {
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": i}, nil); err != nil {
			return err
		}
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": i}, nil); err != nil {
			return err
		}
	}
	return nil
}
func Hover(ctx context.Context, opts Options, target string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	objID, backendID, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	x, y, err := elementCenter(ctx, cli, objID, backendID)
	if err != nil {
		return err
	}
	return cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil)
}
func Fill(ctx context.Context, opts Options, target, value string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	fn := `function(val) {
		this.focus();
		if (this instanceof HTMLInputElement || this instanceof HTMLTextAreaElement) {
			const proto = this instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
			const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
			if (setter) setter.call(this, val); else this.value = val;
			this.dispatchEvent(new Event('input', { bubbles: true }));
			this.dispatchEvent(new Event('change', { bubbles: true }));
			return true;
		}
		if (this.isContentEditable) {
			this.textContent = val;
			this.dispatchEvent(new Event('input', { bubbles: true }));
			return true;
		}
		return false;
	}`
	var resp struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "functionDeclaration": fn, "arguments": []map[string]any{{"value": value}}, "returnByValue": true}, &resp); err != nil {
		return err
	}
	if !resp.Result.Value {
		return cli.Call(ctx, "Input.insertText", map[string]any{"text": value}, nil)
	}
	return nil
}
func TypeText(ctx context.Context, opts Options, target, text string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	if strings.TrimSpace(target) != "" {
		objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
		if err != nil {
			return err
		}
		_ = cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "functionDeclaration": `function() { this.focus(); }`}, nil)
	}
	return cli.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}
func PressKey(ctx context.Context, opts Options, combo string) error {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	key, code, vk, modifiers, text := parseCDPKeyCombo(combo)
	if key == "" {
		return errors.New("key is required")
	}
	downParams := map[string]any{"type": "keyDown", "key": key, "code": code, "windowsVirtualKeyCode": vk, "modifiers": modifiers}
	if text != "" && modifiers == 0 {
		downParams["text"] = text
	}
	if err := cli.Call(ctx, "Input.dispatchKeyEvent", downParams, nil); err != nil {
		return err
	}
	return cli.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": code, "windowsVirtualKeyCode": vk, "modifiers": modifiers}, nil)
}
func Scroll(ctx context.Context, opts Options, x, y, dx, dy float64) error {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	if x == 0 && y == 0 {
		x, y = 400, 400
	}
	return cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy}, nil)
}
func Get(ctx context.Context, opts Options, what, target string) (string, error) {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return "", err
	}
	defer cli.Close()
	switch strings.ToLower(strings.TrimSpace(what)) {
	case "url":
		u, _ := pageURLAndTitle(ctx, cli)
		return u, nil
	case "title":
		_, t := pageURLAndTitle(ctx, cli)
		return t, nil
	case "text":
		if strings.TrimSpace(target) != "" {
			objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
			if err != nil {
				return "", err
			}
			var resp struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "returnByValue": true, "functionDeclaration": `function() { return (this.innerText || this.textContent || this.value || "").trim(); }`}, &resp); err != nil {
				return "", err
			}
			return resp.Result.Value, nil
		}
		v, err := evalString(ctx, cli, `document.body ? document.body.innerText : ""`)
		return v, err
	case "html":
		if strings.TrimSpace(target) != "" {
			objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
			if err != nil {
				return "", err
			}
			var resp struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "returnByValue": true, "functionDeclaration": `function() { return this.outerHTML || ""; }`}, &resp); err != nil {
				return "", err
			}
			return resp.Result.Value, nil
		}
		return evalString(ctx, cli, `document.documentElement ? document.documentElement.outerHTML : ""`)
	default:
		return "", fmt.Errorf("unsupported get field %q (expected url|title|text|html)", what)
	}
}
func Eval(ctx context.Context, opts Options, expr string) (any, error) {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	var resp struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true}, &resp); err != nil {
		return nil, err
	}
	if resp.ExceptionDetails != nil {
		return nil, fmt.Errorf("js exception: %s", resp.ExceptionDetails.Text)
	}
	if resp.Result.Value != nil {
		return resp.Result.Value, nil
	}
	return resp.Result.Description, nil
}
func Screenshot(ctx context.Context, opts Options, outPath string, fullPage bool) (*ScreenshotResult, error) {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	params := map[string]any{"format": "png"}
	if fullPage {
		params["captureBeyondViewport"] = true
	}
	var resp struct {
		Data string `json:"data"`
	}
	if err := cli.Call(ctx, "Page.captureScreenshot", params, &resp); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(resp.Data)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(outPath) != "" {
		abs, err := filepath.Abs(outPath)
		zzSet(err != nil, &abs, outPath)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(abs, raw, 0o644); err != nil {
			return nil, err
		}
		return &ScreenshotResult{Path: abs, Bytes: len(raw)}, nil
	}
	return &ScreenshotResult{Bytes: len(raw), DataBase64: resp.Data}, nil
}
func Wait(ctx context.Context, opts Options, ms int, selector, text string, timeout time.Duration) error {
	if ms > 0 && selector == "" && text == "" {
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	zzSet(timeout <= 0, &timeout, 10*time.Second)
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if selector != "" {
			selJSON, _ := json.Marshal(selector)
			if ok, _ := evalBool(ctx, cli, fmt.Sprintf(`Boolean(document.querySelector(%s))`, string(selJSON))); ok {
				return nil
			}
		}
		if text != "" {
			txtJSON, _ := json.Marshal(text)
			if ok, _ := evalBool(ctx, cli, fmt.Sprintf(`Boolean(document.body && document.body.innerText.includes(%s))`, string(txtJSON))); ok {
				return nil
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("wait condition timed out")
}
func ListTabs(ctx context.Context, opts Options) ([]TargetInfo, string, error) {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, "", err
	}
	defer cli.Close()
	targets, err := ListCDPTargets(ctx, st.HTTPBase)
	if err != nil {
		return nil, "", err
	}
	var pages []TargetInfo
	for _, t := range targets {
		if t.Type == "page" {
			pages = append(pages, t)
		}
	}
	return pages, st.TargetID, nil
}
func NewTab(ctx context.Context, opts Options, targetURL string) (*TargetInfo, error) {
	st, cli, err := EnsureSession(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	t, err := CreateCDPTab(ctx, st.HTTPBase, targetURL)
	if err != nil {
		return nil, err
	}
	st.TargetID, st.Refs = t.ID, nil
	_ = SaveSessionState(opts.StateDir, st)
	return t, nil
}
func SwitchTab(ctx context.Context, opts Options, idOrIndex string) (*TargetInfo, error) {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	targets, err := ListCDPTargets(ctx, st.HTTPBase)
	if err != nil {
		return nil, err
	}
	var pages []TargetInfo
	for _, t := range targets {
		if t.Type == "page" {
			pages = append(pages, t)
		}
	}
	var chosen *TargetInfo
	for i := range pages {
		if pages[i].ID == idOrIndex || fmt.Sprintf("%d", i) == idOrIndex {
			chosen = &pages[i]
			break
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("tab %q not found", idOrIndex)
	}
	_ = ActivateCDPTab(ctx, st.HTTPBase, chosen.ID)
	st.TargetID, st.Refs = chosen.ID, nil
	_ = SaveSessionState(opts.StateDir, st)
	return chosen, nil
}
func CloseTab(ctx context.Context, opts Options, targetID string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	id := cmp.Or(strings.TrimSpace(targetID), st.TargetID)
	if id == "" {
		return errors.New("no active tab to close")
	}
	if err := CloseCDPTab(ctx, st.HTTPBase, id); err != nil {
		return err
	}
	if st.TargetID == id {
		st.TargetID, st.Refs = "", nil
		_ = SaveSessionState(opts.StateDir, st)
	}
	return nil
}
func pageURLAndTitle(ctx context.Context, cli *CDPClient) (string, string) {
	var resp struct {
		Result struct {
			Value struct {
				URL   string `json:"u"`
				Title string `json:"t"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": `({u:location.href,t:document.title})`, "returnByValue": true}, &resp); err == nil {
		return resp.Result.Value.URL, resp.Result.Value.Title
	}
	u, _ := evalString(ctx, cli, `location.href`)
	t, _ := evalString(ctx, cli, `document.title`)
	return u, t
}
func evalString(ctx context.Context, cli *CDPClient, expr string) (string, error) {
	var resp struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &resp); err != nil {
		return "", err
	}
	return resp.Result.Value, nil
}
func evalBool(ctx context.Context, cli *CDPClient, expr string) (bool, error) {
	var resp struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &resp); err != nil {
		return false, err
	}
	return resp.Result.Value, nil
}
var (
	cdpKeyCodeAZ    = [26]string{"KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "KeyG", "KeyH", "KeyI", "KeyJ", "KeyK", "KeyL", "KeyM", "KeyN", "KeyO", "KeyP", "KeyQ", "KeyR", "KeyS", "KeyT", "KeyU", "KeyV", "KeyW", "KeyX", "KeyY", "KeyZ"}
	cdpKeyCodeDigit = [10]string{"Digit0", "Digit1", "Digit2", "Digit3", "Digit4", "Digit5", "Digit6", "Digit7", "Digit8", "Digit9"}
)

func equalASCIIFoldBrowser(s, lowerTarget string) bool {
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}

func parseCDPKeyCombo(combo string) (key, code string, vk, modifiers int, text string) {
	main := ""
	rest := combo
	for {
		var raw string
		if idx := strings.IndexByte(rest, '+'); idx >= 0 {
			raw = rest[:idx]
			rest = rest[idx+1:]
		} else {
			raw = rest
			rest = ""
		}
		p := strings.TrimSpace(raw)
		if p != "" {
			switch len(p) {
			case 3:
				if equalASCIIFoldBrowser(p, "alt") || equalASCIIFoldBrowser(p, "opt") {
					modifiers |= 1
				} else if equalASCIIFoldBrowser(p, "cmd") {
					modifiers |= 4
				} else {
					main = p
				}
			case 4:
				if equalASCIIFoldBrowser(p, "ctrl") {
					modifiers |= 2
				} else if equalASCIIFoldBrowser(p, "meta") {
					modifiers |= 4
				} else {
					main = p
				}
			case 5:
				if equalASCIIFoldBrowser(p, "super") {
					modifiers |= 4
				} else if equalASCIIFoldBrowser(p, "shift") {
					modifiers |= 8
				} else {
					main = p
				}
			case 6:
				if equalASCIIFoldBrowser(p, "option") {
					modifiers |= 1
				} else {
					main = p
				}
			case 7:
				if equalASCIIFoldBrowser(p, "control") {
					modifiers |= 2
				} else if equalASCIIFoldBrowser(p, "command") {
					modifiers |= 4
				} else {
					main = p
				}
			default:
				main = p
			}
		}
		if rest == "" && strings.IndexByte(combo, '+') < 0 {
			break
		}
		if rest == "" {
			break
		}
	}
	switch len(main) {
	case 1:
		ch := main[0]
		if ch == ' ' {
			return " ", "Space", 32, modifiers, " "
		}
		if ch >= 'a' && ch <= 'z' {
			u := ch - ('a' - 'A')
			return main, cdpKeyCodeAZ[u-'A'], int(u), modifiers, main
		}
		if ch >= 'A' && ch <= 'Z' {
			return main, cdpKeyCodeAZ[ch-'A'], int(ch), modifiers, main
		}
		if ch >= '0' && ch <= '9' {
			return main, cdpKeyCodeDigit[ch-'0'], int(ch), modifiers, main
		}
		return main, main, int(ch), modifiers, main
	case 2:
		if equalASCIIFoldBrowser(main, "up") {
			return "ArrowUp", "ArrowUp", 38, modifiers, ""
		}
	case 3:
		if equalASCIIFoldBrowser(main, "tab") {
			return "Tab", "Tab", 9, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "esc") {
			return "Escape", "Escape", 27, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "del") {
			return "Delete", "Delete", 46, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "end") {
			return "End", "End", 35, modifiers, ""
		}
	case 4:
		if equalASCIIFoldBrowser(main, "down") {
			return "ArrowDown", "ArrowDown", 40, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "left") {
			return "ArrowLeft", "ArrowLeft", 37, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "home") {
			return "Home", "Home", 36, modifiers, ""
		}
	case 5:
		if equalASCIIFoldBrowser(main, "enter") {
			return "Enter", "Enter", 13, modifiers, "\r"
		}
		if equalASCIIFoldBrowser(main, "space") {
			return " ", "Space", 32, modifiers, " "
		}
		if equalASCIIFoldBrowser(main, "right") {
			return "ArrowRight", "ArrowRight", 39, modifiers, ""
		}
	case 6:
		if equalASCIIFoldBrowser(main, "return") {
			return "Enter", "Enter", 13, modifiers, "\r"
		}
		if equalASCIIFoldBrowser(main, "escape") {
			return "Escape", "Escape", 27, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "delete") {
			return "Delete", "Delete", 46, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "pageup") {
			return "PageUp", "PageUp", 33, modifiers, ""
		}
	case 7:
		if equalASCIIFoldBrowser(main, "arrowup") {
			return "ArrowUp", "ArrowUp", 38, modifiers, ""
		}
	case 8:
		if equalASCIIFoldBrowser(main, "spacebar") {
			return " ", "Space", 32, modifiers, " "
		}
		if equalASCIIFoldBrowser(main, "pagedown") {
			return "PageDown", "PageDown", 34, modifiers, ""
		}
	case 9:
		if equalASCIIFoldBrowser(main, "backspace") {
			return "Backspace", "Backspace", 8, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "arrowdown") {
			return "ArrowDown", "ArrowDown", 40, modifiers, ""
		}
		if equalASCIIFoldBrowser(main, "arrowleft") {
			return "ArrowLeft", "ArrowLeft", 37, modifiers, ""
		}
	case 10:
		if equalASCIIFoldBrowser(main, "arrowright") {
			return "ArrowRight", "ArrowRight", 39, modifiers, ""
		}
	}
	return main, main, 0, modifiers, ""
}
func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 0 {
		return ""
	}
	runeCount := 0
	cutByte := 0
	for i := range s {
		if runeCount == maxLen-1 {
			cutByte = i
		}
		runeCount++
		if runeCount > maxLen {
			return s[:cutByte] + "…"
		}
	}
	return s
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
