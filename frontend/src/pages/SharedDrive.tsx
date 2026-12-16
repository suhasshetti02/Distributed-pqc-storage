import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowDownToLine, ArrowUpFromLine, ArrowUpDown, CheckCircle2, Clock3,
  CloudUpload, File, FileArchive, FileAudio, FileImage, FileSpreadsheet,
  FileText, FileVideo, FolderOpen, Info, LogOut, Search, ShieldCheck, Trash2, X,
} from 'lucide-react'
import { api, type SharedFile } from '../api/client'
import { useAuth } from '../context/AuthContext'
import { bytes } from '../components/storage/model'
import './SharedDrive.css'

const views = [
  { name: 'Files', icon: FolderOpen },
  { name: 'Recent', icon: Clock3 },
  { name: 'Transfers', icon: ArrowUpDown },
]
type Transfer = { id: number; name: string; progress?: number; cancel?: AbortController }
const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

function FileIcon({ name }: { name: string }) {
  const types = [
    { pattern: /\.(png|jpe?g|webp|gif|heic)$/i, icon: FileImage, color: '#ba9afa' },
    { pattern: /\.(csv|xlsx?|ods)$/i, icon: FileSpreadsheet, color: '#43e3ae' },
    { pattern: /\.pdf$/i, icon: FileText, color: '#ff8682' },
    { pattern: /\.(mp4|mov|mkv|webm)$/i, icon: FileVideo, color: '#eb92d5' },
    { pattern: /\.(mp3|wav|flac)$/i, icon: FileAudio, color: '#8f9fff' },
    { pattern: /\.(zip|gz|rar|7z)$/i, icon: FileArchive, color: '#ffbf69' },
    { pattern: /\.(docx?|txt|md|json)$/i, icon: FileText, color: '#75baff' },
  ]
  const { icon: Icon, color } = types.find(t => t.pattern.test(name)) ?? { icon: File, color: '#a8b2c2' }
  return <span className="drive-icon" style={{ color, background: color + '18' }}><Icon size={21} /></span>
}

function protection(policy: string) {
  const [, data, spare] = /^rs-(\d+)-(\d+)$/.exec(policy) ?? []
  if (data) return data + ' data parts and ' + spare + ' recovery parts per stripe'
  if (policy === 'single') return 'One copy'
  return policy.replace('replication-', '') + ' copies'
}

function Details({ file, close, download }: {
  file: SharedFile; close: () => void; download: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [preview, setPreview] = useState('')
  const [error, setError] = useState(false)
  const canPreview = /\.(png|jpe?g|gif|webp)$/i.test(file.key) && file.originalSize <= 8 * 1024 * 1024
  useEffect(() => {
    dialog.current?.showModal()
    if (!canPreview) return
    let stopped = false
    let url = ''
    api.downloadFile(file.key, file.cid).then(blob => {
      if (!stopped) {
        url = URL.createObjectURL(blob)
        setPreview(url)
      }
    }).catch(() => { if (!stopped) setError(true) })
    return () => {
      stopped = true
      if (url) URL.revokeObjectURL(url)
    }
  }, [file, canPreview])
  return (
    <dialog ref={dialog} className="drive-details" onClose={close} aria-label="File details">
      <header><FileIcon name={file.key} /><h2>{file.key}</h2>
        <button aria-label="Close details" onClick={close}><X /></button></header>
      {preview && !error && <img src={preview} alt={file.key} onError={() => setError(true)} />}
      {error && <p>Preview unavailable</p>}
      <dl>
        <dt>Size</dt><dd>{bytes(file.originalSize)}</dd>
        <dt>Uploaded</dt><dd>{new Date(file.createdAt).toLocaleString()}</dd>
        <dt>Version</dt><dd>{file.version}</dd>
        <dt>Availability</dt><dd>{file.availability ?? 'Unknown'}</dd>
        <dt>Protection</dt><dd>{protection(file.policy)}</dd>
      </dl>
      <p><ShieldCheck size={18} /> Integrity checked on every download</p>
      <details><summary>SHA-256 fingerprint</summary><code>{file.cid}</code></details>
      <button className="drive-primary" onClick={() => { close(); download() }}>
        <ArrowDownToLine size={17} /> Download
      </button>
    </dialog>
  )
}

export function SharedDrive() {
  const { user, logout } = useAuth()
  const writer = user?.role === 'writer'
  const [view, setView] = useState('Files')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<SharedFile>()
  const [drag, setDrag] = useState(false)
  const [transfers, setTransfers] = useState<Transfer[]>([])
  const [message, setMessage] = useState('')
  const [failure, setFailure] = useState('')
  const picker = useRef<HTMLInputElement>(null)
  const sequence = useRef(0)
  const cache = useQueryClient()
  const { data: files = [], isPending, isError, refetch } = useQuery({
    queryKey: ['shared-files'], queryFn: api.sharedFiles, refetchInterval: 15000,
  })
  useEffect(() => api.subscribeEvents(() => {
    void cache.invalidateQueries({ queryKey: ['shared-files'] })
  }), [cache])
  useEffect(() => {
    if (!message) return
    const timer = window.setTimeout(() => setMessage(''), 4500)
    return () => clearTimeout(timer)
  }, [message])

  function finish(id: number) {
    setTransfers(items => items.filter(item => item.id !== id))
  }

  async function upload(file: File) {
    if (!writer || isPending || isError) return
    const previous = files.find(f => f.key === file.name)
    if (previous && !confirm('Save a new shared version of ' + file.name + '?')) return
    const id = ++sequence.current
    const cancel = new AbortController()
    setTransfers(items => [...items, { id, name: file.name, progress: 0, cancel }])
    try {
      await api.uploadFile(file, { version: previous?.version, signal: cancel.signal }, progress => {
        setTransfers(items => items.map(t => t.id === id ? { ...t, progress } : t))
      })
      setMessage('Uploaded ' + file.name)
    } catch (error) {
      setFailure(file.name + ' · ' + (error instanceof Error ? error.message : 'Upload failed'))
    } finally {
      finish(id)
      void refetch()
    }
  }

  async function download(file: SharedFile) {
    const id = ++sequence.current
    setTransfers(items => [...items, { id, name: file.key }])
    try {
      const blob = await api.downloadFile(file.key, file.cid)
      const link = document.createElement('a')
      link.href = URL.createObjectURL(blob)
      link.download = file.key
      link.click()
      window.setTimeout(() => URL.revokeObjectURL(link.href), 30000)
      setMessage('Download ready · ' + file.key)
    } catch (error) {
      setFailure(error instanceof Error ? error.message : 'Download failed')
    } finally {
      finish(id)
    }
  }

  async function remove(file: SharedFile) {
    if (!writer || !confirm('Delete ' + file.key + ' from shared storage for everyone?')) return
    try {
      await api.deleteFile(file.key, file.version)
      setMessage('Deleted ' + file.key)
    } catch (error) {
      setFailure(error instanceof Error ? error.message : 'Delete failed')
    } finally {
      void refetch()
    }
  }

  const rows = files.filter(f => f.key.toLowerCase().includes(query.trim().toLowerCase()))
    .sort((a, b) => view === 'Recent'
      ? Date.parse(b.createdAt) - Date.parse(a.createdAt)
      : a.key.localeCompare(b.key, undefined, { numeric: true }))
  const visible = view === 'Recent' ? rows.slice(0, 20) : rows
  const transferring = view === 'Transfers'
  return (
    <div className="drive">
      <aside>
        <div className="wordmark"><img src="/hydra.svg" width="34" alt="" />Hydra<span>PQC</span></div>
        <nav aria-label="Shared storage">
          {views.map(({ name, icon: Icon }) => (
            <button key={name} aria-current={view === name ? 'page' : undefined}
              onClick={() => { setView(name); setQuery('') }}>
              <Icon size={18} />{name}
              {name === 'Transfers' && transfers.length > 0 && <b>{transfers.length}</b>}
            </button>
          ))}
        </nav>
        <div className="drive-account">
          <span>{user?.username.slice(0, 2).toUpperCase()}</span>
          <div>{user?.username}<small>{writer ? 'Writer' : 'Read only'}</small></div>
          <button title="Sign out" aria-label="Sign out" onClick={logout}><LogOut size={18} /></button>
        </div>
      </aside>
      <main>
        <header>
          <h1>{view === 'Files' ? 'Shared files' : transferring ? 'Active transfers' : 'Recent files'}</h1>
          {!transferring && <label><Search size={18} /><input type="search" placeholder="Search shared files" aria-label="Search shared files"
            value={query} onChange={e => setQuery(e.target.value)} /></label>}
          {writer && <>
            <input ref={picker} type="file" multiple hidden onChange={e => {
              Array.from(e.target.files ?? []).forEach(upload)
              e.target.value = ''
            }} />
            <button className="drive-primary" disabled={isPending || isError} onClick={() => picker.current?.click()}>
              <ArrowUpFromLine size={17} />Upload
            </button>
          </>}
        </header>
        {failure && <div role="alert">{failure}<button aria-label="Dismiss" onClick={() => setFailure('')}><X size={16} /></button></div>}
        {writer && view === 'Files' && <button className={'drive-drop' + (drag ? ' hovering' : '')}
          disabled={isPending || isError} onClick={() => picker.current?.click()}
          onDragOver={e => { e.preventDefault(); setDrag(true) }}
          onDragLeave={() => setDrag(false)}
          onDrop={e => { e.preventDefault(); setDrag(false); Array.from(e.dataTransfer.files).forEach(upload) }}>
          <CloudUpload size={30} /><span>Drop files here or <strong>browse</strong></span>
        </button>}
        {transfers.map(t => <div className="drive-transfer" key={t.id}>
          <FileIcon name={t.name} /><div>{t.name}
            <progress max={100} value={t.progress} />
          </div>
          <small>{t.progress === undefined ? 'Downloading' : t.progress === 100 ? 'Saving…' : t.progress + '%'}</small>
          {t.cancel && <button aria-label="Cancel upload" onClick={() => t.cancel?.abort()}><X size={18} /></button>}
        </div>)}
        {transferring && !transfers.length && <div className="drive-empty"><ArrowUpDown />No active transfers</div>}
        {!transferring && <section aria-label="Shared files">
          <div className="drive-row drive-head">
            <span>Name</span><span>Uploaded</span><span>Size</span><span>{visible.length} {visible.length === 1 ? 'file' : 'files'}</span>
          </div>
          {isError ? <button className="drive-empty" onClick={() => refetch()}>Couldn’t load files. Retry</button>
            : isPending ? <p className="drive-empty">Loading files…</p>
            : !visible.length && <div className="drive-empty"><FolderOpen size={36} />
              {query ? 'No files match this search' : 'No shared files yet'}</div>}
          {visible.map(file => (
            <div className="drive-row" key={file.key}>
              <button className="drive-name" onClick={() => setSelected(file)}>
                <FileIcon name={file.key} /><span>{file.key}
                  {file.availability && file.availability !== 'Available' && <em className="block text-xs text-amber-400 not-italic">{file.availability}</em>}
                  <small>{bytes(file.originalSize)}</small></span>
              </button>
              <time>{date.format(new Date(file.createdAt))}</time>
              <span>{bytes(file.originalSize)}</span>
              <div>
                <button title="Details" aria-label={'Details for ' + file.key} onClick={() => setSelected(file)}><Info size={17} /></button>
                <button title="Download" aria-label={'Download ' + file.key} onClick={() => download(file)}><ArrowDownToLine size={18} /></button>
                {writer && <button title="Delete" aria-label={'Delete ' + file.key} onClick={() => remove(file)}><Trash2 size={17} /></button>}
              </div>
            </div>
          ))}
        </section>}
        {selected && <Details file={selected} close={() => setSelected(undefined)} download={() => download(selected)} />}
        {message && <div role="status"><CheckCircle2 size={18} />{message}</div>}
      </main>
    </div>
  )
}
