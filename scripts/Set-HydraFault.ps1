#requires -Version 5.1
param(
    [Parameter(Mandatory)][ValidateSet('One','Two')][string]$Trial,
    [Parameter(Mandatory)][ValidateSet('Fail','Restore','Boundary')][string]$Action
)
. "$PSScriptRoot\HydraCommon.ps1"
if ($project -notin 'hydra-drill-one','hydra-drill-two') { throw 'Only isolated drill projects are eligible.' }
$gateway=Invoke-HydraDocker @compose ps -q node1
if (!$gateway) { throw 'Start the disposable trial first.' }
$labels = Invoke-HydraDocker inspect --format '{{json .Config.Labels}}' $gateway | ConvertFrom-Json
if ($labels.'hydra.disposable' -ne 'true' -or $labels.'com.docker.compose.project' -ne $project) {
    throw 'Missing disposable project marker or unexpected Compose project.'
}
if ($Action -eq 'Restore') {
    Invoke-HydraDocker @compose start --wait --wait-timeout 120 node2 node3 node4 node5
} else {
    $targets=@('node2')
    if ($Trial -eq 'Two') { $targets+='node3' }
    if ($Action -eq 'Boundary') { $targets=@('node3','node4','node5') }
    # Kill just the selected test processes together, preserving all volumes.
    Invoke-HydraDocker @compose kill -s SIGKILL @targets
}
