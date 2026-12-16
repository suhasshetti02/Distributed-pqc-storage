import { timestamp } from '../components/common/presentation'
import { useState, useEffect } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { label, kind, useFabric, online } from '../components/storage/model'
import type { RecoveryJob, ProtectionPolicy } from '../types'
function ProtectionVisualizer({ p }: { p: ProtectionPolicy }) {
  return (
    <div className="coverage">
      <div className="mini-stripe">
        {Array.from({ length: p.totalShards }, (_, i) => (
          <i key={i} className={kind(p, i)} />
        ))}
      </div>
      <p>
        {p.type === 'erasure'
          ? p.dataShards + ' data + ' + p.parityShards + ' parity'
          : p.totalShards + ' copies'}{' '}
        · need {p.dataShards} of {p.totalShards} to read
      </p>
      <small>{p.description}</small>
    </div>
  )
}
function RecoveryVisualizer() {
  const [step, set] = useState(0)
  return (
    <section className="panel scenario">
      <div className="row">
        <h2>Rebuild a stripe</h2>
        <span className="tag">Simulation</span>
      </div>
      <p>RS 3 + 2 · educational example only</p>
      <div className="demo-rack">
        {['D1', 'D2', 'D3', 'P1', 'P2', 'Spare'].map((title, i) => (
          <div
            key={i}
            className={
              i === 5
                ? step === 3
                  ? 'data replaced'
                  : 'standby'
                : i === 1 && step
                  ? 'failed'
                  : i < 3
                    ? 'data'
                    : 'parity'
            }
          >
            <strong>
              {i === 1 && step ? '×' : i === 5 && step === 3 ? 'D2' : title}
            </strong>
            <small>N0{i + 1}</small>
          </div>
        ))}
      </div>
      <p role="status">
        {
          [
            'Five online shards. Three are required to recover.',
            'Node 2 is offline. Four shards remain available.',
            'Reconstruct D2 from three surviving shards.',
            'The spare holds D2. Two-shard tolerance is restored.',
          ][step]
        }
      </p>
      <button className="primary" onClick={() => set((step + 1) % 4)}>
        {
          [
            'Simulate node loss',
            'Reconstruct shard',
            'Move to spare',
            'Reset example',
          ][step]
        }
      </button>
      <Link to="/resilience" className="link">
        Open Fault Tolerance Lab ↗
      </Link>
    </section>
  )
}
export function ProtectionCenter() {
  const { data, error } = useFabric()
  const [name, set] = useState('rs-3-2')
  const job = useQuery({
    queryKey: ['recovery-live'],
    queryFn: api.getRecoveryStatus,
    refetchInterval: 4000,
  })
  const [history, record] = useState<RecoveryJob[]>(() =>
    JSON.parse(sessionStorage.getItem('hydra-recovery-view') || '[]'),
  )
  useEffect(() => {
    const j = job.data
    if (!j?.id) return
    record((old) => [j, ...old.filter((x) => x.id !== j.id)].slice(0, 8))
  }, [job.data])
  useEffect(
    () =>
      sessionStorage.setItem('hydra-recovery-view', JSON.stringify(history)),
    [history],
  )
  if (!data)
    return <p>{error ? 'Unable to load policies' : 'Reading policies…'}</p>
  const pol = data.policies.find((p) => p.name === name)
  const spare = data.nodes.filter((n) => n.isSpare && online(n))
  const j = job.data
  const margins = data.files
    .map((f) => {
      const policy = data.policies.find((p) => p.name === f.policy)
      if (!policy || !f.shards?.length) return null
      const stripes = new Map<number, Set<string>>()
      for (const piece of data.pieces.filter((p) => p.file.key === f.key)) {
        const n = piece.stripe || 1
        if (!stripes.has(n)) stripes.set(n, new Set())
        if (piece.color !== 'failed') stripes.get(n)!.add(piece.shard.nodeId)
      }
      return Math.min(
        ...[...stripes.values()].map((nodes) => nodes.size - policy.dataShards),
      )
    })
    .filter((value): value is number => value !== null)
  const margin = margins.length ? Math.min(...margins) : null
  return (
    <div className="storage">
      <div className="row">
        <h1>Protection & Recovery</h1>
        <Link className="link" to="/scrubbing">
          Integrity scrub ↗
        </Link>
      </div>
      <div className="protect-grid">
        <section className="panel">
          <h2>Compare protection</h2>
          <div
            className="policy-cards"
            aria-label="Compare protection policies"
          >
            {data.policies.map((policy) => (
              <button
                key={policy.name}
                aria-pressed={name === policy.name}
                onClick={() => set(policy.name)}
              >
                <strong>{label(policy.name)}</strong>
                <small>
                  {policy.requiredNodes <= data.active
                    ? 'Available'
                    : 'Needs ' + policy.requiredNodes + ' active nodes'}
                </small>
                <span>
                  {Math.round(policy.efficiency * 100)}% efficient ·{' '}
                  {policy.failureTolerance} tolerated
                </span>
              </button>
            ))}
          </div>
          {pol && <ProtectionVisualizer p={pol} />}
        </section>
        <div className="stack">
          <section className="panel">
            <div className="row">
              <h2>Live recovery</h2>
              <Link className="link" to="/recovery">
                Recovery center ↗
              </Link>
            </div>
            <p>
              {data.active} active ·{' '}
              {spare.map((n) => n.id).join(', ') || 'No online spare'}{' '}
              {spare.length ? 'on standby' : ''}
            </p>
            <p>
              {data.pieces.filter((p) => p.color === 'failed').length}{' '}
              unavailable or flagged placements in listed files
            </p>
            <p>
              Minimum placement redundancy ·{' '}
              {margin === null
                ? 'Unknown'
                : margin < 0
                  ? 'Below threshold'
                  : margin + ' additional node losses'}{' '}
              across {margins.length} listed files
            </p>
            {j?.id && (
              <div>
                <b>
                  {j.status} · {j.shardsRebuilt} rebuilt
                </b>
                <small>{j.remainingRedundancy}</small>
                {j.status === 'in_progress' && (
                  <progress aria-label="Recovery running" />
                )}
              </div>
            )}
            <h3>Observed recovery history</h3>
            {job.error ? (
              <p>Recovery telemetry unavailable</p>
            ) : history.length ? (
              history.map((h) => (
                <p key={h.id}>
                  {timestamp(h.startedAt)} · {h.failedNodeId || 'Scan'} →{' '}
                  {h.spareNodeId || '—'} · {h.status} · {h.shardsRebuilt}{' '}
                  rebuilt
                </p>
              ))
            ) : (
              <small>No jobs observed in this browser session.</small>
            )}
          </section>
          <RecoveryVisualizer />
        </div>
      </div>
    </div>
  )
}
