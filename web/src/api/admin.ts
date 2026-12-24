import { BASE_PATH } from '../basePath'
import { api } from './client'
import type {
  AdminNodeView,
  AdminUserDetail,
  AdminUserListEntry,
  AuditPage,
  CreateUserRequest,
  ResetUserPasswordRequest,
  RunsPage,
  SetNodeLogLevelRequest,
  UpdateStatus,
  User,
  ServerVersion,
} from './types'

export const adminApi = {
  listUsers: () => api.get<AdminUserListEntry[]>('/api/admin/users'),
  getUserDetail: (uuid: string) => api.get<AdminUserDetail>(`/api/admin/users/${uuid}`),
  createUser: (req: CreateUserRequest) => api.post<User>('/api/admin/users', req),
  setUserDisabled: (uuid: string, disabled: boolean) =>
    api.post<void>(`/api/admin/users/${uuid}/${disabled ? 'disable' : 'enable'}`),
  resetUserPassword: (uuid: string, req: ResetUserPasswordRequest) =>
    api.post<void>(`/api/admin/users/${uuid}/reset-password`, req),
  unlockUser: (uuid: string) => api.post<void>(`/api/admin/users/${uuid}/unlock`),
  deleteUser: (uuid: string) => api.delete<void>(`/api/admin/users/${uuid}`),
  listAllNodes: () => api.get<AdminNodeView[]>('/api/admin/nodes'),
  // Re-pulls the image on every enabled node, one after another -- see
  // internal/api/admin_handlers.go's handleUpdateAllNodes. 409 while the
  // previous update is still running.
  updateAllNodes: () => api.post<{ total: number }>('/api/admin/nodes/update-all'),
  // Empty for a build that wasn't given a version.
  getVersion: () => api.get<ServerVersion>('/api/admin/version'),
  getUpdateStatus: () => api.get<UpdateStatus>('/api/admin/nodes/update-all'),
  getNode: (id: number) => api.get<AdminNodeView>(`/api/admin/nodes/${id}`),
  listNodeRuns: (id: number, before = 0) => api.get<RunsPage>(`/api/admin/nodes/${id}/runs${before ? `?before=${before}` : ''}`),
  runScreenshotUrl: (id: number, run: number, service: string) =>
    `${BASE_PATH}/api/admin/nodes/${id}/runs/${run}/screenshots/${encodeURIComponent(service)}`,
  setNodeLogLevel: (id: number, req: SetNodeLogLevelRequest) => api.put<void>(`/api/admin/nodes/${id}/log-level`, req),
  // Newest first; pass the previous page's next_before to page further back.
  listAuditEvents: (before = 0) => api.get<AuditPage>(`/api/admin/audit${before ? `?before=${before}` : ''}`),
}
