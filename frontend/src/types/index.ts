export type Role = 'reader' | 'writer' | 'admin'

export interface User {
  username: string
  role: Role
}

export interface AuthResponse {
  token: string
  user: User
}

export interface NodeState {
  id: string
  ip: string
  status: 'UP' | 'DOWN' | 'STANDBY' | 'DEGRADED'
  shards: number
  tier?: string
  isSpare?: boolean
  latencyMs?: number
  capacityBytes?: number
  usedBytes?: number
}

export interface ShardMeta {
  stripeBytes?: number
  index: number
  cid: string
  nodeId: string
  corrupted?: boolean
}

export interface FileRecord {
  key: string
  cid: string
  originalSize: number
  shards: ShardMeta[]
  version: number
  deleted: boolean
  policy: string
  poolId: string
  tier: string
  accessCount: number
  createdAt: string
  updatedAt: string
  lastAccessedAt: string
}

export interface ProtectionPolicy {
  name: string
  type: 'replication' | 'erasure'
  dataShards: number
  parityShards: number
  totalShards: number
  requiredNodes: number
  failureTolerance: number
  overhead: number
  efficiency: number
  description: string
}

export interface StoragePool {
  id: string
  name: string
  logicalCapacity: number
  physicalCapacity: number
  allocatedCapacity: number
  consumedCapacity: number
  availableCapacity: number
  protectionPolicy: string
  provisioningMode: 'thin' | 'thick'
  tier: string
  quota: number
  overcommitRatio: number
  createdAt: string
  updatedAt: string
}

export interface TierNodeInfo {
  nodeId: string
  tier: string
}

export interface TierSummary {
  tier: string
  nodeCount: number
  nodes: string[]
  objectCount: number
  totalBytes: number
}

export interface RecoveryJob {
  id: string
  status: 'idle' | 'in_progress' | 'completed' | 'failed'
  failedNodeId?: string
  spareNodeId?: string
  filesChecked: number
  filesRepaired: number
  shardsRebuilt: number
  bytesRebuilt: number
  remainingRedundancy: string
  startedAt: string
  finishedAt?: string
  durationMs: number
  error?: string
}

export interface SpareStatus {
  standbySpares: string[]
  isSpareStandby: boolean
  activeJob: RecoveryJob
}

export interface ScrubResult {
  id: string
  status: 'idle' | 'in_progress' | 'completed' | 'cancelled' | 'failed'
  filesChecked: number
  shardsChecked: number
  corruptedShards: number
  missingShards: number
  repairedShards: number
  startedAt: string
  finishedAt?: string
  durationMs: number
  error?: string
}

export interface StorageMetrics {
  totalUploads: number
  totalDownloads: number
  totalDeletes: number
  bytesUploaded: number
  bytesDownloaded: number
  activeUploads: number
  activeDownloads: number
  failedOperations: number
  readLatencyAvgMs: number
  writeLatencyAvgMs: number
  readThroughputBps: number
  writeThroughputBps: number
  memoryAllocBytes: number
  goroutines: number
  timestamp: string
}

export interface SecurityStatus {
  isolatedLab?: boolean
  faultLab?: boolean
  kemProtocol: string
  recordCipher: string
  kdf: string
  storageEncryption: string
  authMethod: string
  peerVerification: string
  activeEncryptedSessions: number
  nodeId: string
  quantumResistanceLevel: string
}

export interface SystemEvent {
  id: string
  type: string
  level: 'info' | 'warn' | 'error' | 'success'
  message: string
  timestamp: string
  nodeId?: string
  data?: any
}

// Phase 4 Types

export interface PolicyRecommendationRequest {
  importance: 'critical' | 'high' | 'normal' | 'archival'
  sizeEstimate: number
  requiredTolerance: number
  accessFrequency: 'frequent' | 'infrequent' | 'rare'
  performanceGoal: 'throughput' | 'capacity' | 'balanced'
}

export interface PolicyRecommendation {
  recommendedPolicy: string
  recommendedPool: string
  recommendedTier: string
  efficiency: number
  overhead: number
  failureTolerance: number
  rationale: string[]
  warnings: string[]
  achievable: boolean
}

export interface OptimizationRecommendation {
  id: string
  type: string
  severity: 'info' | 'warning' | 'critical'
  target: string
  title: string
  description: string
  savingsEst: number
  actionable: boolean
  createdAt: string
}

export interface ProtectionMigrationRecord {
  id: string
  fileKey: string
  sourcePolicy: string
  targetPolicy: string
  status: 'in_progress' | 'completed' | 'failed'
  startedAt: string
  finishedAt: string
  savingsBytes: number
  error?: string
}

export interface ObjectVersion {
  id: string
  fileKey: string
  cid: string
  originalSize: number
  shards: ShardMeta[]
  version: number
  policy: string
  poolId: string
  tier: string
  createdAt: string
}

export interface SnapshotItem {
  key: string
  cid: string
  originalSize: number
  version: number
  shards: ShardMeta[]
  policy: string
  poolId: string
  tier: string
}

export interface SnapshotRecord {
  id: string
  name: string
  description: string
  scope: string
  itemCount: number
  totalSize: number
  items: SnapshotItem[]
  createdAt: string
}

export interface BackupRecord {
  id: string
  type: 'full' | 'incremental'
  targetDir: string
  status: 'in_progress' | 'completed' | 'failed'
  objectCount: number
  totalBytes: number
  manifestChecksum: string
  startedAt: string
  finishedAt: string
  durationMs: number
  error?: string
}

export interface DRStatus {
  lastBackupTime: string
  rpoMinutes: number
  lastRtoMs: number
  backupCount: number
  totalBackupBytes: number
  disasterRecoveryMode: string
}

export interface AlertRecord {
  id: string
  fingerprint: string
  severity: 'critical' | 'warning' | 'info'
  category: string
  title: string
  message: string
  status: 'active' | 'acknowledged' | 'resolved'
  nodeId?: string
  count: number
  createdAt: string
  updatedAt: string
  resolvedAt?: string
}

export interface ResilienceSimulationResult {
  disposableObject: string
  scenario: string
  recovered: boolean
  durationMs: number
  message: string
}
