import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { Modal } from '../components/common/Modal'
import { api } from '../api/client'
import { SpareStatus, RecoveryJob, NodeState } from '../types'
import { useAuth } from '../context/AuthContext'
import { ActivitySquare, Zap, ShieldAlert, CheckCircle2, Clock, RefreshCw, AlertTriangle } from 'lucide-react'

export const Recovery: React.FC = () => {
  const [spareStatus, setSpareStatus] = useState<SpareStatus | null>(null)
  const [recoveryJob, setRecoveryJob] = useState<RecoveryJob | null>(null)
  const [nodes, setNodes] = useState<NodeState[]>([])
  const [isTriggerModalOpen, setIsTriggerModalOpen] = useState(false)
  const [targetFailedNode, setTargetFailedNode] = useState('node2')
  const [isLoading, setIsLoading] = useState(false)
  const [isActivatingSpare, setIsActivatingSpare] = useState(false)

  const { hasRole } = useAuth()
  const canAdmin = hasRole('admin')

  const loadData = async () => {
    try {
      const [spare, job, nodeList] = await Promise.all([
        api.getSpareStatus().catch(() => null),
        api.getRecoveryStatus().catch(() => null),
        api.getClusterNodes().catch(() => []),
      ])
      setSpareStatus(spare)
      setRecoveryJob(job)
      setNodes(nodeList)
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    loadData()
    const timer = setInterval(loadData, 4000)
    return () => clearInterval(timer)
  }, [])

  const handleActivateSpare = async () => {
    if(!confirm('Activate node6 as an active storage node? This changes the live cluster.')) return
    setIsActivatingSpare(true)
    try {
      await api.activateSpare('node6')
      loadData()
    } catch (err: any) {
      alert(`Activation failed: ${err.message}`)
    } finally {
      setIsActivatingSpare(false)
    }
  }

  const handleStartRebuild = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!confirm('Start a live repair scan for '+targetFailedNode+'? Use the simulation for a demonstration.')) return
    setIsLoading(true)
    try {
      await api.startRecovery(targetFailedNode)
      setIsTriggerModalOpen(false)
      loadData()
    } catch (err: any) {
      alert(`Recovery failed: ${err.message}`)
    } finally {
      setIsLoading(false)
    }
  }

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <ActivitySquare className="w-5 h-5 text-cyan-400" />
            Shard Rebuild & Hot Spare Recovery
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            Automatic failover, Reed-Solomon polynomial parity reconstruction, and hot spare activation
          </p>
        </div>

        <div className="flex items-center gap-3">
          <Button
            variant="secondary"
            size="md"
            onClick={loadData}
            icon={<RefreshCw className="w-4 h-4" />}
          >
            Refresh
          </Button>

          {canAdmin && (
            <Button
              variant="accent"
              size="md"
              onClick={() => setIsTriggerModalOpen(true)}
              icon={<Zap className="w-4 h-4" />}
            >
              Trigger Shard Rebuild
            </Button>
          )}
        </div>
      </div>

      {recoveryJob?.id && <div className="flow-strip" aria-label="Latest recovery workflow">
        <div><span className="flow-label">Affected node</span><strong>{recoveryJob.failedNodeId || 'Cluster scan'}</strong></div>
        <div><span className="flow-label">Surviving data</span><strong>{recoveryJob.remainingRedundancy || 'Redundancy unavailable'}</strong><small>{recoveryJob.filesChecked} files checked</small></div>
        <div><span className="flow-label">Reconstruction</span><strong>{recoveryJob.shardsRebuilt} shards rebuilt</strong>{recoveryJob.status === 'in_progress' && <progress aria-label="Recovery running" />}</div>
        <div><span className="flow-label">Destination</span><strong>{recoveryJob.spareNodeId || 'Unavailable'}</strong><small>{recoveryJob.error || recoveryJob.status.replaceAll('_',' ')}</small></div>
      </div>}
      {/* Hot Spare and Active Job Grid */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-6">
        {/* Hot Spare Status */}
        <Card title="Hot Spare Architecture" subtitle="Standby dedicated replacement node">
          <div className="space-y-4 font-mono text-xs">
            <div className="flex items-center justify-between p-3 rounded-lg bg-surface-200 border border-border">
              <div>
                <span className="text-slate-400 block text-[10px] uppercase">Designated Hot Spare</span>
                <span className="text-sm font-bold text-cyan-400">node6 (Volume: hydra_data_node6)</span>
              </div>
              <Badge variant={spareStatus?.isSpareStandby ? 'warning' : 'success'}>
                {!spareStatus ? 'STATUS UNAVAILABLE' : spareStatus.isSpareStandby ? 'STANDBY HOT SPARE' : 'ACTIVE IN FABRIC'}
              </Badge>
            </div>

            <p className="text-slate-400 leading-relaxed text-[11px]">
              {spareStatus?.isSpareStandby
                ? 'node6 is isolated from regular shard placement. It stands by ready to instantly absorb reconstructed shards upon any node outage.'
                : 'node6 has been promoted to an active storage peer participating in full cluster mesh operations.'}
            </p>

            {canAdmin && spareStatus?.isSpareStandby && (
              <Button
                variant="secondary"
                size="sm"
                onClick={handleActivateSpare}
                isLoading={isActivatingSpare}
                className="w-full"
              >
                Promote node6 To Active Fabric Peer
              </Button>
            )}
          </div>
        </Card>

        {/* Current Rebuild Job Telemetry */}
        <Card title="Active Rebuild Pipeline" subtitle="Real-time parity reconstruction telemetry">
          <div className="space-y-3 font-mono text-xs">
            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Job Status:</span>
              <Badge
                variant={
                  recoveryJob?.status === 'in_progress'
                    ? 'warning'
                    : recoveryJob?.status === 'completed'
                    ? 'success'
                    : 'neutral'
                }
              >
                {recoveryJob?.status?.toUpperCase() || 'IDLE'}
              </Badge>
            </div>

            <div className="flex justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Target Node:</span>
              <span className="text-slate-200 font-bold">{recoveryJob?.failedNodeId || 'None'}</span>
            </div>

            <div className="flex justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Shards Rebuilt:</span>
              <span className="text-emerald-400 font-bold">{recoveryJob?.shardsRebuilt || 0} Shards</span>
            </div>

            <div className="flex justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Reconstructed Bytes:</span>
              <span className="text-slate-200 font-bold">{formatBytes(recoveryJob?.bytesRebuilt || 0)}</span>
            </div>

            <div className="flex justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Redundancy Restored:</span>
              <span className="text-cyan-400 font-bold">{recoveryJob?.remainingRedundancy || 'Not reported'}</span>
            </div>

            <div className="flex justify-between">
              <span className="text-slate-400">Rebuild Duration:</span>
              <span className="text-slate-300 font-bold">{recoveryJob?.durationMs || 0}ms</span>
            </div>
          </div>
        </Card>
      </div>

      {/* Trigger Rebuild Modal */}
      <Modal
        isOpen={isTriggerModalOpen}
        onClose={() => setIsTriggerModalOpen(false)}
        title="Initiate Cluster Shard Rebuild"
        subtitle="Recover missing parity or data shards from surviving peers"
        maxWidth="md"
      >
        <form onSubmit={handleStartRebuild} className="space-y-4 font-mono">
          <div>
            <label className="block text-xs text-slate-300 mb-1">Target / Outage Node</label>
            <select
              value={targetFailedNode}
              onChange={(e) => setTargetFailedNode(e.target.value)}
              className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
            >
              {Array.from(new Set([...Array.from({length:6},(_,i)=>'node'+(i+1)),...nodes.map(n=>n.id)])).sort().map(id=>nodes.find(n=>n.id===id) ?? {id,status:'not connected'}).map((n) => (
                <option key={n.id} value={n.id}>
                  {n.id} ({n.status})
                </option>
              ))}
            </select>
          </div>

          <div className="p-3 bg-cyan-950 border border-cyan-800 rounded text-cyan-300 text-xs">
            Recovery engine will scan all object manifests referencing this node, fetch surviving shards,
            reconstruct missing data chunks in memory, and transfer them onto healthy nodes or standby hot spare.
          </div>

          <div className="flex justify-end gap-3 pt-4 border-t border-border">
            <Button variant="secondary" onClick={() => setIsTriggerModalOpen(false)}>
              Cancel
            </Button>
            <Button variant="accent" type="submit" isLoading={isLoading}>
              Start Rebuild Pipeline
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  )
}
