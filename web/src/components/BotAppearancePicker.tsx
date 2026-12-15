import React, { useState } from 'react';
import type { BotStatus, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import { BOT_COLORS, botColor, normalizeBotAvatar, normalizeBotHex, randomPebbleAvatar } from '../lib/theme';
import { BotAvatar } from './BotAvatar';

interface BotAppearancePickerProps {
  botId: string;
  bots: BotStatus[];
  avatar: string;
  color: string;
  lang: ResolvedLang;
  onAvatarChange: (next: string) => void;
  onColorChange: (next: string) => void;
}

const CANDIDATE_COUNT = 7;

function freshCandidates(keep: string): string[] {
  const list = keep ? [keep] : [];
  while (list.length < CANDIDATE_COUNT) list.push(randomPebbleAvatar());
  return list;
}

export const BotAppearancePicker: React.FC<BotAppearancePickerProps> = ({
  botId,
  bots,
  avatar,
  color,
  lang,
  onAvatarChange,
  onColorChange,
}) => {
  const t = (k: string) => translate(lang, k);
  const effectiveAvatar = normalizeBotAvatar(avatar);
  const effectiveColor = botColor(botId, bots, color);
  const hasCustom = Boolean(effectiveAvatar || normalizeBotHex(color));
  const [candidates, setCandidates] = useState(() => freshCandidates(effectiveAvatar));
  const shown =
    effectiveAvatar && !candidates.includes(effectiveAvatar)
      ? [effectiveAvatar, ...candidates.slice(0, CANDIDATE_COUNT - 1)]
      : candidates;
  const options = ['', ...shown];

  return (
    <div className="bot-appear">
      <div className="row-between">
        <span className="bot-appear-lbl">{t('avatarShape')}</span>
        <span className="bot-appear-acts">
          <button type="button" className="link-btn" onClick={() => setCandidates(freshCandidates(effectiveAvatar))}>
            {t('avShuffle')}
          </button>
          {hasCustom && (
            <button
              type="button"
              className="link-btn"
              onClick={() => {
                onAvatarChange('');
                onColorChange('');
              }}
            >
              {t('restoreDefault')}
            </button>
          )}
        </span>
      </div>
      <div className="av-grid" role="radiogroup" aria-label={t('avatarShape')}>
        {options.map((value) => {
          const active = effectiveAvatar === value;
          const label = t(value ? 'avGenerated' : 'avBlob');
          return (
            <button
              key={value || 'auto'}
              type="button"
              role="radio"
              aria-checked={active}
              aria-label={label}
              title={label}
              className={`av-opt${active ? ' on' : ''}`}
              onClick={() => onAvatarChange(value)}
            >
              <BotAvatar id={botId} bots={bots} avatar={value || 'blob'} color={effectiveColor} />
            </button>
          );
        })}
      </div>
      <div className="bot-appear-lbl">{t('botColorLabel')}</div>
      <div className="accent-row">
        {BOT_COLORS.map((hex) => {
          const active = normalizeBotHex(color) === hex;
          return (
            <button
              key={hex}
              type="button"
              className={`swatch${active ? ' on' : ''}`}
              style={{ backgroundColor: hex }}
              aria-label={hex}
              title={hex}
              onClick={() => onColorChange(hex)}
            />
          );
        })}
        <input
          type="color"
          className="accent-pick"
          aria-label={t('botColorLabel')}
          value={effectiveColor}
          onChange={(e) => onColorChange(e.target.value.toLowerCase())}
        />
      </div>
    </div>
  );
};
