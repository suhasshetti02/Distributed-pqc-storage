import { Link } from 'react-router-dom'
import { bytes } from '../components/storage/model'
import { useAuth } from '../context/AuthContext'
import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  TrendingUp,
  AlertTriangle,
  Layers,
  ArrowRight,
  HardDrive,
  RefreshCw,
  CheckCircle2,
  Info,
} from 'lucide-react'

export const Optimization: React.FC = () => {


  const { hasRole } = useAuth()
  const [result, setResult] = React.useState('')
  const collect = async () => {
    if (!window.confirm('Sweep unreferenced shards across all nodes?')) return
    setResult('Collecting…')
    try { setResult((await api.runGarbageCollect()).message) }
    catch (err) { setResult(String(err)) }
  }
  const { data: recommendations, isLoading, error, refetch } = useQuery({
    queryKey: ['optimization-recommendations'],
    queryFn: () => api.getOptimizationRecommendations(),
    refetchInterval: 15000,
  })

  const { data: tiers } = useQuery({
    queryKey: ['tiers'],
    queryFn: () => api.getTiers(),
  })

  const { data: pools } = useQuery({
    queryKey: ['pools'],
    queryFn: () => api.listPools(),
  })

  const getSeverityBadge = (severity: string) => {
    switch (severity) {
      case 'critical':
        return <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-rose-950 text-rose-400 border border-rose-800">CRITICAL</span>
      case 'warning':
        return <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-amber-950 text-amber-400 border border-amber-800">WARNING</span>
      default:
        return <span className="px-2 py-0.5 rounded text-[10px] font-mono font-bold bg-cyan-950 text-cyan-400 border border-cyan-800">INFO</span>
    }
  }

  return (
    <div className="space-y-6">
      {result && <p role="status" className="text-sm text-cyan-300">{result}</p>}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <TrendingUp className="w-5 h-5 text-cyan-400" />
            Intelligent Storage Optimization
          </h1>
          <p className="text-xs text-slate-400">
            Review tier placement, capacity warnings and unused shards.
          </p>
        </div>
        <div className="flex items-center gap-2">
          {hasRole('admin') && <button className="rounded-lg bg-cyan-400 px-4 py-2 text-sm text-slate-950 font-semibold" disabled={result === 'Collecting…'} onClick={collect}>Collect unused shards</button>}
          <button
            onClick={() => refetch()}
            className="px-3 py-1.5 bg-surface-100 hover:bg-surface-200 border border-border rounded text-xs text-slate-300 flex items-center gap-1.5 transition-colors"
          >
            <RefreshCw className="w-3.5 h-3.5" /> Refresh Telemetry
          </button>
          <a href="/tiering" className="text-xs text-cyan-400">Manage tier placement</a>
        </div>
      </div>

      {/* Cluster Capacity & Tier Overview */}
      <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
        {tiers?.map((t: any) => (
          <div key={t.tier} className="bg-surface-50 border border-border rounded-lg p-4">
            <div className="flex items-center justify-between mb-2">
              <span className="text-xs font-bold text-slate-200 uppercase font-mono">{t.tier} Tier</span>
              <span className="text-[10px] font-mono text-cyan-400 bg-cyan-950 px-1.5 py-0.5 rounded border border-cyan-800">
                {t.objectCount} Objects
              </span>
            </div>
            <div className="text-lg font-bold font-mono text-slate-100">
              {(t.totalBytes / (1024 * 1024)).toFixed(2)} MB
            </div>
            <div className="text-[11px] text-slate-400 mt-1">
              Assigned nodes: <span className="font-mono text-slate-300">{t.nodeCount}</span>
            </div>
          </div>
        ))}
      </div>

      {/* Active Recommendations Feed */}
      <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
        <div className="px-5 py-3 border-b border-border bg-surface-200 flex items-center justify-between">
          <h2 className="text-xs font-bold uppercase tracking-wider text-slate-300 flex items-center gap-2">
            <AlertTriangle className="w-4 h-4 text-cyan-400" />
            Detected Storage Optimization Actions ({recommendations?.length || 0})
          </h2>
        </div>

        {error ? <p role="alert">{error.message}</p> : isLoading ? (
          <div className="p-8 text-center text-xs text-slate-400">Analyzing cluster telemetry...</div>
        ) : recommendations && recommendations.length > 0 ? (
          <div className="divide-y divide-border">
            {recommendations.map((item) => (
              <div key={item.id} className="p-4 hover:bg-surface-200 transition-colors flex items-start gap-4">
                <div className="mt-1">{getSeverityBadge(item.severity)}</div>
                <div className="flex-1 space-y-1">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold text-slate-200">{item.title}</span>
                    <span className="text-[10px] font-mono text-slate-500 uppercase">{item.type}</span>
                  </div>
                  <p className="text-xs text-slate-400">{item.description}</p>
                  <div className="pt-2 flex items-center gap-2 text-xs text-cyan-400">
                    <ArrowRight className="w-3.5 h-3.5" />
                    <span className="font-medium">Affects</span>
                    <span className="text-slate-300">{item.target}</span>
                    {item.savingsEst > 0 && <span>· {bytes(item.savingsEst)} potential savings</span>}
                    {item.actionable && (
                      <Link to={item.type === 'tier_migration' ? '/tiering' : '/pools'} className="link">Review →</Link>
                    )}
                  </div>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <div className="p-6 text-center text-xs text-slate-400 flex flex-col items-center gap-2">
            <CheckCircle2 className="w-8 h-8 text-emerald-400" />
            <span className="text-slate-200 font-semibold">No current recommendations</span>
            <span className="text-slate-500 max-w-sm">
              The latest rule evaluation returned no suggested changes.
            </span>
          </div>
        )}
      </div>
    </div>
  )
}
