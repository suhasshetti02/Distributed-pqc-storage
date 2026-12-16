# Hydra-PQC over Wi-Fi

## Start the host

Use Windows PowerShell 7.2+ (pwsh), Docker Desktop in Linux container mode, Go 1.26, Node with npm, and Python 3.12 with cryptography 42 or newer. Start Docker Desktop first. On a fresh host run these once from the repository.

```powershell
Set-Location D:\Hydra_PQC\Hydra-PQC
python -m pip install "cryptography>=42"
npm.cmd --prefix frontend ci
docker pull nginx:alpine
```

For Wi-Fi that you authorize, run the following once in **elevated PowerShell 7**. Windows requires elevation to change inbound rules.

```powershell
Set-Location D:\Hydra_PQC\Hydra-PQC
.\scripts\Set-HydraFirewall.ps1 -CurrentWifi
```

This permits the Python relay on TCP 24443 on the selected Wi-Fi adapter from LocalSubnet on Private and Public profiles. The relay checks the actual source IP against the selected network prefix before forwarding. Anyone on that subnet can reach the login screen while it runs. Use a network you trust. For a Private-only rule tied to one IP and subnet, omit -CurrentWifi from both setup and startup.

In a normal PowerShell 7 window run

```powershell
Set-Location D:\Hydra_PQC\Hydra-PQC
.\scripts\Start-HydraLAN.ps1 -CurrentWifi
.\scripts\Test-HydraLAN.ps1
```

Use the **printed HTTPS URL**. The URL and QR are also under **Account → Connect device** for admins. After changing Wi-Fi, rerun the following to detect the new IP and subnet, update the certificate if needed and reuse the existing images and data.

```powershell
.\scripts\Start-HydraLAN.ps1 -CurrentWifi -ReuseBuild
```

Omit -ReuseBuild after source changes. Use -Address with a specific active physical adapter IPv4 address if detection is ambiguous. The advertised URL derives from this address and -Port (default 24443). Match the firewall port to any change. Set -MaxMiB 100 and -TimeoutSeconds 300 to override limits. Nginx allows an extra 1 MiB for multipart framing. The API checks actual file size. Use -LocalOnly for loopback HTTPS. A network change requires restarting the launcher, even when DHCP reuses the same IP.

## Trust and sign in

The first start creates a host-specific 30-day CA and server certificate. The CA private key exists only during generation. The server key stays outside the web root. When the IP changes or renewal occurs, remove previous trust and install the new public certificate. Verify the SHA-256 fingerprint over a trusted channel.

```powershell
$folder = "$env:LOCALAPPDATA\hydra-lan"
Get-FileHash "$folder\Hydra-CA.crt" -Algorithm SHA256
certutil.exe -user -addstore Root "$folder\Hydra-CA.crt"
```

1. Copy **only Hydra-CA.crt** to authorized devices over a trusted channel such as USB. On another Windows laptop run the same certutil command with the copied file path. On macOS use Keychain Access to import and trust it for SSL.
2. On iOS install the downloaded profile in Settings, then enable trust under General → About → Certificate Trust Settings. On Android use Security → Encryption & credentials → Install a certificate → CA certificate. Menu names vary. Use a browser that honors local trust.
3. Join the same Wi-Fi. Scan the admin QR or open the exact printed HTTPS address. Stop if the browser reports a certificate error. Clients need only a browser.
4. Open the local storage.env privately on the host. The launcher generates independent random passwords for admin, writer and reader. Give each tester only the password for their role. Keep the file paired with the Docker volumes. It also contains storage keys. Never share the file or project it.
5. Remove trust afterward. On Windows run the command below while the matching certificate is still present. For an older issuer remove its matching thumbprint from Current User → Trusted Root Certification Authorities. On mobile remove the Hydra profile or user CA. On macOS remove it from Keychain Access.

```powershell
$ca = [Security.Cryptography.X509Certificates.X509Certificate2]::new("$folder\Hydra-CA.crt")
certutil.exe -user -delstore Root $ca.Thumbprint
```

## Demonstrate and verify

Open Files on two devices. Sign in as writer on one and reader on the other. Upload disposable data with RS 3+2. Watch the reader list change, inspect the filename for its hash, and use Highlight shards or Storage → Fabric to inspect placement. Download and compare Get-FileHash on both machines. Confirm the reader cannot mutate objects. Disconnect the reader briefly, upload another object, reconnect and check reconciliation. Test-HydraLAN uses independent accounts, checks actual shard holders and hashes, and deletes its own disposable objects. Repeated logins from one IP can hit five attempts per minute.

Access is shared by role. Anyone with read access can see shared files. Login returns a 24-hour bearer JWT held in tab session storage. Sign-out clears local state. An already copied token remains valid until expiry. Live events use authenticated fetch streaming plus periodic status reconciliation. The browser buffers downloads as blobs. For an interrupted transfer check the file list before retrying. A committed upload may outlive a lost response. Concurrent updates and deletes must send X-Object-Version with the current version. New uploads can send zero.

## Isolated recovery exercise

Use a separate loopback-only project with disposable credentials and data. HTTP here is an explicit option only for this isolated test. Omit -DisposableHttp for HTTPS and trust the certificate from the hydra-lan-test folder.

```powershell
.\scripts\Start-HydraLAN.ps1 -LocalOnly -FaultTest -DisposableHttp
```

Open http://127.0.0.1:25443 in two browser profiles. Use the accounts in the separate hydra-lan-test storage.env. Upload one disposable RS 3+2 file, confirm node2 holds a shard and node6 is standby. Run the following with the service interruption confined to this test project.

```powershell
try {
    docker stop hydra-lan-test-node2-1
    Read-Host 'Download on client B, compare SHA-256 and inspect recovery onto node6. Press Enter to restore node2'
} finally {
    docker start hydra-lan-test-node2-1
}
```

Check that all six nodes return and download again. A promoted spare may remain active after repair. Stop the isolated project with .\scripts\Stop-HydraLAN.ps1 -FaultTest.

## Boundaries and troubleshooting

The Windows relay passes TLS through to Nginx on Docker loopback port 24444. Nginx serves the production SPA and proxies /v1/ to node1:8080. The storage nodes have project-specific volumes and no published ports. Browser TLS protects the Wi-Fi hop. ML-KEM protects inter-node key establishment. AES-256-GCM protects stored shards. Six logical nodes on one laptop share the same host, disk and power failure risks. The LAN project starts with independent storage. Other demo or preview containers may expose their own ports.

- **Wrong address or port** — check Get-NetConnectionProfile, Get-NetIPAddress -AddressFamily IPv4 and Get-NetTCPConnection -State Listen. Rerun startup after DHCP changes. Check forward.log under the local state folder.
- **Host works but phone cannot connect** — verify matching subnet, firewall profile, Wi-Fi adapter, Python executable and port. Reapply the firewall command after changing adapters or Python. Guest networks and institutional access points may isolate clients. Use a trusted Wi-Fi network that allows peer traffic.
- **Trust error** — check time, IP and issuer fingerprint. Renew with startup and reinstall the matching CA. Avoid certificate bypasses.
- **Docker or gateway issues** — check docker version, docker ps and docker logs hydra-lan-gateway-1. Ensure the 10.226.0.0/24 and test 10.227.0.0/24 bridges do not overlap existing routes. Allow time for all peers to join. Rebuild after source changes. Avoid running two startup commands simultaneously.
- **Shutdown** — run .\scripts\Stop-HydraLAN.ps1. Volumes and keys persist. To remove the rule run .\scripts\Set-HydraFirewall.ps1 -Remove elevated.
