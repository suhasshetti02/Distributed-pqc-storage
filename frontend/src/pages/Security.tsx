import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { api } from '../api/client'
import { SecurityStatus } from '../types'
import { useAuth } from '../context/AuthContext'
import { ShieldCheck, Lock, Key, Users, CheckCircle2, Shield, Eye } from 'lucide-react'

export const Security: React.FC = () => {
  const [secStatus, setSecStatus] = useState<SecurityStatus | null>(null)
  const { user } = useAuth()

  useEffect(() => {
    api.getSecurityStatus()
      .then(setSecStatus)
      .catch(() => {})
  }, [])

  return (
    <div className="space-y-6">
      {/* Header */}
      <div>
        <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
          <ShieldCheck className="w-5 h-5 text-cyan-400" />
          Security
        </h2>
        <p className="text-xs text-slate-400 font-mono mt-0.5">
          ML-KEM-768 establishes session keys. AES-256-GCM encrypts traffic and stored shards.
        </p>
      </div>

      <div className="flow-strip" aria-label="Configured cryptographic pipeline">
        {[
          ['Establish', 'ML-KEM-768', 'Establish a shared secret between peers'],
          ['Derive', 'HKDF-SHA256', 'Derive session keys'],
          ['Encrypt', 'AES-256-GCM', 'Protect transport frames and stored shards'],
          ['Verify', 'SHA-256', 'Check content against its identifier'],
        ].map(([name, algorithm, purpose]) => (
          <div key={name}><span className="flow-label">{name}</span><strong className="font-mono">{algorithm}</strong><small>{purpose}</small></div>
        ))}
      </div>
      <div className="grid grid-cols-1 md:grid-cols-2 gap-6">
        {/* Cryptographic Architecture */}
        <Card title="Transport Cryptography" subtitle="Quantum-secure P2P communication layer">
          <div className="space-y-3 font-mono text-xs">
            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Key Encapsulation:</span>
              <span className="text-cyan-400 font-bold">{secStatus?.kemProtocol || 'ML-KEM-768 (FIPS 203)'}</span>
            </div>

            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Algorithm standard:</span>
              <span className="text-emerald-400 font-bold">FIPS 203 (ML-KEM)</span>
            </div>

            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Record Cipher:</span>
              <span className="text-slate-200 font-bold">{secStatus?.recordCipher || 'AES-256-GCM'}</span>
            </div>

            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Key Derivation:</span>
              <span className="text-slate-200">{secStatus?.kdf || 'HKDF-SHA256'}</span>
            </div>

            <div className="flex items-center justify-between border-b border-border/60 pb-2">
              <span className="text-slate-400">Storage Shard Encryption:</span>
              <span className="text-slate-200">{secStatus?.storageEncryption || 'AES-256-GCM'}</span>
            </div>

            <div className="flex items-center justify-between">
              <span className="text-slate-400">Observed encrypted sessions:</span>
              <span className="text-cyan-400 font-bold">{secStatus?.activeEncryptedSessions ?? '—'} P2P Links</span>
            </div>
          </div>
        </Card>

        {/* Authentication & RBAC Policy */}
        <Card title="Access Control & RBAC Policy" subtitle="Current operator session and permissions">
          <div className="space-y-4 font-mono text-xs">
            <div className="p-3 rounded-lg bg-surface-200 border border-border flex items-center justify-between">
              <div>
                <span className="text-slate-400 block text-[10px] uppercase">Active User</span>
                <span className="text-sm font-bold text-slate-100">{user?.username}</span>
              </div>
              <Badge variant="accent">{user?.role?.toUpperCase()} ROLE</Badge>
            </div>

            <div>
              <h4 className="text-slate-300 font-bold mb-2 uppercase text-[11px]">Role Permission Matrix</h4>
              <div className="space-y-1.5">
                <div className="flex justify-between items-center p-2 rounded bg-surface-200">
                  <span>Read / Download Files</span>
                  <Badge variant="success">All Roles</Badge>
                </div>
                <div className="flex justify-between items-center p-2 rounded bg-surface-200">
                  <span>Upload & Overwrite Objects</span>
                  <Badge variant="info">Writer, Admin</Badge>
                </div>
                <div className="flex justify-between items-center p-2 rounded bg-surface-200">
                  <span>Pool & Tier Administration</span>
                  <Badge variant="warning">Admin Only</Badge>
                </div>
                <div className="flex justify-between items-center p-2 rounded bg-surface-200">
                  <span>Hot Spare & Scrub Control</span>
                  <Badge variant="danger">Admin Only</Badge>
                </div>
              </div>
            </div>
          </div>
        </Card>
      </div>
    </div>
  )
}
