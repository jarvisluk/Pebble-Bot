package update

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"runtime"
	"strings"
)

const pebbleMetaPrefix = "PEBBLE_META_V1:"
const pebbleMetaSuffix = ":END"

// verifyPebbleBinaryFast inspects the staged Go executable in-process using
// debug/buildinfo plus the embedded PEBBLE_META_V1 stamp in read-only data.
// This avoids spawning a freshly-written 40MB binary (which triggers a 300-500ms
// macOS AMFI/XProtect first-exec scan) while still validating executable format,
// target OS/arch, module path, and exact version.
//
// Returns (version, true, err) when the binary was verified (or definitively
// rejected) in-process. Returns ("", false, nil) when the binary is not a
// stamped Go executable (e.g. legacy binary or test shell script) so the caller
// falls back to executing `<bin> version --json`.
func verifyPebbleBinaryFast(binPath, expectedVersion string) (string, bool, error) {
	bi, err := buildinfo.ReadFile(binPath)
	if err != nil || bi == nil {
		return "", false, nil
	}
	// Must be a Pebble main binary.
	if bi.Path != "bot-hub/cmd/pebble" && bi.Path != "bot-hub/cmd/bot-hub" && bi.Path != desktopMainPath {
		return "", false, nil
	}
	var binOS, binArch string
	for _, s := range bi.Settings {
		switch s.Key {
		case "GOOS":
			binOS = s.Value
		case "GOARCH":
			binArch = s.Value
		}
	}
	if binOS != "" && binOS != runtime.GOOS {
		return "", true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary GOOS %q does not match host %q", binOS, runtime.GOOS)}
	}
	if binArch != "" && binArch != runtime.GOARCH {
		return "", true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary GOARCH %q does not match host %q", binArch, runtime.GOARCH)}
	}

	ver, commit, found := readEmbeddedVersionStamp(binPath)
	if !found || ver == "" {
		return "", false, nil
	}
	ver = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(ver), "v"), "V")
	if expected := strings.TrimSpace(expectedVersion); expected != "" {
		wantV, wantOK := ParseVersion(expected)
		if gotV, gotOK := ParseVersion(ver); wantOK {
			if !gotOK || Compare(wantV, gotV) != 0 {
				return "", true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary version %q does not match expected %q", ver, expectedVersion)}
			}
		} else {
			if wantNorm := strings.TrimPrefix(strings.TrimPrefix(expected, "v"), "V"); !strings.EqualFold(ver, wantNorm) {
				return "", true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary version %q does not match expected %q", ver, expectedVersion)}
			}
		}
		return ver, true, nil
	}
	if commit = strings.TrimSpace(commit); commit != "" && !strings.EqualFold(commit, "unknown") {
		return ver + "+" + commit, true, nil
	}
	return ver, true, nil
}

func readEmbeddedVersionStamp(binPath string) (version, commit string, ok bool) {
	prefix := []byte(pebbleMetaPrefix)
	suffix := []byte(pebbleMetaSuffix)
	scan := func(data []byte) (string, string, bool) {
		for len(data) > 0 {
			idx := bytes.Index(data, prefix)
			if idx < 0 {
				return "", "", false
			}
			rest := data[idx+len(prefix):]
			end := bytes.Index(rest, suffix)
			if end < 0 || end > 128 {
				data = rest
				continue
			}
			body := string(rest[:end])
			parts := strings.Split(body, ":")
			if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" {
				return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
			}
			data = rest
		}
		return "", "", false
	}

	switch runtime.GOOS {
	case "darwin":
		f, err := macho.Open(binPath)
		if err != nil {
			return "", "", false
		}
		defer f.Close()
		for _, sec := range f.Sections {
			if sec.Name == "__rodata" || sec.Name == "__noptrdata" || sec.Name == "__data" {
				if data, derr := sec.Data(); derr == nil {
					if v, c, found := scan(data); found {
						return v, c, true
					}
				}
			}
		}
	case "linux":
		f, err := elf.Open(binPath)
		if err != nil {
			return "", "", false
		}
		defer f.Close()
		for _, sec := range f.Sections {
			if sec.Name == ".rodata" || sec.Name == ".noptrdata" || sec.Name == ".data" {
				if data, derr := sec.Data(); derr == nil {
					if v, c, found := scan(data); found {
						return v, c, true
					}
				}
			}
		}
	case "windows":
		f, err := pe.Open(binPath)
		if err != nil {
			return "", "", false
		}
		defer f.Close()
		for _, sec := range f.Sections {
			if sec.Name == ".rdata" || sec.Name == ".data" {
				if data, derr := sec.Data(); derr == nil {
					if v, c, found := scan(data); found {
						return v, c, true
					}
				}
			}
		}
	}
	return "", "", false
}
