# Dev: runs the dev exe in demo mode, opens the long chat, prints total memory.
param([string]$Exe = "$PSScriptRoot\..\SlimChat-dev.exe", [string]$BrowserArgs = "")
if ($BrowserArgs) { $env:SLIMCHAT_BROWSER_ARGS = $BrowserArgs } else { Remove-Item Env:SLIMCHAT_BROWSER_ARGS -ErrorAction SilentlyContinue }
$p = Start-Process $Exe -ArgumentList "--demo" -PassThru
Start-Sleep 5
Add-Type @"
using System; using System.Runtime.InteropServices;
public static class WD { [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n); }
"@
[void][WD]::ShowWindow($p.MainWindowHandle, 9); Start-Sleep 2
& "$PSScriptRoot\memtree.ps1" -RootPid $p.Id
Stop-Process -Id $p.Id
