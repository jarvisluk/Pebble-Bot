import { useEffect, useSyncExternalStore } from 'react';
import type { ResolvedLang } from '../types';
import {
  ensureI18nNamespaces,
  getI18nVersion,
  subscribeI18n,
  type I18nLazyNamespace,
} from '../lib/i18n';

/**
 * Ensures the given lazy i18n namespaces are loaded for `lang` and triggers a
 * component re-render when new translations arrive. Safe when namespaces are
 * already preloaded inside a `React.lazy` loader (zero extra render).
 */
export function useI18nNamespaces(
  namespaces: readonly I18nLazyNamespace[],
  lang: ResolvedLang,
): number {
  const version = useSyncExternalStore(subscribeI18n, getI18nVersion, getI18nVersion);
  const key = namespaces.join(',');

  useEffect(() => {
    if (!key) return;
    void ensureI18nNamespaces(namespaces, lang);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, lang]);

  return version;
}
