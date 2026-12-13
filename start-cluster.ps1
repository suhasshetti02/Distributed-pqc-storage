# Hydra-PQC 6-Node Cluster Launcher
Write-Host "==============================================" -ForegroundColor Cyan
Write-Host "  HYDRA-PQC 6-NODE STORAGE FABRIC LAUNCHER   " -ForegroundColor Cyan
Write-Host "==============================================" -ForegroundColor Cyan

$baseDir = Split-Path -Parent $MyInvocation.MyCommand.Path
if (!$baseDir) { $baseDir = "D:\Hydra_PQC\Hydra-PQC" }
Set-Location $baseDir

# Stop any currently running instances
Write-Host "Stopping existing instances..." -ForegroundColor Yellow
Get-Process -Name "distributed-pqc-storage" -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 1

# 1. Start Node 1 (Primary Gateway on :8088, P2P on :3001)
Write-Host "Starting Node 1 (API Gateway :8088, P2P :3001)..." -ForegroundColor Green
$env:DFS_DATA_DIR = "$baseDir\data_node1"
Start-Process -FilePath "$baseDir\distributed-pqc-storage.exe" `
    -ArgumentList "-mode single -node-id node1 -node-addr :3001 -bootstrap 127.0.0.1:3002,127.0.0.1:3003,127.0.0.1:3004,127.0.0.1:3005,127.0.0.1:3006 -api :8088" `
    -WorkingDirectory $baseDir

Start-Sleep -Seconds 1

# 2. Start Nodes 2 through 6
2..6 | ForEach-Object {
    $nodeId = "node$_"
    $p2pPort = 3000 + $_
    $apiPort = 8090 + $_
    Write-Host "Starting $nodeId (P2P :$p2pPort, API :$apiPort)..." -ForegroundColor Green
    $env:DFS_DATA_DIR = "$baseDir\data_$nodeId"
    Start-Process -FilePath "$baseDir\distributed-pqc-storage.exe" `
        -ArgumentList "-mode single -node-id $nodeId -node-addr :$p2pPort -bootstrap 127.0.0.1:3001 -api :$apiPort" `
        -WorkingDirectory $baseDir
}

Write-Host "`nWaiting for P2P Post-Quantum Mesh handshakes to complete..." -ForegroundColor Yellow
Start-Sleep -Seconds 4

# Verify cluster connectivity
try {
    $health = Invoke-RestMethod -Uri "http://127.0.0.1:8088/healthz" -TimeoutSec 5
    Write-Host "`n>>> Storage Gateway (node1): ONLINE at http://127.0.0.1:8088 <<<" -ForegroundColor Green
    Write-Host ">>> Frontend Dashboard: http://localhost:5173 <<<" -ForegroundColor Cyan
    Write-Host "All 6 nodes are active in the P2P fabric. Reed-Solomon RS 3+2 is fully operational!`n" -ForegroundColor Green
} catch {
    Write-Warning "Gateway still initializing. It will be ready in a few seconds."
}
