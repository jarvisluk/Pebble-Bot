package browser

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

func TestFindAppBrowserLinuxOrder(t *testing.T) {
	t.Parallel()
	var probed []string
	lookPath := func(name string) (string, error) {
		probed = append(probed, name)
		if name == "microsoft-edge" {
			return "/usr/bin/microsoft-edge", nil
		}
		return "", errors.New("not found")
	}
	got, ok := findAppBrowserFor("linux", func(string) string { return "" }, nil, lookPath)
	if !ok || got != "/usr/bin/microsoft-edge" {
		t.Fatalf("expected /usr/bin/microsoft-edge, got path=%q ok=%v", got, ok)
	}
	wantProbe := []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"}
	if !reflect.DeepEqual(probed, wantProbe) {
		t.Fatalf("unexpected Linux probe order: got %v, want %v", probed, wantProbe)
	}
}

func TestFindAppBrowserEnvOverride(t *testing.T) {
	t.Parallel()
	getenv := func(k string) string {
		if k == "PEBBLE_BROWSER_EXECUTABLE_PATH" {
			return "/opt/custom/chrome"
		}
		return ""
	}
	stat := func(p string) (os.FileInfo, error) {
		if p == "/opt/custom/chrome" {
			return nil, nil
		}
		return nil, os.ErrNotExist
	}
	got, ok := findAppBrowserFor("linux", getenv, stat, func(string) (string, error) {
		return "/usr/bin/google-chrome", nil
	})
	if !ok || got != "/opt/custom/chrome" {
		t.Fatalf("expected env override /opt/custom/chrome, got path=%q ok=%v", got, ok)
	}
}

func TestBuildAppWindowCommandModes(t *testing.T) {
	t.Parallel()
	noEnv := func(string) string { return "" }
	noStat := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	noLook := func(string) (string, error) { return "", errors.New("not found") }

	t.Run("linux chromium app mode", func(t *testing.T) {
		res, err := buildAppWindowCommandFor("linux", 1000, AppWindowOptions{URL: "http://127.0.0.1:3789"}, noEnv, noStat, func(bin string) (string, error) {
			if bin == "chromium" {
				return "/usr/bin/chromium", nil
			}
			return "", errors.New("not found")
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Mode != AppWindowModeApp || res.Command != "/usr/bin/chromium" || !reflect.DeepEqual(res.Args, []string{"--app=http://127.0.0.1:3789"}) {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("linux root adds no-sandbox", func(t *testing.T) {
		res, err := buildAppWindowCommandFor("linux", 0, AppWindowOptions{URL: "http://127.0.0.1:3789", BrowserPath: "/usr/bin/google-chrome"}, noEnv, noStat, noLook)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantArgs := []string{"--app=http://127.0.0.1:3789", "--no-sandbox"}
		if res.Mode != AppWindowModeApp || !reflect.DeepEqual(res.Args, wantArgs) {
			t.Fatalf("unexpected root args: %+v", res)
		}
	})

	t.Run("linux fallback to xdg-open", func(t *testing.T) {
		res, err := buildAppWindowCommandFor("linux", 1000, AppWindowOptions{URL: "http://127.0.0.1:3789"}, noEnv, noStat, func(bin string) (string, error) {
			if bin == "xdg-open" {
				return "/usr/bin/xdg-open", nil
			}
			return "", errors.New("not found")
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Mode != AppWindowModeFallback || res.Command != "/usr/bin/xdg-open" || !reflect.DeepEqual(res.Args, []string{"http://127.0.0.1:3789"}) {
			t.Fatalf("unexpected xdg-open fallback: %+v", res)
		}
	})

	t.Run("linux error when no browser and no xdg-open", func(t *testing.T) {
		if _, err := buildAppWindowCommandFor("linux", 1000, AppWindowOptions{URL: "http://127.0.0.1:3789"}, noEnv, noStat, noLook); err == nil {
			t.Fatal("expected error when neither Chromium nor xdg-open is installed")
		}
	})

	t.Run("darwin fallback uses open", func(t *testing.T) {
		res, err := buildAppWindowCommandFor("darwin", 501, AppWindowOptions{URL: "http://127.0.0.1:3789", ForceFallback: true}, noEnv, noStat, noLook)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Mode != AppWindowModeFallback || res.Command != "open" || !reflect.DeepEqual(res.Args, []string{"http://127.0.0.1:3789"}) {
			t.Fatalf("unexpected darwin fallback: %+v", res)
		}
	})

	t.Run("windows fallback uses rundll32", func(t *testing.T) {
		res, err := buildAppWindowCommandFor("windows", -1, AppWindowOptions{URL: "http://127.0.0.1:3789"}, noEnv, noStat, noLook)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantArgs := []string{"url.dll,FileProtocolHandler", "http://127.0.0.1:3789"}
		if res.Mode != AppWindowModeFallback || res.Command != "rundll32" || !reflect.DeepEqual(res.Args, wantArgs) {
			t.Fatalf("unexpected windows fallback: %+v", res)
		}
	})
}

func TestValidateOpenURL(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "   ", "javascript:alert(1)", "file:///etc/passwd", "http://", "127.0.0.1:3789"} {
		if _, err := ValidateOpenURL(bad); err == nil {
			t.Errorf("expected ValidateOpenURL(%q) to fail", bad)
		}
	}
	for _, good := range []string{"http://127.0.0.1:3789", "https://pebble.local:8443/chat?bot=assistant"} {
		got, err := ValidateOpenURL(good)
		if err != nil || got != good {
			t.Errorf("ValidateOpenURL(%q) = (%q, %v), want (%q, nil)", good, got, err, good)
		}
	}
}
