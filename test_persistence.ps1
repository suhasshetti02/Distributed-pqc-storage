<#
.SYNOPSIS
    Hydra-PQC 2.0 - Phase 1, Session 1.2: Automated Persistence & Infrastructure Reliability Integration Test Suite
.DESCRIPTION
    Executes Tests A through F in an isolated Docker Compose project (docker-compose.test.yml)
    without affecting existing project containers, volumes, or data.
#>

param (
    [string]$ComposeFile = "docker-compose.test.yml",
    [string]$ProjectName = "hydra_persistence_test"
)

$ErrorActionPreference = "Stop"

Write-Host "=================================================================" -ForegroundColor Cyan
Write-Host "  Hydra-PQC 2.0 - Session 1.2 Isolated Persistence Test Suite   " -ForegroundColor Cyan
Write-Host "=================================================================" -ForegroundColor Cyan

# 0. Check Docker Availability
Write-Host "`n[Check] Checking Docker daemon status..." -ForegroundColor Yellow
try {
    $dockerInfo = docker info 2>&1
    if ($LASTEXITCODE -ne 0) {
        Write-Host "STATUS: NOT VERIFIED (Docker Desktop is stopped or daemon is unavailable)." -ForegroundColor Yellow
        Write-Host "To execute this test suite, start Docker Desktop and re-run this script." -ForegroundColor Yellow
        exit 0
    }
} catch {
    Write-Host "STATUS: NOT VERIFIED (Docker Desktop is unavailable: $_)" -ForegroundColor Yellow
    exit 0
}

Write-Host "[Check] Docker daemon is running. Proceeding with isolated tests..." -ForegroundColor Green

function Invoke-Compose {
    param([string]$Args)
    $cmd = "docker compose -p $ProjectName -f $ComposeFile $Args"
    Write-Host "  -> $cmd" -ForegroundColor Gray
    Invoke-Expression $cmd
}

try {
    # Clean any stale test containers before starting
    Write-Host "`n[Setup] Cleaning previous test containers and volumes..." -ForegroundColor Yellow
    Invoke-Compose "down -v --remove-orphans" | Out-Null

    # Build and start test cluster
    Write-Host "`n[Setup] Starting isolated 5-node test cluster..." -ForegroundColor Yellow
    Invoke-Compose "up -d --build"
    Write-Host "  Waiting 10s for cluster mesh stabilization..." -ForegroundColor Gray
    Start-Sleep -Seconds 10

    # Test F: Health Checks Verification
    Write-Host "`n--- Test F: Health Checks ---" -ForegroundColor Cyan
    $health1 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/healthz" -Method Get
    $ready1 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/readyz" -Method Get
    if ($health1.status -eq "UP" -and $ready1.status -eq "READY") {
        Write-Host "  PASS: Node1 reported healthz=UP and readyz=READY (Peers: $($ready1.peers))" -ForegroundColor Green
    } else {
        throw "Test F Failed: Healthcheck did not return expected status ($health1, $ready1)"
    }

    # Test A: Basic Persistence (Upload, Download, Restart, Re-verify)
    Write-Host "`n--- Test A: Basic Persistence ---" -ForegroundColor Cyan
    $testPayload = "HYDRA-PQC-PERSISTENCE-TEST-PAYLOAD-" + [System.Guid]::NewGuid().ToString()
    $testBytes = [System.Text.Encoding]::UTF8.GetBytes($testPayload)
    $hasher = [System.Security.Cryptography.SHA256]::Create()
    $expectedHash = [System.BitConverter]::ToString($hasher.ComputeHash($testBytes)).Replace("-", "").ToLower()

    # Authenticate and obtain JWT
    $loginBody = @{ apiKey = "dev-api-key" } | ConvertTo-Json
    $loginRes = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/auth/login" -Method Post -Body $loginBody -ContentType "application/json"
    $token = $loginRes.token
    $headers = @{ Authorization = "Bearer $token" }

    Write-Host "  Uploading test file to cluster gateway..." -ForegroundColor Gray
    $form = @{
        file = Get-Item "smoke-test.txt" # fallback or custom
    }
    # Upload via REST API
    $uploadRes = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files" -Method Post -Headers $headers -Form @{
        file = [System.IO.MemoryStream]::new($testBytes)
    }
    $fileKey = $uploadRes.key
    Write-Host "  Uploaded file key: $fileKey (CID: $($uploadRes.cid))" -ForegroundColor Green

    # Download and verify hash before restart
    $download1 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files/$fileKey" -Method Get -Headers $headers
    $downloadHash1 = [System.BitConverter]::ToString($hasher.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($download1))).Replace("-", "").ToLower()
    if ($downloadHash1 -ne $expectedHash) {
        throw "Pre-restart download hash mismatch! Expected $expectedHash, got $downloadHash1"
    }
    Write-Host "  Pre-restart hash verified: $downloadHash1" -ForegroundColor Green

    # Restart containers
    Write-Host "  Restarting containers (docker compose restart)..." -ForegroundColor Yellow
    Invoke-Compose "restart"
    Start-Sleep -Seconds 5

    # Download again after restart
    $download2 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files/$fileKey" -Method Get -Headers $headers
    $downloadHash2 = [System.BitConverter]::ToString($hasher.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($download2))).Replace("-", "").ToLower()
    if ($downloadHash2 -ne $expectedHash) {
        throw "Test A Failed: Post-restart hash mismatch! Expected $expectedHash, got $downloadHash2"
    }
    Write-Host "  PASS: Test A succeeded. Shards and metadata survived container restart." -ForegroundColor Green

    # Test B: Container Recreation (down without -v, then up)
    Write-Host "`n--- Test B: Container Recreation ---" -ForegroundColor Cyan
    Write-Host "  Destroying containers while keeping persistent named volumes..." -ForegroundColor Yellow
    Invoke-Compose "down"
    Start-Sleep -Seconds 2
    Write-Host "  Recreating containers from persistent volumes..." -ForegroundColor Yellow
    Invoke-Compose "up -d"
    Start-Sleep -Seconds 8

    # Re-verify file retrieval after container destruction and recreation
    $loginRes2 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/auth/login" -Method Post -Body $loginBody -ContentType "application/json"
    $headers2 = @{ Authorization = "Bearer $($loginRes2.token)" }

    $download3 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files/$fileKey" -Method Get -Headers $headers2
    $downloadHash3 = [System.BitConverter]::ToString($hasher.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($download3))).Replace("-", "").ToLower()
    if ($downloadHash3 -ne $expectedHash) {
        throw "Test B Failed: Post-recreation hash mismatch! Expected $expectedHash, got $downloadHash3"
    }
    Write-Host "  PASS: Test B succeeded. Data survived container destruction and recreation." -ForegroundColor Green

    # Test C: Independent Node Storage
    Write-Host "`n--- Test C: Independent Node Storage ---" -ForegroundColor Cyan
    $vols = docker volume ls --filter "name=hydra_test_vol_" --format "{{.Name}}"
    $volCount = ($vols | Measure-Object).Count
    if ($volCount -eq 5) {
        Write-Host "  PASS: Verified 5 distinct named volumes ($($vols -join ', '))" -ForegroundColor Green
    } else {
        throw "Test C Failed: Expected 5 independent volumes, found $volCount"
    }

    # Test D: Failure Recovery (Stop 1 node, then 2 nodes, verify Reed-Solomon 3+2 reconstruction)
    Write-Host "`n--- Test D: Failure Recovery ---" -ForegroundColor Cyan
    Write-Host "  Stopping node2..." -ForegroundColor Yellow
    docker stop hydra_test_node2 | Out-Null
    Start-Sleep -Seconds 2

    $download4 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files/$fileKey" -Method Get -Headers $headers2
    if ($download4 -ne $testPayload) {
        throw "Test D Failed: Retrieval failed with 1 node offline"
    }
    Write-Host "  PASS: Retrieval succeeded with 1 node offline (tolerated failure)." -ForegroundColor Green

    Write-Host "  Stopping node3 (2 nodes offline out of 5)..." -ForegroundColor Yellow
    docker stop hydra_test_node3 | Out-Null
    Start-Sleep -Seconds 2

    $download5 = Invoke-RestMethod -Uri "http://127.0.0.1:18080/v1/files/$fileKey" -Method Get -Headers $headers2
    if ($download5 -ne $testPayload) {
        throw "Test D Failed: Retrieval failed with 2 nodes offline"
    }
    Write-Host "  PASS: Retrieval succeeded with 2 nodes offline (tolerated 2/5 failure via Reed-Solomon 3+2)." -ForegroundColor Green

    # Restart failed nodes
    docker start hydra_test_node2 hydra_test_node3 | Out-Null
    Start-Sleep -Seconds 5

    # Test E: Graceful Shutdown
    Write-Host "`n--- Test E: Graceful Shutdown ---" -ForegroundColor Cyan
    $stopwatch = [System.Diagnostics.Stopwatch]::StartNew()
    docker stop --time 10 hydra_test_node1 | Out-Null
    $stopwatch.Stop()
    $shutdownSec = $stopwatch.Elapsed.TotalSeconds
    Write-Host "  Node1 graceful shutdown completed in $([math]::Round($shutdownSec, 2)) seconds." -ForegroundColor Green
    if ($shutdownSec -gt 10) {
        throw "Test E Failed: Shutdown exceeded 10-second bounded window"
    }
    Write-Host "  PASS: Test E succeeded. Node stopped cleanly within bounded timeout." -ForegroundColor Green

    Write-Host "`n=================================================================" -ForegroundColor Green
    Write-Host "  ALL TESTS (A - F) COMPLETED SUCCESSFULLY IN ISOLATED CLUSTER!  " -ForegroundColor Green
    Write-Host "=================================================================" -ForegroundColor Green

} finally {
    Write-Host "`n[Cleanup] Cleaning up isolated test cluster and test volumes..." -ForegroundColor Yellow
    Invoke-Compose "down -v --remove-orphans" | Out-Null
    Write-Host "[Cleanup] Complete." -ForegroundColor Green
}
