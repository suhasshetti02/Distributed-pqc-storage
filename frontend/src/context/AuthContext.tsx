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
      const t = localStorage.getItem('hydra_token')
      return t && t !== 'undefined' && t !== 'null' ? t : null
    } catch {
      return null
    }
  })
  const [user, setUser] = useState<User | null>(() => {
    try {
      const saved = localStorage.getItem('hydra_user')
      if (!saved || saved === 'undefined' || saved === 'null') return null
      return JSON.parse(saved)
    } catch {
      return null
    }
  })

  useEffect(() => {
    if (token) {
      localStorage.setItem('hydra_token', token)
    } else {
      localStorage.removeItem('hydra_token')
    }
  }, [token])

  useEffect(() => {
    if (user) {
      localStorage.setItem('hydra_user', JSON.stringify(user))
    } else {
      localStorage.removeItem('hydra_user')
    }
  }, [user])

  const login = async (username: string, password: string) => {
    const res = await api.login(username, password)
    setToken(res.token)
    setUser(res.user)
  }

  const logout = () => {
    setToken(null)
    setUser(null)
    try {
      localStorage.removeItem('hydra_token')
      localStorage.removeItem('hydra_user')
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
