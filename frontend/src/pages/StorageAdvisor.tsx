import React, { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  BrainCircuit,
  ShieldAlert,
  HardDrive,
  Layers,
  ArrowRight,
  CheckCircle2,
  AlertTriangle,
  Info,
  Sparkles,
} from 'lucide-react'

export const StorageAdvisor: React.FC = () => {
  const [fileSizeMB, setFileSizeMB] = useState<number>(50)
  const [importance, setImportance] = useState<'critical' | 'high' | 'normal' | 'archival'>('high')
  const [faultTolerance, setFaultTolerance] = useState<number>(2)
  const [accessFreq, setAccessFreq] = useState<'frequent' | 'infrequent' | 'rare'>('infrequent')
  const [perfReq, setPerfReq] = useState<'throughput' | 'balanced' | 'capacity'>('balanced')

  const { data: pools } = useQuery({
    queryKey: ['pools'],
    queryFn: () => api.listPools(),
  })

  const { data: nodes } = useQuery({
    queryKey: ['nodes'],
    queryFn: () => api.getClusterNodes(),
  })

  const advisorMutation = useMutation({
    mutationFn: () =>
      api.getPolicyRecommendation({
        sizeEstimate: fileSizeMB * 1024 * 1024,
        importance,
        requiredTolerance: faultTolerance,
        accessFrequency: accessFreq,
        performanceGoal: perfReq,
      }),
  })

  const handleRecommend = (e: React.FormEvent) => {
    e.preventDefault()
    advisorMutation.mutate()
  }

  const rec = advisorMutation.data

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-col gap-1">
        <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
          <BrainCircuit className="w-5 h-5 text-cyan-400" />
          Intelligent Storage Policy Advisor
        </h1>
        <p className="text-xs text-slate-400">
          Rule-based heuristic advisor computing optimal erasure coding parameters, storage tiers,
          and placement pools based on workload metrics and cluster headroom.
        </p>
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        {/* Workload Parameter Input Form */}
        <div className="lg:col-span-1 bg-surface-50 border border-border rounded-lg p-5">
          <h2 className="text-sm font-semibold text-slate-200 mb-4 flex items-center gap-2">
            <Sparkles className="w-4 h-4 text-cyan-400" /> Workload Profile
          </h2>
          <form onSubmit={handleRecommend} className="space-y-4 text-xs">
            <div>
              <label className="block text-slate-400 mb-1">Estimated Object Size (MB)</label>
              <input
                type="number"
                min="1"
                max="102400"
                value={fileSizeMB}
                onChange={(e) => setFileSizeMB(Number(e.target.value))}
                className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500"
              />
            </div>

            <div>
              <label className="block text-slate-400 mb-1">Data Importance</label>
              <select
                value={importance}
                onChange={(e) => setImportance(e.target.value as typeof importance)}
                className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500"
              >
                <option value="critical">Critical (Zero data loss tolerance)</option>
                <option value="high">High (Enterprise business data)</option>
                <option value="normal">Normal (Standard workload)</option>
                <option value="archival">Archival</option>
              </select>
            </div>

            <div>
              <label className="block text-slate-400 mb-1">Fault Tolerance (Node Failures)</label>
              <div className="flex gap-2">
                {[1, 2, 3].map((ft) => (
                  <button
                    key={ft}
                    type="button"
                    onClick={() => setFaultTolerance(ft)}
                    className={`flex-1 py-1.5 rounded border text-xs font-mono transition-colors ${
                      faultTolerance === ft
                        ? 'bg-cyan-950 border-cyan-500 text-cyan-400 font-bold'
                        : 'bg-surface-200 border-border text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    {ft} {ft === 1 ? 'Node' : 'Nodes'}
                  </button>
                ))}
              </div>
            </div>

            <div>
              <label className="block text-slate-400 mb-1">Access Frequency</label>
              <select
                value={accessFreq}
                onChange={(e) => setAccessFreq(e.target.value as typeof accessFreq)}
                className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500"
              >
                <option value="frequent">Hot (Frequent IOPS & Low Latency)</option>
                <option value="infrequent">Warm (Regular access)</option>
                <option value="rare">Cold (Infrequent read / Archive)</option>
              </select>
            </div>

            <div>
              <label className="block text-slate-400 mb-1">Performance Requirement</label>
              <select
                value={perfReq}
                onChange={(e) => setPerfReq(e.target.value as typeof perfReq)}
                className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-500"
              >
                <option value="throughput">High IOPS / Throughput</option>
                <option value="balanced">Balanced</option>
                <option value="capacity">Storage capacity</option>
              </select>
            </div>

            <button
              type="submit"
              disabled={advisorMutation.isPending}
              className="w-full mt-2 bg-cyan-600 hover:bg-cyan-500 text-slate-950 font-bold py-2 px-4 rounded transition-colors flex items-center justify-center gap-2"
            >
              <Sparkles className="w-4 h-4" />
              {advisorMutation.isPending ? 'Evaluating Policies...' : 'Generate Recommendation'}
            </button>
          </form>
        </div>

        {/* Recommendation Output Display */}
        <div className="lg:col-span-2 space-y-4">
          {advisorMutation.error && <p role="alert" className="text-rose-400">{advisorMutation.error.message}</p>}
          {!rec && !advisorMutation.isPending && !advisorMutation.error && (
            <div className="flex flex-col items-start panel gap-2">
              <BrainCircuit className="w-5 h-5 text-cyan-400" />
              <h3 className="text-sm font-semibold text-slate-300">Workload recommendation</h3>
              <p className="text-xs text-slate-500 mt-1 max-w-sm">
                Configure your workload characteristics on the left and click Generate Recommendation
                to evaluate cluster state.
              </p>
            </div>
          )}

          {rec && (
            <div className="space-y-4">
              {/* Warnings Banner */}
              {rec.failureTolerance < faultTolerance && (
                <p role="alert">This policy falls short of the requested failure tolerance.</p>
              )}
              {rec.warnings && rec.warnings.length > 0 && (
                <div className="bg-amber-950 border border-amber-800/80 rounded-lg p-3 space-y-1">
                  <div className="flex items-center gap-2 text-amber-400 text-xs font-semibold">
                    <AlertTriangle className="w-4 h-4" /> Policy Warnings Detected
                  </div>
                  {rec.warnings.map((warn, i) => (
                    <p key={i} className="text-[11px] text-amber-300/80 pl-6">
                      • {warn}
                    </p>
                  ))}
                </div>
              )}

              {/* Primary Recommendation Card */}
              <div className="bg-surface-50 border border-cyan-800/60 rounded-lg p-5 relative overflow-hidden">
                <div className="absolute top-0 right-0 px-3 py-1 bg-cyan-950 border-b border-l border-cyan-800/80 text-[10px] font-mono text-cyan-400 font-semibold rounded-bl">
                  {rec.achievable ? 'WITHIN LIMITS' : 'REVIEW LIMITS'}
                </div>

                <div className="flex items-center gap-2 text-xs font-mono text-cyan-400 mb-1">
                  <CheckCircle2 className="w-4 h-4" /> RECOMMENDED STORAGE CONFIGURATION
                </div>
                <h3 className="text-xl font-bold text-slate-100 font-mono mb-4">
                  {rec.recommendedPolicy.toUpperCase()}
                </h3>

                <div className="grid grid-cols-3 gap-3 mb-4">
                  <div className="bg-surface-100 border border-border p-3 rounded">
                    <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
                      <ShieldAlert className="w-3.5 h-3.5 text-cyan-400" /> Fault Tolerance
                    </div>
                    <div className="text-sm font-bold text-slate-100 font-mono">
                      {rec.failureTolerance} Node{rec.failureTolerance > 1 ? 's' : ''}
                    </div>
                  </div>

                  <div className="bg-surface-100 border border-border p-3 rounded">
                    <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
                      <HardDrive className="w-3.5 h-3.5 text-cyan-400" /> Target Pool
                    </div>
                    <div className="text-sm font-bold text-slate-100 font-mono truncate">
                      {rec.recommendedPool}
                    </div>
                  </div>

                  <div className="bg-surface-100 border border-border p-3 rounded">
                    <div className="text-[11px] text-slate-400 flex items-center gap-1.5 mb-1">
                      <Layers className="w-3.5 h-3.5 text-cyan-400" /> Target Tier
                    </div>
                    <div className="text-sm font-bold text-slate-100 font-mono uppercase">
                      {rec.recommendedTier}
                    </div>
                  </div>
                </div>

                <div className="bg-surface-200 rounded p-3 border border-border text-xs text-slate-300 space-y-1">
                  <div className="font-semibold text-slate-200 flex items-center gap-1">
                    <Info className="w-3.5 h-3.5 text-cyan-400" /> Analytical Rationale
                  </div>
                  <p className="text-[11px] text-slate-400 leading-relaxed">
                    {Array.isArray(rec.rationale) ? rec.rationale.join(' ') : rec.rationale}
                  </p>
                </div>
              </div>

              {/* System State Snapshot */}
              <div className="bg-surface-50 border border-border rounded-lg p-4">
                <h4 className="text-xs font-semibold text-slate-300 mb-2">Live Evaluated Cluster State</h4>
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-xs">
                  <div className="p-2 bg-surface-100 rounded border border-border">
                    <div className="text-[10px] text-slate-400">Total Nodes</div>
                    <div className="font-mono font-bold text-slate-200">{nodes?.length ?? '—'}</div>
                  </div>
                  <div className="p-2 bg-surface-100 rounded border border-border">
                    <div className="text-[10px] text-slate-400">Storage Pools</div>
                    <div className="font-mono font-bold text-slate-200">{pools?.length ?? '—'}</div>
                  </div>
                  <div className="p-2 bg-surface-100 rounded border border-border">
                    <div className="text-[10px] text-slate-400">Efficiency Ratio</div>
                    <div className="font-mono font-bold text-cyan-400">
                      {Math.round(rec.efficiency * 100)}% ({rec.overhead.toFixed(2)}x)
                    </div>
                  </div>
                  <div className="p-2 bg-surface-100 rounded border border-border">
                    <div className="text-[10px] text-slate-400">Crypto Post-Quantum</div>
                    <div className="font-mono font-bold text-emerald-400">ML-KEM-768</div>
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
