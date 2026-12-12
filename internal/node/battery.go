package node

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	batteryCacheTTL       = 30 * time.Second
	batteryFirstWaitLimit = 80 * time.Millisecond
)

var batteryCache = struct {
	mu      sync.Mutex
	val     bool
	checked time.Time
	probing bool
	waitCh  chan struct{}
}{}

func DetectOnBattery() bool {
	now := time.Now()
	batteryCache.mu.Lock()
	if !batteryCache.checked.IsZero() && now.Sub(batteryCache.checked) < batteryCacheTTL {
		v := batteryCache.val
		batteryCache.mu.Unlock()
		return v
	}
	hasValue := !batteryCache.checked.IsZero()
	cachedVal := batteryCache.val
	if batteryCache.probing {
		waitCh := batteryCache.waitCh
		batteryCache.mu.Unlock()
		if hasValue {
			return cachedVal
		}
		if waitCh != nil {
			timer := time.NewTimer(batteryFirstWaitLimit)
			select {
			case <-waitCh:
				timer.Stop()
			case <-timer.C:
			}
		}
		batteryCache.mu.Lock()
		v := batteryCache.val
		batteryCache.mu.Unlock()
		return v
	}

	waitCh := make(chan struct{})
	batteryCache.probing = true
	batteryCache.waitCh = waitCh
	batteryCache.mu.Unlock()

	go func() {
		onBatt := detectOnBatteryUncached()
		batteryCache.mu.Lock()
		batteryCache.val = onBatt
		batteryCache.checked = time.Now()
		batteryCache.probing = false
		batteryCache.waitCh = nil
		batteryCache.mu.Unlock()
		close(waitCh)
	}()

	if hasValue {
		return cachedVal
	}
	timer := time.NewTimer(batteryFirstWaitLimit)
	select {
	case <-waitCh:
		timer.Stop()
	case <-timer.C:
	}
	batteryCache.mu.Lock()
	v := batteryCache.val
	batteryCache.mu.Unlock()
	return v
}

func detectOnBatteryUncached() bool {
	switch runtime.GOOS {
	case "linux":
		return detectLinuxOnBattery()
	case "darwin":
		return detectDarwinOnBattery()
	default:
		return false
	}
}

func detectLinuxOnBattery() bool {
	entries, err := os.ReadDir("/sys/class/power_supply")
	if err != nil {
		return false
	}
	sawBattery := false
	sawACOnline := false
	for _, ent := range entries {
		dir := filepath.Join("/sys/class/power_supply", ent.Name())
		typBytes, err := os.ReadFile(filepath.Join(dir, "type"))
		if err != nil {
			continue
		}
		typ := strings.TrimSpace(string(typBytes))
		switch typ {
		case "Mains", "USB", "USB_C":
			if b, err := os.ReadFile(filepath.Join(dir, "online")); err == nil && strings.TrimSpace(string(b)) == "1" {
				sawACOnline = true
			}
		case "Battery":
			sawBattery = true
			if b, err := os.ReadFile(filepath.Join(dir, "status")); err == nil {
				if strings.EqualFold(strings.TrimSpace(string(b)), "Discharging") {
					return true
				}
			}
		}
	}
	return sawBattery && !sawACOnline
}

func detectDarwinOnBattery() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pmset", "-g", "batt").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "Battery Power")
}
