import { APIError } from './api.ts';

export type UploadTranslateFn = (key: string, vars?: Record<string, string | number>) => string;

const NETWORK_ERROR_MSG_RE = /failed to fetch|networkerror|load failed|network error/i;

export function formatUploadError(err: unknown, t: UploadTranslateFn): string {
  if (err instanceof APIError) {
    switch (err.code) {
      case 'upload_timeout':
      case 'tunnel_timeout':
        return t('uploadErrTimeout');
      case 'upload_interrupted':
        return t('uploadErrInterrupted');
      case 'tunnel_bad_gateway':
      case 'tunnel_transient':
      case 'tunnel_unreachable':
      case 'tunnel_relay_failed':
      case 'attachment_origin_unavailable':
        return t('uploadErrGateway');
      case 'attachment_too_large':
        return t('uploadErrTooLarge');
      case 'message_too_large':
        return t('messageTooLarge');
      case 'upload_hash_mismatch':
        return t('uploadErrHashMismatch');
      default:
        break;
    }
    if (err.status === 401) return t('uploadErrUnauthorized');
    if (err.status === 408 || err.status === 504) return t('uploadErrTimeout');
    if (err.status === 413) return t('uploadErrTooLarge');
    if (err.status === 502 || err.status === 503) return t('uploadErrGateway');
    if (err.status === 0) return t('uploadErrInterrupted');
    return err.message.trim() || t('uploadFailed');
  }
  if (err instanceof TypeError || (err instanceof Error && NETWORK_ERROR_MSG_RE.test(err.message))) {
    return t('uploadErrInterrupted');
  }
  if (err instanceof Error && err.message.trim()) {
    return err.message;
  }
  return t('uploadFailed');
}
