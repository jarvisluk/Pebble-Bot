package push

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type pooledPushJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
	raw []byte
}

var pushJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledPushJSONEncoder{raw: make([]byte, 0, 512)}
		p.buf.Grow(512)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

const pushHexDigits = "0123456789abcdef"

func appendPushJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			i++
			continue
		}
		if c >= 0x80 {
			if c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9) {
				if start < i {
					dst = append(dst, s[start:i]...)
				}
				if s[i+2] == 0xa8 {
					dst = append(dst, `\u2028`...)
				} else {
					dst = append(dst, `\u2029`...)
				}
				i += 3
				start = i
				continue
			}
			i++
			continue
		}
		if start < i {
			dst = append(dst, s[start:i]...)
		}
		switch c {
		case '"', '\\':
			dst = append(dst, '\\', c)
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', pushHexDigits[c>>4], pushHexDigits[c&0x0f])
		}
		i++
		start = i
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func appendPushJSONFloat(dst []byte, f float64) ([]byte, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return dst, false
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		n := len(dst)
		if n-start >= 4 && dst[n-4] == 'e' && (dst[n-3] == '+' || dst[n-3] == '-') && dst[n-2] == '0' {
			dst[n-2] = dst[n-1]
			dst = dst[:n-1]
		}
	}
	return dst, true
}

func appendPushStringSlice(dst []byte, ss []string) []byte {
	dst = append(dst, '[')
	for i, s := range ss {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendPushJSONString(dst, s)
	}
	return append(dst, ']')
}

func appendLiveActivityBotItemJSON(dst []byte, b LiveActivityBotItem) ([]byte, bool) {
	dst = append(dst, `{"botId":`...)
	dst = appendPushJSONString(dst, b.BotID)
	dst = append(dst, `,"botName":`...)
	dst = appendPushJSONString(dst, b.BotName)
	if b.BotAvatar != "" {
		dst = append(dst, `,"botAvatar":`...)
		dst = appendPushJSONString(dst, b.BotAvatar)
	}
	if b.BotColor != "" {
		dst = append(dst, `,"botColor":`...)
		dst = appendPushJSONString(dst, b.BotColor)
	}
	dst = append(dst, `,"phase":`...)
	dst = appendPushJSONString(dst, b.Phase)
	dst = append(dst, `,"statusText":`...)
	dst = appendPushJSONString(dst, b.StatusText)
	dst = append(dst, `,"startedAt":`...)
	var ok bool
	dst, ok = appendPushJSONFloat(dst, b.StartedAt)
	if !ok {
		return dst, false
	}
	if b.Summary != "" {
		dst = append(dst, `,"summary":`...)
		dst = appendPushJSONString(dst, b.Summary)
	}
	if len(b.RecentTools) > 0 {
		dst = append(dst, `,"recentTools":`...)
		dst = appendPushStringSlice(dst, b.RecentTools)
	}
	if b.ActiveSubBotCount != 0 {
		dst = append(dst, `,"activeSubBotCount":`...)
		dst = strconv.AppendInt(dst, int64(b.ActiveSubBotCount), 10)
	}
	if b.BlockedSubBotCount != 0 {
		dst = append(dst, `,"blockedSubBotCount":`...)
		dst = strconv.AppendInt(dst, int64(b.BlockedSubBotCount), 10)
	}
	return append(dst, '}'), true
}

func appendLiveActivitySubBotItemJSON(dst []byte, sb LiveActivitySubBotItem) []byte {
	dst = append(dst, `{"taskId":`...)
	dst = appendPushJSONString(dst, sb.TaskID)
	dst = append(dst, `,"label":`...)
	dst = appendPushJSONString(dst, sb.Label)
	if sb.Avatar != "" {
		dst = append(dst, `,"avatar":`...)
		dst = appendPushJSONString(dst, sb.Avatar)
	}
	if sb.Color != "" {
		dst = append(dst, `,"color":`...)
		dst = appendPushJSONString(dst, sb.Color)
	}
	dst = append(dst, `,"phase":`...)
	dst = appendPushJSONString(dst, sb.Phase)
	dst = append(dst, `,"statusText":`...)
	dst = appendPushJSONString(dst, sb.StatusText)
	return append(dst, '}')
}

func appendLiveActivityContentStateJSON(dst []byte, cs *LiveActivityContentState) ([]byte, bool) {
	dst = append(dst, `{"phase":`...)
	dst = appendPushJSONString(dst, cs.Phase)
	dst = append(dst, `,"statusText":`...)
	dst = appendPushJSONString(dst, cs.StatusText)
	dst = append(dst, `,"stepCount":`...)
	dst = strconv.AppendInt(dst, int64(cs.StepCount), 10)
	dst = append(dst, `,"startedAt":`...)
	var ok bool
	dst, ok = appendPushJSONFloat(dst, cs.StartedAt)
	if !ok {
		return dst, false
	}
	if cs.Summary != "" {
		dst = append(dst, `,"summary":`...)
		dst = appendPushJSONString(dst, cs.Summary)
	}
	if cs.TakeoverReason != "" {
		dst = append(dst, `,"takeoverReason":`...)
		dst = appendPushJSONString(dst, cs.TakeoverReason)
	}
	if cs.ActiveTaskCount != 0 {
		dst = append(dst, `,"activeTaskCount":`...)
		dst = strconv.AppendInt(dst, int64(cs.ActiveTaskCount), 10)
	}
	if cs.QueuedCount != 0 {
		dst = append(dst, `,"queuedCount":`...)
		dst = strconv.AppendInt(dst, int64(cs.QueuedCount), 10)
	}
	if len(cs.RecentTools) > 0 {
		dst = append(dst, `,"recentTools":`...)
		dst = appendPushStringSlice(dst, cs.RecentTools)
	}
	if cs.BotID != "" {
		dst = append(dst, `,"botId":`...)
		dst = appendPushJSONString(dst, cs.BotID)
	}
	if cs.BotName != "" {
		dst = append(dst, `,"botName":`...)
		dst = appendPushJSONString(dst, cs.BotName)
	}
	if cs.BotAvatar != "" {
		dst = append(dst, `,"botAvatar":`...)
		dst = appendPushJSONString(dst, cs.BotAvatar)
	}
	if cs.BotColor != "" {
		dst = append(dst, `,"botColor":`...)
		dst = appendPushJSONString(dst, cs.BotColor)
	}
	if cs.TargetName != "" {
		dst = append(dst, `,"targetName":`...)
		dst = appendPushJSONString(dst, cs.TargetName)
	}
	if len(cs.Bots) > 0 {
		dst = append(dst, `,"bots":[`...)
		for i, item := range cs.Bots {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst, ok = appendLiveActivityBotItemJSON(dst, item)
			if !ok {
				return dst, false
			}
		}
		dst = append(dst, ']')
	}
	if cs.TotalActiveBots != 0 {
		dst = append(dst, `,"totalActiveBots":`...)
		dst = strconv.AppendInt(dst, int64(cs.TotalActiveBots), 10)
	}
	if len(cs.SubBots) > 0 {
		dst = append(dst, `,"subBots":[`...)
		for i, sb := range cs.SubBots {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendLiveActivitySubBotItemJSON(dst, sb)
		}
		dst = append(dst, ']')
	}
	if cs.OverflowSubBotCount != 0 {
		dst = append(dst, `,"overflowSubBotCount":`...)
		dst = strconv.AppendInt(dst, int64(cs.OverflowSubBotCount), 10)
	}
	if cs.BlockedSubBotCount != 0 {
		dst = append(dst, `,"blockedSubBotCount":`...)
		dst = strconv.AppendInt(dst, int64(cs.BlockedSubBotCount), 10)
	}
	return append(dst, '}'), true
}

func appendAPNSPayloadJSON(dst []byte, p APNSPayload) ([]byte, bool) {
	dst = append(dst, `{"aps":{`...)
	apsFirst := true
	addAPSComma := func() {
		if !apsFirst {
			dst = append(dst, ',')
		}
		apsFirst = false
	}
	aps := p.APS
	if aps.Alert != nil {
		addAPSComma()
		dst = append(dst, `"alert":{`...)
		aFirst := true
		if aps.Alert.Title != "" {
			dst = append(dst, `"title":`...)
			dst = appendPushJSONString(dst, aps.Alert.Title)
			aFirst = false
		}
		if aps.Alert.Subtitle != "" {
			if !aFirst {
				dst = append(dst, ',')
			}
			dst = append(dst, `"subtitle":`...)
			dst = appendPushJSONString(dst, aps.Alert.Subtitle)
			aFirst = false
		}
		if aps.Alert.Body != "" {
			if !aFirst {
				dst = append(dst, ',')
			}
			dst = append(dst, `"body":`...)
			dst = appendPushJSONString(dst, aps.Alert.Body)
		}
		dst = append(dst, '}')
	}
	if aps.Badge != nil {
		addAPSComma()
		dst = append(dst, `"badge":`...)
		dst = strconv.AppendInt(dst, int64(*aps.Badge), 10)
	}
	if aps.Sound != "" {
		addAPSComma()
		dst = append(dst, `"sound":`...)
		dst = appendPushJSONString(dst, aps.Sound)
	}
	if aps.InterruptionLevel != "" {
		addAPSComma()
		dst = append(dst, `"interruption-level":`...)
		dst = appendPushJSONString(dst, aps.InterruptionLevel)
	}
	if aps.MutableContent != 0 {
		addAPSComma()
		dst = append(dst, `"mutable-content":`...)
		dst = strconv.AppendInt(dst, int64(aps.MutableContent), 10)
	}
	if aps.ThreadID != "" {
		addAPSComma()
		dst = append(dst, `"thread-id":`...)
		dst = appendPushJSONString(dst, aps.ThreadID)
	}
	if aps.Event != "" {
		addAPSComma()
		dst = append(dst, `"event":`...)
		dst = appendPushJSONString(dst, aps.Event)
	}
	if aps.AttributesType != "" {
		addAPSComma()
		dst = append(dst, `"attributes-type":`...)
		dst = appendPushJSONString(dst, aps.AttributesType)
	}
	if aps.Attributes != nil {
		addAPSComma()
		dst = append(dst, `"attributes":{"kind":`...)
		dst = appendPushJSONString(dst, aps.Attributes.Kind)
		if aps.Attributes.BotID != "" {
			dst = append(dst, `,"botId":`...)
			dst = appendPushJSONString(dst, aps.Attributes.BotID)
		}
		if aps.Attributes.BotName != "" {
			dst = append(dst, `,"botName":`...)
			dst = appendPushJSONString(dst, aps.Attributes.BotName)
		}
		if aps.Attributes.BotAvatar != "" {
			dst = append(dst, `,"botAvatar":`...)
			dst = appendPushJSONString(dst, aps.Attributes.BotAvatar)
		}
		if aps.Attributes.BotColor != "" {
			dst = append(dst, `,"botColor":`...)
			dst = appendPushJSONString(dst, aps.Attributes.BotColor)
		}
		if aps.Attributes.Target != "" {
			dst = append(dst, `,"target":`...)
			dst = appendPushJSONString(dst, aps.Attributes.Target)
		}
		if aps.Attributes.TargetName != "" {
			dst = append(dst, `,"targetName":`...)
			dst = appendPushJSONString(dst, aps.Attributes.TargetName)
		}
		dst = append(dst, '}')
	}
	if aps.ContentState != nil {
		addAPSComma()
		dst = append(dst, `"content-state":`...)
		var ok bool
		dst, ok = appendLiveActivityContentStateJSON(dst, aps.ContentState)
		if !ok {
			return dst, false
		}
	}
	if aps.Timestamp != 0 {
		addAPSComma()
		dst = append(dst, `"timestamp":`...)
		dst = strconv.AppendInt(dst, aps.Timestamp, 10)
	}
	if aps.DismissalDate != 0 {
		addAPSComma()
		dst = append(dst, `"dismissal-date":`...)
		dst = strconv.AppendInt(dst, aps.DismissalDate, 10)
	}
	dst = append(dst, '}')
	if p.DeepLink != "" {
		dst = append(dst, `,"deepLink":`...)
		dst = appendPushJSONString(dst, p.DeepLink)
	}
	if p.BotID != "" {
		dst = append(dst, `,"botId":`...)
		dst = appendPushJSONString(dst, p.BotID)
	}
	if p.BotName != "" {
		dst = append(dst, `,"botName":`...)
		dst = appendPushJSONString(dst, p.BotName)
	}
	if p.BotAvatar != "" {
		dst = append(dst, `,"botAvatar":`...)
		dst = appendPushJSONString(dst, p.BotAvatar)
	}
	if p.BotColor != "" {
		dst = append(dst, `,"botColor":`...)
		dst = appendPushJSONString(dst, p.BotColor)
	}
	if p.TaskID != "" {
		dst = append(dst, `,"taskId":`...)
		dst = appendPushJSONString(dst, p.TaskID)
	}
	if p.TaskLabel != "" {
		dst = append(dst, `,"taskLabel":`...)
		dst = appendPushJSONString(dst, p.TaskLabel)
	}
	if p.Target != "" {
		dst = append(dst, `,"target":`...)
		dst = appendPushJSONString(dst, p.Target)
	}
	if p.Kind != "" {
		dst = append(dst, `,"kind":`...)
		dst = appendPushJSONString(dst, p.Kind)
	}
	if !p.Loc.IsEmpty() {
		dst = append(dst, `,"loc":{`...)
		locFirst := true
		addLocComma := func() {
			if !locFirst {
				dst = append(dst, ',')
			}
			locFirst = false
		}
		if p.Loc.TitleKey != "" {
			addLocComma()
			dst = append(dst, `"titleKey":`...)
			dst = appendPushJSONString(dst, p.Loc.TitleKey)
		}
		if len(p.Loc.TitleArgs) > 0 {
			addLocComma()
			dst = append(dst, `"titleArgs":`...)
			dst = appendPushStringSlice(dst, p.Loc.TitleArgs)
		}
		if p.Loc.SubtitleKey != "" {
			addLocComma()
			dst = append(dst, `"subtitleKey":`...)
			dst = appendPushJSONString(dst, p.Loc.SubtitleKey)
		}
		if len(p.Loc.SubtitleArgs) > 0 {
			addLocComma()
			dst = append(dst, `"subtitleArgs":`...)
			dst = appendPushStringSlice(dst, p.Loc.SubtitleArgs)
		}
		if p.Loc.BodyKey != "" {
			addLocComma()
			dst = append(dst, `"bodyKey":`...)
			dst = appendPushJSONString(dst, p.Loc.BodyKey)
		}
		if len(p.Loc.BodyArgs) > 0 {
			addLocComma()
			dst = append(dst, `"bodyArgs":`...)
			dst = appendPushStringSlice(dst, p.Loc.BodyArgs)
		}
		dst = append(dst, '}')
	}
	return append(dst, '}'), true
}

func encodePushJSONPooled(v any) (*pooledPushJSONEncoder, []byte, error) {
	p := pushJSONEncPool.Get().(*pooledPushJSONEncoder)
	switch payload := v.(type) {
	case APNSPayload:
		if out, ok := appendAPNSPayloadJSON(p.raw[:0], payload); ok {
			p.raw = out
			return p, p.raw, nil
		}
	case *APNSPayload:
		if payload != nil {
			if out, ok := appendAPNSPayloadJSON(p.raw[:0], *payload); ok {
				p.raw = out
				return p, p.raw, nil
			}
		}
	}
	p.buf.Reset()
	if err := p.enc.Encode(v); err != nil {
		releasePushJSONEncoder(p)
		return nil, nil, err
	}
	b := p.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return p, b, nil
}

func releasePushJSONEncoder(p *pooledPushJSONEncoder) {
	if p != nil && p.buf.Cap() <= 64<<10 && cap(p.raw) <= 64<<10 {
		p.buf.Reset()
		p.raw = p.raw[:0]
		pushJSONEncPool.Put(p)
	}
}

func apnsPriorityString(priority int) string {
	switch priority {
	case 10:
		return "10"
	case 5:
		return "5"
	case 1:
		return "1"
	default:
		return strconv.Itoa(priority)
	}
}

const apnsProdBaseURL, apnsSandboxBaseURL, jwtCacheTTL, apnsMaxPayloadBytes, apnsMaxCollapseID, apnsMaxTokenHexLen = "https://api.push.apple.com", "https://api.sandbox.push.apple.com", 50 * time.Minute, 4096, 64, 512

type APNsSenderOptions struct {
	KeyPath, KeyPEM, KeyID, TeamID, DefaultBundle, DefaultEnv, BaseURLProd, BaseURLSandbox string
	HTTPClient                                                                             *http.Client
}
type apnsJWTCache struct {
	token      string
	authHeader string
	issuedUnix int64
}

type APNsSender struct {
	key                                                                   *ecdsa.PrivateKey
	keyID, teamID, defaultBundle, defaultEnv, baseURLProd, baseURLSandbox string
	client                                                                *http.Client
	nowFn                                                                 func() time.Time
	jwtMu                                                                 sync.Mutex
	jwtCache                                                              atomic.Pointer[apnsJWTCache]
}

func NewAPNsSender(opts APNsSenderOptions) (*APNsSender, error) {
	pemBytes := []byte(strings.TrimSpace(opts.KeyPEM))
	if len(pemBytes) == 0 && strings.TrimSpace(opts.KeyPath) != "" {
		b, err := os.ReadFile(strings.TrimSpace(opts.KeyPath))
		if err != nil {
			return nil, fmt.Errorf("read apns key %s: %w", opts.KeyPath, err)
		}
		pemBytes = b
	}
	if len(pemBytes) == 0 || strings.TrimSpace(opts.KeyID) == "" || strings.TrimSpace(opts.TeamID) == "" {
		return nil, ErrNotConfigured
	}
	key, err := parseP8PrivateKey(pemBytes)
	if err != nil {
		return nil, err
	}
	client := opts.HTTPClient
	zzIf(client == nil, func() { client = &http.Client{Timeout: 15 * time.Second} })
	prodURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLProd), "/")
	prodURL = cmp.Or(prodURL, apnsProdBaseURL)
	sandboxURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLSandbox), "/")
	sandboxURL = cmp.Or(sandboxURL, apnsSandboxBaseURL)
	defaultEnv := strings.ToLower(strings.TrimSpace(opts.DefaultEnv))
	zzIf(defaultEnv != "sandbox", func() { defaultEnv = "production" })
	return &APNsSender{key: key, keyID: strings.TrimSpace(opts.KeyID), teamID: strings.TrimSpace(opts.TeamID), defaultBundle: strings.TrimSpace(opts.DefaultBundle), defaultEnv: defaultEnv, baseURLProd: prodURL, baseURLSandbox: sandboxURL, client: client, nowFn: time.Now}, nil
}
func (s *APNsSender) Mode() string                          { return "direct" }
func (s *APNsSender) SupportsPlatform(platform string) bool { return isApplePlatform(platform) }
func isApplePlatform(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "ios", "ipados", "macos", "apple":
		return true
	default:
		return false
	}
}
func isValidAPNsHexToken(tok string) bool {
	if len(tok) == 0 || len(tok) > apnsMaxTokenHexLen {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if c := tok[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
func normalizeAPNsCollapseID(raw string) string {
	cid := strings.TrimSpace(raw)
	if cid == "" {
		return ""
	}
	if len(cid) <= apnsMaxCollapseID {
		return cid
	}
	sum := sha256.Sum256([]byte(cid))
	return hex.EncodeToString(sum[:])
}
func (s *APNsSender) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}
func buildAPNsHeaders(authHeader string, pushType PushType, topic, priorityStr, collapseID string) http.Header {
	var vals [6]string
	vals[0] = authHeader
	vals[1] = "application/json"
	vals[2] = string(pushType)
	vals[3] = topic
	vals[4] = priorityStr
	h := make(http.Header, 6)
	h["Authorization"] = vals[0:1:1]
	h["Content-Type"] = vals[1:2:2]
	h["Apns-Push-Type"] = vals[2:3:3]
	h["Apns-Topic"] = vals[3:4:4]
	h["Apns-Priority"] = vals[4:5:5]
	if collapseID != "" {
		vals[5] = collapseID
		h["Apns-Collapse-Id"] = vals[5:6:6]
	}
	return h
}

func (s *APNsSender) Send(ctx context.Context, req SendRequest) error {
	if plat := strings.TrimSpace(req.Platform); plat != "" && !s.SupportsPlatform(plat) {
		return fmt.Errorf("%w: %s", ErrUnsupportedPlatform, plat)
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" {
		return errors.New("device token is required")
	}
	if !isValidAPNsHexToken(tok) {
		return errors.New("invalid APNs device token format")
	}
	bundleID, topic := cmp.Or(strings.TrimSpace(req.BundleID), s.defaultBundle), strings.TrimSpace(req.Topic)
	if topic == "" {
		if bundleID == "" {
			return errors.New("bundleId or topic is required")
		}
		if req.PushType == PushTypeLiveActivity {
			topic = bundleID + ".push-type.liveactivity"
		} else {
			topic = bundleID
		}
	}
	env := strings.ToLower(strings.TrimSpace(req.Env))
	env = cmp.Or(env, s.defaultEnv)
	baseURL := s.baseURLProd
	zzIf(env == "sandbox", func() { baseURL = s.baseURLSandbox })
	enc, body, err := encodePushJSONPooled(req.Payload)
	if err != nil {
		return err
	}
	defer releasePushJSONEncoder(enc)
	if len(body) > apnsMaxPayloadBytes {
		return fmt.Errorf("apns payload exceeds %d bytes (%d)", apnsMaxPayloadBytes, len(body))
	}
	endpoint, pushType := baseURL+"/3/device/"+tok, req.PushType
	pushType = cmp.Or(pushType, PushTypeAlert)
	priority := req.Priority
	zzIf(priority == 0, func() { priority = 10 })
	collapseID := normalizeAPNsCollapseID(req.CollapseID)
	priorityStr := apnsPriorityString(priority)
	for attempt := 0; attempt < 2; attempt++ {
		jwtStr, authHeader, err := s.bearerJWTWithHeader()
		if err != nil {
			return &DeliveryError{Code: "apns_auth_invalid", Provider: "apns", Message: fmt.Sprintf("APNs signing key error: %v", err), Err: err}
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		httpReq.Header = buildAPNsHeaders(authHeader, pushType, topic, priorityStr, collapseID)
		resp, err := s.client.Do(httpReq)
		if err != nil {
			return err
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			return nil
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		apnsID := strings.TrimSpace(resp.Header.Get("apns-id"))
		var apnsErr struct {
			Reason string `json:"reason"`
		}
		if _ = json.Unmarshal(respBody, &apnsErr); resp.StatusCode == http.StatusForbidden && (apnsErr.Reason == "ExpiredProviderToken" || apnsErr.Reason == "InvalidProviderToken") {
			s.invalidateJWT(jwtStr)
			if attempt == 0 {
				continue
			}
		}
		idSuffix := ""
		if apnsID != "" {
			idSuffix = " apns-id=" + apnsID
		}
		if resp.StatusCode == http.StatusGone || apnsErr.Reason == "BadDeviceToken" || apnsErr.Reason == "Unregistered" || apnsErr.Reason == "DeviceTokenNotForTopic" {
			return fmt.Errorf("%w: status=%d reason=%s%s", ErrInvalidToken, resp.StatusCode, apnsErr.Reason, idSuffix)
		}
		if resp.StatusCode == http.StatusForbidden && (apnsErr.Reason == "ExpiredProviderToken" || apnsErr.Reason == "InvalidProviderToken" || apnsErr.Reason == "InvalidProviderCertificate" || apnsErr.Reason == "ExpiredProviderCertificate") {
			return &DeliveryError{
				Code:     "apns_auth_invalid",
				Provider: "apns",
				Message:  fmt.Sprintf("apns error status=%d reason=%s%s", resp.StatusCode, apnsErr.Reason, idSuffix),
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests || apnsErr.Reason == "TooManyRequests" {
			return &DeliveryError{
				Code:     "apns_rate_limited",
				Provider: "apns",
				Message:  fmt.Sprintf("apns error status=%d reason=%s%s", resp.StatusCode, apnsErr.Reason, idSuffix),
				Err:      ErrTransient,
			}
		}
		if resp.StatusCode >= 500 || apnsErr.Reason == "InternalServerError" || apnsErr.Reason == "ServiceUnavailable" || apnsErr.Reason == "Shutdown" {
			return &DeliveryError{
				Code:     "apns_unavailable",
				Provider: "apns",
				Message:  fmt.Sprintf("apns error status=%d reason=%s%s", resp.StatusCode, apnsErr.Reason, idSuffix),
				Err:      ErrTransient,
			}
		}
		return &DeliveryError{
			Code:     "apns_bad_config",
			Provider: "apns",
			Message:  fmt.Sprintf("apns error status=%d reason=%s%s", resp.StatusCode, apnsErr.Reason, idSuffix),
		}
	}
	return &DeliveryError{Code: "apns_auth_invalid", Provider: "apns", Message: "apns request failed after token refresh"}
}
func (s *APNsSender) invalidateJWT(stale string) {
	s.jwtMu.Lock()
	if cur := s.jwtCache.Load(); cur != nil && cur.token == stale {
		s.jwtCache.Store(nil)
	}
	s.jwtMu.Unlock()
}
func (s *APNsSender) bearerJWT() (string, error) {
	tok, _, err := s.bearerJWTWithHeader()
	return tok, err
}
func (s *APNsSender) bearerJWTWithHeader() (string, string, error) {
	nowUnix := s.now().Unix()
	if cur := s.jwtCache.Load(); cur != nil {
		if age := nowUnix - cur.issuedUnix; cur.token != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
			return cur.token, cur.authHeader, nil
		}
	}
	s.jwtMu.Lock()
	defer s.jwtMu.Unlock()
	nowUnix = s.now().Unix()
	if cur := s.jwtCache.Load(); cur != nil {
		if age := nowUnix - cur.issuedUnix; cur.token != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
			return cur.token, cur.authHeader, nil
		}
	}
	tok, err := signES256JWT(s.key, s.keyID, s.teamID, nowUnix)
	if err != nil {
		return "", "", err
	}
	authHdr := "bearer " + tok
	s.jwtCache.Store(&apnsJWTCache{token: tok, authHeader: authHdr, issuedUnix: nowUnix})
	return tok, authHdr, nil
}
func signES256JWT(key *ecdsa.PrivateKey, keyID, teamID string, iat int64) (string, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return "", errors.New("APNs signing key must use P-256 curve")
	}
	var hdrArr [128]byte
	hdr := append(hdrArr[:0], `{"alg":"ES256","kid":`...)
	hdr = appendPushJSONString(hdr, keyID)
	hdr = append(hdr, '}')

	var clmArr [128]byte
	clm := append(clmArr[:0], `{"iss":`...)
	clm = appendPushJSONString(clm, teamID)
	clm = append(clm, `,"iat":`...)
	clm = strconv.AppendInt(clm, iat, 10)
	clm = append(clm, '}')

	hdrEncLen := base64.RawURLEncoding.EncodedLen(len(hdr))
	clmEncLen := base64.RawURLEncoding.EncodedLen(len(clm))
	sigEncLen := base64.RawURLEncoding.EncodedLen(64)
	totalLen := hdrEncLen + 1 + clmEncLen + 1 + sigEncLen

	var tokenArr [384]byte
	var tokenBuf []byte
	if totalLen <= len(tokenArr) {
		tokenBuf = tokenArr[:totalLen]
	} else {
		tokenBuf = make([]byte, totalLen)
	}
	base64.RawURLEncoding.Encode(tokenBuf[:hdrEncLen], hdr)
	tokenBuf[hdrEncLen] = '.'
	clmStart := hdrEncLen + 1
	base64.RawURLEncoding.Encode(tokenBuf[clmStart:clmStart+clmEncLen], clm)
	signingEnd := clmStart + clmEncLen

	sum := sha256.Sum256(tokenBuf[:signingEnd])
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	var sigArr [64]byte
	if err := encodeP1363Into(sigArr[:], r, s, 32); err != nil {
		return "", err
	}
	tokenBuf[signingEnd] = '.'
	base64.RawURLEncoding.Encode(tokenBuf[signingEnd+1:], sigArr[:])
	return string(tokenBuf), nil
}
func encodeP1363Into(out []byte, r, s *big.Int, coordLen int) error {
	if r.BitLen() > coordLen*8 || s.BitLen() > coordLen*8 {
		return fmt.Errorf("ECDSA signature coordinate exceeds %d bytes", coordLen)
	}
	r.FillBytes(out[:coordLen])
	s.FillBytes(out[coordLen : coordLen*2])
	return nil
}
func encodeP1363(r, s *big.Int, coordLen int) ([]byte, error) {
	out := make([]byte, coordLen*2)
	if err := encodeP1363Into(out, r, s, coordLen); err != nil {
		return nil, err
	}
	return out, nil
}
func parseP8PrivateKey(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("invalid APNs .p8 PEM")
	}
	var ec *ecdsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
		ecKey, ecErr := x509.ParseECPrivateKey(block.Bytes)
		if ecErr != nil {
			return nil, fmt.Errorf("parse APNs private key: %w", err)
		}
		ec = ecKey
	} else {
		ok := false
		if ec, ok = parsed.(*ecdsa.PrivateKey); !ok {
			return nil, errors.New("APNs key is not ECDSA")
		}
	}
	if ec.Curve != elliptic.P256() {
		curveName := "unknown"
		zzIf(ec.Curve != nil && ec.Curve.Params() != nil && ec.Curve.Params().Name != "", func() { curveName = ec.Curve.Params().Name })
		return nil, fmt.Errorf("APNs key must use P-256 curve (got %s)", curveName)
	}
	return ec, nil
}
