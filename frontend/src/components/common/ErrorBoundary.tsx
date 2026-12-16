import React, { Component, ErrorInfo, ReactNode } from 'react'
import { AlertTriangle, RotateCcw } from 'lucide-react'

interface Props {
  children: ReactNode
}

interface State {
  hasError: boolean
  error: Error | null
}

export class ErrorBoundary extends Component<Props, State> {
  public state: State = {
    hasError: false,
    error: null,
  }

  public static getDerivedStateFromError(error: Error): State {
    return { hasError: true, error }
  }

  public componentDidCatch(error: Error, errorInfo: ErrorInfo) {
    console.error('Uncaught React render error:', error, errorInfo)
  }

  private handleReset = () => {
    try {
      sessionStorage.removeItem('hydra_token')
      sessionStorage.removeItem('hydra_user')
    } catch {
      // ignore
    }
    window.location.href = '/login'
  }

  public render() {
    if (this.state.hasError) {
      return (
        <div className="min-h-screen w-screen bg-slate-950 text-slate-100 flex items-center justify-center p-6">
          <div className="max-w-md w-full bg-surface-100 border border-red-800/80 rounded-xl p-6 shadow-2xl space-y-4">
            <div className="flex items-center gap-3 text-red-400 font-mono text-sm font-bold">
              <AlertTriangle className="w-5 h-5 text-red-400" />
              <span>Console Rendering Recovered</span>
            </div>
            <p className="text-xs text-slate-300">
              An unexpected render issue was caught by the boundary layer.
            </p>
            {this.state.error && (
              <div className="p-3 bg-surface-200 border border-border rounded font-mono text-[11px] text-red-300 overflow-x-auto max-h-32">
                {this.state.error.message}
              </div>
            )}
            <div className="flex justify-end gap-3 pt-2">
              <button
                type="button"
                onClick={this.handleReset}
                className="px-4 py-2 bg-cyan-600 hover:bg-cyan-500 text-slate-950 font-bold rounded text-xs flex items-center gap-2 transition-colors"
              >
                <RotateCcw className="w-3.5 h-3.5" />
                Reset Session & Return to Login
              </button>
            </div>
          </div>
        </div>
      )
    }

    return this.props.children
  }
}
