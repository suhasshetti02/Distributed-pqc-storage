import React, { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useAuth } from '../context/AuthContext'
import { Lock, Shield, User, AlertCircle, CheckCircle2 } from 'lucide-react'

export const Login: React.FC = () => {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const { login } = useAuth()
  const navigate = useNavigate()

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    setIsLoading(true)

    try {
      await login(username, password)
      navigate('/')
    } catch (err: any) {
      setError(err.message || 'Authentication failed. Please verify credentials.')
    } finally {
      setIsLoading(false)
    }
  }

  return (
    <div className="min-h-screen w-screen flex items-center justify-center p-6 bg-background relative overflow-hidden">
      <div className="w-full max-w-md bg-surface-100 border border-border rounded-xl shadow-inner relative z-10 overflow-hidden">
        {/* Brand Banner */}
        <div className="p-8 border-b border-border bg-surface-100 text-center">
          <div className="inline-flex items-center justify-center w-12 h-12 rounded-xl bg-surface-200 border border-cyan-800/80 text-cyan-400 mb-3 shadow-inner">
            <img src="/hydra.svg" width="32" alt=""/>
          </div>
          <h1 className="text-2xl font-bold tracking-tight text-slate-100">HydraPQC</h1>
          <p className="text-xs text-slate-400 mt-1">Sign in to HydraPQC</p>

          <div className="flex items-center justify-center gap-2 mt-4">
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-mono font-medium bg-emerald-950 text-emerald-400 border border-emerald-800/60">
              <CheckCircle2 className="w-3 h-3" /> ML-KEM-768
            </span>
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-mono font-medium bg-cyan-950 text-cyan-400 border border-cyan-800/60">
              <Shield className="w-3 h-3" /> AES-256-GCM
            </span>
          </div>
        </div>

        {/* Login Form */}
        <form onSubmit={handleSubmit} className="p-8 space-y-5">
          {error && (
            <div className="flex items-start gap-2.5 p-3 rounded-lg bg-red-950 border border-red-800/60 text-red-300 text-xs font-mono">
              <AlertCircle className="w-4 h-4 shrink-0 text-red-400 mt-0.5" />
              <span>{error}</span>
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-slate-300 mb-1.5">
              Username
            </label>
            <div className="relative">
              <User className="w-4 h-4 text-slate-500 absolute left-3 top-3" />
              <input
                type="text"
                required
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="Username" autoComplete="username"
                className="w-full pl-9 pr-4 py-2 bg-surface-200 border border-border rounded-lg text-sm text-slate-100 placeholder-slate-500 focus:outline-none focus:border-cyan-500 focus:ring-1 focus:ring-cyan-500 transition-colors"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-300 mb-1.5">
              Password
            </label>
            <div className="relative">
              <Lock className="w-4 h-4 text-slate-500 absolute left-3 top-3" />
              <input
                type="password" autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="••••••••"
                className="w-full pl-9 pr-4 py-2 bg-surface-200 border border-border rounded-lg text-sm text-slate-100 placeholder-slate-500 focus:outline-none focus:border-cyan-500 focus:ring-1 focus:ring-cyan-500 transition-colors"
              />
            </div>
          </div>

          <button
            type="submit"
            disabled={isLoading}
            className="w-full py-2.5 bg-accent hover:bg-accent-hover disabled:opacity-50 text-slate-950 font-semibold rounded-lg text-sm transition-colors shadow-sm focus:outline-none focus:ring-2 focus:ring-cyan-400"
          >
            {isLoading ? 'Authenticating...' : 'Sign in'}
          </button>

        </form>
      </div>
    </div>
  )
}
