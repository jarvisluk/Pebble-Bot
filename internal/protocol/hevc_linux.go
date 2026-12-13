//go:build linux

package protocol

import (
	"os"
	"os/exec"
	"strings"
	"sync"
)

var (
	linuxHEVCOnce sync.Once
	linuxHEVCOK   bool
)

func hostSupportsDesktopWSHEVC() bool {
	linuxHEVCOnce.Do(func() {
		if _, err := os.Stat("/dev/nvidia0"); err != nil {
			return
		}
		ffmpegBin, err := exec.LookPath("ffmpeg")
		if err != nil {
			return
		}
		out, err := exec.Command(ffmpegBin, "-hide_banner", "-encoders").CombinedOutput()
		if err != nil {
			return
		}
		linuxHEVCOK = strings.Contains(string(out), "hevc_nvenc")
	})
	return linuxHEVCOK
}
