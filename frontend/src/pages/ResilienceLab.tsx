import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, cluster, showcase } from '../api/client'
import { FlaskConical } from 'lucide-react'
import { LiveFault } from './LiveFault'

export const ResilienceLab = () => {
  const [activeTab, setActiveTab] = useState<'simulation' | 'livelab'> (cluster === 'main' ? 'simulation' : 'livelab')
  const { data: security } = useQuery({queryKey:['lab-status'], queryFn:api.getSecurityStatus})
  const layouts = ['RAID 0','RAID 1','RAID 5','RAID 6','RAID 10','Triple replication','RS 3+2']
  const [layout, choose] = useState(6)
  const [lost, setLost] = useState<number[]>([])
  const count = [4,2,4,6,4,3,5][layout]
  const readable = layout === 4 ? ![0,2].some(i => lost.includes(i) && lost.includes(i+1)) : lost.length <= [0,1,1,2,1,2,2][layout]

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
      <div className="flex flex-wrap gap-4 items-center justify-between">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-100 flex items-center gap-2">
            <FlaskConical className="w-5 h-5 text-cyan-400" />
            Fault Tolerance Lab
          </h1>
          <p className="text-xs text-slate-400">
            Explore failure limits or open the live storage fabric.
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
            Educational Simulation
          </button>
          <button
            onClick={() => showcase ? location.assign('/') : setActiveTab('livelab')}
            className={`px-3 py-1.5 rounded text-xs font-semibold transition-colors ${
              activeTab === 'livelab'
                ? 'bg-cyan-950 text-cyan-400 border border-cyan-800'
                : 'text-slate-400 hover:text-slate-200'
            }`}
          >
            Live Fault Tolerance Demo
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
      ) : cluster !== 'main' || security?.faultLab ? <LiveFault /> : (
        <section className="rounded-xl border border-border p-6">
          <h2 className="text-lg font-semibold">Open a disposable cluster</h2>
          <p className="mt-2 text-slate-400">Select Trial One or Trial Two from the main administrator header. Main storage stays online.</p>
        </section>
      )}
    </div>
  )
}
