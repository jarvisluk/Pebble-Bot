export function normalizeDigits(raw: string): string {
  return raw.replace(/\D+/g, '');
}

export function validateLuhn(raw: string): boolean {
  const digits = normalizeDigits(raw);
  if (digits.length < 12 || digits.length > 19) return false;
  let sum = 0;
  let double = false;
  for (let i = digits.length - 1; i >= 0; i -= 1) {
    let d = digits.charCodeAt(i) - 48;
    if (double) {
      d *= 2;
      if (d > 9) d -= 9;
    }
    sum += d;
    double = !double;
  }
  return sum % 10 === 0;
}

const ZERO_DECIMAL_CURRENCIES = new Set([
  'BIF', 'CLP', 'DJF', 'GNF', 'ISK', 'JPY', 'KMF', 'KRW', 'PYG', 'RWF', 'UGX', 'UYI', 'VND', 'VUV', 'XAF', 'XOF', 'XPF',
]);
const THREE_DECIMAL_CURRENCIES = new Set(['BHD', 'IQD', 'JOD', 'KWD', 'LYD', 'OMR', 'TND']);

export function currencyExponent(currency: string): number {
  const c = currency.trim().toUpperCase();
  if (ZERO_DECIMAL_CURRENCIES.has(c)) return 0;
  if (THREE_DECIMAL_CURRENCIES.has(c)) return 3;
  return 2;
}

export function formatAmountMinor(amountMinor: number, currency: string): string {
  const code = (currency || 'USD').trim().toUpperCase();
  const exp = currencyExponent(code);
  const value = amountMinor / Math.pow(10, exp);
  return `${code} ${value.toFixed(exp)}`;
}

export function computeBufferedAmountMinor(baseAmountMinor: number, pct: number): number {
  if (!Number.isFinite(baseAmountMinor) || baseAmountMinor <= 0) return 0;
  return Math.ceil((baseAmountMinor * (100 + pct)) / 100);
}

export function formatRemainingTTL(expiresAt: string, nowMs: number = Date.now()): string {
  const target = Date.parse(expiresAt);
  if (!Number.isFinite(target)) return '';
  const diffSec = Math.floor((target - nowMs) / 1000);
  if (diffSec <= 0) return 'expired';
  if (diffSec < 60) return `${diffSec}s`;
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m ${diffSec % 60}s`;
  const hrs = Math.floor(mins / 60);
  return `${hrs}h ${mins % 60}m`;
}
