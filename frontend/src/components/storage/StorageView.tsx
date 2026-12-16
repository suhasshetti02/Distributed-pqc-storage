import { useState, useEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  RefreshCw,
  Files,
  HardDrive,
  Server,
  ChartPie,
  Download,
  Trash2,
  FileText,
  ArrowUpRight,
  Search,
  Network,
  FolderOpen,
  X,
} from 'lucide-react'
import { api } from '../../api/client'
import { useAuth } from '../../context/AuthContext'
import type { FileRecord } from '../../types'
import { StorageFabric, PieceInfo, Sheet } from './Fabric'
import { LiveFault } from '../../pages/LiveFault'
import { cluster, showcase } from '../../api/client'
import { UploadPipeline } from './UploadPipeline'
import { useFabric, bytes, label, online, type FabricData } from './model'
function FileInspector({
  file,
  data,
  close,
  focus,
}: {
  file: FileRecord
  data: FabricData
  close: () => void
  focus: () => void
}) {
  const pieces = data.pieces.filter((p) => p.file.key === file.key),
    p = data.policies.find((p) => p.name === file.policy)
  const bad = pieces.filter((p) => p.color === 'failed').length
  const stripes = [...new Set(pieces.map((p) => p.stripe))]
  const [stripe, set] = useState(stripes[0])
  const danger =
    p &&
    stripes.some(
      (n) =>
        pieces.filter((piece) => piece.stripe === n && piece.color !== 'failed')
          .length < p.dataShards,
    )
  return (
    <Sheet title={file.key} close={close}>
      <small>SHA-256 content hash</small>
      <code>{file.cid}</code>
      <dl>
        {Object.entries({
          Original: bytes(file.originalSize),
          'Protected estimate': pieces.every((s) => s.size !== null)
            ? bytes(pieces.reduce((sum, s) => sum + s.size!, 0))
            : 'Unavailable',
          Policy: label(file.policy),
          Placement:
            !p || !pieces.length
              ? 'Unknown'
              : danger
                ? 'Below threshold'
                : bad
                  ? 'Degraded'
                  : p.failureTolerance + ' node tolerance',
          Encryption: 'AES-256-GCM',
          Version: 'v' + file.version,
          'Pool / tier': file.poolId + ' / ' + file.tier,
          Integrity: 'Checked on download',
        }).map(([k, v]) => (
          <div className="row" key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      <button className="primary" onClick={focus}>
        <Network size={16} />
        Highlight in fabric
      </button>
      <div className="row">
        <h3>Shard placement</h3>
        {stripes.length > 1 && (
          <select
            aria-label="Stripe"
            value={stripe || 1}
            onChange={(e) => set(+e.target.value)}
          >
            {stripes.map((n) => (
              <option key={n} value={n!}>
                Stripe {n} of {stripes.length}
              </option>
            ))}
          </select>
        )}
      </div>
      {pieces
        .filter((p) => p.stripe === stripe)
        .map((p) => (
          <PieceInfo p={p} key={p.id} />
        ))}
    </Sheet>
  )
}
function Comparison({ data, policy }: { data: FabricData; policy: string }) {
  const rs =
    data.policies.find((p) => p.name === policy && p.type === 'erasure') ||
    data.policies.find((p) => p.name === 'rs-3-2')
  if (!rs) return null
  const ratio = rs.totalShards / rs.dataShards
  return (
    <section className="panel comparison">
      <h2>Storage overhead</h2>
      <small>Raw space for 1 GiB · before encryption</small>
      {[
        [label(rs.name), ratio],
        ['Triple replication', 3],
      ].map(([name, n]) => (
        <div key={name}>
          <div className="row">
            <span>{name}</span>
            <code>{Number(n).toFixed(2)} GiB</code>
          </div>
          <div className="track">
            <i style={{ width: (Number(n) / 3) * 100 + '%' }} />
          </div>
        </div>
      ))}
      <strong>
        {Math.round((1 - ratio / 3) * 100)}% less space with {label(rs.name)}
      </strong>
    </section>
  )
}
export function StorageView({
  mode,
}: {
  mode: 'overview' | 'files' | 'fabric'
}) {
  const { data, error, refetch, isFetching, dataUpdatedAt } = useFabric()
  const { hasRole } = useAuth()
  const [params, setParams] = useSearchParams()
  const selected = params.get('file') || ''
  const select = (s: string) =>
    setParams(s ? { file: s } : {}, { replace: true })
  const [policy, choose] = useState('rs-3-2'),
    [query, search] = useState(''),
    [inspect, setInspect] = useState(''),
    [notice, setNotice] = useState(''),
    [arriving, setArrival] = useState(false)
  const [checked, setChecked] = useState<string[]>([])
  const overview = mode === 'overview',
    files = mode === 'files'
  useEffect(() => {
    if (!notice) return
    const t = setTimeout(() => setNotice(''), 4800)
    return () => clearTimeout(t)
  }, [notice])
  useEffect(() => {
    if (!arriving) return
    const t = setTimeout(() => setArrival(false), 6500)
    return () => clearTimeout(t)
  }, [arriving])
  async function download(f: FileRecord) {
    try {
      const blob = await api.downloadFile(f.key)
      if (blob.size !== f.originalSize) throw Error('Length mismatch')
      const a = document.createElement('a')
      a.href = URL.createObjectURL(blob)
      a.download = f.key
      a.click()
      setTimeout(() => URL.revokeObjectURL(a.href), 30000)
      setChecked((old) => [...old, f.cid])
      setNotice('Download verified by gateway')
    } catch (e) {
      setNotice(String(e))
    }
  }
  async function remove(f: FileRecord) {
    if (!confirm('Delete ' + f.key + ' from active storage?')) return
    try {
      await api.deleteFile(f.key, f.version)
      if (selected === f.key) select('')
      await refetch()
      setNotice('Deleted ' + f.key)
    } catch (e) {
      setNotice(String(e))
    }
  }
  if (!data)
    return (
      <div className="panel">
        {error ? (
          <button onClick={() => refetch()}>
            Unable to read storage · Retry
          </button>
        ) : (
          'Reading storage…'
        )}
      </div>
    )
  const p = data.policies.find((p) => p.name === policy)
  const current = data.files.find((f) => f.key === inspect)
  const rows = overview
    ? data.files.slice(0, 4)
    : data.files.filter((f) =>
        f.key.toLowerCase().includes(query.toLowerCase()),
      )
  const fabric = overview && (showcase || cluster!=='main') ? (
    <section className="panel demo-fabric">
      <div className="row"><h2>Storage fabric</h2><Link className="link" to="/topology">All placements →</Link></div>
      <LiveFault selectedFile={selected} />
      {showcase && !data.files.length && <StorageFabric data={data} selected="" select={select} inspectFile={f=>setInspect(f.key)} />}
    </section>
  ) : (
    <StorageFabric
      data={data}
      selected={selected}
      select={select}
      arriving={arriving}
      inspectFile={(f) => setInspect(f.key)}
      expanded={!overview}
    />
  )
  const upload = (
    <UploadPipeline
      data={data}
      policy={policy}
      choose={choose}
      notify={setNotice}
      highlight={(key) => {
        select(key)
        setArrival(true)
      }}
      refresh={async () => (await refetch()).data}
    />
  )
  const table = (
    <section className="panel filepanel">
      <div className="row">
        <h2>{overview ? 'Recent files' : 'Files · ' + rows.length}</h2>
        {overview ? (
          <Link
            to={'/objects?file=' + encodeURIComponent(selected)}
            className="link"
          >
            View all <ArrowUpRight size={15} />
          </Link>
        ) : (
          <label className="search">
            <Search size={16} />
            <input
              placeholder="Search files"
              value={query}
              onChange={(e) => search(e.target.value)}
            />
          </label>
        )}
      </div>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {[
                'File name',
                'Size',
                'Protection',
                'Uploaded',
                ...(!overview ? ['Integrity'] : []),
                'Actions',
              ].map((k) => (
                <th key={k}>{k}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((f) => {
              const damaged = data.pieces.some(
                (p) => p.file.key === f.key && p.color === 'failed',
              )
              return (
                <tr
                  key={f.key}
                  className={selected === f.key ? 'highlight' : ''}
                >
                  <td>
                    <button
                      className="filename"
                      onClick={() => {
                        select(f.key)
                        setInspect(f.key)
                      }}
                    >
                      <FileText size={17} />
                      <span>
                        {f.key}
                        {files && (
                          <small>
                            {f.key.includes('.')
                              ? f.key.split('.').pop()?.toUpperCase()
                              : 'File'}
                          </small>
                        )}
                      </span>
                    </button>
                  </td>
                  <td>{bytes(f.originalSize)}</td>
                  <td>
                    <span className="tag">{label(f.policy)}</span>
                  </td>
                  <td title={new Date(f.createdAt).toLocaleString()}>
                    {new Date(f.createdAt).toLocaleDateString('en-GB', {
                      day: 'numeric',
                      month: 'short',
                      year: 'numeric',
                    })}
                  </td>
                  {files && (
                    <td>
                      {damaged
                        ? 'Check shards'
                        : checked.includes(f.cid)
                          ? 'Verified on read'
                          : 'Checked on read'}
                    </td>
                  )}
                  <td>
                    <div className="actions">
                      <button
                        title="Highlight shards"
                        className="icon"
                        onClick={() => select(selected === f.key ? '' : f.key)}
                      >
                        <Network />
                      </button>
                      <button
                        className="icon"
                        title="Download"
                        onClick={() => download(f)}
                      >
                        <Download />
                      </button>
                      {cluster === 'main' && hasRole('writer') && (
                        <button
                          className="icon danger"
                          title="Delete"
                          onClick={() => remove(f)}
                        >
                          <Trash2 />
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {!rows.length && (
        <div className="empty">
          <FolderOpen />
          {query ? 'No matching files' : 'Your files will appear here'}
        </div>
      )}
    </section>
  )
  return (
    <div className="storage">
      <div className="row titlebar">
        <h1>{overview ? 'Overview' : files ? 'My Files' : 'Storage Fabric'}</h1>
        <button className="link refresh" onClick={() => refetch()}>
          <RefreshCw size={14} className={isFetching ? 'animate-spin' : ''} />
          {error
            ? 'Refresh failed · retry'
            : 'Updated ' + new Date(dataUpdatedAt).toLocaleTimeString()}
        </button>
      </div>
      {data.files.length >= 100 && (
        <p>
          Showing the latest 100 files. Sizes and colored blocks cover this list
          only. Node totals cover all active files.
        </p>
      )}
      {overview && (
        <div className="stats panel">
          {(
            [
              [Files, 'Stored files', data.files.length, ''],
              [
                HardDrive,
                'Storage used',
                bytes(data.logical),
                'logical · ' +
                  (data.physical === null
                    ? 'unknown'
                    : '≈ ' + bytes(data.physical)) +
                  ' physical est.',
              ],
              [
                Server,
                'Storage nodes',
                data.active,
                'active · ' +
                  data.nodes.filter((n) => online(n) && n.isSpare).length +
                  ' standby',
              ],
              [
                ChartPie,
                'Policy efficiency',
                p ? Math.round(p.efficiency * 100) + '%' : '—',
                label(policy),
              ],
            ] as const
          ).map(([Icon, title, value, suffix]) => (
            <div key={title}>
              <span>
                <Icon size={16} />
                {title}
              </span>
              <div>
                <b key={value}>{value}</b>
                <small>{suffix}</small>
              </div>
            </div>
          ))}
        </div>
      )}
      {overview ? (
        <>
          {showcase ? fabric : <div className={cluster === 'main' ? 'split' : ''}>
            {cluster === 'main' && upload}
            {fabric}
          </div>}
          <div className="split lower">
            {table}
            {showcase ? upload : <Comparison policy={policy} data={data} />}
          </div>
        </>
      ) : files ? (
        <>
          <div className={cluster === 'main' ? 'split' : ''}>
            {cluster === 'main' && upload}
            {table}
          </div>
          {(selected || arriving) && fabric}
        </>
      ) : (
        fabric
      )}
      {current && (
        <FileInspector
          data={data}
          file={current}
          close={() => setInspect('')}
          focus={() => {
            select(current.key)
            setInspect('')
            requestAnimationFrame(() =>
              document
                .querySelector('.fabric')
                ?.scrollIntoView({ block: 'nearest' }),
            )
          }}
        />
      )}
      {notice && (
        <button className="toast" role="status" onClick={() => setNotice('')}>
          {notice}
          <X size={15} />
        </button>
      )}
    </div>
  )
}
