# Hydra-PQC 2.0 — College Project Demonstration Guide

This guide provides an end-to-end walkthrough for demonstrating Hydra-PQC 2.0 to professors and evaluators.

---

### Updated isolated lab · 12 December 2026

Use **Hydra-Lab on port 23000** for the new controls and dashboard. The original demo on port 13000 retains its existing build, data, keys and volumes. Both deployments are already built.

```powershell
Set-Location D:\Hydra_PQC\Hydra-Lab
docker compose up -d --wait
Start-Process http://127.0.0.1:23000
```

Sign in as **admin** with DFS_ADMIN_PASSWORD from the local Hydra-Lab .env. Keep credentials off the projector. Each cluster has separate credentials. The lab project name is hydra-next. Keep the existing .env paired with its volumes.

**Acceptance moved from 20 to 29 verified groups out of 30.** See the [matrix and execution logs](../Hydra-Demo/acceptance.html). The remaining long-run group is partial. A [91.78-second test](../Hydra-Lab/stability.log) passed 36 cycles with a peer restart, scrubbing and collection. The [final check](../Hydra-Lab/online.log) found five active nodes, one standby and no missing or corrupt shards out of 42 checked. [Race tests and vet](../Hydra-Lab/race2.log) passed with benchmarks excluded.

#### Short walkthrough for the lab

1. Upload a file larger than 4 MiB with RS 3+2. Inspect the stripe numbers in Shard Details. The [50 MiB test](../Hydra-Lab/memory.log) used 13 stripes and matched SHA-256 on download. New files use bounded payload buffers and temporary disk space. Legacy files retain their original shard sizes.
2. Open Advanced and Storage Advisor. Compare tolerance two against three. Check the recommendation warnings before selecting a pool. [Quota checks](../Hydra-Lab/policies.log) rejected concurrent overuse. For a thick pool use 0.05 GiB. [Linux reservations](../Hydra-Lab/reserve.log) use the shared Docker backing filesystem, limited to 128 MiB total by DFS_RESERVATION_LIMIT.
3. Storage Tiering shows the current rules. The gateway checks every minute, demotes after 48 and 720 idle hours, and promotes active files after five reads. Configure DFS_TIER_INTERVAL, DFS_WARM_AFTER, DFS_COLD_AFTER and DFS_HOT_ACCESSES in the lab environment. The [accelerated test](../Hydra-Lab/tier.log) moved a file through hot, warm, cold and back to hot.
4. In Backup Engine create a full backup, add a disposable file, then create and verify an incremental backup. The [restore test](../Hydra-Lab/data2.log) reused 36 shards, wrote 3,495 new bytes and verified the restored files. The archives share a filesystem and require the original key. Restoring can replace matching keys.
5. In Resilience Lab toggle disks or use Live drill on disposable data. [Edge tested seven layouts](../Hydra-Lab/ux2.log) and verified the RS recovery boundary. In Optimization use Collect unused shards afterward. Collection runs through node1 with DFS_GATEWAY_ID configured on all nodes and DFS_EXPECTED_NODES set to six on the gateway. It preserves current, historical and snapshot placements.
6. [Edge also verified](../Hydra-Lab/dash2.log) a two-stripe upload, six data and four parity shards, an identical download and deletion. The [dashboard preview](../Hydra-Lab/dashboard.png) shows the lab build.

### Step 1: Cluster Startup
- **Local Dev:** Run the Go node (`go run . -mode single -node-id node1 -node-addr :3001 -api :8088`) and Vite frontend (`npm run dev` in `frontend/`).
- **Isolated Windows demonstration** uses the local image, generated credentials, separate backups and persistent volumes in the adjacent Hydra-Demo deployment. Restart it in PowerShell with Docker Desktop running.

  ```powershell
  Set-Location D:\Hydra_PQC\Hydra-Demo
  docker compose up -d --wait
  Start-Process http://127.0.0.1:13000
  ```

  The original deployment mounts the repository frontend/dist directly. Build only in the separate lab copy while preserving that demo. Keep the deployment's original .env with its volumes.
- **Explanation:** Point out that inter-node channels initialize with **FIPS 203 ML-KEM-768** post-quantum key agreement.

### Step 2: Authentication & Security Center
- Open `http://127.0.0.1:13000` for the isolated cluster or `http://localhost:5173` for Vite.
- Sign in as `admin` using the configured `DFS_ADMIN_PASSWORD`. The isolated deployment stores it in the local Hydra-Demo .env. Keep this file off the projector.
- Navigate to **Security Center** (`/security`).
- Show the post-quantum transport status, active cipher suites, bcrypt authentication, and JWT claim enforcement.

### Step 3: File Upload & Content-Addressable Storage (CAS)
- Navigate to **Object Explorer** (`/objects`).
- Upload a test PDF, image, or text file.
- Point out the computed cryptographic **SHA-256 CID**.
- Note how Content-Addressable Storage provides native deduplication: identical payloads reference the same physical shards.

### Step 4: Protection Policy Comparison
- Navigate to **Data Protection** (`/protection`).
- Compare the supported policies:
  - `rs-3-2`: 3 Data + 2 Parity (tolerates 2 node losses, 1.67x footprint).
  - `rs-4-2`: 4 Data + 2 Parity (tolerates 2 node losses, 1.50x footprint).
  - `replication-3`: Triple replication (3.00x footprint).
- RS 4+2 needs six active nodes. The standby does not count. The protection migration API accepts a file key and a target policy.

### Step 5: Shard Distribution & Cluster Topology
- Navigate to **Cluster Topology** (`/topology`).
- Show the interactive React Flow visual graph showing nodes 1 through 5 (Active Peers) and node 6 (Standby Hot Spare).
- Click a node to inspect its address, logical tier and manifest shard count.

### Step 6: Storage Pools & Provisioning Quotas
- Navigate to **Storage Pools** (`/pools`).
- Inspect the default pool. Create a new pool with thin provisioning and a quota limit (e.g. 1 GiB).
- Demonstrate that uploads exceeding the configured pool quota are blocked with HTTP 507.

### Step 7: Safe Node Failure Demonstration
- Use only disposable files on an isolated cluster. From the Hydra-Lab directory only, run `docker compose stop node2` after verifying the file has a shard on node2.
- Navigate to **Object Explorer** and download the file.
- Explain that because RS 3+2 tolerates up to 2 concurrent node failures, the gateway mathematically reconstructs the original file from the remaining 3 shards and verifies the SHA-256 CID before returning data to the client.

### Step 8: Standby Hot Spare Recovery
- Navigate to **Recovery Center** (`/recovery`).
- Allow one 30-second repair scan. Inspect the updated manifest and recovery counters, then run `docker compose start node2` and verify the peer rejoins. Promotion is local to the gateway. Rejoining does not move shards back automatically.

### Step 9: Data Integrity & Scrubbing
- Navigate to **Integrity Scrub** (`/scrubbing`).
- Click **Start Storage Scrub**.
- Watch the cryptographic background scrubber inspect each stored shard against its expected SHA-256 hash.

### Step 10: Point-in-Time Snapshot Restoration
- Navigate to **Snapshots & Versions** (`/snapshots`).
- Click **Take Snapshot** (e.g. `pre-upgrade-snapshot`).
- Modify or delete a file in Object Explorer.
- Return to Snapshots and click **Restore**. Verify that the original metadata state is restored without data loss.

### Step 11: Independent Backup Engine & Disaster Recovery
- Navigate to **Backup Engine** (`/backups`).
- Trigger a **Full Backup**.
- Click **Verify** to check the manifest and encrypted shard checksums. The backup volume shares the same host.
- Navigate to **Disaster Recovery** (`/dr`).
- Show real-time RPO (minutes since last backup) and RTO (recovery latency in ms).

### Step 12: Performance & Metrics Dashboard
- Navigate to **Performance** (`/performance`).
- Show the last completed transfer rate, memory consumption, operation latency and Prometheus telemetry.
