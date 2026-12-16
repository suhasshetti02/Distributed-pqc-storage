#requires -Version 7.2
param([switch]$Demo,[string]$Address, [switch]$LocalOnly, [switch]$FaultTest, [switch]$CurrentWifi,
      [ValidateSet('One','Two')][string]$Trial,
      [ValidateRange(1024,65535)][int]$Port=24443,
      [ValidateRange(1,2048)][int]$MaxMiB=100,
      [ValidateRange(60,3600)][int]$TimeoutSeconds=300,
      [switch]$DisposableHttp, [switch]$ReuseBuild)
if ($Demo -and ($Trial -or $FaultTest -or $LocalOnly -or $DisposableHttp -or $Port -ne 24443)) { throw 'Demo requires the dedicated HTTPS LAN configuration.' }
if ($Trial) { $FaultTest=$true }
if (!$Demo -and !$FaultTest -and (docker ps -q --filter 'label=com.docker.compose.project=hydra-showcase')) {
    throw 'Stop the demo with Stop-HydraLAN.ps1 -Demo before starting the fallback.'
}
. "$PSScriptRoot\HydraCommon.ps1"
if ($FaultTest -and !$PSBoundParameters.ContainsKey('Port')) { $Port=25443 }
if ($DisposableHttp -and !($FaultTest -and $LocalOnly)) { throw 'HTTP requires -FaultTest -LocalOnly and disposable data.' }
if ($LocalOnly) {
    $Address='127.0.0.1'
    $subnet='127.0.0.1/32'
} else {
    $lan=Get-HydraInterface $Address
    $Address=$lan.IP
    $subnet=$lan.Subnet
}
if ((Invoke-HydraDocker version --format '{{.Server.Os}}') -ne 'linux') { throw 'Start Docker Desktop in Linux container mode.' }
New-Item -Type Directory -Force -Path $state | Out-Null
icacls $state /inheritance:r /grant:r "$([System.Security.Principal.WindowsIdentity]::GetCurrent().Name):(OI)(CI)F" | Out-Null
if ($LASTEXITCODE) { throw 'Cannot protect local configuration' }
New-Item -Type Directory -Force -Path "$state\gateway","$state\build" | Out-Null
$credentials="$state\storage.env"
$keyNames='MASTER_KEY','CLUSTER_KEY','JWT_SECRET'
$passwordNames='ADMIN_PASSWORD','WRITER_PASSWORD','READER_PASSWORD'
if (!(Test-Path $credentials)) {
    $existing=Invoke-HydraDocker volume ls -q --filter "label=com.docker.compose.project=$project"
    if ($existing) { throw 'Restore the original storage.env before opening existing volumes.' }
    $keys=foreach ($name in ($keyNames + $passwordNames)) {
        $bytes=[byte[]]::new(24)
        [Security.Cryptography.RandomNumberGenerator]::Fill($bytes)
        "DFS_$name="+[Convert]::ToBase64String($bytes)
    }
    if ($Demo -and (Test-Path "$env:LOCALAPPDATA\hydra-lan\storage.env")) {
        $previous=Get-Content "$env:LOCALAPPDATA\hydra-lan\storage.env" | Where-Object { $_ -match '^DFS_(ADMIN|READER|WRITER)_PASSWORD=' }
        $keys=@($keys | Where-Object { $_ -notmatch '_PASSWORD=' }) + @($previous)
    }
    Set-Content $credentials $keys -Encoding ascii
}
$values=Get-Content $credentials -Raw | ConvertFrom-StringData
foreach ($name in $keyNames) {
    if ($values["DFS_$name"] -notmatch '^[A-Za-z0-9+/]{32}$') { throw "Invalid DFS_$name" }
}
foreach ($name in $passwordNames) {
    $password = $values["DFS_$name"]
    if ($password.Length -lt 5 -or [Text.Encoding]::UTF8.GetByteCount($password) -gt 72) {
        throw "DFS_$name must be at least 5 characters and at most 72 UTF-8 bytes."
    }
}
Stop-HydraForward
$mode='https'
$tls='ssl'
$cert='ssl_certificate /etc/hydra/server.crt; ssl_certificate_key /etc/hydra/server.key; ssl_protocols TLSv1.2 TLSv1.3;'
if ($DisposableHttp) {
    $mode='http'
    $tls=$cert=''
} else {
    if ($Demo -and !(Test-Path "$state\gateway\server.crt")) {
        $prior=Join-Path $env:LOCALAPPDATA 'hydra-lan'
        foreach ($file in 'ca.pem','Hydra-CA.crt','gateway\server.crt','gateway\server.key') {
            if (Test-Path "$prior\$file") { Copy-Item "$prior\$file" "$state\$file" }
        }
    }
    python "$PSScriptRoot\lan_certificate.py" $state $Address
    if ($LASTEXITCODE) { throw 'Certificate setup failed' }
    $ca=[Security.Cryptography.X509Certificates.X509Certificate2]::new("$state\Hydra-CA.crt")
    if (!(Test-Path "Cert:\CurrentUser\Root\$($ca.Thumbprint)")) {
        Write-Host "Trust this 30-day host-specific demo CA in CurrentUser\Root for browser access: $state\Hydra-CA.crt"
    }
}
$url="$mode"+'://' + $Address + ':' + $Port
$bridge=if ($FaultTest) {'10.227.0'} else {'10.226.0'}
if ($Trial -eq 'One') { $bridge='10.228.0' }
if ($Trial -eq 'Two') { $bridge='10.229.0' }
if ($Demo) { $bridge='10.230.0' }
$bytes=[long]$MaxMiB*1MB
$target=$Port
$peer='$remote_addr'
if (!$LocalOnly) {
    $target=if ($FaultTest) { 25444 } else { 24444 }
    $tls+=' proxy_protocol'
    $peer='$proxy_protocol_addr'
}
@("STATE=$($state.Replace('\','/'))","PORT=$target","URL=$url","SUBNET=$subnet","BRIDGE=$bridge","MAX_BYTES=$bytes","TIMEOUT=$TimeoutSeconds") | Set-Content $settings
$template=Get-Content "$PSScriptRoot\lan.conf.template" -Raw
if ($project -eq 'hydra-lan') {
    $template=$template.Replace('    location /v1/',(Get-Content "$PSScriptRoot\trials.conf" -Raw)+"    location /v1/")
}
if ($Demo) {
    $template=$template.Replace('    location /v1/',(Get-Content "$PSScriptRoot\demo.conf" -Raw)+"    location /v1/")
}
$template.Replace('$remote_addr',$peer).Replace('@TLS@',$tls).Replace('@CERT@',$cert).Replace('@IP@',$Address).Replace('@SIZE@',($bytes+1MB).ToString()).Replace('@TIME@',"$TimeoutSeconds") | Set-Content "$state\gateway\site.conf"
Invoke-HydraDocker @compose config --quiet
if (!$ReuseBuild) {
    Push-Location $root
    $oldFrontend=$env:VITE_HYDRA_SHOWCASE
    $env:VITE_HYDRA_SHOWCASE=if ($Demo) { '1' } else { '0' }
    $oldOS=$env:GOOS
    $oldCGO=$env:CGO_ENABLED
    try {
        $env:GOOS='linux'
        $env:CGO_ENABLED='0'
        go build -o "$state\build\hydra" .
        if ($LASTEXITCODE) { throw 'Backend build failed' }
        @('FROM nginx:alpine','WORKDIR /app','COPY --chmod=755 hydra /app/hydra','ENTRYPOINT ["/app/hydra"]') | Set-Content "$state\build\Dockerfile"
        Invoke-HydraDocker build -t "$project-storage:local" "$state\build"
        npm.cmd --prefix frontend run build -- --outDir "$state\web"
        if ($LASTEXITCODE) { throw 'Web build failed' }
    } finally {
        $env:VITE_HYDRA_SHOWCASE=$oldFrontend
        $env:GOOS=$oldOS
        $env:CGO_ENABLED=$oldCGO
        Pop-Location
    }
}
if (!(Test-Path "$state\web\index.html")) { throw 'Run without -ReuseBuild first.' }
if ($Demo) {
    # Finish the build before releasing the old HTTPS address.
    foreach ($trialName in 'One','Two') {
        if (Invoke-HydraDocker ps -q --filter "label=com.docker.compose.project=hydra-drill-$($trialName.ToLowerInvariant())") {
            & "$PSScriptRoot\Stop-HydraLAN.ps1" -Trial $trialName
        }
    }
    if (Invoke-HydraDocker ps -q --filter 'label=com.docker.compose.project=hydra-lan') {
        & "$PSScriptRoot\Stop-HydraLAN.ps1"
    }
}
Invoke-HydraDocker @compose up -d --wait --wait-timeout 360
Invoke-HydraDocker @compose restart gateway
if (!$LocalOnly) {
    $arguments=@(('"' + "$PSScriptRoot\lan_forward.py" + '"'), $Address, $subnet, $Port, $target)
    $listener=Start-Process -FilePath (Get-Command python.exe).Source -ArgumentList $arguments -WindowStyle Hidden -PassThru -RedirectStandardError "$state\forward.log"
    @{Id=$listener.Id; Started=$listener.StartTime.Ticks.ToString()} | ConvertTo-Json | Set-Content "$state\forward.json"
}
python "$PSScriptRoot\lan_smoke.py" $state --health
if ($LASTEXITCODE) { throw 'Gateway health failed' }
if ($Demo -or $project -eq 'hydra-lan') { Start-TrialController }
Write-Host "Hydra gateway $url ($subnet)"
