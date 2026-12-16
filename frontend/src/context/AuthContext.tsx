import React, { createContext, useContext, useState, useEffect } from 'react'
import { User, Role } from '../types'
import { api } from '../api/client'

interface AuthContextType {
  user: User | null
  token: string | null
  login: (username: string, password: string) => Promise<void>
  logout: () => void
  hasRole: (...roles: Role[]) => boolean
  isAuthenticated: boolean
}

const AuthContext = createContext<AuthContextType | undefined>(undefined)

export const AuthProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [token, setToken] = useState<string | null>(() => {
    try {
      const t = sessionStorage.getItem('hydra_token')
      return t && t !== 'undefined' && t !== 'null' ? t : null
    } catch {
      return null
    }
  })
  const [user, setUser] = useState<User | null>(null)
  const [checking, setChecking] = useState(Boolean(token))
  const [unavailable, setUnavailable] = useState(false)

  useEffect(() => {
    if (!token || user) return
    let active = true
    api.me().then(identity => {
      if (active) setUser(identity)
    }).catch(() => {
      if (!active) return
      if (sessionStorage.getItem('hydra_token')) setUnavailable(true)
      else setToken(null)
    }).finally(() => {
      if (active) setChecking(false)
    })
    return () => { active = false }
  }, [token, user])

  if (checking) return <p className="p-8">Checking session…</p>
  if (unavailable) return <button className="p-8" onClick={() => location.reload()}>Session check failed. Retry</button>

  const login = async (username: string, password: string) => {
    sessionStorage.removeItem('hydra_cluster')
    const res = await api.login(username, password)
    sessionStorage.setItem('hydra_token', res.token)
    setToken(res.token)
    setUser(res.user)
  }

  const logout = () => {
    setToken(null)
    setUser(null)
    try {
      sessionStorage.removeItem('hydra_cluster')
      sessionStorage.removeItem('hydra_token')
      sessionStorage.removeItem('hydra_user')
    } catch {
      // ignore
    }
    window.location.href = '/login'
  }

  const hasRole = (...roles: Role[]) => {
    if (!user) return false
    if (roles.length === 0) return true
    if (user.role === 'admin') return true
    if (user.role === 'writer' && roles.includes('writer')) return true
    if (roles.includes(user.role)) return true
    return false
  }

  return (
    <AuthContext.Provider
      value={{
        user,
        token,
        login,
        logout,
        hasRole,
        isAuthenticated: !!token && !!user && token !== 'undefined',
      }}
    >
      {children}
    </AuthContext.Provider>
  )
}

export const useAuth = () => {
  const context = useContext(AuthContext)
  if (!context) {
    throw new Error('useAuth must be used within an AuthProvider')
  }
  return context
}
