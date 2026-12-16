import { showcase, cluster, switchCluster } from '../../api/client'
import { useState, useRef, useEffect } from 'react'
import { Link } from 'react-router-dom'
import { ArrowUpRight, X, ChevronRight, Server } from 'lucide-react'
import { bytes, online, type Piece, type FabricData } from './model'
import type { NodeState, FileRecord } from '../../types'
export function Sheet({
  title,
  close,
  children,
}: {
  title: string
  close: () => void
  children: React.ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const modal = ref.current!
    modal.showModal()
    return () => modal.close()
  }, [])
  return (
    <dialog
      ref={ref}
      className="sheet"
      aria-label={title}
      onCancel={close}
      onClick={(e) => {
        if (e.target === ref.current) close()
      }}
    >
      <div>
        <div className="row">
          <h2>{title}</h2>
          <button className="icon" aria-label="Close" onClick={close}>
            <X />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  )
}
export function PieceInfo({ p }: { p: Piece }) {
  return (
    <div className="piece-info">
      <strong>{p.file.key}</strong>
      <div>
        <i className={'swatch ' + p.color} />
        {p.type} #{p.shard.index} · stripe {p.stripe ?? '—'} · {p.shard.nodeId}
      </div>
      <code>{p.shard.cid}</code>
      <small>
        {p.size === null ? 'Size unknown' : '≈ ' + bytes(p.size) + ' encrypted'}{' '}
        · Integrity: {p.integrity}
      </small>
    </div>
  )
}
function ShardBlock({
  group,
  dim,
  show,
}: {
  group: Piece[]
  dim: boolean
  show: () => void
}) {
  const p = group[0]
  return (
    <button
      onClick={show}
      className={'slot ' + p.color + (dim ? ' dim' : '')}
      aria-label={
        p.file.key +
        ' ' +
        p.type +
        ' ' +
        p.shard.index +
        ' on ' +
        p.shard.nodeId
      }
      title={
        group.length > 1
          ? group.length + ' ' + p.color + ' placements · click to inspect'
          : [
              p.file.key,
              p.shard.nodeId,
              p.type + ' #' + p.shard.index,
              'Stripe ' + p.stripe,
              p.shard.cid,
              p.size === null ? 'Size unknown' : '≈ ' + bytes(p.size),
              p.integrity,
            ].join('\n')
      }
    >
      {group.length > 1 ? group.length : ''}
    </button>
  )
}
function groupsOf(items: Piece[], selected: string) {
  if (items.length <= 16) return items.map((p) => [p])
  const groups = new Map<string, Piece[]>()
  for (const p of items) {
    const k = p.color + (p.file.key === selected ? 'selected' : '')
    if (!groups.has(k)) groups.set(k, [])
    groups.get(k)!.push(p)
  }
  return [...groups.values()]
}
function StorageRack({
  node,
  items,
  selected,
  inspect,
  arriving,
}: {
  node: NodeState
  items: Piece[]
  selected: string
  inspect: (list: Piece[]) => void
  arriving: boolean
}) {
  const groups = groupsOf(items, selected)
  const hit = selected && items.some((p) => p.file.key === selected)
  const state = !online(node)
    ? node.status === 'DEGRADED'
      ? 'Degraded'
      : 'Offline'
    : node.isSpare
      ? 'Standby'
      : 'Online'
  return (
    <section
      data-node={node.id}
      className={
        'rack ' +
        state +
        (hit ? ' lit' : '') +
        (arriving && hit ? ' arrival' : '')
      }
    >
      <button className="rackhead" onClick={() => inspect(items)}>
        <Server size={15} />
        <strong>{node.id}</strong>
        <span className="state">
          <i />
          {state}
        </span>
      </button>
      <div className="bays">
        {groups.map((group) => (
          <ShardBlock
            key={group[0].id}
            group={group}
            dim={!!selected && selected !== group[0].file.key}
            show={() => inspect(group)}
          />
        ))}
        {Array.from({ length: 16 - groups.length }, (_, i) => (
          <i key={i} />
        ))}
      </div>
      <footer>
        <span>{node.tier || 'Tier unknown'} · <span className="rack-role">{node.isSpare ? 'Spare' : node.id === 'node1' ? 'Gateway' : 'Peer'}</span></span>
        <span>
          {node.ip ? node.shards : items.length} shards
          {node.usedBytes != null ? ' · ' + bytes(node.usedBytes) : ''}
        </span>
      </footer>
    </section>
  )
}
export function StorageFabric({
  data,
  selected,
  select,
  inspectFile,
  expanded = false,
  arriving = false,
}: {
  data: FabricData
  selected: string
  select: (s: string) => void
  inspectFile: (f: FileRecord) => void
  expanded?: boolean
  arriving?: boolean
}) {
  const [view, setView] = useState<{ node: NodeState; items: Piece[] } | null>(
    null,
  )
  const [demo, pick] = useState('one')
  const [enabled, enable] = useState(false)
  useEffect(()=>{
    if(!showcase && cluster==='main') fetch('/trials').then(r=>enable(r.status===204)).catch(()=>{})
  },[])
  const [peers, setPeers] = useState(false)
  const grouped = data.nodes.some(
    (n) => data.pieces.filter((p) => p.shard.nodeId === n.id).length > 16,
  )
  return (
    <section className={'panel fabric ' + (expanded ? 'expanded' : '')}>
      <div className="row">
        <h2>Storage fabric</h2>
        {expanded ? (
          <button className="link" onClick={() => setPeers(!peers)}>
            {peers ? 'Hide' : 'Show'} gateway peers
          </button>
        ) : (
          <Link
            className="link"
            to={'/topology?file=' + encodeURIComponent(selected)}
          >
            Explore <ArrowUpRight size={15} />
          </Link>
        )}
      </div>
      {enabled && <div className="demo-entry">
        <select aria-label="Isolated demo" value={demo} onChange={e=>pick(e.target.value)}>
          <option value="one">Trial One · Fail One Node</option>
          <option value="two">Trial Two · Fail Two Nodes</option>
        </select>
        <button onClick={()=>{
          sessionStorage.setItem('hydra_prepare',demo)
          switchCluster(demo)
        }}>Prepare Demo</button>
        <small>Uses isolated storage</small>
      </div>}
      {expanded && (
        <select
          aria-label="Highlight file"
          value={selected}
          onChange={(e) => select(e.target.value)}
        >
          <option value="">All files</option>
          {data.files.map((f) => (
            <option key={f.key}>{f.key}</option>
          ))}
        </select>
      )}
      {selected && (
        <button className="selection" onClick={() => select('')}>
          Highlighting {selected} <X size={15} />
        </button>
      )}
      <div className="racks">
        {data.nodes.map((node) => (
          <StorageRack
            key={node.id}
            node={node}
            items={data.pieces.filter((p) => p.shard.nodeId === node.id)}
            selected={selected}
            inspect={(items) => setView({ node, items })}
            arriving={arriving}
          />
        ))}
      </div>
      <div className="legend">
        {['Data', 'Parity', 'Replica', 'Unavailable'].map((k, i) => (
          <span key={k}>
            <i className={'swatch ' + (i === 3 ? 'failed' : k.toLowerCase())} />
            {k}
          </span>
        ))}
        {data.pieces.some((p) => p.color === 'unknown') && (
          <span>Gray · unknown</span>
        )}
        <small>
          {grouped ? 'Numbers group shards' : '1 block = 1 shard'} · not
          capacity
        </small>
      </div>
      {peers && (
        <div className="peerlist">
          <h3>Gateway view · node1</h3>
          {data.nodes
            .filter((n) => n.id !== 'node1')
            .map((n) => (
              <div className="row" key={n.id}>
                <code>{n.id}</code>
                <span>{n.ip || 'No address reported'}</span>
                {n.status}
              </div>
            ))}
          <small>
            Only gateway membership is reported. Peer-to-peer links are unknown.
          </small>
        </div>
      )}
      {view && (
        <Sheet
          title={view.node.id + ' · ' + view.items.length + ' placements'}
          close={() => setView(null)}
        >
          <small>
            {view.node.ip || 'Absent from gateway view'} · {view.node.tier} ·{' '}
            {view.node.status}
          </small>
          {view.items.map((p) => (
            <button
              className="inspectrow"
              key={p.id}
              onClick={() => {
                select(p.file.key)
                setView(null)
                inspectFile(p.file)
              }}
            >
              <PieceInfo p={p} />
              <ChevronRight />
            </button>
          ))}
        </Sheet>
      )}
    </section>
  )
}
