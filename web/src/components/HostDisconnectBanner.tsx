import React, { useEffect, useRef, useState } from 'react';
import type { ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import { createBrowserTimerLifecycleEnv, startVisibilityAwarePoll } from '../lib/timerLifecycleCore';
import {
  loadKnownPeerHosts,
  probePeerHostReachable,
  type PeerJumpHost,
} from '../lib/peerJumpHosts';

interface HostDisconnectBannerProps {
  visible: boolean;
  lang: ResolvedLang;
  onRetry: () => void;
}

interface ProbedPeerHost extends PeerJumpHost {
  reachable: boolean | null;
}

export const HostDisconnectBanner: React.FC<HostDisconnectBannerProps> = ({
  visible,
  lang,
  onRetry,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [hosts, setHosts] = useState<ProbedPeerHost[]>([]);
  const [probing, setProbing] = useState(false);
  const inFlightRef = useRef(false);

  useEffect(() => {
    if (!visible) {
      setProbing(false);
      return;
    }
    let cancelled = false;
    const known = loadKnownPeerHosts();
    setHosts(known.map((h) => ({ ...h, reachable: null })));
    if (known.length === 0) return;

    const runProbe = async () => {
      if (inFlightRef.current) return;
      inFlightRef.current = true;
      setProbing(true);
      try {
        const results = await Promise.all(
          known.map(async (h) => ({
            ...h,
            reachable: await probePeerHostReachable(h.webUrl, 2500),
          })),
        );
        if (cancelled) return;
        results.sort((a, b) => {
          if (Boolean(a.reachable) !== Boolean(b.reachable)) return a.reachable ? -1 : 1;
          return a.name.localeCompare(b.name);
        });
        setHosts(results);
      } finally {
        inFlightRef.current = false;
        if (!cancelled) setProbing(false);
      }
    };

    void runProbe();
    const stopPoll = startVisibilityAwarePoll({
      intervalMs: 8000,
      env: createBrowserTimerLifecycleEnv(),
      onPoll: () => {
        void runProbe();
      },
    });

    return () => {
      cancelled = true;
      stopPoll();
    };
  }, [visible]);

  if (!visible) return null;

  const reachableHosts = hosts.filter((h) => h.reachable === true);
  const jumpTargets = reachableHosts.length > 0 ? reachableHosts : hosts;

  return (
    <div className="host-disconnect-banner" role="status" aria-live="polite">
      <div className="host-disconnect-copy">
        <span className="host-disconnect-dot" aria-hidden="true" />
        <div className="host-disconnect-text">
          <strong className="host-disconnect-title">{t('hostDisconnectTitle')}</strong>
          <span className="host-disconnect-desc">
            {probing && reachableHosts.length === 0
              ? t('hostDisconnectProbing')
              : t('hostDisconnectDesc')}
          </span>
        </div>
      </div>
      <div className="host-disconnect-actions">
        {jumpTargets.map((peer) => (
          <a
            key={peer.webUrl}
            href={peer.webUrl}
            className={`btn host-disconnect-jump${peer.reachable ? ' go' : ''}`}
          >
            {t('hostDisconnectJump', { host: peer.name })}
          </a>
        ))}
        <button type="button" className="btn host-disconnect-retry" onClick={onRetry}>
          {t('hostDisconnectRetry')}
        </button>
      </div>
    </div>
  );
};
