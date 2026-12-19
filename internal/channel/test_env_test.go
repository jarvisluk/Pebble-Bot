package channel

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("NO_PROXY", "*")
	_ = os.Setenv("no_proxy", "*")
	os.Exit(m.Run())
}
