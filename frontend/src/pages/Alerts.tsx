import { timestamp } from '../components/common/presentation'
import React, { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  Bell,
  CheckCircle2,
  AlertTriangle,
  Info,
  ShieldAlert,
  Check,
  RefreshCw,
} from 'lucide-react'

export const Alerts: React.FC = () => {
  const queryClient = useQueryClient()
  const [filterStatus, setFilterStatus] = useState<string>('')

  const { data: alerts, isLoading, refetch } = useQuery({
    queryKey: ['alerts', filterStatus],
    queryFn: () => api.listAlerts(filterStatus || undefined),
    refetchInterval: 10000,
  })

  const ackMutation = useMutation({
    mutationFn: (id: string) => api.acknowledgeAlert(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['alerts'] })
    },
  })

  const resolveMutation = useMutation({
    mutationFn: (id: string) => api.resolveAlert(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['alerts'] })
    },
  })

  const getSeverityBadge = (severity: string) => {
    switch (severity) {
      case 'critical':
        return (
          <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-rose-950 text-rose-400 border border-rose-800">
            CRITICAL
          </span>
        )
      case 'warning':
        return (
          <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-amber-950 text-amber-400 border border-amber-800">
            WARNING
          </span>
        )
      default:
        return (
          <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-cyan-950 text-cyan-400 border border-cyan-800">
            INFO
          </span>
        )
    }
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <Bell className="w-5 h-5 text-cyan-400" />
            Alert Management Console
          </h1>
          <p className="text-xs text-slate-400">
            Centralized operational alerts with duplicate suppression, severity routing, and resolution workflows.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <div className="flex bg-surface-100 p-1 rounded-lg border border-border">
            {['', 'active', 'acknowledged', 'resolved'].map((st) => (
              <button
                key={st}
                onClick={() => setFilterStatus(st)}
                className={`px-3 py-1 rounded text-xs font-semibold capitalize transition-colors ${
                  filterStatus === st
                    ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                {st === '' ? 'All Alerts' : st}
              </button>
            ))}
          </div>
          <button
            onClick={() => refetch()}
            className="p-2 bg-surface-100 hover:bg-surface-200 border border-border rounded text-slate-300"
            title="Refresh alerts"
          >
            <RefreshCw className="w-4 h-4" />
          </button>
        </div>
      </div>

      {/* Alerts Table */}
      <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
        {isLoading ? (
          <div className="p-8 text-center text-xs text-slate-400">Loading alerts catalog...</div>
        ) : alerts && alerts.length > 0 ? (
          <div className="divide-y divide-border">
            {alerts.map((al) => (
              <div
                key={al.id}
                className="p-4 hover:bg-surface-200 transition-colors flex items-start gap-4"
              >
                <div className="mt-1">{getSeverityBadge(al.severity)}</div>
                <div className="flex-1 space-y-1">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold text-slate-200">{al.title}</span>
                    <div className="flex items-center gap-2">
                      {al.count > 1 && (
                        <span className="text-[10px] font-mono px-2 py-0.5 rounded bg-surface-200 text-cyan-400 border border-border">
                          Suppressed: {al.count}x
                        </span>
                      )}
                      <span className="text-[10px] font-mono text-slate-500 uppercase">
                        {al.category}
                      </span>
                    </div>
                  </div>
                  <p className="text-xs text-slate-400">{al.message}</p>
                  <div className="pt-2 flex items-center justify-between text-[11px] text-slate-500">
                    <div>
                      <span>Timestamp: {timestamp(al.updatedAt)}</span>
                      {al.nodeId && <span className="ml-3 font-mono">Node: {al.nodeId}</span>}
                    </div>
                    <div className="flex items-center gap-2">
                      {al.status === 'active' && (
                        <button
                          onClick={() => ackMutation.mutate(al.id)}
                          disabled={ackMutation.isPending}
                          className="px-2.5 py-1 bg-surface-200 hover:bg-surface-300 border border-border rounded text-[11px] font-semibold text-slate-300 hover:text-slate-100 transition-colors"
                        >
                          Acknowledge
                        </button>
                      )}
                      {al.status !== 'resolved' && (
                        <button
                          onClick={() => resolveMutation.mutate(al.id)}
                          disabled={resolveMutation.isPending}
                          className="px-2.5 py-1 bg-cyan-950 hover:bg-cyan-900 border border-cyan-800 rounded text-[11px] font-semibold text-cyan-400 transition-colors flex items-center gap-1"
                        >
                          <Check className="w-3 h-3" /> Resolve
                        </button>
                      )}
                      {al.status === 'resolved' && (
                        <span className="text-emerald-400 flex items-center gap-1">
                          <CheckCircle2 className="w-3.5 h-3.5" /> Resolved
                        </span>
                      )}
                    </div>
                  </div>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <div className="p-12 text-center text-xs text-slate-400 flex flex-col items-center gap-2">
            <CheckCircle2 className="w-8 h-8 text-emerald-400" />
            <span className="text-slate-200 font-semibold">No Active Alerts</span>
            <span className="text-slate-500 max-w-sm">
              Cluster telemetry indicates normal operations across all distributed nodes and storage tiers.
            </span>
          </div>
        )}
      </div>
    </div>
  )
}
