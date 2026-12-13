import {
  Archive,
  Folder,
  Gauge,
  LayoutGrid,
  Server,
  ShieldCheck,
} from 'lucide-react'

export const workspaces = [
  {
    title: 'Overview',
    icon: LayoutGrid,
    pages: [{ path: '/', title: 'Overview' }],
  },
  {
    title: 'Files',
    icon: Folder,
    pages: [{ path: '/objects', title: 'My Files' }],
  },
  {
    title: 'Storage',
    icon: Server,
    pages: [
      { path: '/topology', title: 'Fabric' },
      { path: '/pools', title: 'Pools' },
      { path: '/tiering', title: 'Tiering' },
      { path: '/advisor', title: 'Advisor' },
      { path: '/optimization', title: 'Optimization' },
    ],
  },
  {
    title: 'Protection',
    icon: ShieldCheck,
    pages: [
      { path: '/protection', title: 'Policies' },
      { path: '/recovery', title: 'Recovery' },
      { path: '/scrubbing', title: 'Integrity' },
      { path: '/resilience', title: 'Resilience Lab' },
    ],
  },
  {
    title: 'Backup',
    icon: Archive,
    pages: [
      { path: '/backups', title: 'Backups' },
      { path: '/snapshots', title: 'Snapshots' },
      { path: '/dr', title: 'Disaster Recovery' },
    ],
  },
  {
    title: 'System',
    icon: Gauge,
    pages: [
      { path: '/performance', title: 'Performance' },
      { path: '/alerts', title: 'Alerts' },
      { path: '/events', title: 'Events' },
      { path: '/security', title: 'Security' },
    ],
  },
]

export function fileSelection(path: string, search: string) {
  const file = new URLSearchParams(search).get('file')
  return file && ['/', '/objects', '/topology'].includes(path)
    ? path + '?file=' + encodeURIComponent(file)
    : path
}
