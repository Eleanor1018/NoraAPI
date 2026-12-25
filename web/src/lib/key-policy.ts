import type { ApiKeyStatus, GatewayStatus, ProjectStatus, WorkerStatus } from './api'

export function keyState(key: ApiKeyStatus, project?: ProjectStatus) {
  if (key.revoked) return '已吊销'
  if (key.expired || (key.expires_at && Date.parse(key.expires_at) <= Date.now())) return '已过期'
  if (key.project && (!project || project.paused)) return '项目已暂停'
  return '有效'
}

export function activeKeyCount({ keys, projects }: GatewayStatus) {
  const byId = new Map(projects.map(p => [p.id, p]))
  return keys.filter(k => keyState(k, byId.get(k.project)) === '有效').length
}

// Replicas of one published model share its protocol and billing path.
// Pending workers are never passed in.
export function seatModels(workers: WorkerStatus[], seat: string) {
  const unique = new Map<string, WorkerStatus>()
  for (const worker of workers) {
    if (worker.seat !== seat) continue
    for (const model of worker.models) {
      if (model && !unique.has(model)) unique.set(model, { ...worker, model })
    }
  }
  return Array.from(unique.values()).sort((a, b) => a.model.localeCompare(b.model))
}
