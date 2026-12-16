#requires -RunAsAdministrator
#requires -Version 7.2
param([string]$Address,[ValidateRange(1024,65535)][int]$Port=24443,[switch]$Remove,[switch]$CurrentWifi)
. "$PSScriptRoot\HydraCommon.ps1"
$name="Hydra-LAN-$Port"
if (!$Remove) { $lan=Get-HydraInterface $Address }
Get-NetFirewallRule -Name $name -ErrorAction SilentlyContinue | Remove-NetFirewallRule
if (!$Remove -and $CurrentWifi) {
    # Follow DHCP on this adapter. The relay also verifies each source against the selected prefix.
    New-NetFirewallRule -Name $name -DisplayName $name -Profile Private,Public -Direction Inbound -Action Allow -Protocol TCP -LocalPort $Port -InterfaceAlias $lan.Alias -RemoteAddress LocalSubnet -Program (Get-Command python.exe).Source
} elseif (!$Remove) {
    New-NetFirewallRule -Name $name -DisplayName $name -Profile $lan.Profile -Direction Inbound -Action Allow -Protocol TCP -LocalPort $Port -LocalAddress $lan.IP -InterfaceAlias $lan.Alias -RemoteAddress $lan.Subnet
}
