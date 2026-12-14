# Installs dcn for this user into %LOCALAPPDATA%\dcn and adds it to PATH.
#   powershell -ExecutionPolicy Bypass -File install.ps1            install
#   ... install.ps1 -Hub        also open the hub's ports in Windows Firewall (run as administrator)
#   ... install.ps1 -HostApps   also let other machines open apps here through Remote Desktop
#                               (Windows Pro; run as administrator)
param([switch]$Hub, [switch]$HostApps)
$ErrorActionPreference = "Stop"
$dest = Join-Path $env:LOCALAPPDATA "dcn"
New-Item -ItemType Directory -Force -Path $dest | Out-Null
Copy-Item -Force (Join-Path $PSScriptRoot "dcn.exe") (Join-Path $dest "dcn.exe")
Unblock-File (Join-Path $dest "dcn.exe")
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not ($userPath -split ";" | Where-Object { $_ -eq $dest })) {
    [Environment]::SetEnvironmentVariable("Path", ($userPath.TrimEnd(";") + ";" + $dest), "User")
    Write-Host "added $dest to PATH (open a new terminal to use it)"
}
Write-Host "installed $dest\dcn.exe"

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (($Hub -or $HostApps) -and -not $admin) { throw "-Hub and -HostApps change system settings: run PowerShell as administrator" }
if ($Hub) {
    New-NetFirewallRule -DisplayName "dcn hub" -Direction Inbound -Protocol TCP -LocalPort 7340 -Action Allow -Profile Private | Out-Null
    New-NetFirewallRule -DisplayName "dcn hub beacon" -Direction Inbound -Protocol UDP -LocalPort 7339 -Action Allow -Profile Private | Out-Null
    Write-Host "opened TCP 7340 and UDP 7339 on private networks"
}
if ($HostApps) {
    $ts = "HKLM:\System\CurrentControlSet\Control\Terminal Server"
    Set-ItemProperty -Path $ts -Name fDenyTSConnections -Value 0
    New-Item -Force -Path "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Terminal Server\TSAppAllowList" | Out-Null
    Set-ItemProperty -Path "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Terminal Server\TSAppAllowList" -Name fDisabledAllowList -Value 1
    Enable-NetFirewallRule -DisplayGroup "Remote Desktop"
    New-NetFirewallRule -DisplayName "dcn apps" -Direction Inbound -Protocol TCP -LocalPort 7342 -Action Allow -Profile Private | Out-Null
    Write-Host "Remote Desktop is on and other machines can open apps here (they sign in with a Windows account of this PC)"
}
Write-Host ""
Write-Host "Next:"
Write-Host "  on the machine that coordinates:  dcn up"
Write-Host "  on every other machine:           dcn join <code printed by dcn up>"
Write-Host "  start at every login:             dcn service install"
