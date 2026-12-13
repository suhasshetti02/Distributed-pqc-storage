import { timestamp } from '../components/common/presentation'
import React, { useState } from 'react'
import { Card } from '../components/common/Card'
import { Badge } from '../components/common/Badge'
import { Button } from '../components/common/Button'
import { SystemEvent } from '../types'
import { BellRing, Search, Filter, Trash2, Shield, Activity, HardDrive } from 'lucide-react'
import { useOutletContext } from 'react-router-dom'

export const Events: React.FC = () => {
  const outletCtx = useOutletContext<{ events?: SystemEvent[] }>()
  const events = outletCtx?.events || []
  const [filterLevel, setFilterLevel] = useState<string>('all')
  const [search, setSearch] = useState<string>('')
  const [cleared, setCleared] = useState(false)

  const activeEvents = cleared ? [] : events

  const filtered = activeEvents.filter((e) => {
    const matchesLevel = filterLevel === 'all' || e.level === filterLevel
    const matchesSearch =
      e.message.toLowerCase().includes(search.toLowerCase()) ||
      e.type.toLowerCase().includes(search.toLowerCase())
    return matchesLevel && matchesSearch
  })

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <BellRing className="w-5 h-5 text-cyan-400" />
            System Events & Telemetry Stream
          </h2>
          <p className="text-xs text-slate-400 font-mono mt-0.5">
            Audit logging, node heartbeats, recovery actions, and integrity alerts
          </p>
        </div>

        <Button
          variant="secondary"
          size="sm"
          onClick={() => setCleared(!cleared)}
          icon={<Trash2 className="w-3.5 h-3.5" />}
        >
          {cleared ? 'Restore Feed' : 'Clear View'}
        </Button>
      </div>

      {/* Filters */}
      <div className="flex flex-col sm:flex-row gap-3">
        <div className="relative flex-1">
          <Search className="w-4 h-4 text-slate-500 absolute left-3 top-3" />
          <input
            type="text"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search event messages..."
            className="w-full pl-9 pr-4 py-2 bg-surface-100 border border-border rounded-lg text-xs font-mono text-slate-100 focus:outline-none focus:border-cyan-500"
          />
        </div>

        <select
          value={filterLevel}
          onChange={(e) => setFilterLevel(e.target.value)}
          className="px-3 py-2 bg-surface-100 border border-border rounded-lg text-xs font-mono text-slate-100 focus:outline-none focus:border-cyan-500"
        >
          <option value="all">All Severities</option>
          <option value="info">Info</option>
          <option value="warn">Warnings</option>
          <option value="error">Errors</option>
          <option value="success">Success</option>
        </select>
      </div>

      {/* Events Stream Table */}
      <Card noPadding>
        <div className="divide-y divide-border/60 font-mono text-xs max-h-[600px] overflow-y-auto">
          {filtered.length === 0 ? (
            <div className="p-8 text-center text-slate-500">
              No system events matching the selected filters.
            </div>
          ) : (
            filtered.map((evt) => (
              <div
                key={evt.id}
                className="p-4 hover:bg-surface-200 transition-colors flex items-start justify-between gap-4"
              >
                <div className="flex items-start gap-3">
                  <Badge
                    variant={
                      evt.level === 'error'
                        ? 'danger'
                        : evt.level === 'warn'
                          ? 'warning'
                          : evt.level === 'success'
                            ? 'success'
                            : 'info'
                    }
                  >
                    {evt.type?.toUpperCase() || 'INFO'}
                  </Badge>
                  <div>
                    <p className="text-slate-100">{evt.message}</p>
                    {evt.nodeId && (
                      <span className="text-[10px] text-cyan-400 mt-1 inline-block">
                        Node: {evt.nodeId}
                      </span>
                    )}
                  </div>
                </div>
                <span className="text-[11px] text-slate-500 shrink-0">
                  {timestamp(evt.timestamp)}
                </span>
              </div>
            ))
          )}
        </div>
      </Card>
    </div>
  )
}
