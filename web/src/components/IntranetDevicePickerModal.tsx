import React, { useEffect } from 'react';
import { createPortal } from 'react-dom';
import type { IntranetServiceItem, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import { StageIcon } from './stage/StageIcon';

export interface IntranetDevicePickRequest {
  botId: string;
  port: number;
  path: string;
  candidates: IntranetServiceItem[];
}

interface IntranetDevicePickerModalProps {
  request: IntranetDevicePickRequest | null;
  lang: ResolvedLang;
  onSelect: (svc: IntranetServiceItem, req: IntranetDevicePickRequest) => void;
  onClose: () => void;
}

export const IntranetDevicePickerModal: React.FC<IntranetDevicePickerModalProps> = ({
  request,
  lang,
  onSelect,
  onClose,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  useEffect(() => {
    if (!request) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKey, true);
    return () => document.removeEventListener('keydown', onKey, true);
  }, [request, onClose]);

  if (!request || typeof document === 'undefined') return null;

  return createPortal(
    <div
      id="intranetPickDeviceDlg"
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="intranetPickDeviceTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="dlg">
        <div className="dlg-h">
          <h3 id="intranetPickDeviceTitle">
            {t('intranetPickDeviceTitle', { port: request.port })}
          </h3>
          <button
            type="button"
            className="ghost"
            aria-label={t('close')}
            onClick={onClose}
          >
            ×
          </button>
        </div>
        <div className="dlg-b">
          <div className="stage-launcher-list">
            {request.candidates.map((svc) => (
              <button
                key={svc.id}
                type="button"
                className="stage-launcher-row"
                onClick={() => onSelect(svc, request)}
              >
                <span className="stage-launcher-ico">
                  <StageIcon kind="browser" />
                </span>
                <span className="stage-launcher-main">
                  <span className="stage-launcher-title">{svc.deviceName}</span>
                  <span className="stage-launcher-desc">
                    {[`:${svc.port}`, svc.title, svc.process].filter(Boolean).join(' · ')}
                  </span>
                </span>
                <span className="stage-launcher-chev">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="m9 18 6-6-6-6" />
                  </svg>
                </span>
              </button>
            ))}
          </div>
        </div>
        <div className="dlg-f">
          <button type="button" className="btn" onClick={onClose}>
            {t('cancel')}
          </button>
        </div>
      </div>
    </div>,
    document.body
  );
};
