#requires -Version 7.2
param([switch]$Rebuild)
$ErrorActionPreference='Stop'
docker info --format '{{.ServerVersion}}' 2>$null | Out-Null
if ($LASTEXITCODE) {
    docker desktop start
    if ($LASTEXITCODE) { throw 'Docker Desktop could not start.' }
}
$image=docker image ls -q hydra-showcase-storage:local
$reuse=(!$Rebuild -and $image -and (Test-Path "$env:LOCALAPPDATA\hydra-showcase\web\index.html"))
& "$PSScriptRoot\Start-HydraLAN.ps1" -Demo -CurrentWifi -ReuseBuild:$reuse
