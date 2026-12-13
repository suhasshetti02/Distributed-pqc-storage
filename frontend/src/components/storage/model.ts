import { useQuery } from '@tanstack/react-query'
import { api } from '../../api/client'
import type {
  FileRecord,
  ProtectionPolicy,
  ShardMeta,
  NodeState,
} from '../../types'
export const bytes = (n: number) => {
  const i = Math.min(4, Math.max(0, Math.floor(Math.log2(n || 1) / 10)))
  return (
    Number((n / 1024 ** i).toFixed(2)) +
    ' ' +
    ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]
  )
}
export const label = (name: string) =>
  name.startsWith('rs-')
    ? 'RS ' + name.slice(3).replace('-', ' + ')
    : name.replace('replication-', 'Replica × ').replace('single', 'Single')
export const online = (n: NodeState) =>
  n.status === 'UP' || n.status === 'STANDBY'
export function kind(p: ProtectionPolicy | undefined, i: number) {
  if (!p || i < 0 || i >= p.totalShards) return 'unknown'
  if (p.type === 'replication') return p.totalShards === 1 ? 'data' : 'replica'
  return p.type === 'erasure'
    ? i < p.dataShards
      ? 'data'
      : 'parity'
    : 'unknown'
}
export function placements(
  file: FileRecord,
  policies: ProtectionPolicy[],
  nodes: NodeState[],
) {
  const p = policies.find((p) => p.name === file.policy)
  return (file.shards || []).map((shard: ShardMeta, i) => {
    const node = nodes.find((n) => n.id === shard.nodeId)
    const stripe = p ? Math.floor(i / p.totalShards) + 1 : null
    const size = p
      ? Math.ceil((shard.stripeBytes || file.originalSize) / p.dataShards) + 28
      : null
    const type = kind(p, shard.index)
    const integrity = shard.corrupted
      ? 'Corrupt'
      : !node || !online(node)
        ? 'Unavailable'
        : shard.corrupted === false
          ? 'No corruption reported'
          : 'Not reported'
    const color = shard.corrupted || !node || !online(node) ? 'failed' : type
    return {
      file,
      shard,
      stripe,
      type,
      size,
      integrity,
      color,
      id: file.key + ':' + i,
    }
  })
}
export type Piece = ReturnType<typeof placements>[number]
export function useFabric() {
  return useQuery({
    queryKey: ['fabric'],
    refetchInterval: 6000,
    queryFn: async () => {
      const [files, policies, states] = await Promise.all([
        api.listFiles(),
        api.getPolicies(),
        api.getClusterState(),
      ])
      const ids = new Set([
        ...Array.from({ length: 6 }, (_, i) => 'node' + (i + 1)),
        ...states.map((n) => n.id),
        ...files.flatMap((f) => f.shards?.map((s) => s.nodeId) || []),
      ])
      const nodes: NodeState[] = [...ids].sort().map(
        (id) =>
          states.find((n) => n.id === id) ?? {
            id,
            ip: '',
            status: 'DOWN',
            shards: 0,
          },
      )
      const active = nodes.filter((n) => online(n) && !n.isSpare).length
      const pieces = files.flatMap((f) => placements(f, policies, nodes))
      const unique = new Map(
        pieces.map((p) => [p.shard.nodeId + ':' + p.shard.cid, p.size]),
      )
      const physical = pieces.some((p) => p.size === null)
        ? null
        : [...unique.values()].reduce<number>((n, b) => n + (b || 0), 0)
      return {
        files: files.sort(
          (a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt),
        ),
        nodes,
        active,
        policies,
        pieces,
        physical,
        logical: files.reduce((n, f) => n + f.originalSize, 0),
      }
    },
  })
}
export type FabricData = NonNullable<ReturnType<typeof useFabric>['data']>
