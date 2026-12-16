$ErrorActionPreference = 'Stop'
$project = if ($FaultTest) { 'hydra-lan-test' } else { 'hydra-lan' }
if ($Trial -in 'One','Two') { $project='hydra-drill-'+$Trial.ToLowerInvariant() }
if ($Demo) { $project='hydra-showcase' }
$state = Join-Path $env:LOCALAPPDATA $project
$root = Split-Path $PSScriptRoot
$settings = Join-Path $state 'gateway.env'
$compose = @('compose','-p',$project,'--env-file',$settings,'-f',"$root\compose.lan.yaml")
if ($project -eq 'hydra-showcase' -or $project -like 'hydra-drill-*') { $compose += @('-f',"$root\compose.drill.yaml") }

if ($project -eq 'hydra-showcase') { $compose += @('-f',"$root\compose.demo.yaml") }

function Invoke-HydraDocker {
    & docker @args
    if ($LASTEXITCODE) { throw 'Docker operation failed' }
}

function Get-HydraInterface([string]$Address) {
    $choices = @(foreach ($adapter in Get-NetAdapter -Physical) {
        if ($adapter.Status -ne 'Up') { continue }
        $profile = Get-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue
        if ($profile.NetworkCategory -ne 'Private' -and !($CurrentWifi -and $profile.NetworkCategory -eq 'Public')) { continue }
        if ($CurrentWifi -and $adapter.PhysicalMediaType -notmatch '802.11') { continue }
        foreach ($ip in Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4) {
            if ($ip.AddressState -ne 'Preferred' -or ($Address -and $Address -ne $ip.IPAddress)) { continue }
            if ($ip.IPAddress -match '^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)') { $ip }
        }
    })
    if ($choices.Count -ne 1) { throw 'Select exactly one connected Private physical adapter using -Address, or use -LocalOnly.' }
    $ip = $choices[0]
    $network = ([ipaddress]$ip.IPAddress).GetAddressBytes()
    for ($i=0; $i -lt 4; $i++) {
        $bits = [Math]::Clamp(([int]$ip.PrefixLength - 8*$i),0,8)
        $network[$i] = $network[$i] -band (255 -shl (8-$bits))
    }
    $category=(Get-NetConnectionProfile -InterfaceIndex $ip.InterfaceIndex).NetworkCategory
    [pscustomobject]@{ IP=$ip.IPAddress; Alias=$ip.InterfaceAlias; Profile=$category.ToString(); Subnet=($network -join '.') + '/' + $ip.PrefixLength }
}

function Stop-HydraForward {
    param([ValidateSet('forward','controller')][string]$Service='forward')
    $record=Join-Path $state ($Service+'.json')
    if (!(Test-Path $record)) { return }
    $saved=Get-Content $record -Raw | ConvertFrom-Json
    $process=Get-Process -Id $saved.Id -ErrorAction SilentlyContinue
    if ($process -and $process.ProcessName -eq 'python' -and $process.StartTime.Ticks.ToString() -eq $saved.Started) {
        Stop-Process -InputObject $process
        $process.WaitForExit()
    }
}

function Start-TrialController {
    Stop-HydraForward controller
    $scriptName=if ($Demo) { 'demo_controller.py' } else { 'trial_controller.py' }
    $controller=Start-Process -FilePath (Get-Command python.exe).Source -ArgumentList ('"'+ "$PSScriptRoot\$scriptName" +'"') -WindowStyle Hidden -PassThru -RedirectStandardError "$state\controller.log"
    @{Id=$controller.Id; Started=$controller.StartTime.Ticks.ToString()} | ConvertTo-Json | Set-Content "$state\controller.json"
    Start-Sleep -Seconds 2
    if ($controller.HasExited) { throw "Trial controller failed. See $state\controller.log" }
}
