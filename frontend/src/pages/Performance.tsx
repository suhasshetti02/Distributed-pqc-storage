import React, { useState, useEffect } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { api } from '../api/client'
import { StorageMetrics } from '../types'
import {
  BarChart3,
  Cpu,
  Activity,
  ArrowUpRight,
  ArrowDownRight,
  RefreshCw,
  Code2,
  Terminal,
} from 'lucide-react'
import {
  AreaChart,
  Area,
  LineChart,
  Line,
  XAxis,
  YAxis,
  Tooltip,
  ResponsiveContainer,
} from 'recharts'

export const Performance: React.FC = () => {
  const [metrics, setMetrics] = useState<StorageMetrics | null>(null)
  const [history, setHistory] = useState<any[]>([])
  const latest = history.at(-1)
  const [prometheusRaw, setPrometheusRaw] = useState<string>('')
  const [showPrometheus, setShowPrometheus] = useState(false)

  const loadMetrics = async () => {
    try {
      const data = await api.getMetrics()
      setMetrics(data)

      setHistory((prev) => {
        const point = {
          time: new Date().toLocaleTimeString(),
          readMBps: (Number(data?.readThroughputBps || 0) / 1024 / 1024).toFixed(2),
          writeMBps: (Number(data?.writeThroughputBps || 0) / 1024 / 1024).toFixed(2),
          readLatency: Number(data?.readLatencyAvgMs || 0).toFixed(1),
          writeLatency: Number(data?.writeLatencyAvgMs || 0).toFixed(1),
          memoryMB: (Number(data?.memoryAllocBytes || 0) / 1024 / 1024).toFixed(1),
          goroutines: data?.goroutines || 0,
        }
        return [...prev.slice(-29), point]
      })

      if (showPrometheus) {
        const prom = await api.getPrometheusMetrics()
        setPrometheusRaw(prom)
      }
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    loadMetrics()
    const timer = setInterval(loadMetrics, 3000)
    return () => clearInterval(timer)
  }, [showPrometheus])

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <BarChart3 className="w-5 h-5 text-cyan-400" />
            Performance & Telemetry Center
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            Real-time throughput, operation latency, runtime memory, and Prometheus metrics
          </p>
        </div>

        <div className="flex items-center gap-3">
          <Button
            variant="secondary"
            size="md"
            onClick={() => setShowPrometheus(!showPrometheus)}
            icon={<Terminal className="w-4 h-4" />}
          >
            {showPrometheus ? 'Hide Prometheus' : 'View /metrics'}
          </Button>
          <Button
            variant="secondary"
            size="md"
            onClick={loadMetrics}
            icon={<RefreshCw className="w-4 h-4" />}
          >
            Refresh
          </Button>
        </div>
      </div>

      {/* KPI Stats */}
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
        <Card>
          <span className="text-xs font-mono text-slate-400 uppercase">Total Operations</span>
          <h4 className="text-2xl font-bold text-slate-100 mt-1">
            {metrics ? metrics.totalUploads + metrics.totalDownloads + metrics.totalDeletes : 0}
          </h4>
          <p className="text-xs text-slate-400 mt-1 font-mono">
            {metrics?.totalUploads} Up / {metrics?.totalDownloads} Down / {metrics?.totalDeletes} Del
          </p>
        </Card>

        <Card>
          <span className="text-xs font-mono text-slate-400 uppercase">Data Transferred</span>
          <h4 className="text-2xl font-bold text-slate-100 mt-1">
            {formatBytes((metrics?.bytesUploaded || 0) + (metrics?.bytesDownloaded || 0))}
          </h4>
          <p className="text-xs text-cyan-400 mt-1 font-mono">
            {formatBytes(metrics?.bytesUploaded || 0)} In / {formatBytes(metrics?.bytesDownloaded || 0)} Out
          </p>
        </Card>

        <Card>
          <span className="text-xs font-mono text-slate-400 uppercase">Runtime Heap Alloc</span>
          <h4 className="text-2xl font-bold text-slate-100 mt-1">
            {formatBytes(metrics?.memoryAllocBytes || 0)}
          </h4>
          <p className="text-xs text-slate-400 mt-1 font-mono">
            {metrics?.goroutines || 0} Goroutines active
          </p>
        </Card>

        <Card>
          <span className="text-xs font-mono text-slate-400 uppercase">Failed Operations</span>
          <h4 className="text-2xl font-bold text-emerald-400 mt-1">
            {metrics?.failedOperations || 0}
          </h4>
          <p className="text-xs text-slate-400 mt-1 font-mono">
            {!metrics ? 'Awaiting telemetry' : metrics.failedOperations === 0 ? 'No rejected operations reported' : 'Operations rejected'}
          </p>
        </Card>
      </div>

      {/* Performance Charts */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <Card title="Throughput Stream (MiB/s)" subtitle="Last completed read/write">
          {history.length >= 2 ? (
          <div className="h-48 mt-2">
            <ResponsiveContainer width="100%" height="100%">
              <AreaChart data={history}>
                <XAxis dataKey="time" stroke="#a1a1aa" fontSize={11} tickLine={false} />
                <YAxis stroke="#a1a1aa" fontSize={11} tickLine={false} />
                <Tooltip
                  contentStyle={{ backgroundColor: '#151518', borderColor: '#29292e', borderRadius: '8px' }}
                  labelStyle={{ color: '#b5c0b9' }}
                />
                <Area type="monotone" dataKey="readMBps" name="Read MiB/s" stroke="#2ce6c5" fill="#2ce6c5" fillOpacity={0.2} />
                <Area type="monotone" dataKey="writeMBps" name="Write MiB/s" stroke="#a78bfa" fill="#a78bfa" fillOpacity={0.2} />
              </AreaChart>
            </ResponsiveContainer>
          </div>
          ) : <p className="py-4 text-slate-400">{latest ? 'Read ' + latest.readMBps + ' · Write ' + latest.writeMBps + ' MiB/s' : 'Waiting for the first telemetry sample'}</p>}
        </Card>

        <Card title="Last operation latency (ms)" subtitle="Network and disk request duration">
          {history.length >= 2 ? (
          <div className="h-48 mt-2">
            <ResponsiveContainer width="100%" height="100%">
              <LineChart data={history}>
                <XAxis dataKey="time" stroke="#a1a1aa" fontSize={11} tickLine={false} />
                <YAxis stroke="#a1a1aa" fontSize={11} tickLine={false} />
                <Tooltip
                  contentStyle={{ backgroundColor: '#151518', borderColor: '#29292e', borderRadius: '8px' }}
                  labelStyle={{ color: '#b5c0b9' }}
                />
                <Line type="monotone" dataKey="readLatency" name="Read Latency (ms)" stroke="#10b981" strokeWidth={2} dot={false} />
                <Line type="monotone" dataKey="writeLatency" name="Write Latency (ms)" stroke="#f59e0b" strokeWidth={2} dot={false} />
              </LineChart>
            </ResponsiveContainer>
          </div>
          ) : <p className="py-4 text-slate-400">{latest ? 'Read ' + latest.readLatency + ' · Write ' + latest.writeLatency + ' ms' : 'Waiting for the first telemetry sample'}</p>}
        </Card>
      </div>

      {/* Raw Prometheus Exporter Modal/View */}
      {showPrometheus && (
        <Card title="Raw Prometheus Exporter (/metrics)" subtitle="OpenMetrics format text exposition">
          <pre className="p-4 rounded-lg bg-[#121613] border border-border text-xs font-mono text-cyan-300 max-h-96 overflow-y-auto whitespace-pre-wrap">
            {prometheusRaw || 'Loading Prometheus metrics stream...'}
          </pre>
        </Card>
      )}
    </div>
  )
}
