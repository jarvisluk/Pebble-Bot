import React from 'react';
import type { MeshReadyHarnessSummary } from '../../types';

interface StepDeviceProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  deviceName: string;
  onChangeDeviceName: (v: string) => void;
  priorityTier: string;
  recommendedTier?: string;
  onChangePriorityTier: (v: string) => void;
  meshReadyHarnesses?: MeshReadyHarnessSummary[];
  busy: boolean;
}

const TIERS: Array<{ id: 'primary' | 'standard' | 'on_demand'; labelKey: string; descKey: string }> = [
  { id: 'primary', labelKey: 'priorityTier_primary', descKey: 'ubDeviceTierPrimaryDesc' },
  { id: 'standard', labelKey: 'priorityTier_standard', descKey: 'ubDeviceTierStandardDesc' },
  { id: 'on_demand', labelKey: 'priorityTier_on_demand', descKey: 'ubDeviceTierOnDemandDesc' },
];

export const StepDevice: React.FC<StepDeviceProps> = ({
  t,
  deviceName,
  onChangeDeviceName,
  priorityTier,
  recommendedTier,
  onChangePriorityTier,
  meshReadyHarnesses = [],
  busy,
}) => {
  return (
    <div id="ubStepDevice" className="set-stack">
      {meshReadyHarnesses.length > 0 && (
        <div className="note">
          <div className="unbox-fold-info">
            <strong>{t('ubMeshHarnessesReadyTitle')}</strong>
            <span className="set-card-desc">{t('ubMeshHarnessesReadyDesc')}</span>
          </div>
          <div className="row-inline row-wrap">
            {meshReadyHarnesses.map((item) => {
              const peerNames = item.peers
                .filter((p) => !p.isSelf)
                .map((p) => p.name || p.id)
                .join(', ');
              return (
                <span key={item.id} className="mp ok">
                  {peerNames ? `${item.label} · ${peerNames}` : item.label}
                </span>
              );
            })}
          </div>
        </div>
      )}

      <div className="note">
        <div className="fld">
          <label htmlFor="ubDeviceNameIn">{t('ubDeviceNameLbl')}</label>
          <input
            id="ubDeviceNameIn"
            value={deviceName}
            disabled={busy}
            onChange={(e) => onChangeDeviceName(e.target.value)}
            placeholder="MacBook Pro"
          />
        </div>
      </div>

      <div className="unbox-group-hd">{t('ubDeviceTierLbl')}</div>
      <div className="unbox-list">
        {TIERS.map((tier) => {
          const selected = priorityTier === tier.id;
          const isRec = recommendedTier === tier.id;
          return (
            <div key={tier.id} className={`unbox-item${selected ? ' on' : ''}`}>
              <div className="unbox-item-hd">
                <button
                  type="button"
                  className="unbox-item-main"
                  disabled={busy}
                  onClick={() => onChangePriorityTier(tier.id)}
                >
                  <span className="unbox-item-text">
                    <span className="unbox-item-name">{t(tier.labelKey)}</span>
                    <span className="unbox-item-path">{t(tier.descKey)}</span>
                  </span>
                </button>
                <div className="unbox-item-acts">
                  {isRec && !selected && <span className="mp">{t('ubRecommended')}</span>}
                  {selected && <span className="mp go unbox-selected-pill">{t('ubSelected')}</span>}
                </div>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
};
