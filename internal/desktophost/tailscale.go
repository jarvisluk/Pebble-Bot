package desktophost

import (
	"bot-hub/internal/tunnel"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type tailscaleNodeHandle interface {
	Options() tunnel.TailscaleOptions
	Start() error
	Close() error
	Logout(ctx context.Context) error
	WaitStateChange(ctx context.Context) tunnel.TailscaleState
	WaitRunning(ctx context.Context) error
	Status(ctx context.Context, includePeers bool) tunnel.TailscaleState
	Dial(ctx context.Context, addr string) (net.Conn, error)
}

func (h *Host) newTailscaleNode(opts tunnel.TailscaleOptions) tailscaleNodeHandle {
	if h.newTailscaleNodeFn != nil {
		return h.newTailscaleNodeFn(opts)
	}
	return tunnel.NewTailscaleNode(opts)
}

func (h *Host) CloseTailscale() {
	h.tsMu.Lock()
	defer h.tsMu.Unlock()

	h.mu.Lock()
	n := h.tsNode
	h.tsNode = nil
	h.mu.Unlock()
	if n != nil {
		_ = n.Close()
	}
}

func (h *Host) TailscaleStart(ctx context.Context, authKey, controlURL string, openBrowser bool) (tunnel.TailscaleState, error) {
	ctrl := strings.TrimSpace(controlURL)
	key := strings.TrimSpace(authKey)

	h.tsMu.Lock()
	if err := ctx.Err(); err != nil {
		h.tsMu.Unlock()
		return tunnel.TailscaleState{State: "error", Error: err.Error()}, err
	}

	h.mu.Lock()
	if ctrl == "" {
		ctrl = h.prefs.TailscaleControlURL
	}
	existing := h.tsNode
	needRecreate := existing != nil && (ctrl != existing.Options().ControlURL || key != "")
	if needRecreate {
		h.tsNode = nil
	}
	h.mu.Unlock()

	if needRecreate && existing != nil {
		_ = existing.Close()
		existing = nil
	}

	created := false
	if existing == nil {
		n := h.newTailscaleNode(tunnel.TailscaleOptions{
			StateDir:   filepath.Join(h.dir, "tailscale-client"),
			Hostname:   tunnel.DefaultTailscaleHostname("pebble-desktop"),
			ControlURL: ctrl,
			AuthKey:    key,
		})
		if err := n.Start(); err != nil {
			h.tsMu.Unlock()
			return tunnel.TailscaleState{State: "error", Error: err.Error()}, err
		}
		h.mu.Lock()
		h.tsNode = n
		h.prefs.TailscaleBound = true
		h.prefs.TailscaleControlURL = ctrl
		h.mu.Unlock()
		h.Save()
		existing = n
		created = true
	}
	h.tsMu.Unlock()

	if created {
		h.notify()
	}

	wctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	st := existing.WaitStateChange(wctx)
	if st.State == "running" {
		st = existing.Status(ctx, true)
	}
	if openBrowser && st.State == "needs_login" && st.AuthURL != "" && h.hooks.OnOpenURL != nil {
		h.hooks.OnOpenURL(st.AuthURL)
	}
	return st, nil
}

func (h *Host) ensureTailscaleNodeForDial(ctx context.Context) tailscaleNodeHandle {
	h.mu.Lock()
	tsNode := h.tsNode
	tsBound := h.prefs.TailscaleBound
	tsCtrl := h.prefs.TailscaleControlURL
	h.mu.Unlock()
	if tsNode == nil && tsBound {
		if _, err := h.TailscaleStart(ctx, "", tsCtrl, false); err == nil {
			h.mu.Lock()
			tsNode = h.tsNode
			h.mu.Unlock()
		}
	}
	return tsNode
}

func (h *Host) TailscaleStatus(ctx context.Context, includePeers bool) tunnel.TailscaleState {
	h.mu.Lock()
	n := h.tsNode
	h.mu.Unlock()
	if n == nil {
		return tunnel.TailscaleState{State: "disabled"}
	}
	return n.Status(ctx, includePeers)
}

func (h *Host) TailscaleLogout(ctx context.Context) tunnel.TailscaleState {
	h.tsMu.Lock()
	h.mu.Lock()
	n := h.tsNode
	h.tsNode = nil
	h.prefs.TailscaleBound = false
	h.mu.Unlock()
	h.Save()
	if n != nil {
		_ = n.Logout(ctx)
	} else {
		_ = os.RemoveAll(filepath.Join(h.dir, "tailscale-client"))
	}
	h.tsMu.Unlock()
	h.notify()
	return tunnel.TailscaleState{State: "disabled"}
}
