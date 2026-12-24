package node

import (
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"cmp"
	"context"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"
)

func (r *Registry) BroadcastUpdateAvailable(ctx context.Context, offer NodeUpdateOffer) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(offer.Version) == "" {
		offer = r.currentUpdateOffer()
	}
	r.mu.Lock()
	var targets []*wsConn
	for _, e := range r.nodes {
		if e.ws != nil && e.connected {
			targets = append(targets, e.ws)
		}
	}
	r.mu.Unlock()
	sent := 0
	for _, wsc := range targets {
		if err := wsc.writeFrame(ctx, FrameUpdateAvailable, offer); err == nil {
			sent++
		}
	}
	return sent
}
func (a *Agent) nodeInstallTarget() update.InstallTarget {
	return update.DetectInstallTarget(a.updateTargetPath)
}
func (a *Agent) activeWorkCount() int {
	a.tasksMu.Lock()
	n := len(a.tasks)
	a.tasksMu.Unlock()
	return n
}
func (a *Agent) ensureNodeUpdater() *update.Manager {
	a.updMu.Lock()
	defer a.updMu.Unlock()
	if a.updater != nil {
		return a.updater
	}
	curVer := cmp.Or(strings.TrimSpace(a.versionOverride), protocol.AppVersion)
	a.updater = update.NewManager(update.Options{
		StateDir: a.updateStateDir, CurrentVersion: curVer, InstallTargetPath: a.updateTargetPath, SkipCodesignVerify: a.skipCodesignVerify,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, quiet time.Duration, onChange func(update.DrainStatus)) error {
				if quiet <= 0 {
					return nil
				}
				var idleSince time.Time
				ticker := time.NewTicker(250 * time.Millisecond)
				defer ticker.Stop()
				for {
					active := a.activeWorkCount()
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTasks: active})
					}
					if active == 0 {
						if idleSince.IsZero() {
							idleSince = time.Now()
						}
						if time.Since(idleSince) >= quiet {
							return nil
						}
					} else {
						idleSince = time.Time{}
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-ticker.C:
					}
				}
			},
		},
		OnRestart: a.onUpdateRestart,
		OnChange: func(st update.Status) {
			a.mu.Lock()
			a.updateState = st.State
			a.mu.Unlock()
			a.sendUpdateStatusFrame(NodeUpdateStatusPayload{State: st.State, TargetVersion: st.TargetVersion, Progress: st.Progress, Error: st.Error, ErrorCode: st.ErrorCode})
			a.notifyState()
		},
	})
	return a.updater
}
func (a *Agent) sendUpdateStatusFrame(payload NodeUpdateStatusPayload) {
	a.wsMu.Lock()
	wsc := a.wsActive
	a.wsMu.Unlock()
	if wsc == nil {
		return
	}
	_ = wsc.writeFrame(context.Background(), FrameUpdateStatus, payload)
}
func (a *Agent) handleHubUpdateOffer(ctx context.Context, offer NodeUpdateOffer) {
	if !a.autoUpdate || strings.TrimSpace(offer.Version) == "" {
		return
	}
	if curVer := cmp.Or(strings.TrimSpace(a.versionOverride), protocol.AppVersion); !update.IsNewer(offer.Version, curVer) {
		return
	}
	if a.onUpdateRestart == nil && !a.updateNoRestart {
		return
	}
	mgr, idleWait, idleSec := a.ensureNodeUpdater(), a.updateIdleWait, update.DefaultPeerIdleSeconds
	if idleWait > 0 {
		idleSec = 0
	} else if a.updateIdleSeconds > 0 {
		idleSec = a.updateIdleSeconds
	} else if a.updateIdleSeconds < 0 {
		idleSec = 0
	}
	_, _, token := a.snapshot()
	baseURL, client := a.baseURL, a.client
	_, _ = mgr.StartApplyFromPeer(ctx, update.PeerApplyOptions{
		PeerID: "hub", PeerName: "Hub", Version: offer.Version, AutoTriggered: true, IdleSeconds: idleSec, IdleWait: idleWait, NoRestart: a.updateNoRestart, FallbackToGitHub: true,
		FetchBundle: func(fctx context.Context, target update.InstallTarget, destPath string, onProgress func(int)) (update.BundleMeta, string, error) {
			q := url.Values{}
			q.Set("os", runtime.GOOS)
			q.Set("arch", runtime.GOARCH)
			q.Set("kind", target.Kind)
			endpoint := fmt.Sprintf("%s/api/update/self-bundle?%s", baseURL, q.Encode())
			meta, sha, err := update.DownloadPeerBundleToFile(fctx, client, endpoint, token, destPath, 0, onProgress)
			if err != nil && update.ErrorCodeOf(err) == update.ErrCodeBundleIncompatible && fctx.Err() == nil {
				// Heterogeneous OS/Arch: try Hub release-artifact relay over Mesh before falling back to GitHub.
				rq := url.Values{}
				rq.Set("version", offer.Version)
				rq.Set("os", runtime.GOOS)
				rq.Set("arch", runtime.GOARCH)
				rq.Set("kind", target.Kind)
				relayEndpoint := fmt.Sprintf("%s/api/update/release-artifact?%s", baseURL, rq.Encode())
				rmeta, rsha, rerr := update.DownloadPeerBundleToFile(fctx, client, relayEndpoint, token, destPath, 0, onProgress)
				if rerr == nil {
					return rmeta, rsha, nil
				}
				// Preserve bundle_incompatible so StartApplyFromPeer falls back to direct GitHub.
				return update.BundleMeta{}, "", err
			}
			return meta, sha, err
		},
	})
}
