# Hydra-PQC Stop Cluster
Write-Host "Stopping all Hydra-PQC storage nodes..." -ForegroundColor Yellow
Get-Process -Name "distributed-pqc-storage" -ErrorAction SilentlyContinue | Stop-Process -Force
Write-Host "All storage nodes stopped successfully." -ForegroundColor Green
