import React from 'react'

export interface BadgeProps {
  children: React.ReactNode
  variant?: 'success' | 'warning' | 'danger' | 'info' | 'neutral' | 'accent'
  size?: 'sm' | 'md'
  className?: string
}

export const Badge: React.FC<BadgeProps> = ({
  children,
  variant = 'neutral',
  size = 'sm',
  className = '',
}) => {
  const variantStyles = {
    success: 'bg-emerald-950 text-emerald-400 border-emerald-800/60',
    warning: 'bg-amber-950 text-amber-400 border-amber-800/60',
    danger: 'bg-rose-950 text-rose-400 border-rose-800/60',
    info: 'bg-sky-950 text-sky-400 border-sky-800/60',
    accent: 'bg-cyan-950 text-cyan-400 border-cyan-800/60',
    neutral: 'bg-surface-200 text-slate-300 border-border',
  }

  const sizeStyles = {
    sm: 'text-xs px-2 py-0.5',
    md: 'text-sm px-2.5 py-1',
  }

  return (
    <span
      className={`inline-flex items-center gap-1.5 font-medium border rounded-md font-mono ${variantStyles[variant]} ${sizeStyles[size]} ${className}`}
    >
      <span className="w-1.5 h-1.5 rounded-full bg-current opacity-80" />
      {children}
    </span>
  )
}
