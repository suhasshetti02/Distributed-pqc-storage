export function timestamp(value?: string) {
  if (!value || value.startsWith('0001-')) return '—'
  const date = new Date(value)
  return Number.isFinite(date.getTime())
    ? new Intl.DateTimeFormat(undefined, {
        dateStyle: 'medium',
        timeStyle: 'short',
      }).format(date)
    : '—'
}

export function utilization(used: number, capacity: number) {
  if (capacity <= 0) return 'Unavailable'
  const percent = (used / capacity) * 100
  if (percent > 0 && percent < 0.1) return '<0.1%'
  return (
    new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(
      percent,
    ) + '%'
  )
}
