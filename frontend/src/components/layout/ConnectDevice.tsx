import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { Smartphone } from 'lucide-react'
import { api } from '../../api/client'

export function ConnectDevice() {
  const modal = useRef<HTMLDialogElement>(null)
  const [copied, setCopied] = useState('')
  const {data, isError} = useQuery({queryKey:['network'], queryFn:api.network, retry:false})
  return <>
    <button onClick={() => modal.current?.showModal()}><Smartphone size={16}/>Connect device</button>
    <dialog ref={modal} className="device-panel">
      <h2>Network access</h2>
      {data?.url ? <>
        <p>Host online · {new URL(data.url).protocol.slice(0,-1).toUpperCase()} · {data.network}</p>
        <p>Upload limit {data.maxBytes / 1048576} MiB</p>
        {new URL(data.url).hostname === '127.0.0.1' ?
          <p>Host only. Start LAN mode on a trusted private network to connect other devices.</p> :
          <p>Join the same private Wi-Fi. For HTTPS, trust the demo CA first. Scan and sign in with your own account.</p>}
        <QRCodeSVG value={data.url} marginSize={4} size={164}/>
        <p style={{userSelect:'all'}}>{data.url}</p>
        <button onClick={async () => {
          try { await navigator.clipboard.writeText(data.url); setCopied('Copied') }
          catch { setCopied('Select the address above to copy') }
        }}>{copied || 'Copy connection URL'}</button>
        <p>Connection failed? Check the host IP, private firewall rule and Wi-Fi client isolation.</p>
      </> : <p>{isError ? 'Host unreachable' : 'LAN address unavailable'}</p>}
      <button onClick={() => modal.current?.close()}>Close</button>
    </dialog>
  </>
}
