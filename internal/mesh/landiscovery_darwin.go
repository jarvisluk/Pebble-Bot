//go:build darwin

package mesh

import (
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// nativeBonjourRegistrar registers services via macOS's native /usr/bin/dns-sd
// (talking directly to mDNSResponder over /var/run/mDNSResponder) so Bonjour
// discovery works reliably even when macOS Application Firewall or Local Network
// filters drop raw UDP 5353 multicast packets for .app bundles.
type nativeBonjourRegistrar struct {
	mu    sync.Mutex
	sig   string
	cmds  []*exec.Cmd
	closed bool
}

func newNativeBonjourRegistrar() *nativeBonjourRegistrar {
	return &nativeBonjourRegistrar{}
}

func (r *nativeBonjourRegistrar) Sync(info LANServiceInfo) bool {
	if r == nil || info.DisableNativeBonjour || len(info.IPs) > 0 {
		return false
	}
	if _, err := exec.LookPath("/usr/bin/dns-sd"); err != nil {
		return false
	}

	type regSpec struct {
		args []string
	}
	var specs []regSpec
	var sigParts []string

	instanceLabel := sanitizeMDNSInstanceName(info.Name)
	if instanceLabel == "Pebble" && strings.TrimSpace(info.Hostname) != "" {
		instanceLabel = sanitizeMDNSInstanceName(info.Hostname)
	}
	if instanceLabel == "Pebble" && strings.TrimSpace(info.PeerID) != "" {
		shortID := strings.TrimSpace(info.PeerID)
		if len(shortID) > 10 {
			shortID = shortID[:10]
		}
		instanceLabel = "Pebble-" + sanitizeDNSLabel(shortID)
	}

	for _, svcType := range info.allServiceTypes() {
		port := resolveServicePort(info, svcType)
		if port == 0 {
			continue
		}
		regType := mdnsRegType(svcType)
		txtMap := buildMDNSTXTMap(info, svcType, port)
		keys := make([]string, 0, len(txtMap))
		for k, v := range txtMap {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		args := make([]string, 0, 5+len(keys))
		args = append(args, "-R", instanceLabel, regType, "local", strconv.Itoa(int(port)))
		for _, k := range keys {
			args = append(args, k+"="+txtMap[k])
		}
		specs = append(specs, regSpec{args: args})
		sigParts = append(sigParts, strings.Join(args, ""))
	}

	newSig := strings.Join(sigParts, "")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	if newSig == r.sig {
		return len(r.cmds) > 0
	}
	r.stopLocked()
	r.sig = newSig
	for _, sp := range specs {
		cmd := exec.Command("/usr/bin/dns-sd", sp.args...)
		if err := cmd.Start(); err == nil {
			r.cmds = append(r.cmds, cmd)
		}
	}
	return len(r.cmds) > 0
}

func (r *nativeBonjourRegistrar) stopLocked() {
	for _, cmd := range r.cmds {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	r.cmds = nil
}

func (r *nativeBonjourRegistrar) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopLocked()
}
