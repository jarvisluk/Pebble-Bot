import type { SecretFieldSpec } from '../types';

const PLAINTEXT_KINDS = new Set(['username', 'email', 'text']);

export function isSecretFieldMasked(field: Pick<SecretFieldSpec, 'kind' | 'secret'>): boolean {
  const kind = (field.kind || '').trim().toLowerCase();
  if (PLAINTEXT_KINDS.has(kind)) return false;
  return field.secret ?? true;
}

export function secretFieldAutoComplete(
  field: Pick<SecretFieldSpec, 'kind'>,
  allowAutofill: boolean,
): string {
  if (!allowAutofill) return 'off';
  switch ((field.kind || '').trim().toLowerCase()) {
    case 'username':
      return 'username';
    case 'email':
      return 'email';
    case 'password':
      return 'current-password';
    case 'otp':
      return 'one-time-code';
    default:
      return 'off';
  }
}
