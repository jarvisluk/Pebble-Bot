package browser

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type OpenResult struct {
	Session    string `json:"session"`
	TargetID   string `json:"targetId"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
}
type ClickOptions struct {
	Count  int
	Button string // "left" (default), "right", "middle"
}
type ClickResult struct {
	NewTargets []TargetInfo `json:"newTargets,omitempty"`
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

func isCleanHTTPURL(u string) bool {
	var rest string
	if strings.HasPrefix(u, "https://") {
		rest = u[len("https://"):]
	} else if strings.HasPrefix(u, "http://") {
		rest = u[len("http://"):]
	} else {
		return false
	}
	if len(rest) == 0 || rest[0] == '/' || rest[0] == '?' || rest[0] == '#' || rest[0] == ':' {
		return false
	}
	inAuthority := true
	inPort := false
	portDigits := 0
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c <= 0x20 || c >= 0x7f || c == '\\' || c == '%' || c == '@' || c == '[' || c == ']' {
			return false
		}
		if inAuthority {
			if c == '/' || c == '?' || c == '#' {
				if inPort && portDigits == 0 {
					return false
				}
				inAuthority = false
			} else if c == ':' {
				if inPort {
					return false
				}
				inPort = true
			} else if inPort {
				if c < '0' || c > '9' {
					return false
				}
				portDigits++
			}
		}
	}
	if inAuthority && inPort && portDigits == 0 {
		return false
	}
	return true
}

func validateBrowserOpenURL(raw string) (string, error) {
	if isCleanHTTPURL(raw) {
		return raw, nil
	}
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("url is required")
	}
	lower := strings.ToLower(u)
	if lower == "about:blank" {
		return "about:blank", nil
	}
	if !strings.Contains(u, "://") {
		if colon := strings.IndexByte(lower, ':'); colon > 0 {
			prefix := lower[:colon]
			// Reject dangerous schemeless prefixes like javascript:alert(1) or data:text/html,...
			isScheme := true
			for i := 0; i < len(prefix); i++ {
				c := prefix[i]
				if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
					isScheme = false
					break
				}
			}
			if isScheme && (prefix != "localhost" && prefix != "127.0.0.1") {
				return "", fmt.Errorf("disallowed URL scheme %q (only http, https, and about:blank are allowed)", prefix)
			}
		}
		u = "https://" + u
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
		if parsed.Host == "" {
			return "", fmt.Errorf("invalid URL %q: missing host", raw)
		}
		return u, nil
	default:
		return "", fmt.Errorf("disallowed URL scheme %q (only http, https, and about:blank are allowed)", scheme)
	}
}

// scanTopLevelStringType checks if the top-level JSON object in raw has a "type"
// string field whose value is ASCII-only (no backslash escapes). It returns
// (value, true) when unambiguously found, or ("", false) to fall back to json.Unmarshal.
func scanTopLevelStringType(raw []byte) ([]byte, bool) {
	i, n := 0, len(raw)
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
		i++
	}
	if i >= n || raw[i] != '{' {
		return nil, false
	}
	i++
	depth := 1
	expectKey := true
	for i < n {
		c := raw[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == ':' {
			i++
			continue
		}
		if c == '{' || c == '[' {
			depth++
			expectKey = (c == '{')
			i++
			continue
		}
		if c == '}' || c == ']' {
			depth--
			if depth == 0 {
				return nil, false
			}
			i++
			continue
		}
		if c == '"' {
			start := i + 1
			i++
			escaped := false
			for i < n {
				b := raw[i]
				if b == '\\' {
					escaped = true
					i += 2
					continue
				}
				if b == '"' {
					break
				}
				i++
			}
			if i >= n {
				return nil, false
			}
			end := i
			i++
			if depth == 1 && expectKey {
				expectKey = false
				if !escaped && end-start == 4 &&
					raw[start] == 't' && raw[start+1] == 'y' && raw[start+2] == 'p' && raw[start+3] == 'e' {
					for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
						i++
					}
					if i >= n || raw[i] != ':' {
						return nil, false
					}
					i++
					for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
						i++
					}
					if i >= n || raw[i] != '"' {
						return nil, false
					}
					vStart := i + 1
					i++
					vEscaped := false
					for i < n {
						b := raw[i]
						if b == '\\' {
							vEscaped = true
							i += 2
							continue
						}
						if b == '"' {
							break
						}
						i++
					}
					if i >= n || vEscaped {
						return nil, false
					}
					return raw[vStart:i], true
				}
			} else if depth == 1 {
				// After a non-"type" value at depth 1, next string after comma is a key.
				for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
					i++
				}
				if i < n && raw[i] == ',' {
					expectKey = true
					i++
				}
			}
			continue
		}
		// Skip primitive token at current depth.
		for i < n && raw[i] != ',' && raw[i] != '}' && raw[i] != ']' {
			i++
		}
		if depth == 1 && i < n && raw[i] == ',' {
			expectKey = true
			i++
		}
	}
	return nil, false
}

func isASCIIDocumentType(s []byte) bool {
	if len(s) != 8 {
		return false
	}
	const want = "document"
	for i := 0; i < 8; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != want[i] {
			return false
		}
	}
	return true
}

func extractDocumentResponseStatus(raw []byte, wantFrameID string) (int, bool) {
	if typ, ok := scanTopLevelStringType(raw); ok && !isASCIIDocumentType(typ) {
		return 0, false
	}
	var ev struct {
		FrameID  string `json:"frameId"`
		Type     string `json:"type"`
		Response struct {
			Status int    `json:"status"`
			URL    string `json:"url"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &ev) == nil && strings.EqualFold(ev.Type, "Document") {
		if wantFrameID == "" || ev.FrameID == wantFrameID {
			return ev.Response.Status, true
		}
	}
	return 0, false
}

func Open(ctx context.Context, opts Options, targetURL string) (*OpenResult, error) {
	u, err := validateBrowserOpenURL(targetURL)
	if err != nil {
		return nil, err
	}
	st, cli, err := EnsureSession(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	_ = cli.Call(ctx, "Network.enable", nil, nil)
	loadCh, unsub := cli.Subscribe("Page.loadEventFired")
	defer unsub()
	respCh, unsubResp := cli.Subscribe("Network.responseReceived")
	defer unsubResp()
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
	mainStatus := 0
	drainResponses := func() {
		for {
			select {
			case raw := <-respCh:
				if status, ok := extractDocumentResponseStatus(raw, navResp.FrameID); ok {
					mainStatus = status
				}
			default:
				return
			}
		}
	}
	waitTimer := time.NewTimer(8 * time.Second)
	defer waitTimer.Stop()
	loaded := false
	for !loaded {
		select {
		case raw := <-respCh:
			if status, ok := extractDocumentResponseStatus(raw, navResp.FrameID); ok {
				mainStatus = status
			}
		case <-loadCh:
			loaded = true
		case <-waitTimer.C:
			loaded = true
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	drainResponses()
	if derr := cli.takeDialogError(); derr != nil {
		return nil, derr
	}
	curURL, title := pageURLAndTitle(ctx, cli)
	_, _ = UpdateSessionState(opts.StateDir, st.Session, func(s *SessionState) error {
		s.TargetID = st.TargetID
		s.Refs = nil
		s.SnapshotURL = curURL
		return nil
	})
	res := &OpenResult{Session: st.Session, TargetID: st.TargetID, URL: curURL, Title: title, HTTPStatus: mainStatus}
	if mainStatus >= 400 {
		return res, fmt.Errorf("navigation returned HTTP %d for %s", mainStatus, cmp.Or(curURL, u))
	}
	return res, nil
}

type axValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}
type axProperty struct {
	Name  string   `json:"name"`
	Value *axValue `json:"value"`
}
type axNode struct {
	NodeID           string       `json:"nodeId"`
	Ignored          bool         `json:"ignored"`
	Role             *axValue     `json:"role"`
	Name             *axValue     `json:"name"`
	Description      *axValue     `json:"description"`
	Value            *axValue     `json:"value"`
	Properties       []axProperty `json:"properties"`
	BackendDOMNodeID int64        `json:"backendDOMNodeId"`
	ChildIDs         []string     `json:"childIds"`
}

type axProps struct {
	disabled bool
	readonly bool
	expanded string
	checked  string
	selected bool
	editable string
}

func decodeAXProps(n *axNode) axProps {
	var p axProps
	if n == nil {
		return p
	}
	for _, prop := range n.Properties {
		switch prop.Name {
		case "disabled":
			if b, ok := axValBool(prop.Value); ok {
				p.disabled = b
			}
		case "readonly":
			if b, ok := axValBool(prop.Value); ok {
				p.readonly = b
			}
		case "selected":
			if b, ok := axValBool(prop.Value); ok {
				p.selected = b
			}
		case "expanded":
			if b, ok := axValBool(prop.Value); ok {
				if b {
					p.expanded = "true"
				} else {
					p.expanded = "false"
				}
			}
		case "checked":
			p.checked = axValString(prop.Value)
		case "editable":
			p.editable = axValString(prop.Value)
		}
	}
	return p
}

func axValBool(v *axValue) (bool, bool) {
	if v == nil || v.Value == nil {
		return false, false
	}
	switch x := v.Value.(type) {
	case bool:
		return x, true
	case string:
		if strings.EqualFold(x, "true") {
			return true, true
		}
		if strings.EqualFold(x, "false") {
			return false, true
		}
	}
	return false, false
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

type frameTreeNode struct {
	Frame struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	} `json:"frame"`
	ChildFrames []frameTreeNode `json:"childFrames"`
}

func collectFrameIDs(root frameTreeNode, out *[]string) {
	if root.Frame.ID != "" {
		*out = append(*out, root.Frame.ID)
	}
	for _, cf := range root.ChildFrames {
		collectFrameIDs(cf, out)
	}
}

func mergeFrameAXNodes(ctx context.Context, cli *CDPClient) ([]axNode, error) {
	var treeResp struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := cli.Call(ctx, "Accessibility.getFullAXTree", nil, &treeResp); err != nil {
		return nil, err
	}
	merged := treeResp.Nodes
	var ftResp struct {
		FrameTree frameTreeNode `json:"frameTree"`
	}
	if err := cli.Call(ctx, "Page.getFrameTree", nil, &ftResp); err != nil {
		return merged, nil
	}
	var frameIDs []string
	collectFrameIDs(ftResp.FrameTree, &frameIDs)
	if len(frameIDs) <= 1 {
		return merged, nil
	}
	// Prefix child-frame nodeIds so they never collide with the main frame's nodeIds.
	for _, fid := range frameIDs[1:] {
		var childResp struct {
			Nodes []axNode `json:"nodes"`
		}
		if err := cli.Call(ctx, "Accessibility.getFullAXTree", map[string]any{"frameId": fid}, &childResp); err != nil || len(childResp.Nodes) == 0 {
			continue
		}
		prefix := "f:" + fid + ":"
		for i := range childResp.Nodes {
			n := childResp.Nodes[i]
			n.NodeID = prefix + n.NodeID
			if len(n.ChildIDs) > 0 {
				cids := make([]string, len(n.ChildIDs))
				for j, cid := range n.ChildIDs {
					cids[j] = prefix + cid
				}
				n.ChildIDs = cids
			}
			merged = append(merged, n)
		}
	}
	return merged, nil
}

func fillFallbackButtonNames(ctx context.Context, cli *CDPClient, nodes []axNode) {
	for i := range nodes {
		n := &nodes[i]
		if n.Ignored || n.BackendDOMNodeID <= 0 {
			continue
		}
		role := asciiLowerFast(axValString(n.Role))
		if role != "button" && role != "link" {
			continue
		}
		if axValString(n.Name) != "" {
			continue
		}
		if desc := axValString(n.Description); desc != "" {
			n.Name = &axValue{Type: "string", Value: desc}
			continue
		}
		var nodeResp struct {
			Node struct {
				NodeID int64 `json:"nodeId"`
			} `json:"node"`
		}
		var resolved struct {
			Object struct {
				ObjectID string `json:"objectId"`
			} `json:"object"`
		}
		if err := cli.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": n.BackendDOMNodeID}, &resolved); err == nil && resolved.Object.ObjectID != "" {
			var attrResp struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
				"objectId":      resolved.Object.ObjectID,
				"returnByValue": true,
				"functionDeclaration": `function() {
					return this.getAttribute('title') || this.getAttribute('aria-label') || this.getAttribute('data-testid') || '';
				}`,
			}, &attrResp); err == nil && strings.TrimSpace(attrResp.Result.Value) != "" {
				n.Name = &axValue{Type: "string", Value: strings.TrimSpace(attrResp.Result.Value)}
			}
			_ = nodeResp
		}
	}
}

func Snapshot(ctx context.Context, opts Options, sopts SnapshotOptions) (*SnapshotResult, error) {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	_ = cli.Call(ctx, "Accessibility.enable", nil, nil)
	nodes, err := mergeFrameAXNodes(ctx, cli)
	if err != nil {
		return nil, err
	}
	fillFallbackButtonNames(ctx, cli, nodes)
	curURL, title := pageURLAndTitle(ctx, cli)
	tree, refs := formatAXTree(nodes, title, curURL, sopts)
	for k, e := range refs {
		e.URL = curURL
		refs[k] = e
	}
	_, _ = UpdateSessionState(opts.StateDir, st.Session, func(s *SessionState) error {
		s.TargetID = st.TargetID
		s.Refs = refs
		s.SnapshotURL = curURL
		return nil
	})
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

func findAXRoots(nodes []axNode) []string {
	hasParent := make(map[string]bool, len(nodes))
	for i := range nodes {
		for _, cid := range nodes[i].ChildIDs {
			hasParent[cid] = true
		}
	}
	var roots []string
	for i := range nodes {
		if !hasParent[nodes[i].NodeID] {
			roots = append(roots, nodes[i].NodeID)
		}
	}
	if len(roots) == 0 && len(nodes) > 0 {
		roots = []string{nodes[0].NodeID}
	}
	return roots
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
	refSeq, emitted, truncated := 0, 0, 0
	var walk func(nodeID string, depth int)
	walk = func(nodeID string, depth int) {
		n := byID[nodeID]
		if n == nil {
			return
		}
		nextDepth := depth
		if !n.Ignored {
			role := asciiLowerFast(axValString(n.Role))
			props := decodeAXProps(n)
			isContentEditable := props.editable == "richtext" || props.editable == "plaintext"
			isInteractive := n.BackendDOMNodeID > 0 && (isInteractiveAXRole(role) || isContentEditable)
			if isInteractive {
				if emitted >= maxNodes {
					truncated++
				} else {
					name, val := axValString(n.Name), axValString(n.Value)
					if name == "" {
						name = axValString(n.Description)
					}
					if isContentEditable && !isInteractiveAXRole(role) {
						role = "contenteditable"
					}
					refSeq++
					var ref string
					if refSeq < len(axRefTable) {
						ref = axRefTable[refSeq]
					} else {
						refBuf := append(scratch[:0], '@', 'e')
						refBuf = strconv.AppendInt(refBuf, int64(refSeq), 10)
						ref = string(refBuf)
					}
					refs[ref] = RefEntry{
						Ref:              ref,
						BackendDOMNodeID: n.BackendDOMNodeID,
						Role:             role,
						Name:             name,
						Value:            val,
						URL:              curURL,
						Disabled:         props.disabled,
						ReadOnly:         props.readonly,
					}
					b.WriteByte('\n')
					if !sopts.Compact && depth > 0 {
						b.WriteString(axIndentSpaces[:minInt(depth, 6)*2])
					}
					b.WriteString(ref)
					b.WriteString(" [")
					b.WriteString(role)
					b.WriteByte(']')
					if props.disabled {
						b.WriteString(" [disabled]")
					}
					if props.readonly {
						b.WriteString(" [readonly]")
					}
					if props.expanded != "" {
						b.WriteString(" [expanded=")
						b.WriteString(props.expanded)
						b.WriteByte(']')
					}
					if props.checked != "" && props.checked != "false" {
						b.WriteString(" [checked=")
						b.WriteString(props.checked)
						b.WriteByte(']')
					}
					if props.selected {
						b.WriteString(" [selected]")
					}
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
				}
			} else if !sopts.InteractiveOnly && (isStructuralAXRole(role) || (role == "statictext" && !sopts.Compact)) {
				if name := axValString(n.Name); name != "" {
					if emitted >= maxNodes {
						truncated++
					} else {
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
		}
		for _, cid := range n.ChildIDs {
			walk(cid, nextDepth)
		}
	}
	for _, rootID := range findAXRoots(nodes) {
		walk(rootID, 0)
	}
	if truncated > 0 {
		b.WriteString("\n... [truncated: ")
		b.WriteString(strconv.Itoa(truncated))
		b.WriteString(" more nodes]")
	}
	return b.String(), refs
}

type domSearchNode struct {
	NodeID          int64            `json:"nodeId"`
	ShadowRoots     []domSearchNode  `json:"shadowRoots"`
	ContentDocument *domSearchNode   `json:"contentDocument"`
	Children        []domSearchNode  `json:"children"`
}

func querySelectorPierced(ctx context.Context, cli *CDPClient, root domSearchNode, selector string) int64 {
	var q struct {
		NodeID int64 `json:"nodeId"`
	}
	if root.NodeID > 0 {
		if err := cli.Call(ctx, "DOM.querySelector", map[string]any{"nodeId": root.NodeID, "selector": selector}, &q); err == nil && q.NodeID > 0 {
			return q.NodeID
		}
	}
	for _, sr := range root.ShadowRoots {
		if id := querySelectorPierced(ctx, cli, sr, selector); id > 0 {
			return id
		}
	}
	if root.ContentDocument != nil {
		if id := querySelectorPierced(ctx, cli, *root.ContentDocument, selector); id > 0 {
			return id
		}
	}
	for _, ch := range root.Children {
		if id := querySelectorPierced(ctx, cli, ch, selector); id > 0 {
			return id
		}
	}
	return 0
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
		expectedURL := cmp.Or(entry.URL, st.SnapshotURL)
		if expectedURL != "" {
			if curURL, uerr := evalString(ctx, cli, `location.href`); uerr == nil && curURL != "" && curURL != expectedURL {
				return "", 0, fmt.Errorf("ref %s is stale (page URL changed from %s to %s); run 'pebble browser snapshot' again", refKey, expectedURL, curURL)
			}
		}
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
	nodeID := q.NodeID
	if nodeID == 0 {
		// Fall back to pierced full document walk for open shadow DOM and same-origin iframes.
		var pierced struct {
			Root domSearchNode `json:"root"`
		}
		if err := cli.Call(ctx, "DOM.getDocument", map[string]any{"depth": -1, "pierce": true}, &pierced); err == nil {
			nodeID = querySelectorPierced(ctx, cli, pierced.Root, t)
		}
	}
	if nodeID == 0 {
		return "", 0, fmt.Errorf("selector %q matched no element", t)
	}
	var desc struct {
		Node struct {
			BackendNodeID int64 `json:"backendNodeId"`
		} `json:"node"`
	}
	_ = cli.Call(ctx, "DOM.describeNode", map[string]any{"nodeId": nodeID}, &desc)
	var resolved struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if err := cli.Call(ctx, "DOM.resolveNode", map[string]any{"nodeId": nodeID}, &resolved); err != nil {
		return "", 0, err
	}
	return resolved.Object.ObjectID, desc.Node.BackendNodeID, nil
}
func elementCenter(ctx context.Context, cli *CDPClient, objectID string, backendNodeID int64) (float64, float64, error) {
	if objectID != "" {
		_ = cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":     objectID,
			"awaitPromise": true,
			"functionDeclaration": `function() {
				if (this.scrollIntoViewIfNeeded) this.scrollIntoViewIfNeeded(true);
				else if (this.scrollIntoView) this.scrollIntoView({block:"center",inline:"center"});
				if (document.visibilityState !== 'visible' || typeof requestAnimationFrame !== 'function') {
					return;
				}
				return new Promise(r => {
					let done = false;
					const finish = () => { if (!done) { done = true; r(); } };
					setTimeout(finish, 100);
					requestAnimationFrame(() => requestAnimationFrame(finish));
				});
			}`,
		}, nil)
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
	return 0, 0, errors.New("element is hidden or has no bounding box")
}

func checkElementClickability(ctx context.Context, cli *CDPClient, objectID string, x, y float64) error {
	var resp struct {
		Result struct {
			Value struct {
				Disabled bool   `json:"disabled"`
				Obscured bool   `json:"obscured"`
				Desc     string `json:"desc"`
			} `json:"value"`
		} `json:"result"`
	}
	fn := `function(x, y) {
		if (this.disabled === true || (this.getAttribute && this.getAttribute('aria-disabled') === 'true') || (this.matches && this.matches(':disabled'))) {
			return {disabled: true};
		}
		let root = this.getRootNode ? this.getRootNode() : document;
		let hit = (root && root.elementFromPoint) ? root.elementFromPoint(x, y) : document.elementFromPoint(x, y);
		if (!hit) return {disabled: false, obscured: false};
		if (hit === this || this.contains(hit)) return {disabled: false, obscured: false};
		if (hit.tagName === 'LABEL' && hit.contains(this)) return {disabled: false, obscured: false};
		const tag = hit.tagName ? hit.tagName.toLowerCase() : 'node';
		const id = hit.id ? '#' + hit.id : '';
		const cls = (typeof hit.className === 'string' && hit.className.trim()) ? '.' + hit.className.trim().split(/\s+/).slice(0, 2).join('.') : '';
		return {disabled: false, obscured: true, desc: tag + id + cls};
	}`
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            objectID,
		"functionDeclaration": fn,
		"arguments":           []map[string]any{{"value": x}, {"value": y}},
		"returnByValue":       true,
	}, &resp); err != nil {
		return nil
	}
	if resp.Result.Value.Disabled {
		return errors.New("cannot click disabled element")
	}
	if resp.Result.Value.Obscured {
		return fmt.Errorf("element is obscured by <%s> at (%.0f, %.0f)", resp.Result.Value.Desc, x, y)
	}
	return nil
}

func isElementDisabled(ctx context.Context, cli *CDPClient, objectID string) bool {
	var resp struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":      objectID,
		"returnByValue": true,
		"functionDeclaration": `function() {
			return Boolean(this.disabled === true || (this.getAttribute && this.getAttribute('aria-disabled') === 'true') || (this.matches && this.matches(':disabled')));
		}`,
	}, &resp); err == nil {
		return resp.Result.Value
	}
	return false
}

func Click(ctx context.Context, opts Options, target string, clickCount int) error {
	_, err := ClickWithResult(ctx, opts, target, ClickOptions{Count: clickCount})
	return err
}

func ClickWithResult(ctx context.Context, opts Options, target string, copts ClickOptions) (*ClickResult, error) {
	clickCount := copts.Count
	zzSet(clickCount <= 0, &clickCount, 1)
	button := strings.ToLower(strings.TrimSpace(copts.Button))
	zzSet(button == "", &button, "left")
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	objID, backendID, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return nil, err
	}
	if isElementDisabled(ctx, cli, objID) {
		return nil, errors.New("cannot click disabled element")
	}
	x, y, err := elementCenter(ctx, cli, objID, backendID)
	if err != nil {
		return nil, err
	}
	if err := checkElementClickability(ctx, cli, objID, x, y); err != nil {
		return nil, err
	}
	beforeIDs := make(map[string]struct{})
	if targets, terr := ListCDPTargets(ctx, st.HTTPBase); terr == nil {
		for _, t := range targets {
			if t.Type == "page" {
				beforeIDs[t.ID] = struct{}{}
			}
		}
	}
	if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil); err != nil {
		return nil, err
	}
	for i := 1; i <= clickCount; i++ {
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": button, "clickCount": i}, nil); err != nil {
			return nil, err
		}
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": button, "clickCount": i}, nil); err != nil {
			return nil, err
		}
	}
	res := &ClickResult{}
	if len(beforeIDs) > 0 {
		if targets, terr := ListCDPTargets(ctx, st.HTTPBase); terr == nil {
			for _, t := range targets {
				if t.Type == "page" {
					if _, existed := beforeIDs[t.ID]; !existed {
						res.NewTargets = append(res.NewTargets, t)
					}
				}
			}
		}
	}
	return res, nil
}
func Hover(ctx context.Context, opts Options, target string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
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
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	fn := `function(val) {
		if (this.disabled === true || (this.getAttribute && this.getAttribute('aria-disabled') === 'true')) {
			return 'disabled';
		}
		if (this.readOnly === true || (this.getAttribute && this.getAttribute('aria-readonly') === 'true')) {
			return 'readonly';
		}
		if (this instanceof HTMLInputElement || this instanceof HTMLTextAreaElement) {
			if (this instanceof HTMLInputElement) {
				const t = (this.type || 'text').toLowerCase();
				if (t === 'checkbox' || t === 'radio' || t === 'button' || t === 'submit' || t === 'reset' || t === 'image' || t === 'file') {
					return 'not_editable';
				}
			}
			this.focus();
			const proto = this instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
			const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
			if (setter) setter.call(this, val); else this.value = val;
			this.dispatchEvent(new Event('input', { bubbles: true }));
			this.dispatchEvent(new Event('change', { bubbles: true }));
			return 'ok';
		}
		if (this.isContentEditable) {
			this.focus();
			this.textContent = val;
			this.dispatchEvent(new Event('input', { bubbles: true }));
			return 'ok';
		}
		return 'not_editable';
	}`
	var resp struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": objID, "functionDeclaration": fn, "arguments": []map[string]any{{"value": value}}, "returnByValue": true}, &resp); err != nil {
		return err
	}
	switch resp.Result.Value {
	case "ok":
		return nil
	case "disabled":
		return errors.New("cannot fill disabled element")
	case "readonly":
		return errors.New("cannot fill readonly element")
	default:
		return fmt.Errorf("element %q is not editable (cannot fill)", target)
	}
}
func TypeText(ctx context.Context, opts Options, target, text string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	if strings.TrimSpace(target) != "" {
		objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
		if err != nil {
			return err
		}
		var focusResp struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":      objID,
			"returnByValue": true,
			"functionDeclaration": `function() {
				if (this.disabled === true || (this.getAttribute && this.getAttribute('aria-disabled') === 'true')) return 'disabled';
				if (this.focus) this.focus();
				const root = this.getRootNode ? this.getRootNode() : document;
				const active = (root && root.activeElement) ? root.activeElement : document.activeElement;
				return active === this ? 'ok' : 'not_focused';
			}`,
		}, &focusResp); err != nil {
			return fmt.Errorf("focus %q: %w", target, err)
		}
		switch focusResp.Result.Value {
		case "ok":
		case "disabled":
			return errors.New("cannot type into disabled element")
		default:
			return fmt.Errorf("failed to focus element %q for typing", target)
		}
	}
	return cli.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}
func Select(ctx context.Context, opts Options, target, value string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	objID, _, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	var resp struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	fn := `function(val) {
		if (!(this instanceof HTMLSelectElement)) return 'not_select';
		if (this.disabled) return 'disabled';
		const opts = Array.from(this.options || []);
		let idx = opts.findIndex(o => o.value === val);
		if (idx < 0) idx = opts.findIndex(o => (o.textContent || '').trim() === val);
		if (idx < 0) return 'not_found';
		this.selectedIndex = idx;
		this.dispatchEvent(new Event('input', { bubbles: true }));
		this.dispatchEvent(new Event('change', { bubbles: true }));
		return 'ok';
	}`
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            objID,
		"functionDeclaration": fn,
		"arguments":           []map[string]any{{"value": value}},
		"returnByValue":       true,
	}, &resp); err != nil {
		return err
	}
	switch resp.Result.Value {
	case "ok":
		return nil
	case "disabled":
		return errors.New("cannot select option on disabled element")
	case "not_select":
		return fmt.Errorf("element %q is not a <select> element", target)
	case "not_found":
		return fmt.Errorf("option %q not found in <select> %q", value, target)
	default:
		return fmt.Errorf("select failed for %q", target)
	}
}
func SetFiles(ctx context.Context, opts Options, target string, files []string) error {
	if len(files) == 0 {
		return errors.New("at least one file path is required")
	}
	absFiles := make([]string, len(files))
	for i, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return err
		}
		absFiles[i] = abs
	}
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	objID, backendID, err := resolveNodeObjectID(ctx, cli, st, target)
	if err != nil {
		return err
	}
	var check struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := cli.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":      objID,
		"returnByValue": true,
		"functionDeclaration": `function() {
			if (!(this instanceof HTMLInputElement) || (this.type || '').toLowerCase() !== 'file') return 'not_file';
			if (this.disabled) return 'disabled';
			return 'ok';
		}`,
	}, &check); err != nil {
		return err
	}
	switch check.Result.Value {
	case "ok":
	case "disabled":
		return errors.New("cannot set files on disabled input")
	default:
		return fmt.Errorf("element %q is not an <input type=\"file\">", target)
	}
	return cli.Call(ctx, "DOM.setFileInputFiles", map[string]any{
		"backendNodeId": backendID,
		"files":         absFiles,
	}, nil)
}
func Drag(ctx context.Context, opts Options, fromTarget, toTarget string) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	fromObj, fromBackend, err := resolveNodeObjectID(ctx, cli, st, fromTarget)
	if err != nil {
		return err
	}
	toObj, toBackend, err := resolveNodeObjectID(ctx, cli, st, toTarget)
	if err != nil {
		return err
	}
	x1, y1, err := elementCenter(ctx, cli, fromObj, fromBackend)
	if err != nil {
		return fmt.Errorf("drag source: %w", err)
	}
	x2, y2, err := elementCenter(ctx, cli, toObj, toBackend)
	if err != nil {
		return fmt.Errorf("drag target: %w", err)
	}
	if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x1, "y": y1}, nil); err != nil {
		return err
	}
	if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x1, "y": y1, "button": "left", "clickCount": 1}, nil); err != nil {
		return err
	}
	const steps = 6
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		cx, cy := x1+(x2-x1)*t, y1+(y2-y1)*t
		if err := cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": cx, "y": cy, "button": "left"}, nil); err != nil {
			return err
		}
	}
	return cli.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x2, "y": y2, "button": "left", "clickCount": 1}, nil)
}
func PressKey(ctx context.Context, opts Options, combo string) error {
	_, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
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
	return ScrollTarget(ctx, opts, "", x, y, dx, dy)
}
func ScrollTarget(ctx context.Context, opts Options, target string, x, y, dx, dy float64) error {
	st, cli, err := EnsureSession(ctx, opts, false)
	if err != nil {
		return err
	}
	defer cli.Close()
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
	if strings.TrimSpace(target) != "" {
		objID, backendID, err := resolveNodeObjectID(ctx, cli, st, target)
		if err != nil {
			return err
		}
		tx, ty, err := elementCenter(ctx, cli, objID, backendID)
		if err != nil {
			return err
		}
		x, y = tx, ty
	} else if x == 0 && y == 0 {
		var vp struct {
			Result struct {
				Value struct {
					X float64 `json:"x"`
					Y float64 `json:"y"`
				} `json:"value"`
			} `json:"result"`
		}
		if err := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": `({x: window.innerWidth/2, y: window.innerHeight/2})`, "returnByValue": true}, &vp); err == nil && vp.Result.Value.X > 0 && vp.Result.Value.Y > 0 {
			x, y = vp.Result.Value.X, vp.Result.Value.Y
		} else {
			x, y = 400, 400
		}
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
	cli.EnableDialogGuard(ctx, opts.DialogPolicy)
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
const defaultScreenshotTimeout = 30 * time.Second

var screenshotTimeout = defaultScreenshotTimeout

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
	callCtx := ctx
	var timeoutUsed time.Duration
	if t := screenshotTimeout; t > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, t)
		timeoutUsed = t
		defer cancel()
	}
	if err := cli.Call(callCtx, "Page.captureScreenshot", params, &resp); err != nil {
		if timeoutUsed > 0 && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, fmt.Errorf("page screenshot timed out after %s (page may still be loading or compositor is stalled): %w", timeoutUsed, err)
		}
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
	_, _ = UpdateSessionState(opts.StateDir, st.Session, func(s *SessionState) error {
		s.TargetID = t.ID
		s.Refs = nil
		s.SnapshotURL = ""
		return nil
	})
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
	_, _ = UpdateSessionState(opts.StateDir, st.Session, func(s *SessionState) error {
		s.TargetID = chosen.ID
		s.Refs = nil
		s.SnapshotURL = ""
		return nil
	})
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
		_, _ = UpdateSessionState(opts.StateDir, st.Session, func(s *SessionState) error {
			if s.TargetID == id {
				s.TargetID = ""
				s.Refs = nil
				s.SnapshotURL = ""
			}
			return nil
		})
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
