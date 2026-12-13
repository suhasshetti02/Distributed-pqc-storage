<div align="center">
  <img src="https://raw.githubusercontent.com/suhasshetti02/suhasshetti02/main/assets/projects/pqc-storage.svg" width="100%" alt="pqc-storage project banner"/>
</div>

---

# Hydra-PQC 2.0: Post-Quantum Distributed Storage Fabric

Hydra-PQC 2.0 is an enterprise-grade, post-quantum secure distributed storage system with mathematical fault tolerance, autonomous self-healing, content-aware deduplication, adaptive policy protection, and an enterprise web management console.

---

## 🏛️ System Architecture

Hydra-PQC organizes independent storage nodes into an authenticated post-quantum mesh:

```
[ Web Management Console (React / Vite) :5173 / :3000 ]
                      │ (REST API & Server-Sent Events)
                      ▼
[ Node 1 (Gateway / Storage Peer) :8080 (API) / :3000 (P2P Mesh) ]
        │                       │                       │
        │ ML-KEM-768            │ ML-KEM-768            │ ML-KEM-768
        ▼                       ▼                       ▼
[ Node 2 :8081 ]        [ Node 3 :8082 ]        [ Node 4 :8083 ]
        │                       │
        ▼                       ▼
[ Node 5 :8084 ]        [ Node 6 (Standby Hot Spare) :8085 ]
```

---

## 🚀 Key Implemented Features

1. **Post-Quantum Secure Transport (FIPS 203 ML-KEM-768):**
   - Mutual quantum-safe key exchange across all inter-node TCP streams.
   - Independent HKDF session key derivation and AES-256-GCM record protection.
   - Pre-shared cluster key authentication (HMAC-SHA256) preventing MITM and spoofing.
   - Nonce-based replay protection and strict frame size enforcement (64 MiB max).

2. **Advanced Erasure Coding & Storage Policies:**
   - Reed-Solomon schemes: RS(3+2), RS(4+2), RS(3+1).
   - Multi-way replication: `replication-2`, `replication-3`, and `single`.
   - Streaming chunking pipeline with bounded memory footprint during upload/download.

3. **Storage Pools, Provisioning & Tiering:**
   - Logical pools with thin/thick provisioning and soft/hard quota enforcement.
   - Three-tier storage hierarchy: `HOT`, `WARM`, and `COLD` with access frequency demotion.

4. **Hot Spare Recovery & Autonomous Scrubbing:**
   - Dedicated standby hot spare (`node6`) with automatic and on-demand reconstruction.
   - Background cryptographic scrubber continuously verifying local and remote shard CIDs.

5. **Snapshots, File Versioning & Independent Backup:**
   - Immutable point-in-time cluster snapshots and object version rollbacks.
   - Garbage collector reference tracking protecting historical versions and snapshots.
   - Isolated backup engine (full/incremental) with SHA-256 manifests and retention safety locks.

6. **Intelligent Policy Advisor & Resilience Twin:**
   - Rule-based policy recommender analyzing workload importance, size, and fault tolerance.
   - Resilience lab featuring RAID vs Reed-Solomon comparison and controlled disposable drills.

7. **Enterprise React Management Console:**
   - Premium dashboard with real-time cluster topology, SSE alerts, Prometheus metrics, and full administration capabilities.

---

## 📋 Prerequisites

- **Go:** Version 1.24+ (Windows, Linux, or macOS)
- **Node.js:** Version 20+ and npm 10+
- **Docker & Docker Compose:** Optional for containerized multi-node deployment

---

## ⚙️ Environment Configuration

Copy `.env.example` to `.env`:

```bash
cp .env.example .env
```

Key configuration variables:
- `DFS_DATA_DIR`: Base directory for shards and SQLite metadata databases (default: `/data` or `./data`).
- `DFS_MASTER_KEY`: 32-byte secret for AES-256-GCM at-rest shard encryption.
- `DFS_CLUSTER_KEY`: Shared cluster secret for ML-KEM handshake authentication.
- `DFS_JWT_SECRET`: Secret key for signing admin and reader session tokens.
- `DFS_ADMIN_USERNAME` / `DFS_ADMIN_PASSWORD`: Administrator login credentials.
- `DFS_READER_USERNAME` / `DFS_READER_PASSWORD`: Read-only user credentials.

---

## 💻 Startup Commands

### Option A: Local Development (Recommended for quick testing)

1. **Start Primary Backend Node (Node 1):**
   ```powershell
   $env:Path = "C:\Program Files\Go\bin;" + $env:Path
   go run . -mode single -node-id node1 -node-addr :3001 -api :8088
   ```

2. **Start Frontend Console:**
   ```powershell
   cd frontend
   npm run dev
   ```
   Open `http://localhost:5173` in your browser.

### Option B: Docker Multi-Node Cluster

1. Ensure Docker Desktop is running.
2. Launch the 6 storage nodes and Nginx frontend:
   ```bash
   docker compose up -d --build
   ```
3. Open `http://localhost:3000` to access the console.

---

## 🔐 Default Authentication Credentials

| Role | Username | Default Password | Permissions |
| :--- | :--- | :--- | :--- |
| **Admin** | `admin` | `adminpass` (or `$DFS_ADMIN_PASSWORD`) | Full read/write, policy migrations, recovery, snapshots, backups, drills |
| **Reader** | `reader` | `readerpass` (or `$DFS_READER_PASSWORD`) | Read-only object downloads and metrics inspection |

---

## 🧪 Testing and Benchmarks

Run the complete backend test suite:
```powershell
go test -v ./...
```

Run the lightweight performance benchmark:
```powershell
go test -v -run TestBenchmark_ReplicationVsRS .
```

Build the frontend production bundle:
```powershell
cd frontend && npm run build
```

---

## ⚠️ Known Limitations

1. **Windows CGO / Race Detector:** `-race` requires GCC/MinGW on Windows. Continuous test runs verify concurrency correctness without CGO dependencies.
2. **Cluster Node Discovery:** Static bootstrap peers are configured via CLI/Docker Compose. Dynamic discovery (e.g. mDNS/etcd) is out of current scope.
3. **Hardware Acceleration:** AES-NI is utilized where supported by the Go runtime; dedicated quantum coprocessor hardware is not required.
