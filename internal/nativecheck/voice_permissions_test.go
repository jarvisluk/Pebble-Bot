package nativecheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	plistKeyStringRE = func(key string) *regexp.Regexp {
		return regexp.MustCompile(`<key>` + regexp.QuoteMeta(key) + `</key>\s*<string>([^<]*)</string>`)
	}
	stringsFileEntryRE = func(key string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^\s*"` + regexp.QuoteMeta(key) + `"\s*=\s*"([^"]*)"\s*;`)
	}
)

func TestVoicePermissions(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	requiredAppleKeys := []string{
		"NSMicrophoneUsageDescription",
		"NSSpeechRecognitionUsageDescription",
	}

	t.Run("AppleInfoPlists", func(t *testing.T) {
		t.Parallel()
		plists := []string{
			"apps/apple/Info.plist",
			"apps/apple/Info-macOS.plist",
		}
		for _, rel := range plists {
			rel := rel
			t.Run(rel, func(t *testing.T) {
				t.Parallel()
				data, err := os.ReadFile(filepath.Join(root, rel))
				if err != nil {
					t.Fatalf("read %s: %v", rel, err)
				}
				src := string(data)
				for _, key := range requiredAppleKeys {
					m := plistKeyStringRE(key).FindStringSubmatch(src)
					if len(m) < 2 {
						t.Errorf("%s missing <key>%s</key> with <string> value", rel, key)
						continue
					}
					if strings.TrimSpace(m[1]) == "" {
						t.Errorf("%s has empty value for %s", rel, key)
					}
				}
			})
		}
	})

	t.Run("AppleInfoPlistStrings", func(t *testing.T) {
		t.Parallel()
		files := []string{
			"apps/apple/Pebble/en.lproj/InfoPlist.strings",
			"apps/apple/Pebble/zh-Hans.lproj/InfoPlist.strings",
		}
		for _, rel := range files {
			rel := rel
			t.Run(rel, func(t *testing.T) {
				t.Parallel()
				data, err := os.ReadFile(filepath.Join(root, rel))
				if err != nil {
					t.Fatalf("read %s: %v", rel, err)
				}
				src := string(data)
				for _, key := range requiredAppleKeys {
					m := stringsFileEntryRE(key).FindStringSubmatch(src)
					if len(m) < 2 {
						t.Errorf("%s missing localized entry for %q", rel, key)
						continue
					}
					if strings.TrimSpace(m[1]) == "" {
						t.Errorf("%s has empty localized value for %q", rel, key)
					}
				}
			})
		}
	})

	t.Run("AndroidManifest", func(t *testing.T) {
		t.Parallel()
		rel := "apps/android/app/src/main/AndroidManifest.xml"
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(data)
		if !strings.Contains(src, "android.permission.RECORD_AUDIO") {
			t.Errorf("%s missing android.permission.RECORD_AUDIO permission", rel)
		}
		if !strings.Contains(src, `<action android:name="android.speech.RecognitionService" />`) {
			t.Errorf(`%s missing <action android:name="android.speech.RecognitionService" /> query intent`, rel)
		}
	})
}
