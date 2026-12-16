//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework CoreGraphics
#include "curtain_darwin.h"
*/
import "C"
import (
	"context"
	"errors"
	"os/exec"
)

func nativeSetCurtain(displayID uint32, enabled bool, savedBrightness *float32) error {
	en := 0
	if enabled {
		en = 1
	}
	var sb C.float
	if savedBrightness != nil {
		sb = C.float(*savedBrightness)
	}
	rc := C.bh_curtain_set(C.uint32_t(displayID), C.int(en), &sb)
	if savedBrightness != nil {
		*savedBrightness = float32(sb)
	}
	if rc != 0 {
		return errors.New("failed to toggle display privacy curtain")
	}
	return nil
}

func nativeLockScreen(ctx context.Context) error {
	const cgSession = "/System/Library/CoreServices/Menu Extras/User.menu/Contents/Resources/CGSession"
	if err := exec.CommandContext(ctx, cgSession, "-suspend").Run(); err == nil {
		return nil
	}
	return exec.CommandContext(ctx, "/usr/bin/pmset", "displaysleepnow").Run()
}
