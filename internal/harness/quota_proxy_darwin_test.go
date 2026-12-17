//go:build darwin

package harness

import "testing"

func TestParseScutilProxy(t *testing.T) {
	raw := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : localhost
    2 : *.local
  }
  HTTPEnable : 1
  HTTPPort : 7897
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7897
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7897
  SOCKSProxy : 127.0.0.1
}`
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	env := parseScutilProxy(raw)
	if env["HTTP_PROXY"] != "http://127.0.0.1:7897" || env["HTTPS_PROXY"] != "http://127.0.0.1:7897" {
		t.Fatalf("unexpected proxy env: %+v", env)
	}
	if env["NO_PROXY"] != "127.0.0.1,localhost,*.local" {
		t.Fatalf("unexpected NO_PROXY: %q", env["NO_PROXY"])
	}
	if parseScutilProxy("<dictionary> {\n  HTTPEnable : 0\n  HTTPSEnable : 0\n}") != nil {
		t.Fatalf("expected nil when proxies disabled")
	}
}
