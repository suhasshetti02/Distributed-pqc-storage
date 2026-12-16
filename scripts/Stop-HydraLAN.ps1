param([switch]$Demo,[switch]$FaultTest,[ValidateSet('One','Two')][string]$Trial)
. "$PSScriptRoot\HydraCommon.ps1"
if ($Demo -or $project -eq 'hydra-lan') { Stop-HydraForward controller }
Stop-HydraForward
Invoke-HydraDocker @compose stop
