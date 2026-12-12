# Dev: demo mode, open the long "Yossi" chat, send a few messages, screenshot.
# Used to check the conversation follows new messages to the bottom.
param([string]$Exe = "$PSScriptRoot\..\SlimChat-dev.exe", [int]$Count = 3)
$p = Start-Process $Exe -ArgumentList "--demo" -PassThru
Start-Sleep 5
Add-Type @"
using System; using System.Runtime.InteropServices;
public static class WS { [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n); }
"@
[void][WS]::ShowWindow($p.MainWindowHandle, 9); Start-Sleep 1
& "$PSScriptRoot\click.ps1" -X 100 -Y 220 | Out-Null; Start-Sleep 2
for ($i = 1; $i -le $Count; $i++) {
  & "$PSScriptRoot\type.ps1" -Text "new message $i - הודעה חדשה" -Enter | Out-Null
  Start-Sleep -Milliseconds 800
}
Start-Sleep 2
& "$PSScriptRoot\shot.ps1"
Stop-Process -Id $p.Id
