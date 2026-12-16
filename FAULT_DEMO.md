# Hydra-PQC shared LAN demo

From the project directory in PowerShell 7.2 or later run

```powershell
.\scripts\Start-HydraDemo.ps1
```

Use the HTTPS address printed by startup on every device. The current address is [Hydra-PQC](https://192.168.1.136:24443). The host needs Docker Desktop, Python with aiohttp and cryptography, and the existing LAN configuration. Use `-Rebuild` after source changes with Go and the frontend dependencies installed. No new browser trust or firewall permissions are applied.

The dedicated `hydra-showcase` project has one gateway, six nodes and separate storage and signing keys. Its initial admin, writer and reader passwords are copied from the existing LAN accounts. Keep %LOCALAPPDATA%\hydra-showcase\storage.env private and preserve it with the volumes. Refresh old tabs and sign in again. Use separate browser profiles or devices for different roles.

## Present from Overview → Storage fabric

1. Choose **Prepare Demo**. This rechecks all six peers, copies any current spare placements to distinct active holders, verifies the copies and creates a new 256 KiB RS 3+2 object. Previous files remain stored. An authorized writer can upload another file from the shared drive. Use the object menu to follow a specific stripe.
2. Use **Stop Node** on an eligible card or choose **Fail One Node** or **Fail Two Nodes**. Confirm the named targets. Only node2–node5 are eligible. Node1 serves the API and node6 is reserved for repairs.
3. During the 20-second wait, download from a reader session and choose **Verify File Retrieval** on the dashboard. The countdown starts at disconnect detection. Reads reconstruct in memory. Returning a peer early cancels its pending repair.
4. Watch node6 take a verified replacement. One loss goes from four reachable parts to five. Two losses go from three to four and remain degraded. The repair scan duration excludes the intentional wait. **Replay Recovery** uses the recorded decoder inputs and destination. The gateway holds 512 observations in memory until restart.
5. **Start Node** brings one peer back. **Restore Nodes** brings all stopped demo peers back. Check six online and five reachable parts before preparing again. Restoring a peer does not undo a replacement. Card usage measures shard directory bytes including retained copies. Offline cards show the last sample.

## Stop and fallback

```powershell
.\scripts\Stop-HydraLAN.ps1 -Demo
```

To return to the preserved original LAN deployment after stopping the demo, run `.\scripts\Start-HydraLAN.ps1 -CurrentWifi -ReuseBuild`. It has its own files. The previous drill projects stay stopped. No databases are merged. Do not remove volumes or regenerate keys.
