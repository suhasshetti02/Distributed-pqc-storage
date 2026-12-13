import { timestamp } from '../components/common/presentation'
import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { api } from '../api/client'
import { ScrubResult } from '../types'
import { useAuth } from '../context/AuthContext'
import { Sparkles, Play, StopCircle, RefreshCw, ShieldCheck, AlertCircle, CheckCircle2 } from 'lucide-react'

export const Scrubbing: React.FC = () => {
  const [scrubStatus, setScrubStatus] = useState<ScrubResult | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const [isTriggering, setIsTriggering] = useState(false)

  const { hasRole } = useAuth()
  const canAdmin = hasRole('admin')

  const loadData = async () => {
    try {
      const status = await api.getScrubStatus()
      setScrubStatus(status)
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    loadData()
    const timer = setInterval(loadData, 3000)
    return () => clearInterval(timer)
  }, [])

  const handleStartScrub = async () => {
    setIsTriggering(true)
    try {
      await api.startScrub()
      loadData()
    } catch (err: any) {
      alert(`Scrub start failed: ${err.message}`)
    } finally {
      setIsTriggering(false)
    }
  }

  const handleCancelScrub = async () => {
    try {
      await api.cancelScrub()
      loadData()
    } catch (err: any) {
      alert(`Scrub cancel failed: ${err.message}`)
    }
  }

  const hasScan = !!scrubStatus?.id && scrubStatus.status !== 'idle'
  const isRunning = scrubStatus?.status === 'in_progress'

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <Sparkles className="w-5 h-5 text-cyan-400" />
            Storage Scrubbing & Bit-Rot Auditing
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            Continuous background deep integrity audit and silent data corruption detection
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
            isRunning ? (
              <Button
                variant="danger"
                size="md"
                onClick={handleCancelScrub}
                icon={<StopCircle className="w-4 h-4" />}
              >
                Cancel Scrub
              </Button>
            ) : (
              <Button
                variant="accent"
                size="md"
                onClick={handleStartScrub}
                isLoading={isTriggering}
                icon={<Play className="w-4 h-4" />}
              >
                Start Storage Scrub
              </Button>
            )
          )}
        </div>
      </div>

      {/* Scrub Telemetry Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
        <Card className="border-l-4 border-l-cyan-500">
          <span className="text-xs font-mono text-slate-400 uppercase">Audit Status</span>
          <h3 className="text-2xl font-bold text-slate-100 mt-1 uppercase">
            {scrubStatus?.status || 'IDLE'}
          </h3>
          <p className="text-xs text-slate-400 mt-1 font-mono">
            Duration: {scrubStatus?.status === 'completed' ? scrubStatus.durationMs + ' ms' : '—'}
          </p>
        </Card>

        <Card className="border-l-4 border-l-emerald-500">
          <span className="text-xs font-mono text-slate-400 uppercase">Shards checked</span>
          <h3 className="text-2xl font-bold text-slate-100 mt-1">
            {hasScan ? scrubStatus?.shardsChecked : '—'}
          </h3>
          <p className="text-xs text-emerald-400 mt-1 font-mono flex items-center gap-1">
            <CheckCircle2 className="w-3.5 h-3.5" /> Checked against SHA-256 CIDs
          </p>
        </Card>

        <Card className="border-l-4 border-l-rose-500">
          <span className="text-xs font-mono text-slate-400 uppercase">Bit-Rot Detected</span>
          <h3 className="text-2xl font-bold text-slate-100 mt-1">
            {hasScan ? scrubStatus?.corruptedShards : '—'}
          </h3>
          <p className="text-xs text-rose-400 mt-1 font-mono">
            {!hasScan ? 'Run a scan to check for corruption' : scrubStatus?.corruptedShards === 0 ? 'None detected in checked shards' : 'Corrupted shards flagged'}
          </p>
        </Card>

        <Card className="border-l-4 border-l-amber-500">
          <span className="text-xs font-mono text-slate-400 uppercase">Missing Shards</span>
          <h3 className="text-2xl font-bold text-slate-100 mt-1">
            {hasScan ? scrubStatus?.missingShards : '—'}
          </h3>
          <p className="text-xs text-amber-400 mt-1 font-mono">
            {!hasScan ? 'Awaiting scan results' : scrubStatus?.missingShards === 0 ? 'None reported by this scan' : 'Missing shard files'}
          </p>
        </Card>
      </div>

      {/* Scrub Audit Details Card */}
      <Card title="Latest scan" subtitle="Results reported by the scrub service">
        {isRunning && <progress aria-label="Integrity scan in progress" />}
        <div className="space-y-4 font-mono text-xs">
          <div className="p-4 rounded-lg bg-surface-200 border border-border space-y-2">
            <div className="flex justify-between">
              <span className="text-slate-400">Scrub Job ID:</span>
              <span className="text-slate-200 font-bold">{scrubStatus?.id || 'No scan recorded'}</span>
            </div>
            <div className="flex justify-between">
              <span className="text-slate-400">Files Evaluated:</span>
              <span className="text-slate-200">{scrubStatus?.filesChecked || 0} Files</span>
            </div>
            <div className="flex justify-between">
              <span className="text-slate-400">Started At:</span>
              <span className="text-slate-200">
                {scrubStatus?.startedAt ? timestamp(scrubStatus.startedAt) : 'Never'}
              </span>
            </div>
            <div className="flex justify-between">
              <span className="text-slate-400">Finished At:</span>
              <span className="text-slate-200">
                {scrubStatus?.finishedAt ? timestamp(scrubStatus.finishedAt) : '—'}
              </span>
            </div>
          </div>

          <div className="p-3 bg-cyan-950 border border-cyan-800 rounded text-cyan-300 text-[11px] leading-relaxed">
            The storage scrubber traverses every manifest in the metadata store, reads the raw ciphertext from local and remote nodes,
            verifies AES-256-GCM authentication tags, checks SHA-256 CID integrity, and automatically feeds detected corruptions into the Recovery Engine.
          </div>
        </div>
      </Card>
    </div>
  )
}
