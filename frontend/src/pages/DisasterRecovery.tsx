import { timestamp } from '../components/common/presentation'
import React, { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  ShieldAlert,
  Clock,
  RotateCcw,
  CheckCircle2,
  AlertTriangle,
  HardDrive,
  FileCheck2,
  ActivitySquare,
} from 'lucide-react'

export const DisasterRecovery: React.FC = () => {
  const queryClient = useQueryClient()
  const [selectedBackupId, setSelectedBackupId] = useState(new URLSearchParams(window.location.search).get('backup') || '')
  const [recoveryLog, setRecoveryLog] = useState<string | null>(null)

  const { data: drStatus, isLoading: loadingDR } = useQuery({
    queryKey: ['dr-status'],
    queryFn: () => api.getDRStatus(),
    refetchInterval: 15000,
  })

  const { data: backups } = useQuery({
    queryKey: ['backups'],
    queryFn: () => api.listBackups(),
  })

  const selectedBackup = backups?.find(backup => backup.id === selectedBackupId && backup.status === 'completed')
  const restoreMutation = useMutation({
    mutationFn: () => api.restoreBackup(selectedBackupId),
    onSuccess: (data) => {
      setRecoveryLog(data.message)
      queryClient.invalidateQueries({ queryKey: ['dr-status'] })
      queryClient.invalidateQueries({ queryKey: ['files'] })
    },
    onError: (err: any) => {
      setRecoveryLog(`Recovery Drill Failed: ${err.message}`)
    },
  })

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <ShieldAlert className="w-5 h-5 text-cyan-400" />
            Disaster Recovery & Business Continuity
          </h1>
          <p className="text-xs text-slate-400">
            Check backup freshness and restore archived files.
          </p>
        </div>
      </div>

      {/* RPO / RTO Metrics Cards */}
      <div className="grid grid-cols-1 md:grid-cols-4 gap-4">
        <div className="bg-surface-50 border border-border rounded-lg p-4">
          <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
            <Clock className="w-4 h-4 text-cyan-400" /> Backup age
          </div>
          <div className="text-2xl font-bold font-mono text-slate-100">
            {drStatus?.backupCount ? `${drStatus.rpoMinutes.toFixed(1)}m` : 'Unavailable'}
          </div>
          <div className="text-[10px] text-slate-500 mt-1">Elapsed time since last valid backup</div>
        </div>

        <div className="bg-surface-50 border border-border rounded-lg p-4">
          <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
            <ActivitySquare className="w-4 h-4 text-cyan-400" /> Last restore duration
          </div>
          <div className="text-2xl font-bold font-mono text-emerald-400">
            {drStatus?.lastRtoMs ? `${drStatus.lastRtoMs}ms` : 'Unavailable'}
          </div>
          <div className="text-[10px] text-slate-500 mt-1">Observed duration of the last successful restore</div>
        </div>

        <div className="bg-surface-50 border border-border rounded-lg p-4">
          <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
            <HardDrive className="w-4 h-4 text-cyan-400" /> Available Backups
          </div>
          <div className="text-2xl font-bold font-mono text-slate-100">
            {drStatus?.backupCount || 0}
          </div>
          <div className="text-[10px] text-slate-500 mt-1">
            {((drStatus?.totalBackupBytes || 0) / 1024).toFixed(1)} KB archived
          </div>
        </div>

        <div className="bg-surface-50 border border-border rounded-lg p-4">
          <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
            <FileCheck2 className="w-4 h-4 text-cyan-400" /> DR Operational State
          </div>
          <div className="text-base font-bold font-mono text-cyan-400 uppercase">
            {drStatus?.disasterRecoveryMode || 'STANDBY'}
          </div>
          <div className="text-[10px] text-slate-500 mt-1">Hot standby & active telemetry</div>
        </div>
      </div>

      {/* Recovery Drill Execution Panel */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <div className="bg-surface-50 border border-border rounded-lg p-5 space-y-4">
          <h2 className="text-sm font-semibold text-slate-200 flex items-center gap-2">
            <RotateCcw className="w-4 h-4 text-cyan-400" />
            Execute Disaster Recovery Drill
          </h2>
          <p className="text-xs text-slate-400">
            Select a completed backup archive to restore cluster manifests and metadata in the event of catastrophic data store loss.
          </p>

          <div className="space-y-3 pt-2 text-xs">
            <div>
              <label className="block text-slate-400 mb-1">Target Backup Archive</label>
              <select
                value={selectedBackupId}
                onChange={(e) => setSelectedBackupId(e.target.value)}
                className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500 font-mono"
              >
                <option value="">-- Select Backup Archive --</option>
                {backups
                  ?.filter((b) => b.status === 'completed')
                  .map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.id} ({b.type.toUpperCase()} - {b.objectCount} objects)
                    </option>
                  ))}
              </select>
            </div>

            <p>Full restore writes archived shards and replaces matching file records.</p>

            <button
              onClick={() => {
                if (selectedBackup && confirm('Restore files from this backup and overwrite matching keys?')) {
                  restoreMutation.mutate()
                }
              }}
              disabled={!selectedBackup || restoreMutation.isPending}
              className={`w-full py-2 px-4 rounded text-xs font-bold flex items-center justify-center gap-2 transition-colors ${
                selectedBackupId && !restoreMutation.isPending
                  ? 'bg-rose-600 hover:bg-rose-500 text-slate-950'
                  : 'bg-surface-200 text-slate-500 cursor-not-allowed border border-border'
              }`}
            >
              <RotateCcw className="w-3.5 h-3.5" />
              {restoreMutation.isPending ? 'Restoring Cluster...' : 'Restore backup'}
            </button>
          </div>
        </div>

        <div className="bg-surface-50 border border-border rounded-lg p-5 flex flex-col justify-between">
          <div>
            <h3 className="text-sm font-semibold text-slate-200 mb-2">Recovery Drill Telemetry</h3>
            {recoveryLog ? (
              <div className="p-3 bg-surface-100 rounded border border-border text-xs font-mono text-cyan-400">
                {recoveryLog}
              </div>
            ) : (
              <p className="text-xs text-slate-400">
                No restore has run in this session.
              </p>
            )}
          </div>
          <div className="pt-4 border-t border-border text-[11px] text-slate-500 flex items-center gap-2">
            <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
            <span>Latest backup: {drStatus?.backupCount ? timestamp(drStatus.lastBackupTime) : 'None recorded'}</span>
          </div>
        </div>
      </div>
    </div>
  )
}
