param([switch]$FaultTest)
. "$PSScriptRoot\HydraCommon.ps1"
python "$PSScriptRoot\lan_smoke.py" $state
if ($LASTEXITCODE) { throw 'Hydra integration check failed' }
