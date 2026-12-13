import { timestamp } from '../components/common/presentation'
import { useOutletContext } from 'react-router-dom'
import type { SystemEvent } from '../types'
import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { Modal } from '../components/common/Modal'
import { api } from '../api/client'
import { TierSummary, FileRecord } from '../types'
import { useAuth } from '../context/AuthContext'
import { Layers, ArrowRightLeft, Flame, Sun, Snowflake, RefreshCw, Clock } from 'lucide-react'

export const Tiering: React.FC = () => {
  const { events } = useOutletContext<{ events: SystemEvent[] }>()
  const [manualMoves, setManualMoves] = useState<{ message: string; timestamp: string }[]>([])
  const moves = [...manualMoves, ...events.filter(event => event.type === 'tier')]
    .sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp)).slice(0, 6)
  const [loadError, setLoadError] = useState(false)
  const [rules, setRules] = useState('')
  const [tiers, setTiers] = useState<TierSummary[]>([])
  const [files, setFiles] = useState<FileRecord[]>([])
  const [isMigrateModalOpen, setIsMigrateModalOpen] = useState(false)
  const [selectedFileKey, setSelectedFileKey] = useState('')
  const [targetTier, setTargetTier] = useState('warm')
  const [isMigrating, setIsMigrating] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const { hasRole } = useAuth()
  const canAdmin = hasRole('admin')

  const loadData = async () => {
    try {
      const [tierList, fileList] = await Promise.all([
        api.getTiers(),
        api.listFiles(100),
      ])
      setTiers(tierList)
      setRules((await api.getTierRules()).rules)
      setLoadError(false)
      setFiles(fileList)
    } catch {
      setLoadError(true)
    }
  }

  useEffect(() => {
    loadData()
    const timer = window.setInterval(loadData, 15000)
    return () => window.clearInterval(timer)
  }, [])

  const handleMigrate = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!selectedFileKey) return
    setIsMigrating(true)
    setError(null)
    try {
      if (!confirm('Move this file to the ' + targetTier + ' tier? The cluster may relocate shards.')) return
      await api.migrateTier(selectedFileKey, targetTier)
      setManualMoves(previous => [{ message: 'Migration accepted for ' + selectedFileKey + ' → ' + targetTier, timestamp: new Date().toISOString() }, ...previous].slice(0, 6))
      setIsMigrateModalOpen(false)
      loadData()
    } catch (err: any) {
      setError(err.message || 'Migration failed')
    } finally {
      setIsMigrating(false)
    }
  }

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  const tierIcons = {
    hot: <Flame className="w-5 h-5 text-rose-400" />,
    warm: <Sun className="w-5 h-5 text-amber-400" />,
    cold: <Snowflake className="w-5 h-5 text-sky-400" />,
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <Layers className="w-5 h-5 text-cyan-400" />
            Intelligent Storage Tiering
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            {loadError ? 'Unable to refresh placement. Retry with Refresh.' : rules || 'Manual tier migration'}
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
              onClick={() => {
                if (files.length > 0) setSelectedFileKey(files[0].key)
                setIsMigrateModalOpen(true)
              }}
              icon={<ArrowRightLeft className="w-4 h-4" />}
            >
              Migrate Object Tier
            </Button>
          )}
        </div>
      </div>

      {/* Tiers Overview Cards */}
      <div className="flow-strip">
        {tiers.map((t) => (
          <Card
            key={t.tier}
            title={
              <div className="flex items-center gap-2">
                {tierIcons[t.tier as keyof typeof tierIcons]}
                <span>{t.tier.charAt(0).toUpperCase() + t.tier.slice(1)}</span>
              </div>
            }
          >
            <div className="space-y-3 font-mono text-xs">
              <div className="flex justify-between border-b border-border/60 pb-2">
                <span className="text-slate-400">Preferred nodes</span>
                <span className="text-slate-100 font-bold">{t.nodes?.join(', ') || 'None'}</span>
              </div>
              <div className="flex justify-between border-b border-border/60 pb-2">
                <span className="text-slate-400">Objects tagged</span>
                <span className="text-cyan-400 font-bold">{t.objectCount} Objects</span>
              </div>
              <div className="flex justify-between">
                <span className="text-slate-400">Logical data</span>
                <span className="text-emerald-400 font-bold">{formatBytes(t.totalBytes)}</span>
              </div>
            </div>
          </Card>
        ))}
      </div>

      {/* Object Access Frequency Table */}
      <Card title="Tier placement and access" subtitle="Object tier is a placement preference. The Fabric shows current shard holders." noPadding>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs font-mono">
            <thead className="bg-surface-200 border-b border-border text-slate-400 uppercase tracking-wider">
              <tr>
                <th className="px-5 py-3">Object Key</th>
                <th className="px-5 py-3">Current Tier</th>
                <th className="px-5 py-3">Access Count</th>
                <th className="px-5 py-3">Last Accessed</th>
                <th className="px-5 py-3">Size</th>
                <th className="px-5 py-3 text-right">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/60">
              {files.length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-5 py-8 text-center text-slate-500">
                    No objects tracked in storage tiers.
                  </td>
                </tr>
              ) : (
                files.map((file) => (
                  <tr key={file.key} className="hover:bg-surface-200 transition-colors">
                    <td className="px-5 py-3 font-bold text-slate-100">{file.key}</td>
                    <td className="px-5 py-3">
                      <Badge
                        variant={
                          file.tier === 'cold'
                            ? 'neutral'
                            : file.tier === 'warm'
                            ? 'warning'
                            : 'danger'
                        }
                      >
                        {file.tier || 'hot'}
                      </Badge>
                    </td>
                    <td className="px-5 py-3 text-cyan-400 font-semibold">{file.accessCount || 0} Hits</td>
                    <td className="px-5 py-3 text-slate-400">
                      {timestamp(file.lastAccessedAt)}
                    </td>
                    <td className="px-5 py-3 text-slate-300">{formatBytes(file.originalSize)}</td>
                    <td className="px-5 py-3 text-right">
                      {canAdmin && (
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => {
                            setSelectedFileKey(file.key)
                            setIsMigrateModalOpen(true)
                          }}
                        >
                          Migrate
                        </Button>
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </Card>

      <Card title="Recent migration activity" subtitle="Observed during this browser session">
        {moves.length ? <ul className="timeline space-y-3">{moves.map((move, index) => (
          <li key={move.timestamp + index}><strong>{move.message}</strong><div className="text-slate-400">{timestamp(move.timestamp)}</div></li>
        ))}</ul> : <p className="text-slate-400">No migrations observed yet.</p>}
      </Card>

      {/* Migration Modal */}
      <Modal
        isOpen={isMigrateModalOpen}
        onClose={() => setIsMigrateModalOpen(false)}
        title="Migrate Object Storage Tier"
        subtitle="Reposition shards to tier-designated nodes"
        maxWidth="md"
      >
        <form onSubmit={handleMigrate} className="space-y-4 font-mono">
          {error && (
            <div className="p-3 bg-red-950 border border-red-800 text-red-300 text-xs rounded">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs text-slate-300 mb-1">Target Object Key</label>
            <select
              value={selectedFileKey}
              onChange={(e) => setSelectedFileKey(e.target.value)}
              className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
            >
              {files.map((f) => (
                <option key={f.key} value={f.key}>
                  {f.key} (Current: {f.tier || 'hot'})
                </option>
              ))}
            </select>
          </div>

          <div>
            <label className="block text-xs text-slate-300 mb-1">Destination Tier</label>
            <select
              value={targetTier}
              onChange={(e) => setTargetTier(e.target.value)}
              className="w-full px-3 py-2 bg-surface-200 border border-border rounded text-xs text-slate-100"
            >
              <option value="hot">Hot (NVMe Tier - nodes 1 & 2)</option>
              <option value="warm">Warm (Balanced Tier - nodes 3 & 4)</option>
              <option value="cold">Cold (Archival Tier - nodes 5 & 6)</option>
            </select>
          </div>

          <div className="flex justify-end gap-3 pt-4 border-t border-border">
            <Button variant="secondary" onClick={() => setIsMigrateModalOpen(false)}>
              Cancel
            </Button>
            <Button variant="accent" type="submit" isLoading={isMigrating}>
              Execute Tier Migration
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  )
}
