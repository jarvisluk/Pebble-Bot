import type { PendingSecretRequest, SecretFieldSpec, SecretProviderMatch } from '../types';

const PLAINTEXT_KINDS = new Set(['username', 'email', 'text']);
const SENSITIVE_KINDS = new Set(['password', 'otp', 'token']);
const SENSITIVE_FIELD_NAMES = new Set([
  'password',
  'passwd',
  'passphrase',
  'pwd',
  'secret',
  'token',
  'otp',
  'totp',
  'pin',
  'cvv',
  'cvc',
  'api_key',
  'apikey',
  'access_token',
  'refresh_token',
  'private_key',
  'privatekey',
  'client_secret',
]);
const ACCOUNT_FIELD_NAMES = new Set(['username', 'user', 'account', 'email', 'login']);

export function isSecretFieldMasked(field: Pick<SecretFieldSpec, 'kind' | 'secret'>): boolean {
  const kind = (field.kind || '').trim().toLowerCase();
  if (PLAINTEXT_KINDS.has(kind)) return false;
  return field.secret ?? true;
}

export function canPrefillSecretField(
  field: Pick<SecretFieldSpec, 'name' | 'kind' | 'secret'>,
): boolean {
  if (isSecretFieldMasked(field) || field.secret === true) return false;
  const kind = (field.kind || '').trim().toLowerCase();
  if (SENSITIVE_KINDS.has(kind)) return false;
  const name = (field.name || '').trim().toLowerCase();
  if (SENSITIVE_FIELD_NAMES.has(name)) return false;
  return true;
}

export function isAccountSecretField(
  field: Pick<SecretFieldSpec, 'name' | 'kind' | 'secret'>,
): boolean {
  if (!canPrefillSecretField(field)) return false;
  const kind = (field.kind || '').trim().toLowerCase();
  if (kind === 'username' || kind === 'email') return true;
  const name = (field.name || '').trim().toLowerCase();
  return ACCOUNT_FIELD_NAMES.has(name);
}

export function defaultProviderMatchUsername(
  providerMatches?: ReadonlyArray<Pick<SecretProviderMatch, 'provider' | 'username'>>,
): string {
  if (!providerMatches || providerMatches.length === 0) return '';
  for (const m of providerMatches) {
    if ((m.provider || '').trim().toLowerCase() === 'vault') {
      const user = (m.username || '').trim();
      if (user) return user;
    }
  }
  for (const m of providerMatches) {
    const user = (m.username || '').trim();
    if (user) return user;
  }
  return '';
}

export function initialSecretFieldValues(
  request: Pick<PendingSecretRequest, 'fields' | 'providerMatches'>,
): Record<string, string> {
  const fields = request.fields || [];
  if (fields.length === 0) return {};
  const out: Record<string, string> = {};
  for (const f of fields) {
    if (!canPrefillSecretField(f)) continue;
    const prefill = (f.value || '').trim() || (f.defaultValue || '').trim();
    if (prefill) out[f.name] = prefill;
  }
  const matchUser = defaultProviderMatchUsername(request.providerMatches);
  if (matchUser) {
    const accountField = fields.find((f) => isAccountSecretField(f));
    if (accountField && !(out[accountField.name] || '').trim()) {
      out[accountField.name] = matchUser;
    }
  }
  return out;
}

export function mergeSecretFieldPrefills(
  prev: Record<string, string>,
  nextPrefills: Record<string, string>,
  dirtyFields: ReadonlySet<string>,
): Record<string, string> {
  let changed = false;
  let merged: Record<string, string> | null = null;
  for (const [k, v] of Object.entries(nextPrefills)) {
    if (!v || dirtyFields.has(k) || (prev[k] || '').length > 0) continue;
    if (!merged) merged = { ...prev };
    merged[k] = v;
    changed = true;
  }
  return changed && merged ? merged : prev;
}

export function canSubmitSecretRequest(
  request: Pick<PendingSecretRequest, 'fields'>,
  singleValue: string,
  fieldValues: Record<string, string>,
): boolean {
  const fields = request.fields || [];
  if (fields.length > 0) {
    return fields.every((f) => !f.required || (fieldValues[f.name] || '').trim().length > 0);
  }
  return singleValue.trim().length > 0;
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
