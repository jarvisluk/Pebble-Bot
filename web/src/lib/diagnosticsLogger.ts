import { api, CLIENT_PROTOCOL, setApiErrorReporter } from './api.ts';
import {
  APP_BOOT_PERF_MS,
  PENDING_STORAGE_KEY,
  WebDiagnosticsLogger as BaseWebDiagnosticsLogger,
  type DiagLogEntry,
  type DiagLogSourceSummary,
  type DiagLogsResponse,
  type DiagLogTransport,
  type DiagLogUploadPayload,
} from './pebbleDiagnosticsLogger.ts';

export {
  APP_BOOT_PERF_MS,
  PENDING_STORAGE_KEY,
  type DiagLogEntry,
  type DiagLogSourceSummary,
  type DiagLogsResponse,
  type DiagLogTransport,
  type DiagLogUploadPayload,
};

function createBotHubTransport(): DiagLogTransport {
  return {
    uploadBatch: (payload) =>
      api<{ accepted?: number }>('/api/debug/logs', {
        method: 'POST',
        body: payload,
      }),
    getKeepaliveHeaders: () => ({
      'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
      'X-Pebble-Client': 'web',
    }),
  };
}

export class WebDiagnosticsLogger extends BaseWebDiagnosticsLogger {
  constructor(transport?: DiagLogTransport) {
    super(transport ?? createBotHubTransport());
  }
}

export const diagLogger = new WebDiagnosticsLogger();

setApiErrorReporter((level, message, fields) => {
  diagLogger.log(level, 'api', message, fields);
});

export async function fetchDebugLogs(opts: {
  source?: string;
  sourceId?: string;
  level?: string;
  query?: string;
  limit?: number;
}): Promise<DiagLogsResponse> {
  const qs = new URLSearchParams();
  qs.set('limit', String(Math.max(1, Math.min(1000, opts.limit ?? 250))));
  qs.set('scope', 'mesh');
  if (opts.source && opts.source !== 'all') qs.set('source', opts.source);
  if (opts.sourceId?.trim()) qs.set('sourceId', opts.sourceId.trim());
  if (opts.level && opts.level !== 'all') qs.set('level', opts.level);
  if (opts.query?.trim()) qs.set('q', opts.query.trim());
  return api<DiagLogsResponse>(`/api/debug/logs?${qs.toString()}`);
}

export async function clearDebugLogs(): Promise<void> {
  await api('/api/debug/logs?scope=mesh', { method: 'DELETE' });
}
