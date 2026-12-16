import { useState, useRef, useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CloudUpload, SlidersHorizontal, Check, FileCheck2 } from 'lucide-react'
import { api } from '../../api/client'
import { useAuth } from '../../context/AuthContext'
import { label, kind, type FabricData, type Piece } from './model'
import { Sheet } from './Fabric'
const stages = [
  'File selected',
  'Encoding',
  'Shard generation',
  'Encryption',
  'Distribution',
  'Storage check',
]
function Replay({ pieces }: { pieces: Piece[] }) {
  const ref = useRef<HTMLDivElement>(null)
  const [stage, setStage] = useState(0)
  const [stripe, pickStripe] = useState(1)
  const stripes = [...new Set(pieces.map((p) => p.stripe))]
  useEffect(() => {
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
    if (reduced) {
      setStage(5)
      return
    }
    let current = 0
    const animations: Animation[] = []
    const timer = setInterval(() => {
      current++
      setStage(current)
      if (current === 4) {
        const dots = ref.current?.querySelectorAll('i')
        pieces
          .filter((p) => p.stripe === stripe)
          .forEach((p, i) => {
            const dot = dots?.[i]
            const target = Array.from(
              document.querySelectorAll<HTMLElement>('[data-node]'),
            ).find((n) => n.dataset.node === p.shard.nodeId)
            if (!dot || !target) return
            const a = dot.getBoundingClientRect(),
              b = target.getBoundingClientRect()
            animations.push(
              dot.animate(
                [
                  { transform: 'none' },
                  {
                    transform:
                      'translate(' +
                      (b.x + b.width / 2 - a.x) +
                      'px,' +
                      (b.y + b.height / 2 - a.y) +
                      'px)',
                    opacity: 0.25,
                  },
                ],
                { duration: 670, delay: i * 60, easing: 'ease-in-out' },
              ),
            )
          })
      }
      if (current === 5) clearInterval(timer)
    }, 950)
    return () => {
      clearInterval(timer)
      animations.forEach((a) => a.cancel())
    }
  }, [stripe])
  return (
    <div className="replay">
      <small>
        Illustrated replay ·{' '}
        {stripes.length > 1 ? (
          <select
            aria-label="Replay stripe"
            value={stripe}
            onChange={(e) => {
              setStage(0)
              pickStripe(Number(e.target.value))
            }}
          >
            {stripes.map((n) => (
              <option key={n} value={n!}>
                Stripe {n} / {stripes.length}
              </option>
            ))}
          </select>
        ) : (
          '1 stripe'
        )}
      </small>
      <div ref={ref} className="mini-stripe">
        {pieces
          .filter((p) => p.stripe === stripe)
          .map((p) => (
            <i className={p.type} key={p.id} title={p.shard.nodeId} />
          ))}
      </div>
      <b>
        {stage + 1} / 6 · {stages[stage]}
      </b>
      <small>
        {stage === 5
          ? 'Manifest confirmed · integrity checked on read'
          : 'Stored · ' + pieces.length + ' placements'}
      </small>
    </div>
  )
}
type Props = {
  data: FabricData
  policy: string
  choose: (s: string) => void
  refresh: () => Promise<FabricData | undefined>
  highlight: (s: string) => void
  notify: (s: string) => void
}
export function UploadPipeline({
  data,
  policy,
  choose,
  refresh,
  highlight,
  notify,
}: Props) {
  const { hasRole } = useAuth()
  const input = useRef<HTMLInputElement>(null)
  const [drag, setDrag] = useState(false),
    [options, setOptions] = useState(false)
  const [pool, setPool] = useState('default'),
    [tier, setTier] = useState('hot'),
    [key, setKey] = useState('')
  const [progress, setProgress] = useState<number | null>(null),
    [done, setDone] = useState<{ key: string; at: number } | null>(null)
  const { data: pools } = useQuery({
    queryKey: ['upload-pools'],
    queryFn: api.getPools,
  })
  const p = data.policies.find((p) => p.name === policy)
  const [transfer, setTransfer] = useState<AbortController>()
  const disabled =
    progress !== null ||
    !p ||
    p.requiredNodes > data.active ||
    !hasRole('writer')
  useEffect(() => {
    if (
      !done ||
      data.pieces.some((p) => p.file.key === done.key && (p.stripe || 0) > 1)
    )
      return
    const t = setTimeout(() => setDone(null), 7000)
    return () => clearTimeout(t)
  }, [done])
  async function upload(file?: File) {
    if (!file) return
    if (disabled) {
      notify('Choose an available policy and check write access.')
      return
    }
    if (file.name.includes('/') || key.includes('/')) {
      notify('Use a file name without slashes.')
      return
    }
    const name = key.trim() || file.name
    if (
      (data.files.some((f) => f.key === name) || data.files.length >= 100) &&
      !confirm(
        'This name may already exist. Store a new version of ' + name + '?',
      )
    )
      return
    setDone(null)
    const controller = new AbortController()
    setTransfer(controller)
    setProgress(0)
    try {
      const result = await api.uploadFile(
        file,
        { key: name, policy, pool, tier, signal:controller.signal, version:data.files.find(f=>f.key===name)?.version },
        setProgress,
      )
      const latest = await refresh()
      setKey('')
      if (
        !latest?.files.some((f) => f.key === result.key && f.cid === result.cid)
      ) {
        notify('Upload accepted. Refresh to see placement.')
        return
      }
      highlight(result.key)
      setDone({ key: result.key, at: Date.now() })
      notify('Stored ' + result.key + ' · ' + result.shards + ' shards')
    } catch (e) {
      notify(String(e))
    } finally {
      setTransfer(undefined)
      setProgress(null)
    }
  }
  const effective = data.policies.find((p) => p.name === policy)
  return (
    <section className="panel upload">
      <div className="row">
        <h2>Upload file</h2>
        {transfer && <button onClick={()=>transfer.abort()}>Cancel</button>}
        <button
          className="icon"
          aria-label="Upload settings"
          onClick={() => setOptions(true)}
        >
          <SlidersHorizontal size={17} />
        </button>
      </div>
      <input
        type="file"
        hidden
        ref={input}
        onChange={(e) => {
          void upload(e.target.files?.[0])
          e.target.value = ''
        }}
      />
      <div
        className={'drop ' + (drag ? 'drag' : '')}
        onDragOver={(e) => {
          e.preventDefault()
          setDrag(true)
        }}
        onDragLeave={() => setDrag(false)}
        onDrop={(e) => {
          e.preventDefault()
          setDrag(false)
          void upload(e.dataTransfer.files[0])
        }}
      >
        {progress !== null ? (
          <>
            <FileCheck2 />
            <b>
              {progress === 100
                ? 'Awaiting confirmation…'
                : 'Sending · ' + progress + '%'}
            </b>
            <progress value={progress} max={100} />
          </>
        ) : done ? (
          <>
            <Replay
              key={done.at}
              pieces={data.pieces.filter((p) => p.file.key === done.key)}
            />
            <button className="link" onClick={() => setDone(null)}>
              Upload another
            </button>
          </>
        ) : (
          <>
            <span className="upload-symbol">
              <CloudUpload size={30} />
            </span>
            <strong>
              {hasRole('writer') ? 'Drop a file here' : 'Read-only access'}
            </strong>
            <button
              className="primary"
              disabled={disabled}
              onClick={() => input.current?.click()}
            >
              Browse files
            </button>
          </>
        )}
      </div>
      <div className="policyselect">
        <label htmlFor="policy">Protection</label>
        <select
          id="policy"
          value={policy}
          disabled={pool !== 'default' || progress !== null}
          onChange={(e) => choose(e.target.value)}
        >
          {data.policies.map((p) => (
            <option
              key={p.name}
              value={p.name}
              disabled={p.requiredNodes > data.active}
            >
              {label(p.name)}
              {p.requiredNodes > data.active
                ? ' · needs ' + p.requiredNodes
                : ''}
            </option>
          ))}
        </select>
      </div>
      <div className="stripe-label">
        <div className="mini-stripe">
          {Array.from({ length: p?.totalShards || 0 }, (_, i) => (
            <i key={i} className={kind(p, i)} />
          ))}
        </div>
        {effective?.type === 'erasure'
          ? effective.dataShards +
            ' data + ' +
            effective.parityShards +
            ' parity'
          : p?.totalShards === 1
            ? '1 copy'
            : p?.totalShards + ' copies'}
        {pool !== 'default' && ' · ' + pool}
      </div>
      {options && (
        <Sheet title="Upload settings" close={() => setOptions(false)}>
          <label>
            Custom file name
            <input
              value={key}
              placeholder="Use original file name"
              onChange={(e) => setKey(e.target.value)}
            />
          </label>
          <label>
            Pool
            <select
              value={pool}
              onChange={(e) => {
                setPool(e.target.value)
                const p = pools?.find((p) => p.id === e.target.value)
                if (p) {
                  choose(p.protectionPolicy)
                  setTier(p.tier || 'hot')
                }
              }}
            >
              {pools?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            Storage tier
            <select value={tier} onChange={(e) => setTier(e.target.value)}>
              {['hot', 'warm', 'cold'].map((t) => (
                <option key={t}>{t}</option>
              ))}
            </select>
          </label>
          <button className="primary" onClick={() => setOptions(false)}>
            <Check size={16} />
            Done
          </button>
        </Sheet>
      )}
    </section>
  )
}
