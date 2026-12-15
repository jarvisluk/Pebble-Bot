package desktop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestBotHostClientRaceAndCleanClose(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("shell script helper requires POSIX sh") })
	dir := t.TempDir()
	exitBin := filepath.Join(dir, "bot-host-exit")
	tbMust(t, os.WriteFile(exitBin, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	t.Setenv("BOT_HOST_BIN", exitBin)
	client := newBotHostClient()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				var out map[string]any
				_ = client.Request(ctx, "ping", nil, &out)
				cancel()
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	client.Close()
	wg.Wait()
	echoBin := filepath.Join(dir, "bot-host-echo")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  if [ -n "$id" ]; then
    printf '{"id":%s,"result":{"ok":true}}\n' "$id"
  fi
done
`
	tbMust(t, os.WriteFile(echoBin, []byte(script), 0o755))
	t.Setenv("BOT_HOST_BIN", echoBin)
	client2 := newBotHostClient()
	defer client2.Close()
	var res struct {
		OK bool `json:"ok"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tbMustf(t, client2.Request(ctx, "ping", nil, &res), "echo Request failed: %v")
	tbFailNowIf(t, !res.OK, "expected ok=true response")
	client2.Close()
	client2.Close()
}
