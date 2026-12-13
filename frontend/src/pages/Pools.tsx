import { utilization } from '../components/common/presentation'
import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { Modal } from '../components/common/Modal'
import { api } from '../api/client'
import { StoragePool } from '../types'
import { useAuth } from '../context/AuthContext'
import { Database, Plus, Trash2, AlertCircle, HardDrive, Cpu, RefreshCw } from 'lucide-react'

export const Pools: React.FC = () => {
  const [pools, setPools] = useState<StoragePool[]>([])
  const [isCreateModalOpen, setIsCreateModalOpen] = useState(false)
  const [isLoading, setIsLoading] = useState(false)

  // Form State
  const [poolId, setPoolId] = useState('')
  const [poolName, setPoolName] = useState('')
  const [provisioningMode, setProvisioningMode] = useState<'thin' | 'thick'>('thin')
  const [physicalCapacityGB, setPhysicalCapacityGB] = useState(10)
  const [quotaGB, setQuotaGB] = useState(15)
  const [overcommitRatio, setOvercommitRatio] = useState(1.5)
  const [protectionPolicy, setProtectionPolicy] = useState('rs-3-2')
  const [tier, setTier] = useState('hot')
  const [error, setError] = useState<string | null>(null)

  const { hasRole } = useAuth()
  const canAdmin = hasRole('admin')

  const loadPools = async () => {
    setIsLoading(true)
    try {
      const data = await api.getPools()
      setPools(data)
    } finally {
      setIsLoading(false)
    }
  }

  useEffect(() => {
    loadPools()
  }, [])

  const handleCreatePool = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    try {
      const bytesPerGB = 1024 * 1024 * 1024
      await api.createPool({
        id: poolId,
        name: poolName,
        provisioningMode,
        physicalCapacity: Math.round(physicalCapacityGB * bytesPerGB),
        logicalCapacity: Math.round(physicalCapacityGB * overcommitRatio * bytesPerGB),
        quota: quotaGB * bytesPerGB,
        overcommitRatio,
        protectionPolicy,
        tier,
      })
      setIsCreateModalOpen(false)
      setPoolId('')
      setPoolName('')
      loadPools()
    } catch (err: any) {
      setError(err.message || 'Failed to create storage pool')
    }
  }

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <Database className="w-5 h-5 text-cyan-400" />
            Storage Pools & Virtual Provisioning
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            Thin & thick provisioning pools, overcommit safeguards, and tenant quotas
          </p>
        </div>

        <div className="flex items-center gap-3">
          <Button
            variant="secondary"
            size="md"
            onClick={loadPools}
            isLoading={isLoading}
            icon={<RefreshCw className="w-4 h-4" />}
          >
            Refresh
          </Button>

          {canAdmin && (
            <Button
              variant="accent"
              size="md"
              onClick={() => setIsCreateModalOpen(true)}
              icon={<Plus className="w-4 h-4" />}
            >
              Create Storage Pool
            </Button>
          )}
        </div>
      </div>

      {/* Pools Grid */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-6">
        {pools.map((pool) => {
          return (
            <Card
              key={pool.id}
              title={pool.name}
              subtitle={`ID: ${pool.id}`}
              action={
                <div className="flex items-center gap-2">
                  <Badge variant={pool.provisioningMode === 'thin' ? 'accent' : 'info'}>
                    {pool.provisioningMode.toUpperCase()} PROVISIONED
                  </Badge>
                  {canAdmin && pool.id !== 'default' && (
                    <button
                      title="Delete empty pool" onClick={async () => {
                        if (!window.confirm('Delete empty pool ' + pool.name + '?')) return
                        try { await api.deletePool(pool.id); await loadPools() }
                        catch (err) { window.alert(String(err)) }
                      }}
                      className="p-1 text-slate-500 hover:text-red-400"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  )}
                </div>
              }
            >
              <div className="space-y-4 font-mono text-xs">
                <CapacityBar pool={pool} format={formatBytes} />

                <div className="grid grid-cols-2 gap-3 pt-2 border-t border-border/80">
                  <div>
                    <span className="text-slate-400 block text-[10px] uppercase">Logical Quota</span>
                    <span className="text-slate-200 font-bold">{formatBytes(pool.quota)}</span>
                  </div>
                  <div>
                    <span className="text-slate-400 block text-[10px] uppercase">Overcommit Ratio</span>
                    <span className="text-cyan-400 font-bold">{pool.overcommitRatio}x</span>
                  </div>
                  <div>
                    <span className="text-slate-400 block text-[10px] uppercase">Protection Policy</span>
                    <span className="text-slate-200 font-bold">{pool.protectionPolicy || 'rs-3-2'}</span>
                  </div>
                  <div>
                    <span className="text-slate-400 block text-[10px] uppercase">Target Tier</span>
                    <span className="text-slate-200 font-bold uppercase">{pool.tier || 'hot'}</span>
                  </div>
                </div>
              </div>
            </Card>
          )
        })}
      </div>

      {/* Create Pool Modal */}
      <Modal
        isOpen={isCreateModalOpen}
        onClose={() => setIsCreateModalOpen(false)}
        title="Create New Storage Pool"
        subtitle="Provision logical storage bounds backed by cluster nodes"
        maxWidth="md"
      >
        <form onSubmit={handleCreatePool} className="space-y-4 font-mono">
          {error && (
            <div className="p-3 bg-red-950 border border-red-800 text-red-300 text-xs rounded">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs text-slate-300 mb-1">Pool Identifier (Slug)</label>
            <input
              type="text"
              required
              value={poolId}
              onChange={(e) => setPoolId(e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, ''))}
              placeholder="e.g. pool-analytics"
              className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-sm text-slate-100"
            />
          </div>

          <div>
            <label className="block text-xs text-slate-300 mb-1">Display Name</label>
            <input
              type="text"
              required
              value={poolName}
              onChange={(e) => setPoolName(e.target.value)}
              placeholder="Analytics Tier-1 Pool"
              className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-sm text-slate-100"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-300 mb-1">Provisioning Mode</label>
              <select
                value={provisioningMode}
                onChange={e => {
                  const thick = e.target.value === 'thick'
                  setProvisioningMode(thick ? 'thick' : 'thin')
                  setOvercommitRatio(thick ? 1 : 1.5)
                  if (thick) setPhysicalCapacityGB(0.05)
                }}
                className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
              >
                <option value="thin">Thin Provisioning</option>
                <option value="thick">Thick Provisioning</option>
              </select>
            </div>

            <div>
              <label className="block text-xs text-slate-300 mb-1">Raw capacity (GiB)</label>
              <input
                type="number"
                min="0.001" step="0.001"
                value={physicalCapacityGB}
                onChange={(e) => setPhysicalCapacityGB(Number(e.target.value))}
                className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
              />
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-300 mb-1">Tenant Quota (GB)</label>
              <input
                type="number"
                min="1"
                value={quotaGB}
                onChange={(e) => setQuotaGB(Number(e.target.value))}
                className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
              />
            </div>

            <div>
              <label className="block text-xs text-slate-300 mb-1">Overcommit Ratio</label>
              <input
                type="number"
                step="0.1"
                min="1.0"
                max="5.0"
                disabled={provisioningMode === 'thick'} value={overcommitRatio}
                onChange={(e) => setOvercommitRatio(Number(e.target.value))}
                className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
              />
            </div>
          </div>

          <div className="flex justify-end gap-3 pt-4 border-t border-border">
            <Button variant="secondary" onClick={() => setIsCreateModalOpen(false)}>
              Cancel
            </Button>
            <Button variant="accent" type="submit">
              Provision Pool
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  )
}

function CapacityBar({ pool, format }: { pool: StoragePool; format: (value: number) => string }) {
  const { consumedCapacity, availableCapacity, physicalCapacity, allocatedCapacity, logicalCapacity } = pool
  const used = physicalCapacity > 0 ? Math.min(100, consumedCapacity / physicalCapacity * 100) : 0
  const free = physicalCapacity > 0 ? Math.min(100 - used, availableCapacity / physicalCapacity * 100) : 0
  return <div className="space-y-2">
    <div className="row"><span>Physical usage</span><strong>{utilization(consumedCapacity, physicalCapacity)}</strong></div>
    <div className="capacity-track" aria-hidden="true">
      <span style={{ width: used + '%' }} />
      <span style={{ width: free + '%' }} />
    </div>
    <div className="row"><span>Consumed {format(consumedCapacity)}</span><span>Available {format(availableCapacity)}</span></div>
    <p className="text-slate-400">Allocated {format(allocatedCapacity)} / {format(logicalCapacity)} logical</p>
  </div>
}
