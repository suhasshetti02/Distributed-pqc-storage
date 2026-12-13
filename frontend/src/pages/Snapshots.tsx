import { bytes } from '../components/storage/model'
import { timestamp } from '../components/common/presentation'
import React, { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  Camera,
  History,
  RotateCcw,
  Plus,
  Search,
  CheckCircle2,
  AlertCircle,
  Clock,
  Layers,
} from 'lucide-react'

export const Snapshots: React.FC = () => {
  const queryClient = useQueryClient()
  const [activeTab, setActiveTab] = useState<'snapshots' | 'versions'>('snapshots')
  const [snapshotName, setSnapshotName] = useState('')
  const [snapshotDesc, setSnapshotDesc] = useState('')
  const [showCreateModal, setShowCreateModal] = useState(false)
  const [searchKey, setSearchKey] = useState('')
  const [queriedKey, setQueriedKey] = useState('')

  // Snapshots query
  const { data: snapshots, isLoading: loadingSnapshots } = useQuery({
    queryKey: ['snapshots'],
    queryFn: () => api.listSnapshots(),
  })

  // Create snapshot mutation
  const createSnapshotMutation = useMutation({
    mutationFn: () =>
      api.createSnapshot({
        name: snapshotName,
        description: snapshotDesc,
      }),
    onSuccess: () => {
      setShowCreateModal(false)
      setSnapshotName('')
      setSnapshotDesc('')
      queryClient.invalidateQueries({ queryKey: ['snapshots'] })
    },
  })

  // Restore snapshot mutation
  const restoreSnapshotMutation = useMutation({
    mutationFn: (id: string) => api.restoreSnapshot(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['snapshots'] })
      queryClient.invalidateQueries({ queryKey: ['files'] })
    },
  })

  // Versions query
  const { data: versions, isLoading: loadingVersions } = useQuery({
    queryKey: ['object-versions', queriedKey],
    queryFn: () => api.listObjectVersions(queriedKey),
    enabled: !!queriedKey,
  })

  // Restore version mutation
  const restoreVersionMutation = useMutation({
    mutationFn: ({ key, version }: { key: string; version: number }) =>
      api.restoreObjectVersion(key, version),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['object-versions', queriedKey] })
      queryClient.invalidateQueries({ queryKey: ['files'] })
    },
  })

  const handleSearchVersions = (e: React.FormEvent) => {
    e.preventDefault()
    setQueriedKey(searchKey.trim())
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <Camera className="w-5 h-5 text-cyan-400" />
            Snapshots & File Versioning
          </h1>
          <p className="text-xs text-slate-400">
            Immutable point-in-time cluster snapshots and granular historical object versioning with rollback capabilities.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <div className="flex bg-surface-100 p-1 rounded-lg border border-border">
            <button
              onClick={() => setActiveTab('snapshots')}
              className={`px-3 py-1.5 rounded text-xs font-semibold transition-colors ${
                activeTab === 'snapshots'
                  ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              Point-in-Time Snapshots
            </button>
            <button
              onClick={() => setActiveTab('versions')}
              className={`px-3 py-1.5 rounded text-xs font-semibold transition-colors ${
                activeTab === 'versions'
                  ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              Object Version History
            </button>
          </div>
          {activeTab === 'snapshots' && (
            <button
              onClick={() => setShowCreateModal(true)}
              className="px-3 py-1.5 bg-cyan-600 hover:bg-cyan-500 rounded text-xs font-bold text-slate-950 flex items-center gap-1.5 transition-colors"
            >
              <Plus className="w-4 h-4" /> Take Snapshot
            </button>
          )}
        </div>
      </div>

      {activeTab === 'snapshots' ? (
        <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
          <div className="px-5 py-3 border-b border-border bg-surface-200 flex items-center justify-between">
            <h2 className="text-xs font-bold uppercase tracking-wider text-slate-300">
              Cluster Snapshots ({snapshots?.length || 0})
            </h2>
            <span className="text-[11px] text-slate-400 font-mono">
              Retained restore points
            </span>
          </div>

          {loadingSnapshots ? (
            <div className="p-8 text-center text-xs text-slate-400">Loading snapshots...</div>
          ) : snapshots && snapshots.length > 0 ? (
            <ol className="timeline m-4 space-y-2">
              {[...snapshots].sort((a,b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)).map(snapshot => (
                <li key={snapshot.id} className="timeline-item backup-entry">
                  <div><strong>{snapshot.name}</strong><p>{timestamp(snapshot.createdAt)}</p><code>{snapshot.id}</code></div>
                  <div><strong>{snapshot.itemCount} objects · {bytes(snapshot.totalSize)}</strong>{snapshot.description && <p>{snapshot.description}</p>}</div>
                  <button
                    className="link justify-start"
                    disabled={restoreSnapshotMutation.isPending}
                    onClick={() => {
                      if (confirm('Restore cluster metadata to “' + snapshot.name + '”?')) {
                        restoreSnapshotMutation.mutate(snapshot.id)
                      }
                    }}
                  ><RotateCcw size={14} /> Restore snapshot</button>
                </li>
              ))}
            </ol>
          ) : (
            <div className="p-12 text-center text-xs text-slate-400">
              No snapshots created yet. Click "Take Snapshot" above to capture point-in-time metadata.
            </div>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          <form onSubmit={handleSearchVersions} className="flex gap-2">
            <div className="relative flex-1">
              <Search className="w-4 h-4 absolute left-3 top-2.5 text-slate-400" />
              <input
                type="text"
                placeholder="Enter exact object key (e.g. telemetry.log)..."
                value={searchKey}
                onChange={(e) => setSearchKey(e.target.value)}
                className="w-full pl-9 pr-4 py-2 bg-surface-50 border border-border rounded text-xs text-slate-200 focus:outline-none focus:border-cyan-500"
              />
            </div>
            <button
              type="submit"
              className="px-4 py-2 bg-cyan-600 hover:bg-cyan-500 text-slate-950 font-bold rounded text-xs transition-colors"
            >
              Query Versions
            </button>
          </form>

          {queriedKey && (
            <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
              <div className="px-5 py-3 border-b border-border bg-surface-200 flex items-center justify-between">
                <h2 className="text-xs font-bold uppercase tracking-wider text-slate-300">
                  Version History for <code className="text-cyan-400 font-mono">{queriedKey}</code>
                </h2>
              </div>

              {loadingVersions ? (
                <div className="p-8 text-center text-xs text-slate-400">Loading version logs...</div>
              ) : versions && versions.length > 0 ? (
                <div className="timeline divide-y divide-border">
                  {versions.map((ver) => (
                    <div key={ver.id} className="timeline-item p-4 hover:bg-surface-200 transition-colors flex items-center justify-between">
                      <div className="space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-cyan-950 text-cyan-400 border border-cyan-800">
                            v{ver.version}
                          </span>
                          <span className="text-xs font-mono text-slate-200">{ver.cid}</span>
                        </div>
                        <div className="text-[11px] text-slate-400 flex items-center gap-3">
                          <span>Size: {(ver.originalSize / 1024).toFixed(1)} KB</span>
                          <span>Policy: {ver.policy}</span>
                          <span>Tier: {ver.tier}</span>
                          <span>{timestamp(ver.createdAt)}</span>
                        </div>
                      </div>
                      <button
                        onClick={() => {
                          if (confirm(`Rollback object ${ver.fileKey} to version ${ver.version}?`)) {
                            restoreVersionMutation.mutate({ key: ver.fileKey, version: ver.version })
                          }
                        }}
                        disabled={restoreVersionMutation.isPending}
                        className="px-3 py-1 bg-surface-200 hover:bg-surface-300 border border-border rounded text-xs font-semibold text-cyan-400 flex items-center gap-1.5 transition-colors"
                      >
                        <RotateCcw className="w-3.5 h-3.5" /> Rollback to v{ver.version}
                      </button>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="p-8 text-center text-xs text-slate-400">
                  No historical versions found for this key. (Changes generate historical versions on overwrite).
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* Create Modal */}
      {showCreateModal && (
        <div className="fixed inset-0 bg-black flex items-center justify-center z-50 p-4">
          <div className="bg-surface-50 border border-border rounded-lg max-w-md w-full p-6 space-y-4">
            <h3 className="text-sm font-bold text-slate-100">Create Point-in-Time Snapshot</h3>
            <div className="space-y-3 text-xs">
              <div>
                <label className="block text-slate-400 mb-1">Snapshot Identifier</label>
                <input
                  type="text"
                  placeholder="e.g. pre-migration-snapshot"
                  value={snapshotName}
                  onChange={(e) => setSnapshotName(e.target.value)}
                  className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500"
                />
              </div>
              <div>
                <label className="block text-slate-400 mb-1">Description / Notes</label>
                <textarea
                  placeholder="Optional context..."
                  value={snapshotDesc}
                  onChange={(e) => setSnapshotDesc(e.target.value)}
                  className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500 h-20"
                />
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={() => setShowCreateModal(false)}
                className="px-3 py-1.5 rounded text-xs text-slate-400 hover:text-slate-200"
              >
                Cancel
              </button>
              <button
                type="button"
                onClick={() => createSnapshotMutation.mutate()}
                disabled={!snapshotName.trim() || createSnapshotMutation.isPending}
                className="px-4 py-1.5 bg-cyan-600 hover:bg-cyan-500 rounded text-xs font-bold text-slate-950 disabled:opacity-50"
              >
                {createSnapshotMutation.isPending ? 'Capturing...' : 'Capture Snapshot'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
