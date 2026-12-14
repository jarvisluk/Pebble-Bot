//go:build linux

package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func resolveStreamEnvForOS(extraEnv []string) []string {
	_, _, eff := resolveLinuxX11Env(extraEnv)
	return eff
}

// captureLinuxPNGBytes captures a PNG screenshot of a specific X11 window (if wid > 0)
// or the root display using native X11 utilities (import / scrot / ffmpeg).
func captureLinuxPNGBytes(ctx context.Context, extraEnv []string, wid uint32) ([]byte, error) {
	display, _, effExtra := resolveLinuxX11Env(extraEnv)
	env := mergeEnv(os.Environ(), effExtra)

	if imp, err := exec.LookPath("import"); err == nil {
		target := "root"
		if wid > 0 {
			target = fmt.Sprintf("0x%x", wid)
		}
		cmd := exec.CommandContext(ctx, imp, "-window", target, "png:-")
		cmd.Env = env
		if raw, err := cmd.Output(); err == nil && len(raw) > 0 {
			return raw, nil
		}
	}

	if wid == 0 {
		if ffmpegPath, err := exec.LookPath("ffmpeg"); err == nil {
			srcW, srcH, _, hasDim := mainDisplayMetricsWithEnv(ctx, effExtra)
			args := []string{"-loglevel", "error", "-nostdin", "-f", "x11grab"}
			if hasDim && srcW > 0 && srcH > 0 {
				args = append(args, "-video_size", fmt.Sprintf("%dx%d", evenDim(srcW), evenDim(srcH)))
			}
			args = append(args, "-i", display, "-frames:v", "1", "-f", "image2pipe", "-vcodec", "png", "pipe:1")
			cmd := exec.CommandContext(ctx, ffmpegPath, args...)
			cmd.Env = env
			if raw, err := cmd.Output(); err == nil && len(raw) > 0 {
				return raw, nil
			}
		}
	}

	if scrot, err := exec.LookPath("scrot"); err == nil {
		tmpDir, err := os.MkdirTemp("", "pebble-linux-shot-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmpDir)
		outPath := filepath.Join(tmpDir, "shot.png")
		cmd := exec.CommandContext(ctx, scrot, outPath)
		cmd.Env = env
		if err := cmd.Run(); err == nil {
			return os.ReadFile(outPath)
		}
	}

	return nil, errors.New("linux screenshot failed: install ffmpeg, imagemagick (import), or scrot")
}

func captureLinuxFallbackFrame(ctx context.Context, extraEnv []string, windowID string, maxDim, quality int) (*FrameResult, error) {
	if maxDim <= 0 {
		maxDim = 1440
	}
	if quality <= 0 || quality > 100 {
		quality = 75
	}
	wid := parseWindowIDUint32(windowID)
	if wid == 0 {
		if fr, err := captureLinuxFFmpegFrame(ctx, extraEnv, maxDim, quality); err == nil {
			return fr, nil
		}
	}

	raw, err := captureLinuxPNGBytes(ctx, extraEnv, wid)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("failed to decode screenshot image: %w", err)
	}

	origBounds := img.Bounds()
	origW, origH := origBounds.Dx(), origBounds.Dy()
	scaled := scaleImageToMaxDim(img, maxDim)
	sb := scaled.Bounds()

	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, scaled, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}

	return &FrameResult{
		JPEGBase64:    base64.StdEncoding.EncodeToString(jpegBuf.Bytes()),
		ImageWidth:    sb.Dx(),
		ImageHeight:   sb.Dy(),
		LogicalX:      0,
		LogicalY:      0,
		LogicalWidth:  float64(origW),
		LogicalHeight: float64(origH),
		Backend:       "native/x11",
		Timestamp:     time.Now().UnixMilli(),
	}, nil
}

func ffmpegMJPEGQScale(quality int) int {
	if quality < 1 {
		quality = 1
	}
	if quality > 100 {
		quality = 100
	}
	q := 2 + int(math.Round(float64(100-quality)*24.0/90.0))
	if q < 2 {
		q = 2
	}
	if q > 31 {
		q = 31
	}
	return q
}

func captureLinuxFFmpegFrame(ctx context.Context, extraEnv []string, maxDim, quality int) (*FrameResult, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	display, _, effExtra := resolveLinuxX11Env(extraEnv)
	srcW, srcH, _, hasDim := mainDisplayMetricsWithEnv(ctx, effExtra)
	args := []string{"-loglevel", "error", "-nostdin", "-f", "x11grab"}
	if hasDim && srcW > 0 && srcH > 0 {
		args = append(args, "-video_size", fmt.Sprintf("%dx%d", evenDim(srcW), evenDim(srcH)))
	}
	args = append(args, "-i", display, "-frames:v", "1")
	if maxDim > 0 {
		if hasDim && srcW > 0 && srcH > 0 {
			tw, th := fitDimensions(srcW, srcH, maxDim)
			if tw > 0 && th > 0 && (tw != evenDim(srcW) || th != evenDim(srcH)) {
				args = append(args, "-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", tw, th))
			}
		} else {
			args = append(args, "-vf", fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease:flags=fast_bilinear", maxDim, maxDim))
		}
	}
	args = append(args,
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"-q:v", strconv.Itoa(ffmpegMJPEGQScale(quality)),
		"pipe:1",
	)

	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, ffmpegPath, args...)
	cmd.Env = mergeEnv(os.Environ(), effExtra)
	raw, err := cmd.Output()
	if err != nil || len(raw) == 0 {
		if err == nil {
			err = errors.New("ffmpeg x11grab returned empty frame")
		}
		return nil, err
	}
	cfg, cerr := jpeg.DecodeConfig(bytes.NewReader(raw))
	if cerr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("ffmpeg mjpeg decode config: %w", cerr)
	}
	origW, origH := cfg.Width, cfg.Height
	if hasDim && srcW > 0 && srcH > 0 {
		origW, origH = srcW, srcH
	}
	return &FrameResult{
		JPEGBase64:    base64.StdEncoding.EncodeToString(raw),
		ImageWidth:    cfg.Width,
		ImageHeight:   cfg.Height,
		LogicalX:      0,
		LogicalY:      0,
		LogicalWidth:  float64(origW),
		LogicalHeight: float64(origH),
		Backend:       "ffmpeg/x11grab",
		Timestamp:     time.Now().UnixMilli(),
	}, nil
}

func scaleImageToMaxDim(src image.Image, maxDim int) image.Image {
	if maxDim <= 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxDim && h <= maxDim || w <= 0 || h <= 0 {
		return src
	}
	var newW, newH int
	if w >= h {
		newW = maxDim
		newH = int(math.Round(float64(h) * float64(maxDim) / float64(w)))
	} else {
		newH = maxDim
		newW = int(math.Round(float64(w) * float64(maxDim) / float64(h)))
	}
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	switch s := src.(type) {
	case *image.RGBA:
		for y := 0; y < newH; y++ {
			sy := y * h / newH
			srcRow := sy * s.Stride
			dstRow := y * dst.Stride
			for x := 0; x < newW; x++ {
				sx := x * w / newW
				so := srcRow + sx*4
				do := dstRow + x*4
				dst.Pix[do] = s.Pix[so]
				dst.Pix[do+1] = s.Pix[so+1]
				dst.Pix[do+2] = s.Pix[so+2]
				dst.Pix[do+3] = s.Pix[so+3]
			}
		}
		return dst
	case *image.NRGBA:
		for y := 0; y < newH; y++ {
			sy := y * h / newH
			srcRow := sy * s.Stride
			dstRow := y * dst.Stride
			for x := 0; x < newW; x++ {
				sx := x * w / newW
				so := srcRow + sx*4
				do := dstRow + x*4
				dst.Pix[do] = s.Pix[so]
				dst.Pix[do+1] = s.Pix[so+1]
				dst.Pix[do+2] = s.Pix[so+2]
				dst.Pix[do+3] = s.Pix[so+3]
			}
		}
		return dst
	}
	for y := 0; y < newH; y++ {
		sy := b.Min.Y + y*h/newH
		for x := 0; x < newW; x++ {
			sx := b.Min.X + x*w/newW
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func linuxProcName(pid int) string {
	if pid <= 0 {
		return ""
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func listLinuxFallbackWindows(ctx context.Context, extraEnv []string) ([]WindowInfo, error) {
	_, _, effExtra := resolveLinuxX11Env(extraEnv)
	env := mergeEnv(os.Environ(), effExtra)

	if wmctrl, err := exec.LookPath("wmctrl"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, wmctrl, "-l", "-G", "-p")
		cmd.Env = env
		out, err := cmd.Output()
		if err == nil {
			var wins []WindowInfo
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				fields := strings.Fields(line)
				if len(fields) < 8 {
					continue
				}
				widVal, _ := strconv.ParseUint(strings.TrimPrefix(fields[0], "0x"), 16, 32)
				pid, _ := strconv.Atoi(fields[2])
				x, _ := strconv.ParseFloat(fields[3], 64)
				y, _ := strconv.ParseFloat(fields[4], 64)
				w, _ := strconv.ParseFloat(fields[5], 64)
				h, _ := strconv.ParseFloat(fields[6], 64)
				title := strings.Join(fields[8:], " ")
				app := linuxProcName(pid)
				if app == "" {
					app = fields[7]
				}
				wins = append(wins, WindowInfo{
					ID:     fmt.Sprintf("w-%d", widVal),
					App:    app,
					Title:  title,
					X:      x,
					Y:      y,
					Width:  w,
					Height: h,
				})
			}
			return wins, nil
		}
	}

	if xdotool, err := exec.LookPath("xdotool"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, xdotool, "search", "--onlyvisible", "--name", ".")
		cmd.Env = env
		out, err := cmd.Output()
		if err == nil {
			var wins []WindowInfo
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				widVal, err := strconv.ParseUint(line, 10, 32)
				if err != nil {
					continue
				}
				nameCmd := exec.CommandContext(cctx, xdotool, "getwindowname", line)
				nameCmd.Env = env
				titleRaw, _ := nameCmd.Output()
				wins = append(wins, WindowInfo{
					ID:    fmt.Sprintf("w-%d", widVal),
					Title: strings.TrimSpace(string(titleRaw)),
				})
			}
			return wins, nil
		}
	}

	return nil, nil
}

func focusLinuxFallbackWindow(ctx context.Context, extraEnv []string, app, windowID string) error {
	wid := parseWindowIDUint32(windowID)
	app = strings.TrimSpace(app)
	if wid == 0 && app == "" {
		return nil
	}
	_, _, effExtra := resolveLinuxX11Env(extraEnv)
	env := mergeEnv(os.Environ(), effExtra)

	if wmctrl, err := exec.LookPath("wmctrl"); err == nil {
		var args []string
		if wid > 0 {
			args = []string{"-i", "-a", fmt.Sprintf("0x%x", wid)}
		} else {
			args = []string{"-a", app}
		}
		cmd := exec.CommandContext(ctx, wmctrl, args...)
		cmd.Env = env
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	if xdotool, err := exec.LookPath("xdotool"); err == nil && wid > 0 {
		cmd := exec.CommandContext(ctx, xdotool, "windowactivate", strconv.FormatUint(uint64(wid), 10))
		cmd.Env = env
		return cmd.Run()
	}
	return nil
}

func injectLinuxFallbackInput(ctx context.Context, extraEnv []string, ev UnifiedInput) error {
	x11Err := injectLinuxNativeX11Input(ctx, extraEnv, ev)
	if x11Err == nil {
		return nil
	}
	if err := injectLinuxXdotoolInput(ctx, extraEnv, ev); err == nil {
		return nil
	}
	return fmt.Errorf("linux input injection failed (X11/XTest: %v)", x11Err)
}
