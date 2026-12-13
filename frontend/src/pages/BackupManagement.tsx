import { Link } from 'react-router-dom'
import { bytes } from '../components/storage/model'
import { timestamp } from '../components/common/presentation'
import { useAuth } from '../context/AuthContext'
import React, { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  Archive,
  CheckCircle2,
  AlertTriangle,
  Play,
  RotateCcw,
  ShieldCheck,
  HardDrive,
  FileText,
  Clock,
} from 'lucide-react'

export const BackupManagement: React.FC = () => {
  const admin = useAuth().hasRole('admin')
  const queryClient = useQueryClient()
  const [backupType, setBackupType] = useState<'full' | 'incremental'>('full')
  const [verifyStatus, setVerifyStatus] = useState<Record<string, string>>({})

  const { data: backups, isLoading } = useQuery({
    queryKey: ['backups'],
    queryFn: () => api.listBackups(),
    refetchInterval: 10000,
  })

  const createBackupMutation = useMutation({
    mutationFn: () => api.createBackup({ type: backupType }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['backups'] })
      queryClient.invalidateQueries({ queryKey: ['dr-status'] })
    },
  })

  const verifyMutation = useMutation({
    mutationFn: (id: string) => api.verifyBackup(id),
    onSuccess: (data, id) => {
      setVerifyStatus((prev) => ({
        ...prev,
        [id]: data.message,
      }))
    },
    onError: (err: any, id) => {
      setVerifyStatus((prev) => ({
        ...prev,
        [id]: `Verification Failed: ${err.message}`,
      }))
    },
  })

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <Archive className="w-5 h-5 text-cyan-400" />
            Independent Backup Engine
          </h1>
          <p className="text-xs text-slate-400">
            {admin
              ? 'Create and verify full or incremental backups.'
              : 'Only administrators can create or verify backups.'}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <select
            value={backupType}
            onChange={(e) => setBackupType(e.target.value as any)}
            className="bg-surface-100 border border-border rounded px-3 py-1.5 text-xs text-slate-200 focus:outline-none focus:border-cyan-500"
          >
            <option value="full">Full Backup</option>
            <option value="incremental">Incremental</option>
          </select>
          <button
            onClick={() => createBackupMutation.mutate()}
            disabled={!admin || createBackupMutation.isPending}
            className="px-3 py-1.5 bg-cyan-600 hover:bg-cyan-500 rounded text-xs font-bold text-slate-950 flex items-center gap-1.5 transition-colors"
          >
            <Play className="w-3.5 h-3.5" />
            {createBackupMutation.isPending
              ? 'Backing Up...'
              : 'Trigger Backup Job'}
          </button>
        </div>
      </div>

      {createBackupMutation.error && (
        <p role="alert" className="text-rose-400">
          {createBackupMutation.error.message}
        </p>
      )}
      <p className="text-sm text-slate-400">
        Incremental backups reuse verified shards from the latest backup. Size
        shows newly written shard bytes.
      </p>
      <div className="bg-surface-50 border border-border rounded-lg p-4 flex items-center justify-between">
        <div className="flex items-center gap-3">
          <ShieldCheck className="w-5 h-5 text-emerald-400 shrink-0" />
          <div className="text-xs">
            <span className="font-semibold text-slate-200">
              Autonomous Retention Policy Active:{' '}
            </span>
            <span className="text-slate-400">
              Keeps the latest 10 archives on the local backup volume.
            </span>
          </div>
        </div>
        <span className="text-[10px] font-mono px-2 py-0.5 rounded bg-emerald-950 text-emerald-400 border border-emerald-800">
          PROTECTED
        </span>
      </div>

      {/* Backup Jobs Table */}
      <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
        <div className="px-5 py-3 border-b border-border bg-surface-200 flex items-center justify-between">
          <h2 className="text-xs font-bold uppercase tracking-wider text-slate-300">
            Backup Archives ({backups?.length || 0})
          </h2>
        </div>

        {isLoading ? (
          <div className="p-8 text-center text-xs text-slate-400">
            Loading backup catalog...
          </div>
        ) : backups && backups.length > 0 ? (
          <ol className="backup-timeline timeline m-4 space-y-2">
            {[...backups]
              .sort((a, b) => Date.parse(b.startedAt) - Date.parse(a.startedAt))
              .map((backup) => (
                <li className="timeline-item backup-entry" key={backup.id}>
                  <div>
                    <strong>
                      {backup.type === 'full'
                        ? 'Full backup'
                        : 'Incremental backup'}
                    </strong>
                    <p>
                      {timestamp(backup.startedAt)} ·{' '}
                      {backup.status.replaceAll('_', ' ')}
                    </p>
                    <code>{backup.id}</code>
                  </div>
                  <div>
                    <strong>{bytes(backup.totalBytes)} written</strong>
                    <p>
                      {backup.objectCount} objects
                      {backup.durationMs > 0
                        ? ' · ' + backup.durationMs + ' ms'
                        : ''}
                    </p>
                    {backup.type === 'incremental' &&
                      backup.status === 'completed' &&
                      backup.totalBytes === 0 && (
                        <p>Manifest saved. No new shard bytes.</p>
                      )}
                    {backup.error && <p role="alert">{backup.error}</p>}
                    {backup.manifestChecksum && (
                      <code title={backup.manifestChecksum}>
                        SHA-256 {backup.manifestChecksum.slice(0, 16)}…
                      </code>
                    )}
                  </div>
                  <div className="backup-actions">
                    <p
                      className={
                        verifyStatus[backup.id]?.startsWith(
                          'Verification Failed',
                        )
                          ? 'text-red-400'
                          : ''
                      }
                    >
                      {verifyStatus[backup.id] ||
                        'No verification in this session'}
                    </p>
                    {admin && backup.status === 'completed' && (
                      <>
                        <button
                          className="link"
                          disabled={verifyMutation.isPending}
                          onClick={() => verifyMutation.mutate(backup.id)}
                        >
                          <ShieldCheck size={14} /> Verify
                        </button>
                        <Link
                          className="link"
                          to={'/dr?backup=' + encodeURIComponent(backup.id)}
                        >
                          Restore options ↗
                        </Link>
                      </>
                    )}
                  </div>
                </li>
              ))}
          </ol>
        ) : (
          <div className="p-12 text-center text-xs text-slate-400">
            No backups created yet. Trigger a backup job to preserve cluster
            state.
          </div>
        )}
      </div>
    </div>
  )
}
