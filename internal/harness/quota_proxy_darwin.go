//go:build darwin

package harness

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	macProxyMu      sync.Mutex
	macProxyCached  map[string]string
	macProxyFetched time.Time
)

const macProxyCacheTTL = 30 * time.Second

func hasExplicitProxyEnv() bool {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	return false
}

// quotaProxyEnv returns macOS System Proxy settings as standard proxy env vars
// when the daemon process (e.g. LaunchServices GUI app) has no explicit proxy env set.
func quotaProxyEnv() map[string]string {
	if hasExplicitProxyEnv() {
		return nil
	}
	macProxyMu.Lock()
	defer macProxyMu.Unlock()
	if time.Since(macProxyFetched) < macProxyCacheTTL {
		return cloneStringMap(macProxyCached)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	macProxyFetched = time.Now()
	if err != nil {
		macProxyCached = nil
		return nil
	}
	macProxyCached = parseScutilProxy(string(out))
	return cloneStringMap(macProxyCached)
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func parseScutilProxy(raw string) map[string]string {
	var (
		httpEnable, httpsEnable, socksEnable bool
		httpHost, httpPort                   string
		httpsHost, httpsPort                 string
		socksHost, socksPort                 string
		exceptions                           []string
		inExceptions                         bool
	)
	for rem := raw; rem != ""; {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line, rem = rem[:nl], rem[nl+1:]
		} else {
			line, rem = rem, ""
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "ExceptionsList") && strings.Contains(trimmed, "{") {
			inExceptions = true
			continue
		}
		if inExceptions {
			if trimmed == "}" {
				inExceptions = false
				continue
			}
			if _, val, ok := strings.Cut(trimmed, ":"); ok {
				if v := strings.TrimSpace(val); v != "" {
					exceptions = append(exceptions, v)
				}
			}
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "HTTPEnable":
			httpEnable = val == "1"
		case "HTTPProxy":
			httpHost = val
		case "HTTPPort":
			httpPort = val
		case "HTTPSEnable":
			httpsEnable = val == "1"
		case "HTTPSProxy":
			httpsHost = val
		case "HTTPSPort":
			httpsPort = val
		case "SOCKSEnable":
			socksEnable = val == "1"
		case "SOCKSProxy":
			socksHost = val
		case "SOCKSPort":
			socksPort = val
		}
	}
	env := make(map[string]string)
	if httpEnable && httpHost != "" && httpPort != "" {
		u := "http://" + httpHost + ":" + httpPort
		env["HTTP_PROXY"] = u
		env["http_proxy"] = u
	}
	if httpsEnable && httpsHost != "" && httpsPort != "" {
		u := "http://" + httpsHost + ":" + httpsPort
		env["HTTPS_PROXY"] = u
		env["https_proxy"] = u
	}
	if socksEnable && socksHost != "" && socksPort != "" && env["HTTPS_PROXY"] == "" && env["HTTP_PROXY"] == "" {
		u := "socks5://" + socksHost + ":" + socksPort
		env["ALL_PROXY"] = u
		env["all_proxy"] = u
	}
	if len(env) == 0 {
		return nil
	}
	if len(exceptions) > 0 && strings.TrimSpace(os.Getenv("NO_PROXY")) == "" && strings.TrimSpace(os.Getenv("no_proxy")) == "" {
		joined := strings.Join(exceptions, ",")
		env["NO_PROXY"] = joined
		env["no_proxy"] = joined
	}
	return env
}

func quotaHTTPProxyFunc(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	env := quotaProxyEnv()
	if len(env) == 0 {
		return nil, nil
	}
	var raw string
	switch strings.ToLower(req.URL.Scheme) {
	case "https":
		raw = env["HTTPS_PROXY"]
	case "http":
		raw = env["HTTP_PROXY"]
	}
	if raw == "" {
		raw = env["ALL_PROXY"]
	}
	if raw == "" {
		return nil, nil
	}
	return url.Parse(raw)
}
