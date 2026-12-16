import { cluster } from './api/client'
import React from 'react'
import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AuthProvider, useAuth } from './context/AuthContext'
import { AppLayout } from './components/layout/AppLayout'
import { SharedDrive } from './pages/SharedDrive'
import { Login } from './pages/Login'
import { Dashboard } from './pages/Dashboard'
import { Topology } from './pages/Topology'
import { ObjectExplorer } from './pages/ObjectExplorer'
import { ProtectionCenter } from './pages/ProtectionCenter'
import { Pools } from './pages/Pools'
import { Tiering } from './pages/Tiering'
import { Recovery } from './pages/Recovery'
import { Scrubbing } from './pages/Scrubbing'
import { lazy, Suspense } from 'react'
import { Security } from './pages/Security'
import { Events } from './pages/Events'
import { StorageAdvisor } from './pages/StorageAdvisor'
import { Optimization } from './pages/Optimization'
import { ResilienceLab } from './pages/ResilienceLab'
import { Snapshots } from './pages/Snapshots'
import { BackupManagement } from './pages/BackupManagement'
import { DisasterRecovery } from './pages/DisasterRecovery'
import { Alerts } from './pages/Alerts'
import { ErrorBoundary } from './components/common/ErrorBoundary'

const Performance = lazy(async () => ({ default: (await import('./pages/Performance')).Performance }))
const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      queryKeyHashFn: key => JSON.stringify([cluster, ...key]),
      refetchOnWindowFocus: false,
      retry: 1,
    },
  },
})

function Guard({ admin = false }: { admin?: boolean }) {
  const { user } = useAuth()
  if (!user) return <Navigate to="/login" replace />
  if (admin) return user.role === 'admin' ? <AppLayout /> : <Navigate to="/files" replace />
  return user.role === 'admin' ? <Navigate to="/" replace /> : <SharedDrive />
}

function SignIn() {
  const { user } = useAuth()
  return user ? <Navigate to="/" replace /> : <Login />
}

export function App() {
  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <BrowserRouter>
            <Routes>
              <Route path="/login" element={<SignIn />} />
              <Route path="/files" element={<Guard />} />
              <Route path="/" element={<Guard admin />}>
                <Route index element={<Dashboard />} />
                <Route path="topology" element={<Topology />} />
                <Route path="objects" element={<ObjectExplorer />} />
                <Route path="protection" element={<ProtectionCenter />} />
                <Route path="advisor" element={<StorageAdvisor />} />
                <Route path="optimization" element={<Optimization />} />
                <Route path="pools" element={<Pools />} />
                <Route path="tiering" element={<Tiering />} />
                <Route path="resilience" element={<ResilienceLab />} />
                <Route path="snapshots" element={<Snapshots />} />
                <Route path="backups" element={<BackupManagement />} />
                <Route path="dr" element={<DisasterRecovery />} />
                <Route path="recovery" element={<Recovery />} />
                <Route path="scrubbing" element={<Scrubbing />} />
                <Route path="performance" element={<Suspense fallback={<p>Loading charts…</p>}><Performance /></Suspense>} />
                <Route path="security" element={<Security />} />
                <Route path="alerts" element={<Alerts />} />
                <Route path="events" element={<Events />} />
              </Route>
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </BrowserRouter>
        </AuthProvider>
      </QueryClientProvider>
    </ErrorBoundary>
  )
}

export default App
