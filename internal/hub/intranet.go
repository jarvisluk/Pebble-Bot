package hub

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bot-hub/internal/config"
	"bot-hub/internal/intranet"
)

type IntranetSettings struct {
	AllowPeerAccess bool                       `json:"allowPeerAccess"`
	HiddenPorts     []int                      `json:"hiddenPorts,omitempty"`
	Forwards        []config.PortForwardConfig `json:"forwards,omitempty"`
}

func (h *Hub) IntranetSettingsSnapshot() IntranetSettings {
	if h == nil || h.cfg == nil {
		return IntranetSettings{AllowPeerAccess: true}
	}
	h.lanesMu.RLock()
	ic := config.CloneIntranetConfig(h.cfg.Intranet)
	h.lanesMu.RUnlock()
	if ic == nil {
		return IntranetSettings{AllowPeerAccess: true}
	}
	return IntranetSettings{
		AllowPeerAccess: ic.ShouldAllowPeerAccess(),
		HiddenPorts:     ic.HiddenPorts,
		Forwards:        ic.Forwards,
	}
}

func (h *Hub) IntranetPeerAccessAllowed() bool {
	return h.IntranetSettingsSnapshot().AllowPeerAccess
}

func (h *Hub) SetIntranetAllowPeerAccess(allow *bool) (IntranetSettings, error) {
	if allow == nil {
		return h.IntranetSettingsSnapshot(), nil
	}
	if h == nil || h.cfg == nil {
		return IntranetSettings{}, errors.New("hub unavailable")
	}

	next := *allow
	h.lanesMu.Lock()
	if h.cfg.ConfigPath != "" {
		if err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			if raw.Intranet == nil {
				raw.Intranet = &config.IntranetConfig{}
			}
			v := next
			raw.Intranet.AllowPeerAccess = &v
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return IntranetSettings{}, fmt.Errorf("save config: %w", err)
		}
	}
	if h.cfg.Intranet == nil {
		h.cfg.Intranet = &config.IntranetConfig{}
	}
	v := next
	h.cfg.Intranet.AllowPeerAccess = &v
	h.lanesMu.Unlock()

	h.BroadcastEvent("cluster_status", "", map[string]any{
		"selfHostId":        h.HostID(),
		"allowPeerIntranet": next,
	})
	return h.IntranetSettingsSnapshot(), nil
}

func (h *Hub) SetIntranetPortHidden(port int, hidden bool) (IntranetSettings, error) {
	if !intranet.IsValidPort(port) {
		return IntranetSettings{}, &intranet.IntranetError{Code: intranet.ErrCodeInvalidPort, Message: "invalid port number"}
	}
	if h == nil || h.cfg == nil {
		return IntranetSettings{}, errors.New("hub unavailable")
	}

	h.lanesMu.Lock()
	var cur []int
	if h.cfg.Intranet != nil {
		cur = append([]int(nil), h.cfg.Intranet.HiddenPorts...)
	}
	idx := slices.Index(cur, port)
	if hidden && idx < 0 {
		cur = append(cur, port)
		slices.Sort(cur)
	} else if !hidden && idx >= 0 {
		cur = slices.Delete(cur, idx, idx+1)
	}

	if h.cfg.ConfigPath != "" {
		if err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			if raw.Intranet == nil {
				raw.Intranet = &config.IntranetConfig{}
			}
			raw.Intranet.HiddenPorts = append([]int(nil), cur...)
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return IntranetSettings{}, fmt.Errorf("save config: %w", err)
		}
	}
	if h.cfg.Intranet == nil {
		h.cfg.Intranet = &config.IntranetConfig{}
	}
	h.cfg.Intranet.HiddenPorts = cur
	h.lanesMu.Unlock()

	return h.IntranetSettingsSnapshot(), nil
}

type UpsertPortForwardInput struct {
	ID         string
	Name       string
	Target     string
	RemotePort int
	LocalPort  int
	Enabled    *bool
}

func (h *Hub) UpsertIntranetForward(in UpsertPortForwardInput) (config.PortForwardConfig, []config.PortForwardConfig, error) {
	if h == nil || h.cfg == nil {
		return config.PortForwardConfig{}, nil, errors.New("hub unavailable")
	}
	if !intranet.IsValidPort(in.RemotePort) || !intranet.IsValidPort(in.LocalPort) {
		return config.PortForwardConfig{}, nil, &intranet.IntranetError{
			Code:    intranet.ErrCodeInvalidPort,
			Message: "localPort and remotePort must be between 1 and 65535",
		}
	}
	target := strings.TrimSpace(in.Target)
	if target == "" {
		return config.PortForwardConfig{}, nil, errors.New("target device is required")
	}

	h.lanesMu.Lock()
	var list []config.PortForwardConfig
	if h.cfg.Intranet != nil {
		list = append([]config.PortForwardConfig(nil), h.cfg.Intranet.Forwards...)
	}

	id := strings.TrimSpace(in.ID)
	foundIdx := -1
	if id != "" {
		for i := range list {
			if list[i].ID == id {
				foundIdx = i
				break
			}
		}
	}
	for i := range list {
		if i == foundIdx {
			continue
		}
		if list[i].LocalPort == in.LocalPort {
			h.lanesMu.Unlock()
			return config.PortForwardConfig{}, nil, &intranet.IntranetError{
				Code:    intranet.ErrCodePortInUse,
				Message: fmt.Sprintf("local port %d is already configured in another forward rule", in.LocalPort),
			}
		}
	}

	enabledVal := true
	if in.Enabled != nil {
		enabledVal = *in.Enabled
	} else if foundIdx >= 0 {
		enabledVal = list[foundIdx].IsEnabled()
	}

	if id == "" {
		var b [6]byte
		_, _ = rand.Read(b[:])
		id = "fwd_" + hex.EncodeToString(b[:])
	}
	rule := config.PortForwardConfig{
		ID:         id,
		Name:       strings.TrimSpace(in.Name),
		Target:     target,
		RemotePort: in.RemotePort,
		LocalPort:  in.LocalPort,
		Enabled:    &enabledVal,
	}
	if foundIdx >= 0 {
		list[foundIdx] = rule
	} else {
		list = append(list, rule)
	}

	if h.cfg.ConfigPath != "" {
		if err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			if raw.Intranet == nil {
				raw.Intranet = &config.IntranetConfig{}
			}
			raw.Intranet.Forwards = cloneForwardSlice(list)
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return config.PortForwardConfig{}, nil, fmt.Errorf("save config: %w", err)
		}
	}
	if h.cfg.Intranet == nil {
		h.cfg.Intranet = &config.IntranetConfig{}
	}
	h.cfg.Intranet.Forwards = cloneForwardSlice(list)
	outList := cloneForwardSlice(list)
	h.lanesMu.Unlock()

	return rule, outList, nil
}

func (h *Hub) DeleteIntranetForward(id string) ([]config.PortForwardConfig, bool, error) {
	if h == nil || h.cfg == nil {
		return nil, false, errors.New("hub unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return nil, false, errors.New("forward id is required")
	}

	h.lanesMu.Lock()
	var list []config.PortForwardConfig
	if h.cfg.Intranet != nil {
		list = append([]config.PortForwardConfig(nil), h.cfg.Intranet.Forwards...)
	}
	removed := false
	next := make([]config.PortForwardConfig, 0, len(list))
	for _, item := range list {
		if item.ID == cleanID {
			removed = true
			continue
		}
		next = append(next, item)
	}
	if !removed {
		outList := cloneForwardSlice(list)
		h.lanesMu.Unlock()
		return outList, false, nil
	}

	if h.cfg.ConfigPath != "" {
		if err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			if raw.Intranet == nil {
				return nil
			}
			raw.Intranet.Forwards = cloneForwardSlice(next)
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return nil, false, fmt.Errorf("save config: %w", err)
		}
	}
	if h.cfg.Intranet != nil {
		h.cfg.Intranet.Forwards = cloneForwardSlice(next)
	}
	outList := cloneForwardSlice(next)
	h.lanesMu.Unlock()

	return outList, true, nil
}

func cloneForwardSlice(in []config.PortForwardConfig) []config.PortForwardConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]config.PortForwardConfig, len(in))
	for i, item := range in {
		cp := item
		if item.Enabled != nil {
			v := *item.Enabled
			cp.Enabled = &v
		}
		out[i] = cp
	}
	return out
}
