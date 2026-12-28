import { api } from './api.ts';
import type {
  AttachProjectRequest,
  CheckoutProjectRequest,
  CreateProjectRequest,
  ProjectCheckoutResult,
  ProjectDiffResult,
  ProjectLogResponse,
  ProjectStatus,
  ProjectSummary,
  ProjectSyncResponse,
  SyncProjectRequest,
  UpdateProjectRequest,
} from '../types';

export async function fetchProjects(opts: { includeMirror?: boolean; } = {}): Promise<ProjectSummary[]> { const path = opts.includeMirror === false ? '/api/projects' : '/api/projects?include=mirror'; const data = await api<{ projects?: ProjectSummary[]; }>(path); return data.projects || []; }

export async function fetchProject(projectId: string): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`); }

export async function createProject(req: CreateProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>('/api/projects', { method: 'POST', body: req }); }

export async function updateProject(projectId: string, patch: UpdateProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`, { method: 'PATCH', body: patch }); }

export async function deleteProject(projectId: string, opts: { deleteMirror?: boolean; } = {}): Promise<{ deleted?: boolean; ok?: boolean; }> { const qs = new URLSearchParams(); if (opts.deleteMirror) qs.set('deleteMirror', 'true'); const q = qs.toString(); return api<{ deleted?: boolean; ok?: boolean; }>(`/api/projects/${encodeURIComponent(projectId)}${q ? `?${q}` : ''}`, { method: 'DELETE' }); }

export async function attachProject(projectId: string, req: AttachProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}/attach`, { method: 'POST', body: req }); }

export async function checkoutProject(projectId: string, req: CheckoutProjectRequest): Promise<ProjectCheckoutResult> { return api<ProjectCheckoutResult>(`/api/projects/${encodeURIComponent(projectId)}/checkout`, { method: 'POST', body: req }); }

export async function syncProject(projectId: string, req: SyncProjectRequest = {}): Promise<ProjectSyncResponse> { return api<ProjectSyncResponse>(`/api/projects/${encodeURIComponent(projectId)}/sync`, { method: 'POST', body: req }); }

export async function fetchProjectStatus(projectId: string): Promise<ProjectStatus> { return api<ProjectStatus>(`/api/projects/${encodeURIComponent(projectId)}/status`); }

export async function fetchProjectLog(projectId: string, ref: string, limit = 20): Promise<ProjectLogResponse> { const qs = new URLSearchParams({ ref }); if (typeof limit === 'number' && limit > 0) qs.set('limit', String(limit)); return api<ProjectLogResponse>(`/api/projects/${encodeURIComponent(projectId)}/log?${qs.toString()}`); }

export async function fetchProjectDiff(projectId: string, fromRef: string, toRef: string, maxBytes?: number): Promise<ProjectDiffResult> { const qs = new URLSearchParams({ from: fromRef, to: toRef }); if (typeof maxBytes === 'number' && maxBytes > 0) qs.set('maxBytes', String(maxBytes)); return api<ProjectDiffResult>(`/api/projects/${encodeURIComponent(projectId)}/diff?${qs.toString()}`); }
