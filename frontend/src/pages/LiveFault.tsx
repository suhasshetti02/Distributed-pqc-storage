import { useEffect, useState, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Activity, Play, Radio, Server, ShieldCheck } from 'lucide-react'
import { api, cluster, showcase, serverTime, type LabEvent } from '../api/client'
import { bytes, label, online, useFabric } from '../components/storage/model'
import './fault.css'

function describe(e: LabEvent) {
  const node = e.node || ''
  switch (e.kind) {
    case 'rebalanced': return 'Returned shard from spare'
    case 'placed': return 'Original manifest stored'
    case 'stopped': return node+' · Docker process stopped'
    case 'scheduled': return node+' · Recovery scheduled in '+(e.elapsed! / 1000)+' s'
    case 'due': return node+' · Countdown complete · '+e.elapsed+' ms waited'
    case 'cancelled': return node+' · Repair cancelled'
    case 'offline': return node + ' · Disconnect detected'
    case 'timeout': return node + ' missed heartbeats'
    case 'online': return node + ' reconnected'
    case 'activated': return node + ' promoted from standby'
    case 'start': return 'Repair scan started · ' + node
    case 'decode': return 'Verified inputs · ' + e.inputs?.map(i => '#'+i+' '+e.holders?.[i]).join(', ')
    case 'insufficient': return 'Insufficient verified shards'
    case 'stored': return 'Replacement stored and verified on ' + node
    case 'committed': return 'Repaired manifest committed'
    case 'verified': return 'Read verified · SHA-256 matched'
    case 'readFailed': return 'Read verification failed'
    case 'failed': return 'Repair failed'
    case 'partial': return 'Degraded after scan · ' + (e.elapsed ?? 0) + ' ms'
    case 'finished': return 'Repair scan completed · ' + (e.elapsed ?? 0) + ' ms'
    default: return e.kind
  }
}

function timeline(events: LabEvent[], key: string, cid: string, stripe: number) {
  const relevant = events.filter(e => !e.key || (e.key === key && e.cid === cid && (!e.stripe || e.stripe === stripe)))
  const beginning = relevant.map(e => e.kind).lastIndexOf('placed')
  const history = relevant.slice(Math.max(0, beginning))
  const jobs = new Set(history.filter(e => e.key && e.job).map(e => e.job))
  return history.filter(e => (e.key || beginning >= 0) && (!e.job || jobs.has(e.job)))
}

// Animate the recorded replacement from the decoder to the acknowledged slot.
function Arrival({label}:{label:string}) {
  const slot=useRef<HTMLSpanElement>(null)
  useEffect(()=>{
    const el=slot.current
    const origin=el?.closest('.fault')?.querySelector('.fault-channel')
    if (!el || !origin || matchMedia('(prefers-reduced-motion: reduce)').matches) return
    const from=origin.getBoundingClientRect(), to=el.getBoundingClientRect()
    const x=from.left+from.width/2-to.left-to.width/2
    const y=from.top-to.top
    const animation=el.animate([
      {transform:'translate('+x+'px,'+y+'px)',opacity:0.45},
      {transform:'translate(0,0)',opacity:1}
    ],{duration:900,easing:'ease-out'})
    return ()=>animation.cancel()
  },[])
  return <span ref={slot} className="incoming">{label}</span>
}

function Countdown({due}:{due:number}) {
  const [now, tick]=useState(serverTime)
  useEffect(()=>{
    const timer=window.setInterval(()=>tick(serverTime()),200)
    return ()=>window.clearInterval(timer)
  },[])
  const left=Math.ceil((due-now)/1000)
  return <strong className="demo-count" role="timer">{left>0 ?
    'Automatic recovery begins in '+left+' seconds' : 'Checking recovery status…'}</strong>
}

export function LiveFault({selectedFile=''}:{selectedFile?:string}) {
  const fabric = useFabric()
  const journal = useQuery({queryKey: ['lab-events'], queryFn: api.labEvents, refetchInterval: 5000})
  const [key, choose] = useState('')
  const [stripe, setStripe] = useState(1)
  const [replay, setReplay] = useState<{ events: LabEvent[]; index: number }>()
  const trial = cluster !== 'main'
  const run = useQuery({queryKey:['trial-run'], queryFn:()=>showcase?api.demo('status'):api.trial('status'), enabled:trial || showcase, refetchInterval:5000})
  const [preset, pick] = useState('')
  const [seconds, delay] = useState('')
  const [pending, setPending] = useState('')
  const [error, setError] = useState('')
  const [result, setResult] = useState<{key:string; expected:string; actual:string; elapsed:number}>()
  const failed = run.data?.phase==='failed' || run.data?.phase==='pending'
  const chosen = (failed ? run.data?.preset : preset) || run.data?.presets?.[0]
  useEffect(()=>{
    if (trial && sessionStorage.getItem('hydra_prepare')===cluster) {
      sessionStorage.removeItem('hydra_prepare')
      void operate('prepare')
    }
  },[])
  useEffect(()=>{if(showcase){choose(selectedFile);setStripe(1);setReplay(undefined)}},[selectedFile])
  const busy = !!pending || !!replay || !!run.data?.busy
  async function operate(action:'prepare'|'fail'|'restore'|'start',nodes='') {
    if(showcase && action==='fail' && !window.confirm('Stop '+[...nodes].map(n=>'node'+n).join(' and ')+' in the shared demo? All connected clients will see reduced protection.')) return
    setPending(action)
    setError('')
    setResult(undefined)
    try {
      const next = showcase ? await api.demo(action,nodes,run.data?.revision) :
        await api.trial(action as 'prepare'|'fail'|'restore',chosen,seconds)
      if(!showcase || action==='prepare') {
        choose(showcase ? '' : next.key ?? '')
        setStripe(1)
      }
    } catch(e) {
      setError(String(e))
    } finally {
      await Promise.all([run.refetch(),fabric.refetch(),journal.refetch()])
      setPending('')
    }
  }
  async function verify(name:string, expected:string) {
    setPending('read')
    setResult(undefined)
    setError('')
    try {
      const start = performance.now()
      const data = await api.downloadFile(name)
      const elapsed = Math.round(performance.now()-start)
      const digest = await crypto.subtle.digest('SHA-256',await data.arrayBuffer())
      const actual = Array.from(new Uint8Array(digest),n=>n.toString(16).padStart(2,'0')).join('')
      setResult({key:name, expected, actual, elapsed})
    } catch(e) {
      setError('Verification failed · '+String(e))
    } finally { setPending('') }
  }
  const selected = key || (showcase ? '' : run.data?.key)
  const target = fabric.data?.files.find(f=>f.key===selected) ?? fabric.data?.files[0]
  const prepared = target && target.key === run.data?.key && target.cid === run.data.sha
  const down = fabric.data?.nodes.filter(n=>!online(n) && /^node[2-5]$/.test(n.id)) ?? []
  const spare = fabric.data?.nodes.some(n=>n.id==='node6' && n.isSpare && online(n))
  const eligible = (fabric.data?.nodes ?? []).filter(n=>/^node[2-5]$/.test(n.id) && online(n) &&
    target?.policy==='rs-3-2' && target.shards.some(s=>s.nodeId===n.id && !s.corrupted))
  const canFail = !busy && !!spare && !!run.data?.revision && !run.isError && down.length<2
  const first = eligible.slice(0,2).map(n=>n.id.slice(-1))
  const controls = (trial || showcase) && <section className="fault trial-bar">
    {showcase ? <div className="fault-tools">
      <button disabled={busy || !!down.length} onClick={()=>operate('prepare')}>Prepare Demo</button>
      <button className="red" disabled={!canFail || !first.length || !!down.length} onClick={()=>operate('fail',first[0])}>Fail One Node</button>
      <button className="red" disabled={!canFail || first.length<2 || !!down.length} onClick={()=>operate('fail',first.join(''))}>Fail Two Nodes</button>
      <button disabled={busy || !target} onClick={()=>target && verify(target.key,prepared ? run.data!.sha! : target.cid)}>Verify File Retrieval</button>
      <button disabled={busy || !down.length} onClick={()=>operate('restore')}>Restore Nodes</button>
      <small role="status">{pending ? 'Running · '+pending : run.data?.busy ? 'Operation in progress' : !target ? 'Upload a file or prepare a demo' :
        down.length ? down.map(n=>n.id).join(', ')+' offline' : !spare ? 'Prepare Demo to rearm node6' : '20 s recovery delay'}</small>
    </div> : <>
    <div className="fault-tools">
      <b>{cluster==='one'?'Trial One':'Trial Two'} · Isolated</b>
      <select aria-label="Failure targets" value={chosen ?? ''} disabled={busy || failed} onChange={e=>pick(e.target.value)}>
        {run.data?.presets?.map(id=><option key={id} value={id}>{[...id].map(n=>'node'+n).join(' + ')}</option>)}
      </select>
      <select aria-label="Recovery delay" value={failed ? String(run.data?.seconds ?? '') : seconds} disabled={busy || failed} onChange={e=>delay(e.target.value)}>
        <option value="">Server default</option>
        {Array.from({length:16},(_,i)=><option key={i} value={i+15}>{i+15} seconds</option>)}
      </select>
      <button disabled={busy || failed} onClick={()=>operate('prepare')}>Prepare Demo</button>
      <button className="red" disabled={busy || !chosen || !prepared || run.data?.phase!=='ready'} onClick={()=>operate('fail')}>
        {cluster==='one'?'Fail One Node':'Fail Two Nodes'}
      </button>
      <button disabled={busy || !target} onClick={()=>target && verify(target.key,prepared ? run.data!.sha! : target.cid)}>Verify File Retrieval</button>
      <button disabled={busy} onClick={()=>operate('restore')}>Restore Nodes</button>
      <small role="status">{pending ? 'Running · '+pending : run.data?.busy ? 'Operation in progress' :
        run.data?.phase==='failed' ? 'Failure injected' : run.data?.phase==='restored' ? 'Nodes restored' :
        prepared && run.data?.phase==='ready' ? 'Baseline verified' : 'Prepare a test object'}</small>
    </div>
    </>}
    {(error || run.isError) && <p role="alert" className="red">{error || 'Controller unavailable'}</p>}
    {!replay && result && result.key===target?.key && <div role="status">
      <b className={result.actual===result.expected?'jade':'red'}>Retrieved in {result.elapsed} ms · SHA-256 {result.actual===result.expected?'matched':'mismatch'}</b>
      <code>Expected {result.expected}</code><code>Actual &nbsp; {result.actual}</code>
    </div>}
  </section>
  useEffect(() => {
    if (!replay) return
    const timer = window.setTimeout(() => {
      setReplay(replay.index + 1 < replay.events.length ? { ...replay, index: replay.index + 1 } : undefined)
    }, 1650)
    return () => window.clearTimeout(timer)
  }, [replay])
  if (fabric.isError || journal.isError) return <>{controls}<p role="alert">Live telemetry unavailable. Check the isolated gateway.</p></>
  if (!fabric.data || !journal.data) return <p>Reading manifests…</p>
  const { files, nodes, policies } = fabric.data
  const file = target
  if (!file) return trial || showcase ? controls : <Link className="text-cyan-400" to="/objects">Upload a disposable RS 3+2 file in Files to begin →</Link>
  const policy = policies.find(p => p.name === file.policy)
  if (!policy) return <p>Unrecognized protection policy</p>
  const width = policy.totalShards
  const count = Math.ceil(file.shards.length / width)
  const number = Math.min(stripe, count)
  const history = timeline(journal.data, file.key, file.cid, number)
  const awaiting = new Map<string,number>()
  for (const event of journal.data) {
    if (!event.node) continue
    if (event.kind==='scheduled' && event.due) awaiting.set(event.node,Date.parse(event.due))
    if (['due','cancelled','online'].includes(event.kind)) awaiting.delete(event.node)
  }
  const deadline = Math.max(0,...awaiting.values())
  const shown = replay ? replay.events.slice(0, replay.index + 1) : history
  const last = shown.at(-1)
  const original = history.find(e => e.kind === 'placed')
  const current = file.shards.slice((number-1)*width,number*width).map(s => s.nodeId)
  const holders = replay ? shown.filter(e => e.holders).at(-1)?.holders ?? current : current
  const connected = new Set(nodes.filter(online).map(n => n.id))
  const up = new Set(connected)
  if (replay) {
    for (const e of shown) {
      if (e.online) {
        up.clear()
        e.online.forEach(n => up.add(n))
      }
      if (e.node && ['offline','timeout'].includes(e.kind)) up.delete(e.node)
      if (e.node && e.kind === 'online') up.add(e.node)
    }
  }
  const active = last?.kind === 'decode' || last?.kind === 'stored'
  const decode = active ? shown.filter(e => e.kind === 'decode').at(-1) : undefined
  const missing = decode?.missing ?? (last?.kind === 'insufficient' ? last.missing : [])
  const valid = (node:string, i:number) => up.has(node) && !missing?.includes(i) && (replay || !file.shards[(number-1)*width+i]?.corrupted)
  const available = holders.filter(valid).length
  const margin = available - policy.dataShards
  const verification = shown.filter(e => ['verified','readFailed'].includes(e.kind)).at(-1)
  const job = shown.filter(e => ['finished','partial','failed'].includes(e.kind)).at(-1)
  const tag = (i: number) => policy.type === 'replication' ? 'R'+(i+1) : i < policy.dataShards ? 'D'+(i+1) : 'P'+(i-policy.dataShards+1)
  const stops:LabEvent[] = prepared || showcase ? Object.entries(run.data?.stopped ?? {}).map(([node,at])=>({node,at,kind:'stopped'})) : []
  const scheduled = shown.filter(e=>e.kind==='scheduled').at(-1)?.elapsed
  const entries = [...shown,...stops.filter(e=>!replay || Date.parse(e.at)<=Date.parse(last!.at))].sort((a,b)=>Date.parse(b.at)-Date.parse(a.at))
  const affected = files.filter(f => f.shards.some(s => !connected.has(s.nodeId)))
  return <section className="fault">
    {controls}
    <div className="fault-tools">
      <b className={replay ? 'amber' : ''}><Radio size={16}/>{replay ? 'Recorded replay' : showcase ? 'Live · shared storage' : 'Live · isolated cluster'}</b>
      <select aria-label="Test object" value={file.key} disabled={busy} onChange={e => { setResult(undefined); setError(''); choose(e.target.value); setStripe(1) }}>
        {files.map(f => <option key={f.key} value={f.key}>{f.key}</option>)}
      </select>
      {count > 1 && <select aria-label="Stripe" value={number} disabled={!!replay} onChange={e => setStripe(Number(e.target.value))}>
        {Array.from({length:count},(_,i) => <option value={i+1} key={i}>Stripe {i+1}</option>)}
      </select>}
      <button disabled={!!pending || (!replay && (!original || !history.some(e=>e.kind==='decode')))} onClick={() => {
        choose(file.key)
        setReplay(replay ? undefined : {events:history.filter(e=>e.kind!=='verified' && e.kind!=='readFailed'),index:0})
      }}><Play size={14}/>{replay ? 'Return to live' : 'Replay Recovery'}</button>
    </div>
    {!replay && deadline>0 && <Countdown due={deadline}/>}
    <div className="fault-stats">
      <div>Protection<strong>{label(policy.name)}</strong></div>
      <div>Stripe {number} · {width-available} unavailable<strong>{available} / {width}</strong></div>
      <div>Remaining tolerance<strong>{Math.max(0,margin)} {margin === 1 ? 'shard' : 'shards'}</strong></div>
      <div>Stripe status<strong className={margin < 0 ? 'red' : available < width ? 'amber' : 'jade'}>
        {margin < 0 ? 'Unavailable' : available < width ? 'Degraded · Recoverable' : 'Full placement'}
      </strong></div>
    </div>
    <small>{up.size} / {nodes.length} nodes online · Reachable indices {holders.flatMap((n,i)=>valid(n,i)?['#'+i+' '+tag(i)]:[]).join(' · ') || 'none'}</small>
    <div className={'fault-racks ' + (active ? 'routing' : '')}>
      {nodes.map(n => {
        const id = n.id
        const i = holders.indexOf(id)
        const offline = !up.has(id)
        const source = last?.kind === 'decode' && decode?.inputs?.includes(i)
        const arriving = last?.kind === 'stored' && last.node === id
        const standby = replay ? id === 'node6' && !shown.some(e => e.kind === 'activated') && i < 0 : n.isSpare
        const state = offline ? 'Offline' : arriving ? 'Stored' : source ? 'Input' : standby ? 'Standby' : id === 'node6' ? 'Active spare' : 'Online'
        return <div key={id} className={'fault-rack '+(offline?'lost':arriving?'arrival':source?'source':standby?'standby':'')}>
          <b><Server size={16}/>{id}</b><small>{state}</small>
          {showcase && !replay && <small>{id==='node1'?'Gateway':standby?'Standby':'Active'} · {run.data?.usage?.[id]!==undefined ? bytes(run.data.usage[id])+(offline?' last seen':' on disk') : 'Measuring…'}</small>}
          <div style={{gridTemplateColumns:'repeat('+Math.min(5,width)+',minmax(0,1fr))'}}>{Array.from({length:width},(_,index) =>
            arriving && last?.missing?.includes(index) ? <Arrival key={index} label={tag(index)}/> :
            <span key={index} className={i !== index ? '' : !valid(id,index) ? 'bad' : tag(index).startsWith('P') ? 'parity-cell' : 'data-cell'}>
              {index === i ? tag(index) : ''}
            </span>)}</div>
          <small>Initial · {original?.holders ? original.holders.includes(id) ? tag(original.holders.indexOf(id)) : '—' : 'unknown'}</small>
          {showcase && !replay && <>
            <small>{offline ? (deadline ? 'Waiting for repair' : i<0?'Shard moved':'Unavailable') :
              standby ? 'Ready for recovery' : i>=0 && original?.holders && original.holders[i]!==id ? 'Replacement verified' : 'Connected'}</small>
            {/^node[2-5]$/.test(id) &&
              <button className="node-toggle" disabled={busy || (!offline && (!canFail || !eligible.some(item=>item.id===id)))}
                onClick={()=>operate(offline?'start':'fail',id.slice(-1))}>{offline?'Start Node':'Stop Node'}</button>}
          </>}
          {(source || arriving) && <i className="fault-path" aria-hidden="true" />}
        </div>
      })}
    </div>
    <div className={'fault-channel '+(active?'running':'')} key={last?.at}>
      <Activity size={20}/>{last?.kind === 'decode' ? 'Reconstructing · ' : ''}{last ? describe(last) : 'Waiting for recorded events'}
    </div>
    {!replay && affected.length>0 && <p className="amber">Affected objects · {affected.length} · {affected.slice(0,2).map(f=>f.key).join(', ')}{affected.length>2?' …':''}</p>}
    <div className="fault-bottom">
      <article><h2>Recovery timeline</h2>
        <ol>{entries.map((e,i)=><li key={e.at+i}>
          <time title={e.at}>{new Date(e.at).toLocaleTimeString('en-GB')}.{e.at.slice(20,23).replace('Z','').padEnd(3,'0')}</time>{describe(e)}
        </li>)}</ol>
      </article>
      <article><h2><ShieldCheck size={18}/> Object integrity</h2>
        <p>{verification ? describe(verification) : 'Download the object to verify its contents.'}</p>
        <small>Original SHA-256</small><code>{file.cid}</code>
        <p>Scheduled delay · {scheduled ? scheduled / 1000+' s' : '—'}</p>
        <p>Last repair scan · {job ? (job.elapsed ?? 0)+' ms' : 'No completed scan'}</p>
        <small>Cyan · data &nbsp; Violet · parity &nbsp; Red · unavailable</small>
        <p>Reachability reflects the manifest and peer state. A verified read checks the whole file.</p>
      </article>
    </div>
  </section>
}
