import { api } from './client'
import type { CreateNodeRequest, Node, RunsPage, UpdateNodeRequest } from './types'

export const nodesApi = {
  list: () => api.get<Node[]>('/api/nodes'),
  get: (id: number) => api.get<Node>(`/api/nodes/${id}`),
  create: (req: CreateNodeRequest) => api.post<Node>('/api/nodes', req),
  update: (id: number, req: UpdateNodeRequest) => api.patch<Node>(`/api/nodes/${id}`, req),
  // Newest first; pass the previous page's next_before to page further back.
  listRuns: (id: number, before = 0) => api.get<RunsPage>(`/api/nodes/${id}/runs${before ? `?before=${before}` : ''}`),
  // Queues a run outside the schedule; its result appears in the history.
  runNow: (id: number) => api.post<void>(`/api/nodes/${id}/runs`),
  remove: (id: number) => api.delete<void>(`/api/nodes/${id}`),
}
