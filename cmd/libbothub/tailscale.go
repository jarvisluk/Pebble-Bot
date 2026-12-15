package main

import (
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

var tsOpMu, tsMu sync.Mutex
var tsNode *tunnel.TailscaleNode
var tsStateDir string

func marshalTSState(st tunnel.TailscaleState) string {
	b, _ := json.Marshal(st)
	return string(b)
}
func marshalTSError(err error) string {
	return marshalTSState(tunnel.TailscaleState{State: "error", Error: err.Error()})
}
func tailscaleStartJSON(stateDir, hostname, controlURL, authKey string) string {
	stateDir, hostname, controlURL, authKey = strings.TrimSpace(stateDir), strings.TrimSpace(hostname), strings.TrimSpace(controlURL), strings.TrimSpace(authKey)
	if stateDir == "" {
		return marshalTSError(errors.New("tailscale stateDir is required"))
	}
	if hostname == "" {
		hostname = tunnel.DefaultTailscaleHostname("pebble-mobile")
	}
	tsOpMu.Lock()
	defer tsOpMu.Unlock()
	tsMu.Lock()
	tsStateDir = stateDir
	cur := tsNode
	tsMu.Unlock()
	if cur != nil {
		opts := cur.Options()
		sctx, scancel := context.WithTimeout(context.Background(), 4*time.Second)
		st := cur.Status(sctx, false)
		scancel()
		if sameTarget := opts.StateDir == stateDir && opts.ControlURL == controlURL && (hostname == "" || opts.Hostname == hostname); sameTarget && authKey == "" && st.State != "error" && st.State != "disabled" {
			return marshalTSState(st)
		}
		tsMu.Lock()
		zzSet(tsNode == cur, &tsNode, nil)
		tsMu.Unlock()
		_ = cur.Close()
	}
	node := tunnel.NewTailscaleNode(tunnel.TailscaleOptions{StateDir: stateDir, Hostname: hostname, ControlURL: controlURL, AuthKey: authKey})
	if err := node.Start(); err != nil {
		return marshalTSError(err)
	}
	tsMu.Lock()
	tsNode, tsStateDir = node, stateDir
	tsMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	st := node.WaitStateChange(ctx)
	cancel()
	return marshalTSState(st)
}
func tailscaleStatusJSON(includePeers bool) string {
	tsMu.Lock()
	node := tsNode
	tsMu.Unlock()
	if node == nil {
		return marshalTSState(tunnel.TailscaleState{State: "disabled"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return marshalTSState(node.Status(ctx, includePeers))
}
func tailscaleLogoutJSON(stateDir string) string {
	tsOpMu.Lock()
	defer tsOpMu.Unlock()
	stopTailscaleTunnelIfActive()
	tsMu.Lock()
	node := tsNode
	tsNode = nil
	dir := strings.TrimSpace(stateDir)
	dir, tsStateDir = cmp.Or(dir, tsStateDir), ""
	tsMu.Unlock()
	if node != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = node.Logout(ctx)
		cancel()
		if dir != "" && dir != strings.TrimSpace(node.Options().StateDir) {
			_ = os.RemoveAll(dir)
		}
	} else if dir != "" {
		_ = os.RemoveAll(dir)
	}
	return marshalTSState(tunnel.TailscaleState{State: "disabled"})
}
func dialTailscale(ctx context.Context, targetAddr string) (net.Conn, error) {
	tsMu.Lock()
	node := tsNode
	tsMu.Unlock()
	if node == nil {
		return nil, errors.New("tailscale is not bound")
	}
	if err := node.WaitRunning(ctx); err != nil {
		return nil, err
	}
	return node.Dial(ctx, targetAddr)
}
