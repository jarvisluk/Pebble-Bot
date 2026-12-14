package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenResult summarizes a navigation result.
type OpenResult struct {
	Session  string `json:"session"`
	TargetID string `json:"targetId"`
	URL      string `json:"url"`
	Title    string `json:"title"`
}

// SnapshotOptions controls how the accessibility snapshot is filtered.
type SnapshotOptions struct {
	InteractiveOnly bool
	Compact         bool
	MaxNodes        int
}

// SnapshotResult holds the formatted compact accessibility tree and refs.
type SnapshotResult struct {
	Session  string              `json:"session"`
	TargetID string              `json:"targetId"`
	URL      string              `json:"url"`
	Title    string              `json:"title"`
	Tree     string              `json:"tree"`
	RefCount int                 `json:"refCount"`
	Refs     map[string]RefEntry `json:"refs"`
}

// ScreenshotResult holds screenshot output metadata.
type ScreenshotResult struct {
	Path       string `json:"path,omitempty"`
	Bytes      int    `json:"bytes"`
	DataBase64 string `json:"dataBase64,omitempty"`
}

// Open navigates the active browser session tab to targetURL and waits for load.
func Open(ctx context.Context, opts Options, targetURL string) (*OpenResult, error) {
	u := strings.TrimSpace(targetURL)
	if u == "" {
		return nil, errors.New("url is required")
	}
	if !strings.Contains(u, "://") && !strings.HasPrefix(u, "about:") && !strings.HasPrefix(u, "data:") {
		u = "https://" + u
	}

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

	return &OpenResult{
		Session:  st.Session,
		TargetID: st.TargetID,
		URL:      curURL,
		Title:    title,
	}, nil
}

type axValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type axNode struct {
	NodeID           string    `json:"nodeId"`
	Ignored          bool      `json:"ignored"`
	Role             *axValue  `json:"role"`
	Name             *axValue  `json:"name"`
	Value            *axValue  `json:"value"`
	BackendDOMNodeID int64     `json:"backendDOMNodeId"`
	ChildIDs         []string  `json:"childIds"`
}

var interactiveAXRoles = map[string]bool{
	"button":           true,
	"link":             true,
	"textbox":          true,
	"searchbox":        true,
	"combobox":         true,
	"listbox":          true,
	"option":           true,
	"checkbox":         true,
	"radio":            true,
	"switch":           true,
	"tab":              true,
	"menuitem":         true,
	"menuitemcheckbox": true,
	"menuitemradio":    true,
	"slider":           true,
	"spinbutton":       true,
	"treeitem":         true,
}

var structuralAXRoles = map[string]bool{
	"heading":    true,
	"navigation": true,
	"main":       true,
	"dialog":     true,
	"alert":      true,
	"form":       true,
	"region":     true,
	"article":    true,
	"banner":     true,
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

// Snapshot captures a compact accessibility tree with @eN refs and persists refs in SessionState.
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

	return &SnapshotResult{
		Session:  st.Session,
		TargetID: st.TargetID,
		URL:      curURL,
		Title:    title,
		Tree:     tree,
		RefCount: len(refs),
		Refs:     refs,
	}, nil
}

func formatAXTree(nodes []axNode, title, curURL string, sopts SnapshotOptions) (string, map[string]RefEntry) {
	maxNodes := sopts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 250
	}

	byID := make(map[string]*axNode, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		byID[n.NodeID] = n
	}

	refs := make(map[string]RefEntry)
	var lines []string
	lines = append(lines, fmt.Sprintf("Page: %s (%s)", title, curURL))

	refSeq := 0
	emitted := 0

	var walk func(nodeID string, depth int)
	walk = func(nodeID string, depth int) {
		if emitted >= maxNodes {
			return
		}
		n := byID[nodeID]
		if n == nil {
			return
		}
		role := strings.ToLower(axValString(n.Role))
		name := axValString(n.Name)
		val := axValString(n.Value)

		isInteractive := !n.Ignored && interactiveAXRoles[role] && n.BackendDOMNodeID > 0
		isStructural := !n.Ignored && !sopts.InteractiveOnly && (structuralAXRoles[role] || (role == "statictext" && !sopts.Compact && name != ""))

		nextDepth := depth
		if isInteractive {
			refSeq++
			ref := fmt.Sprintf("@e%d", refSeq)
			refs[ref] = RefEntry{
				Ref:              ref,
				BackendDOMNodeID: n.BackendDOMNodeID,
				Role:             role,
				Name:             name,
				Value:            val,
			}
			indent := ""
			if !sopts.Compact && depth > 0 {
				indent = strings.Repeat("  ", minInt(depth, 6))
			}
			line := fmt.Sprintf("%s%s [%s]", indent, ref, role)
			if name != "" {
				line += fmt.Sprintf(" %q", truncateStr(name, 120))
			}
			if val != "" && val != name {
				line += fmt.Sprintf(" value=%q", truncateStr(val, 80))
			}
			lines = append(lines, line)
			emitted++
			nextDepth = depth + 1
		} else if isStructural && name != "" {
			indent := ""
			if !sopts.Compact && depth > 0 {
				indent = strings.Repeat("  ", minInt(depth, 6))
			}
			lines = append(lines, fmt.Sprintf("%s[%s] %q", indent, role, truncateStr(name, 120)))
			emitted++
			nextDepth = depth + 1
		}

		for _, cid := range n.ChildIDs {
			if emitted >= maxNodes {
				break
			}
			walk(cid, nextDepth)
		}
	}

	if len(nodes) > 0 {
		walk(nodes[0].NodeID, 0)
	}
	return strings.Join(lines, "\n"), refs
}

func resolveNodeObjectID(ctx context.Context, cli *CDPClient, st *SessionState, target string) (objectID string, backendNodeID int64, err error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", 0, errors.New("target ref or selector is required")
	}

	// Check @eN or eN ref lookup first.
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
		if err := cli.Call(ctx, "DOM.resolveNode", map[string]any{
			"backendNodeId": entry.BackendDOMNodeID,
		}, &resolved); err != nil {
			return "", 0, fmt.Errorf("resolve ref %s: %w", refKey, err)
		}
		if resolved.Object.ObjectID == "" {
			return "", 0, fmt.Errorf("ref %s is stale; run 'pebble browser snapshot' again", refKey)
		}
		return resolved.Object.ObjectID, entry.BackendDOMNodeID, nil
	}
	if strings.HasPrefix(t, "@") {
		return "", 0, fmt.Errorf("unknown ref %s; run 'pebble browser snapshot' first", t)
	}

	// Fall back to CSS selector via DOM.getDocument + DOM.querySelector.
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
	if err := cli.Call(ctx, "DOM.querySelector", map[string]any{
		"nodeId":   doc.Root.NodeID,
		"selector": t,
	}, &q); err != nil {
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
		_ = cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            objectID,
			"functionDeclaration": `function() { if (this.scrollIntoView) this.scrollIntoView({block:"center",inline:"center"}); }`,
		}, nil)
	}
	if backendNodeID > 0 {
		var box struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if err := cli.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": backendNodeID}, &box); err == nil && len(box.Model.Content) >= 8 {
			x := (box.Model.Content[0] + box.Model.Content[2] + box.Model.Content[4] + box.Model.Content[6]) / 4.0
			y := (box.Model.Content[1] + box.Model.Content[3] + box.Model.Content[5] + box.Model.Content[7]) / 4.0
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
		err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            objectID,
			"returnByValue":       true,
			"functionDeclaration": `function() { const r = this.getBoundingClientRect(); return {x: r.left + r.width/2, y: r.top + r.height/2, w: r.width, h: r.height}; }`,
		}, &rectResp)
		if err == nil && (rectResp.Result.Value.W > 0 || rectResp.Result.Value.H > 0) {
			return rectResp.Result.Value.X, rectResp.Result.Value.Y, nil
		}
	}
	return 0, 0, errors.New("could not compute element bounding box")
}

// Click clicks a target ref (@eN) or CSS selector.
func Click(ctx context.Context, opts Options, target string, clickCount int) error {
	if clickCount <= 0 {
		clickCount = 1
	}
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
		// Fall back to DOM .click() if element has no layout box.
		return cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            objID,
			"functionDeclaration": `function() { this.click(); }`,
		}, nil)
	}
	if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y,
	}, nil); err != nil {
		return err
	}
	for i := 1; i <= clickCount; i++ {
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": i,
		}, nil); err != nil {
			return err
		}
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": i,
		}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Hover moves the pointer over a target ref (@eN) or CSS selector.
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
	return cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y,
	}, nil)
}

// Fill focuses an input/textarea/contenteditable target and sets its value.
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
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            objID,
		"functionDeclaration": fn,
		"arguments":           []map[string]any{{"value": value}},
		"returnByValue":       true,
	}, &resp); err != nil {
		return err
	}
	if !resp.Result.Value {
		return cli.Call(ctx, "Input.insertText", map[string]any{"text": value}, nil)
	}
	return nil
}

// TypeText inserts text into the focused element (or focuses target first if provided).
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
		_ = cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            objID,
			"functionDeclaration": `function() { this.focus(); }`,
		}, nil)
	}
	return cli.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}

// PressKey dispatches a key press (supporting modifier combos like "Control+a", "Meta+l", "Enter").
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
	downParams := map[string]any{
		"type":                  "keyDown",
		"key":                   key,
		"code":                  code,
		"windowsVirtualKeyCode": vk,
		"modifiers":             modifiers,
	}
	if text != "" && modifiers == 0 {
		downParams["text"] = text
	}
	if err := cli.Call(ctx, "Input.dispatchKeyEvent", downParams, nil); err != nil {
		return err
	}
	return cli.Call(ctx, "Input.dispatchKeyEvent", map[string]any{
		"type":                  "keyUp",
		"key":                   key,
		"code":                  code,
		"windowsVirtualKeyCode": vk,
		"modifiers":             modifiers,
	}, nil)
}

// Scroll dispatches a mouseWheel event at (x, y).
func Scroll(ctx context.Context, opts Options, x, y, dx, dy float64) error {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()

	if x == 0 && y == 0 {
		x, y = 400, 400
	}
	return cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type":   "mouseWheel",
		"x":      x,
		"y":      y,
		"deltaX": dx,
		"deltaY": dy,
	}, nil)
}

// Get reads url, title, text, or html from the active page (or a target ref/selector).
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
			if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
				"objectId":            objID,
				"returnByValue":       true,
				"functionDeclaration": `function() { return (this.innerText || this.textContent || this.value || "").trim(); }`,
			}, &resp); err != nil {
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
			if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
				"objectId":            objID,
				"returnByValue":       true,
				"functionDeclaration": `function() { return this.outerHTML || ""; }`,
			}, &resp); err != nil {
				return "", err
			}
			return resp.Result.Value, nil
		}
		return evalString(ctx, cli, `document.documentElement ? document.documentElement.outerHTML : ""`)
	default:
		return "", fmt.Errorf("unsupported get field %q (expected url|title|text|html)", what)
	}
}

// Eval evaluates a JavaScript expression in the active page and returns its JSON value.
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
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	}, &resp); err != nil {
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

// Screenshot captures a PNG screenshot of the active page.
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
		if err != nil {
			abs = outPath
		}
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

// Wait pauses for ms, or polls until a CSS selector or text appears.
func Wait(ctx context.Context, opts Options, ms int, selector, text string, timeout time.Duration) error {
	if ms > 0 && selector == "" && text == "" {
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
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
			ok, _ := evalBool(ctx, cli, fmt.Sprintf(`Boolean(document.querySelector(%s))`, string(selJSON)))
			if ok {
				return nil
			}
		}
		if text != "" {
			txtJSON, _ := json.Marshal(text)
			ok, _ := evalBool(ctx, cli, fmt.Sprintf(`Boolean(document.body && document.body.innerText.includes(%s))`, string(txtJSON)))
			if ok {
				return nil
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("wait condition timed out")
}

// ListTabs returns all page targets in the active browser session.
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

// NewTab opens a new page tab and switches the session to it.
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
	st.TargetID = t.ID
	st.Refs = nil
	_ = SaveSessionState(opts.StateDir, st)
	return t, nil
}

// SwitchTab activates a tab by target ID (or 0-based index string) and saves it as active.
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
	st.TargetID = chosen.ID
	st.Refs = nil
	_ = SaveSessionState(opts.StateDir, st)
	return chosen, nil
}

// CloseTab closes a tab by target ID (defaults to active tab).
func CloseTab(ctx context.Context, opts Options, targetID string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()

	id := strings.TrimSpace(targetID)
	if id == "" {
		id = st.TargetID
	}
	if id == "" {
		return errors.New("no active tab to close")
	}
	if err := CloseCDPTab(ctx, st.HTTPBase, id); err != nil {
		return err
	}
	if st.TargetID == id {
		st.TargetID = ""
		st.Refs = nil
		_ = SaveSessionState(opts.StateDir, st)
	}
	return nil
}

func pageURLAndTitle(ctx context.Context, cli *CDPClient) (string, string) {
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
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	}, &resp); err != nil {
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
	if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	}, &resp); err != nil {
		return false, err
	}
	return resp.Result.Value, nil
}

func parseCDPKeyCombo(combo string) (key, code string, vk, modifiers int, text string) {
	parts := strings.Split(combo, "+")
	main := ""
	for _, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		switch strings.ToLower(p) {
		case "alt", "option", "opt":
			modifiers |= 1
		case "ctrl", "control":
			modifiers |= 2
		case "meta", "cmd", "command", "super":
			modifiers |= 4
		case "shift":
			modifiers |= 8
		default:
			main = p
		}
	}
	switch strings.ToLower(main) {
	case "enter", "return":
		return "Enter", "Enter", 13, modifiers, "\r"
	case "tab":
		return "Tab", "Tab", 9, modifiers, ""
	case "escape", "esc":
		return "Escape", "Escape", 27, modifiers, ""
	case "backspace":
		return "Backspace", "Backspace", 8, modifiers, ""
	case "delete", "del":
		return "Delete", "Delete", 46, modifiers, ""
	case "space", "spacebar", " ":
		return " ", "Space", 32, modifiers, " "
	case "arrowup", "up":
		return "ArrowUp", "ArrowUp", 38, modifiers, ""
	case "arrowdown", "down":
		return "ArrowDown", "ArrowDown", 40, modifiers, ""
	case "arrowleft", "left":
		return "ArrowLeft", "ArrowLeft", 37, modifiers, ""
	case "arrowright", "right":
		return "ArrowRight", "ArrowRight", 39, modifiers, ""
	case "home":
		return "Home", "Home", 36, modifiers, ""
	case "end":
		return "End", "End", 35, modifiers, ""
	case "pageup":
		return "PageUp", "PageUp", 33, modifiers, ""
	case "pagedown":
		return "PageDown", "PageDown", 34, modifiers, ""
	}
	if len(main) == 1 {
		ch := main[0]
		upper := strings.ToUpper(main)
		if upper[0] >= 'A' && upper[0] <= 'Z' {
			return main, "Key" + upper, int(upper[0]), modifiers, main
		}
		if ch >= '0' && ch <= '9' {
			return main, "Digit" + main, int(ch), modifiers, main
		}
		return main, main, int(ch), modifiers, main
	}
	return main, main, 0, modifiers, ""
}

func truncateStr(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
