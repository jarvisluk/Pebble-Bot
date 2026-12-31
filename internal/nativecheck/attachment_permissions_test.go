package nativecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentPermissions(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	requiredAppleKeys := []string{
		"NSCameraUsageDescription",
		"NSPhotoLibraryUsageDescription",
		"NSPhotoLibraryAddUsageDescription",
	}

	t.Run("AppleInfoPlist", func(t *testing.T) {
		t.Parallel()
		rel := "apps/apple/Info.plist"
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

	t.Run("AppleInfoPlistStringsAllLocales", func(t *testing.T) {
		t.Parallel()
		locales := []string{"en", "zh-Hans", "zh-Hant", "ja", "ko", "ru", "es", "fr", "de"}
		for _, loc := range locales {
			loc := loc
			rel := filepath.ToSlash(filepath.Join("apps/apple/Pebble", loc+".lproj", "InfoPlist.strings"))
			t.Run(loc, func(t *testing.T) {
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

	t.Run("AndroidManifestAndFilePaths", func(t *testing.T) {
		t.Parallel()
		manifestRel := "apps/android/app/src/main/AndroidManifest.xml"
		manifestBytes, err := os.ReadFile(filepath.Join(root, manifestRel))
		if err != nil {
			t.Fatalf("read %s: %v", manifestRel, err)
		}
		manifest := string(manifestBytes)
		requiredManifestTokens := []string{
			`android.permission.CAMERA`,
			`android.permission.READ_MEDIA_IMAGES`,
			`android.permission.READ_MEDIA_VISUAL_USER_SELECTED`,
			`android.permission.READ_EXTERNAL_STORAGE`,
			`android.media.action.IMAGE_CAPTURE`,
			`androidx.core.content.FileProvider`,
		}
		for _, token := range requiredManifestTokens {
			if !strings.Contains(manifest, token) {
				t.Errorf("%s missing required token %q", manifestRel, token)
			}
		}

		pathsRel := "apps/android/app/src/main/res/xml/file_paths.xml"
		pathsBytes, err := os.ReadFile(filepath.Join(root, pathsRel))
		if err != nil {
			t.Fatalf("read %s: %v", pathsRel, err)
		}
		if !strings.Contains(string(pathsBytes), `path="camera/"`) {
			t.Errorf(`%s missing camera/ cache-path for FileProvider capture`, pathsRel)
		}
	})
}
