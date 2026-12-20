// GENERATED FROM pebble-kit/sdk/web/PebblePrimitives.tsx
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-primitives.sh to update.

import React from 'react';

export type PebbleButtonVariant =
  | 'secondary'
  | 'primary'
  | 'ghost'
  | 'danger'
  | 'ghost-danger';

export interface PebbleButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: PebbleButtonVariant;
  size?: 'md' | 'sm';
}

export const PebbleButton: React.FC<PebbleButtonProps> = ({
  variant = 'secondary',
  size = 'md',
  className = '',
  type = 'button',
  ...rest
}) => {
  const variantClass = variant === 'secondary' ? '' : `pb-btn-${variant}`;
  const sizeClass = size === 'sm' ? 'pb-btn-sm' : '';
  const cls = ['pb-btn', variantClass, sizeClass, className].filter(Boolean).join(' ');
  return <button type={type} className={cls} {...rest} />;
};

export interface PebbleIconButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  size?: 'md' | 'sm';
}

export const PebbleIconButton: React.FC<PebbleIconButtonProps> = ({
  size = 'md',
  className = '',
  type = 'button',
  ...rest
}) => {
  const cls = ['pb-btn-icon', size === 'sm' ? 'pb-btn-sm' : '', className].filter(Boolean).join(' ');
  return <button type={type} className={cls} {...rest} />;
};

export interface PebbleSwitchProps {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
  disabled?: boolean;
  className?: string;
}

export const PebbleSwitch: React.FC<PebbleSwitchProps> = ({
  checked,
  onChange,
  ariaLabel,
  disabled = false,
  className = '',
}) => (
  <button
    type="button"
    role="switch"
    aria-checked={checked}
    aria-label={ariaLabel}
    disabled={disabled}
    className={['pb-switch', className].filter(Boolean).join(' ')}
    onClick={() => onChange(!checked)}
  >
    <span className="pb-switch-thumb" aria-hidden="true" />
  </button>
);

export interface PebbleSegmentedOption<T extends string> {
  value: T;
  label: string;
}

export interface PebbleSegmentedProps<T extends string> {
  value: T;
  options: readonly PebbleSegmentedOption<T>[];
  onChange: (value: T) => void;
  ariaLabel: string;
  className?: string;
}

export function PebbleSegmented<T extends string>({
  value,
  options,
  onChange,
  ariaLabel,
  className = '',
}: PebbleSegmentedProps<T>): React.ReactElement {
  return (
    <div role="group" aria-label={ariaLabel} className={['pb-segmented', className].filter(Boolean).join(' ')}>
      {options.map((opt) => (
        <button
          key={opt.value}
          type="button"
          className="pb-segmented-btn"
          aria-pressed={value === opt.value}
          onClick={() => onChange(opt.value)}
        >
          {opt.label}
        </button>
      ))}
    </div>
  );
}

export type PebbleStatusTone = 'neutral' | 'ok' | 'busy' | 'danger';

export interface PebbleStatusProps {
  tone?: PebbleStatusTone;
  children: React.ReactNode;
  className?: string;
}

export const PebbleStatus: React.FC<PebbleStatusProps> = ({
  tone = 'neutral',
  children,
  className = '',
}) => {
  const toneClass = tone === 'neutral' ? '' : tone;
  return (
    <span className={['pb-status', toneClass, className].filter(Boolean).join(' ')}>
      <span className="pb-dot" aria-hidden="true" />
      <span>{children}</span>
    </span>
  );
};

export type PebblePillTone = 'neutral' | 'sage' | 'lilac' | 'pink' | 'busy';

export interface PebblePillProps {
  tone?: PebblePillTone;
  children: React.ReactNode;
  className?: string;
}

export const PebblePill: React.FC<PebblePillProps> = ({
  tone = 'neutral',
  children,
  className = '',
}) => {
  const toneClass = tone === 'neutral' ? '' : tone;
  return (
    <span className={['pb-pill', toneClass, className].filter(Boolean).join(' ')}>
      {children}
    </span>
  );
};

export interface PebbleCardProps extends React.HTMLAttributes<HTMLDivElement> {
  surface?: boolean;
}

export const PebbleCard: React.FC<PebbleCardProps> = ({
  surface = false,
  className = '',
  ...rest
}) => (
  <div className={[surface ? 'pb-card-surface' : 'pb-card', className].filter(Boolean).join(' ')} {...rest} />
);
