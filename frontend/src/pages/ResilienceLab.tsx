import { useAuth } from '../context/AuthContext'
import React, { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import {
  FlaskConical,
  ShieldCheck,
  AlertOctagon,
  CheckCircle2,
  Clock,
  Play,
  RotateCcw,
  Cpu,
  Layers,
  ArrowRight,
} from 'lucide-react'

export const ResilienceLab: React.FC = () => {
  const [activeTab, setActiveTab] = useState<'simulation' | 'livelab'>('simulation')
  const [confirmed, setConfirmed] = useState<boolean>(false)
  const [selectedScenario, setSelectedScenario] = useState<string>('single-node-loss')

  const { hasRole } = useAuth()
  const { data: security } = useQuery({queryKey:['lab-status'], queryFn:api.getSecurityStatus})
  const live = hasRole('admin') && security?.isolatedLab
  const layouts = ['RAID 0','RAID 1','RAID 5','RAID 6','RAID 10','Triple replication','RS 3+2']
  const [layout, choose] = useState(6)
  const [lost, setLost] = useState<number[]>([])
  const count = [4,2,4,6,4,3,5][layout]
  const readable = layout === 4 ? ![0,2].some(i => lost.includes(i) && lost.includes(i+1)) : lost.length <= [0,1,1,2,1,2,2][layout]

  const labMutation = useMutation({
    mutationFn: () =>
      api.simulateResilience({
        scenario: selectedScenario,
        confirmed,
      }),
  })

  const raidComparisons = [
    {
      name: 'RAID 0',
      type: 'Striping',
      efficiency: '100%',
      faultTolerance: '0 Disks',
      boundary: 'Any disk lost',
      rebuildImpact: 'N/A (Unrecoverable)',
      hydraDiff: 'Hydra provides 2-node fault tolerance with post-quantum encryption',
    },
    {
      name: 'RAID 1',
      type: 'Mirroring',
      efficiency: '50% (2x overhead)',
      faultTolerance: '1 Disk',
      boundary: 'Both copies lost',
      rebuildImpact: 'High disk read stress',
      hydraDiff: 'Hydra 3+2 RS uses only 1.67x overhead while tolerating 2 node losses',
    },
    {
      name: 'RAID 5',
      type: 'Distributed Parity',
      efficiency: '67% - 80%',
      faultTolerance: '1 Disk',
      boundary: 'Second disk lost',
      rebuildImpact: 'Severe rebuild read penalties',
      hydraDiff: 'Hydra tolerates 2 concurrent failures with cryptographic shard verification',
    },
    {
      name: 'RAID 6',
      type: 'Dual Parity',
      efficiency: '50% - 67%',
      faultTolerance: '2 Disks',
      boundary: 'Third disk lost',
      rebuildImpact: 'Heavy double-parity compute overhead',
      hydraDiff: 'Hydra distributes across independent network nodes with FIPS 203 transport',
    },
    {
      name: 'RAID 10',
      type: 'Stripe of Mirrors',
      efficiency: '50% (2x overhead)',
      faultTolerance: '1-2 Disks (dependent on mirror pair)',
      boundary: 'Both sides of one mirror lost',
      rebuildImpact: 'Fast rebuild but fragile to same-mirror loss',
      hydraDiff: 'Hydra tolerates any 2 nodes failing concurrently with 1.67x storage footprint',
    },
    {
      name: 'Hydra-PQC RS (3+2)',
      type: 'Reed-Solomon Erasure Coding',
      efficiency: '60% (1.67x overhead)',
      faultTolerance: '2 Any Nodes',
      boundary: 'Third shard lost',
      rebuildImpact: 'Reconstruct from three surviving shards',
      hydraDiff: 'Baseline Native Architecture with ML-KEM-768 quantum resistance',
      highlight: true,
    },
  ]

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <FlaskConical className="w-5 h-5 text-cyan-400" />
            Resilience Lab
          </h1>
          <p className="text-xs text-slate-400">
            Compare theoretical RAID resilience against Hydra Reed-Solomon architectures, or execute controlled disposable failure injection drills.
          </p>
        </div>
        <div className="flex bg-surface-100 p-1 rounded-lg border border-border">
          <button
            onClick={() => setActiveTab('simulation')}
            className={`px-3 py-1.5 rounded text-xs font-semibold transition-colors ${
              activeTab === 'simulation'
                ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                : 'text-slate-400 hover:text-slate-200'
            }`}
          >
            Digital Twin Simulation
          </button>
          <button
            disabled={!live} onClick={() => setActiveTab('livelab')}
            className={`px-3 py-1.5 rounded text-xs font-semibold transition-colors ${
              activeTab === 'livelab'
                ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                : 'text-slate-400 hover:text-slate-200'
            }`}
          >
            {live ? 'Live drill' : 'Requires isolated lab admin'}
          </button>
        </div>
      </div>

      {activeTab === 'simulation' ? (
        <div className="space-y-4">
          <section className="bg-surface-50 rounded-xl border border-border p-5 space-y-4">
            <div className="flex gap-4 items-center flex-wrap">
              <label>Failure simulator <select className="ml-3 rounded-lg bg-surface-200 p-2" value={layout} onChange={e => { choose(Number(e.target.value)); setLost([]) }}>
                {layouts.map((name,i) => <option key={name} value={i}>{name}</option>)}
              </select></label>
              <span className="text-slate-400 text-sm">Toggle a disk to simulate a failure. {layout === 4 && 'Mirrors pair disks 1–2 and 3–4.'}</span>
              <button className="ml-auto text-cyan-400" onClick={()=>setLost([])}>Reset disks</button>
            </div>
            <div className="flex gap-3 items-center flex-wrap">
              {Array.from({length:count},(_,i) => <button key={i} aria-pressed={lost.includes(i)} onClick={()=>setLost(lost.includes(i) ? lost.filter(x=>x!==i) : [...lost,i])}
                className={`disk-control text-sm font-semibold ${lost.includes(i) ? 'bg-rose-950 text-rose-300' : 'bg-cyan-950 text-cyan-300'}`}><span className="disk-bays" aria-hidden="true"><i/><i/><i/><i/></span><strong>Disk {i+1}</strong><small>{lost.includes(i) ? 'Offline' : 'Online'}</small></button>)}
              <strong role="status" className={readable ? 'text-emerald-400' : 'text-rose-400'}>{readable ? 'Readable' : 'Unavailable'}</strong>
            </div>
          </section>
          <div className="bg-surface-50 border border-border rounded-lg overflow-hidden">
            <div className="px-5 py-3 border-b border-border bg-surface-200">
              <h2 className="text-xs font-bold uppercase tracking-wider text-slate-300">
                Architectural Resilience Matrix: Traditional RAID vs Hydra Erasure Coding
              </h2>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-border text-slate-400 bg-surface-200">
                    <th className="py-2.5 px-4 font-semibold">Architecture</th>
                    <th className="py-2.5 px-4 font-semibold">Efficiency</th>
                    <th className="py-2.5 px-4 font-semibold">Fault Tolerance</th>
                    <th className="py-2.5 px-4 font-semibold">Failure boundary</th>
                    <th className="py-2.5 px-4 font-semibold">Rebuild Penalty</th>
                    <th className="py-2.5 px-4 font-semibold">Hydra Advantage</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {raidComparisons.map((item) => (
                    <tr
                      key={item.name}
                      className={`hover:bg-surface-200 transition-colors ${
                        item.highlight ? 'bg-cyan-950 font-medium' : ''
                      }`}
                    >
                      <td className="py-3 px-4 font-mono font-bold text-slate-200">
                        {item.name}
                        {item.highlight && (
                          <span className="ml-2 text-[10px] px-1.5 py-0.5 rounded bg-cyan-900 text-cyan-300 border border-cyan-700">
                            CURRENT
                          </span>
                        )}
                      </td>
                      <td className="py-3 px-4 font-mono text-cyan-400">{item.efficiency}</td>
                      <td className="py-3 px-4 text-slate-300">{item.faultTolerance}</td>
                      <td className="py-3 px-4 text-slate-400">{item.boundary}</td>
                      <td className="py-3 px-4 text-slate-400">{item.rebuildImpact}</td>
                      <td className="py-3 px-4 text-slate-300 text-[11px]">{item.hydraDiff}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : (
        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
          <div className="lg:col-span-1 bg-surface-50 border border-border rounded-lg p-5 space-y-4">
            <h2 className="text-sm font-semibold text-slate-200 flex items-center gap-2">
              <AlertOctagon className="w-4 h-4 text-amber-400" />
              Controlled Failure Injection
            </h2>
            <p className="text-xs text-slate-400">
              The drill stores disposable encrypted shards and withholds selected reads for{' '}
              <code className="text-cyan-400 font-mono">disposable-test-obj-*</code>. Production
              manifests are untouched. Collect unused shards afterward in Optimization.
            </p>

            <div className="space-y-3 pt-2">
              <div>
                <label className="block text-xs text-slate-400 mb-1">Failure Drill Scenario</label>
                <select
                  value={selectedScenario}
                  disabled={labMutation.isPending} onChange={(e) => { labMutation.reset(); setSelectedScenario(e.target.value) }}
                  className="w-full bg-surface-200 border border-border rounded px-3 py-1.5 text-xs text-slate-200 focus:outline-none focus:border-cyan-500"
                >
                  <option value="single-node-loss">Withhold one shard</option>
                  <option value="dual-node-loss">Withhold two shards</option>
                  <option value="network-partition">Withhold three shards (beyond tolerance)</option>
                </select>
              </div>

              <div className="bg-amber-950 border border-amber-800/80 rounded p-3 text-[11px] text-amber-300/90 space-y-2">
                <div className="font-semibold flex items-center gap-1.5">
                  <AlertOctagon className="w-3.5 h-3.5" /> Safety Guardrail Active
                </div>
                <div>
                  This action validates Reed-Solomon reconstruction and SHA-256 integrity verification
                  against an isolated disposable file.
                </div>
                <label className="flex items-center gap-2 cursor-pointer pt-1 text-slate-200 font-medium">
                  <input
                    type="checkbox"
                    checked={confirmed}
                    onChange={(e) => setConfirmed(e.target.checked)}
                    className="rounded border-border bg-surface-200 text-cyan-500 focus:ring-0"
                  />
                  I confirm execution on disposable test objects
                </label>
              </div>

              <button
                type="button"
                disabled={!confirmed || labMutation.isPending}
                onClick={() => labMutation.mutate()}
                className={`w-full py-2 px-4 rounded text-xs font-bold flex items-center justify-center gap-2 transition-colors ${
                  confirmed && !labMutation.isPending
                    ? 'bg-cyan-400 hover:bg-cyan-300 text-slate-950'
                    : 'bg-surface-200 text-slate-500 cursor-not-allowed border border-border'
                }`}
              >
                <Play className="w-3.5 h-3.5" />
                {labMutation.isPending ? 'Executing Drill...' : 'Inject Fault & Measure Recovery'}
              </button>
            </div>
          </div>

          <div className="lg:col-span-2 space-y-4">
            {labMutation.error && <p role="alert">{labMutation.error.message}</p>}
            {labMutation.data ? (
              <div className="bg-surface-50 border border-emerald-800/80 rounded-lg p-5 space-y-4">
                <div className="flex items-center justify-between border-b border-border pb-3">
                  <div className="flex items-center gap-2 text-emerald-400 font-mono text-xs font-bold">
                    <CheckCircle2 className="w-4 h-4" /> {labMutation.data.recovered ? 'RECOVERED' : 'UNRECOVERABLE'}
                  </div>
                  <span className="text-[10px] font-mono text-slate-400">
                    Duration: {labMutation.data.durationMs}ms
                  </span>
                </div>

                <div className="grid grid-cols-2 gap-3 text-xs">
                  <div className="p-3 bg-surface-100 rounded border border-border">
                    <span className="text-slate-400 text-[10px]">Disposable Object</span>
                    <div className="font-mono text-cyan-400 font-bold truncate">
                      {labMutation.data.disposableObject}
                    </div>
                  </div>
                  <div className="p-3 bg-surface-100 rounded border border-border">
                    <span className="text-slate-400 text-[10px]">Verification Proof</span>
                    <div className="font-mono text-emerald-400 font-bold">
                      {labMutation.data.recovered ? 'SHA-256 Matched' : 'Verification Failed'}
                    </div>
                  </div>
                </div>

                <div className="p-3 bg-surface-200 rounded border border-border text-xs text-slate-300">
                  <span className="font-semibold text-slate-200">Execution Telemetry:</span>
                  <p className="mt-1 font-mono text-[11px] text-slate-400">
                    {labMutation.data.message}
                  </p>
                </div>
              </div>
            ) : (
              <div className="flex flex-col items-center justify-center border border-border rounded-lg p-5 text-center bg-surface-50">
                <Cpu className="w-12 h-12 text-slate-600 mb-3" />
                <h3 className="text-sm font-semibold text-slate-300">Resilience Engine Idle</h3>
                <p className="text-xs text-slate-500 mt-1 max-w-sm">
                  Select a test drill scenario, confirm safety guardrails, and click Inject Fault to test
                  real-time Reed-Solomon reconstruction.
                </p>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
