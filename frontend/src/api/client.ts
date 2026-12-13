import {
  AuthResponse,
  NodeState,
  FileRecord,
  ProtectionPolicy,
  StoragePool,
  TierSummary,
  SpareStatus,
  RecoveryJob,
  ScrubResult,
  StorageMetrics,
  SecurityStatus,
  SystemEvent,
  PolicyRecommendation,
  PolicyRecommendationRequest,
  OptimizationRecommendation,
  ProtectionMigrationRecord,
  SnapshotRecord,
  ObjectVersion,
  BackupRecord,
  DRStatus,
  AlertRecord,
  ResilienceSimulationResult,
} from '../types'

const API_BASE = '' // Vite dev proxy redirects /v1, /metrics, /healthz to backend (see vite.config.ts → VITE_API_TARGET)

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
    this.name = 'ApiError'
  }
}

function getAuthHeader(): Record<string, string> {
  const token = localStorage.getItem('hydra_token')
  return token ? { Authorization: `Bearer ${token}` } : {}
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers = {
    'Content-Type': 'application/json',
    ...getAuthHeader(),
    ...options.headers,
  }

  const res = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers,
  })

  if (res.status === 401) {
    localStorage.removeItem('hydra_token')
    localStorage.removeItem('hydra_user')
    if (!window.location.pathname.includes('/login')) {
      window.location.href = '/login'
    }
    throw new ApiError(401, 'Session expired. Please log in again.')
  }

  if (!res.ok) {
    let errMsg = `Request failed: ${res.statusText}`
    try {
      const errJson = await res.json()
      if (errJson.error) errMsg = errJson.error
    } catch {
      // ignore
    }
    throw new ApiError(res.status, errMsg)
  }

  // Handle empty or text responses
  const contentType = res.headers.get('content-type')
  if (contentType && contentType.includes('application/json')) {
    return res.json()
  }
  return res.text() as unknown as T
}

export const api = {
  // Authentication
  login: async (username: string, password: string): Promise<AuthResponse> => {
    return request<AuthResponse>('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    })
  },

  // Cluster & Nodes
  getClusterState: async (): Promise<NodeState[]> => {
    return request<NodeState[]>('/v1/cluster/state')
  },

  getClusterNodes: async (): Promise<NodeState[]> => {
    const res = await request<NodeState[]>('/v1/cluster/nodes')
    return Array.isArray(res) ? res : []
  },

  // Files
  listFiles: async (limit = 100): Promise<FileRecord[]> => {
    const res = await request<FileRecord[]>(`/v1/files?limit=${limit}`)
    return Array.isArray(res) ? res : []
  },

  uploadFile: async (
    file: File,
    opts: {
      key?: string
      policy?: string
      pool?: string
      tier?: string
    } = {},
    onProgress?: (percent: number) => void
  ): Promise<{ key: string; cid: string; size: number; shards: number }> => {
    const effectiveKey = opts.key || file.name
    const effectivePolicy = opts.policy || 'rs-3-2'
    const queryParams = new URLSearchParams()
    queryParams.set('key', effectiveKey)
    queryParams.set('policy', effectivePolicy)
    if (opts.pool) queryParams.set('pool', opts.pool)
    if (opts.tier) queryParams.set('tier', opts.tier)

    const formData = new FormData()
    formData.append('file', file)
    formData.append('key', effectiveKey)
    formData.append('policy', effectivePolicy)
    if (opts.pool) formData.append('pool', opts.pool)
    if (opts.tier) formData.append('tier', opts.tier)

    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', `${API_BASE}/v1/files?${queryParams.toString()}`)

      const token = localStorage.getItem('hydra_token')
      if (token) {
        xhr.setRequestHeader('Authorization', `Bearer ${token}`)
      }
      xhr.setRequestHeader('X-File-Key', effectiveKey)
      xhr.setRequestHeader('X-Protection-Policy', effectivePolicy)

      if (xhr.upload && onProgress) {
        xhr.upload.onprogress = (e) => {
          if (e.lengthComputable) {
            onProgress(Math.round((e.loaded / e.total) * 100))
          }
        }
      }

      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            resolve(JSON.parse(xhr.responseText))
          } catch {
            resolve({ key: file.name, cid: '', size: file.size, shards: 0 })
          }
        } else if (xhr.status === 401) {
          localStorage.removeItem('hydra_token')
          window.location.href = '/login'
          reject(new ApiError(401, 'Unauthorized'))
        } else {
          try {
            const err = JSON.parse(xhr.responseText)
            reject(new ApiError(xhr.status, err.error || xhr.statusText))
          } catch {
            reject(new ApiError(xhr.status, xhr.statusText))
          }
        }
      }

      xhr.onerror = () => reject(new ApiError(0, 'Network transfer failed'))
      xhr.send(formData)
    })
  },

  downloadFile: async (key: string): Promise<Blob> => {
    const token = localStorage.getItem('hydra_token')
    const headers: Record<string, string> = token ? { Authorization: `Bearer ${token}` } : {}

    const res = await fetch(`${API_BASE}/v1/files/${encodeURIComponent(key)}`, {
      headers,
    })
    if (!res.ok) {
      throw new ApiError(res.status, `Download failed: ${res.statusText}`)
    }
    return res.blob()
  },

  deleteFile: async (key: string): Promise<{ message: string }> => {
    return request<{ message: string }>(`/v1/files/${encodeURIComponent(key)}`, {
      method: 'DELETE',
    })
  },

  // Protection Policies
  getPolicies: async (): Promise<ProtectionPolicy[]> => {
    return request<ProtectionPolicy[]>('/v1/policies')
  },

  // Storage Pools
  getPools: async (): Promise<StoragePool[]> => {
    return request<StoragePool[]>('/v1/pools')
  },

  listPools: async (): Promise<StoragePool[]> => {
    return request<StoragePool[]>('/v1/pools')
  },

  createPool: async (pool: Partial<StoragePool>): Promise<StoragePool> => {
    return request<StoragePool>('/v1/pools', {
      method: 'POST',
      body: JSON.stringify(pool),
    })
  },

  deletePool: async (id: string): Promise<{ message: string }> => {
    return request<{ message: string }>(`/v1/pools/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    })
  },

  // Storage Tiers
  getTierRules: () => request<{ rules: string }>('/v1/tiers'),
  getTiers: async (): Promise<TierSummary[]> => {
    const [config, files] = await Promise.all([
      request<{ nodeTiers: { nodeId: string; tier: string }[] }>('/v1/tiers'),
      api.listFiles(),
    ])
    return ['hot', 'warm', 'cold'].map(tier => {
      const nodes = config.nodeTiers.filter(n => n.tier === tier).map(n => n.nodeId)
      const objects = files.filter(f => f.tier === tier)
      return {
        tier, nodes, nodeCount: nodes.length, objectCount: objects.length,
        totalBytes: objects.reduce((sum, f) => sum + f.originalSize, 0),
      }
    })
  },

  migrateTier: async (key: string, targetTier: string): Promise<{ message: string }> => {
    return request<{ message: string }>('/v1/tiers/migrate', {
      method: 'POST',
      body: JSON.stringify({ key, targetTier }),
    })
  },

  // Standby Hot Spare & Recovery
  getSpareStatus: async (): Promise<SpareStatus> => {
    return request<SpareStatus>('/v1/spare/status')
  },

  activateSpare: async (nodeId = 'node6'): Promise<{ message: string }> => {
    return request<{ message: string }>('/v1/spare/activate', {
      method: 'POST',
      body: JSON.stringify({ nodeId }),
    })
  },

  getRecoveryStatus: async (): Promise<RecoveryJob> => {
    return request<RecoveryJob>('/v1/recovery/status')
  },

  startRecovery: async (failedNodeId: string): Promise<RecoveryJob> => {
    return request<RecoveryJob>('/v1/recovery/start', {
      method: 'POST',
      body: JSON.stringify({ failedNodeId }),
    })
  },

  // Scrubbing
  getScrubStatus: async (): Promise<ScrubResult> => {
    return request<ScrubResult>('/v1/scrub/status')
  },

  startScrub: async (): Promise<ScrubResult> => {
    return request<ScrubResult>('/v1/scrub/start', {
      method: 'POST',
    })
  },

  cancelScrub: async (): Promise<{ message: string }> => {
    return request<{ message: string }>('/v1/scrub/cancel', {
      method: 'POST',
    })
  },

  // Metrics
  getMetrics: async (): Promise<StorageMetrics> => {
    return request<StorageMetrics>('/v1/metrics')
  },

  getPrometheusMetrics: async (): Promise<string> => {
    const res = await fetch(`${API_BASE}/metrics`)
    return res.text()
  },

  // Security
  getSecurityStatus: async (): Promise<SecurityStatus> => {
    return request<SecurityStatus>('/v1/security/status')
  },

  // Garbage Collection
  runGarbageCollect: async (): Promise<{ message: string; activeReferenced: number }> => {
    return request<{ message: string; activeReferenced: number }>('/v1/gc', {
      method: 'POST',
    })
  },

  // Phase 4: Policy Advisor & Optimization
  getPolicyRecommendation: async (req: PolicyRecommendationRequest): Promise<PolicyRecommendation> => {
    return request<PolicyRecommendation>('/v1/advisor/recommend', {
      method: 'POST',
      body: JSON.stringify(req),
    })
  },

  getOptimizationRecommendations: async (): Promise<OptimizationRecommendation[]> => {
    return request<OptimizationRecommendation[]>('/v1/optimization/recommendations')
  },

  // Adaptive Protection
  migrateProtection: async (req: {
    key: string
    targetPolicy: string
    targetPool?: string
    targetTier?: string
  }): Promise<{ message: string; key: string; newPolicy: string; version: number }> => {
    return request<{ message: string; key: string; newPolicy: string; version: number }>(
      '/v1/protection/migrate',
      {
        method: 'POST',
        body: JSON.stringify(req),
      }
    )
  },

  getProtectionMigrations: async (): Promise<ProtectionMigrationRecord[]> => {
    return request<ProtectionMigrationRecord[]>('/v1/protection/migrations')
  },

  // Snapshots & File Versioning
  listSnapshots: async (): Promise<SnapshotRecord[]> => {
    return request<SnapshotRecord[]>('/v1/snapshots')
  },

  createSnapshot: async (req: {
    name: string
    description?: string
    scope?: string
  }): Promise<SnapshotRecord> => {
    return request<SnapshotRecord>('/v1/snapshots', {
      method: 'POST',
      body: JSON.stringify(req),
    })
  },

  restoreSnapshot: async (id: string): Promise<{ message: string; restoredItems: number }> => {
    return request<{ message: string; restoredItems: number }>(`/v1/snapshots/restore`, {
      method: 'POST',
      body: JSON.stringify({ snapshotId: id }),
    })
  },

  listObjectVersions: async (key: string): Promise<ObjectVersion[]> => {
    return request<ObjectVersion[]>(`/v1/files/versions?key=${encodeURIComponent(key)}`)
  },

  restoreObjectVersion: async (
    key: string,
    version: number
  ): Promise<{ message: string; key: string; restoredVersion: number; currentVersion: number }> => {
    return request<{
      message: string
      key: string
      restoredVersion: number
      currentVersion: number
    }>('/v1/files/versions/restore', {
      method: 'POST',
      body: JSON.stringify({ key, version }),
    })
  },

  // Backup Engine & Disaster Recovery
  createBackup: async (req: {
    type?: 'full' | 'incremental'
    targetDir?: string
  }): Promise<BackupRecord> => {
    return request<BackupRecord>('/v1/backups/create', {
      method: 'POST',
      body: JSON.stringify(req),
    })
  },

  listBackups: async (): Promise<BackupRecord[]> => {
    return request<BackupRecord[]>('/v1/backups')
  },

  verifyBackup: async (id: string) => {
    return request<{ message: string }>('/v1/backups/verify', {
      method: 'POST',
      body: JSON.stringify({ backupId: id }),
    })
  },

  restoreBackup: async (id: string) => {
    return request<{ message: string }>('/v1/backups/restore', {
      method: 'POST',
      body: JSON.stringify({ backupId: id }),
    })
  },

  getDRStatus: async (): Promise<DRStatus> => {
    return request<DRStatus>('/v1/dr/status')
  },

  // Alert Management
  listAlerts: async (status?: string): Promise<AlertRecord[]> => {
    const q = status ? `?status=${encodeURIComponent(status)}` : ''
    return request<AlertRecord[]>(`/v1/alerts${q}`)
  },

  acknowledgeAlert: async (id: string): Promise<{ message: string }> => {
    return request<{ message: string }>('/v1/alerts/ack', {
      method: 'POST',
      body: JSON.stringify({ alertId: id }),
    })
  },

  resolveAlert: async (id: string): Promise<{ message: string }> => {
    return request<{ message: string }>('/v1/alerts/resolve', {
      method: 'POST',
      body: JSON.stringify({ alertId: id }),
    })
  },

  // Resilience & Simulation Lab
  simulateResilience: async (req: {
    scenario: string
    confirmed: boolean
  }): Promise<ResilienceSimulationResult> => {
    return request<ResilienceSimulationResult>('/v1/resilience/simulate', {
      method: 'POST',
      body: JSON.stringify({ scenario: req.scenario, confirm: req.confirmed }),
    })
  },

  // Server-Sent Events for Live Updates
  subscribeEvents: (
    onEvent: (evt: SystemEvent) => void,
    onError?: (err: any) => void
  ): (() => void) => {
    const eventSource = new EventSource(`${API_BASE}/v1/events`)

    eventSource.onmessage = (e) => {
      try {
        const parsed = JSON.parse(e.data)
        const systemEvent: SystemEvent = {
          id: parsed.id || `evt-${Date.now()}-${Math.random().toString(36).substring(7)}`,
          type: parsed.type || parsed.event || 'system',
          level: parsed.level || 'info',
          message: parsed.message || (typeof parsed === 'string' ? parsed : JSON.stringify(parsed)),
          timestamp: parsed.timestamp || new Date().toISOString(),
          nodeId: parsed.nodeId,
          data: parsed,
        }
        onEvent(systemEvent)
      } catch {
        onEvent({
          id: `evt-${Date.now()}`,
          type: 'raw',
          level: 'info',
          message: e.data,
          timestamp: new Date().toISOString(),
        })
      }
    }

    eventSource.onerror = (err) => {
      if (onError) onError(err)
    }

    return () => {
      eventSource.close()
    }
  },
}
