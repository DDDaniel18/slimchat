# Saves a PNG screenshot of the SlimChat window (dev aid for checking the UI).
param([string]$Out = "$env:TEMP\slimchat-shot.png")
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System; using System.Runtime.InteropServices;
public static class W {
  [StructLayout(LayoutKind.Sequential)] public struct R { public int L, T, Rt, B; }
  [DllImport("user32.dll")] public static extern IntPtr FindWindow(string c, string t);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out R r);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint flags);
}
"@
[void][W]::SetProcessDPIAware()
$h = [W]::FindWindow("webview", "SlimChat demo")
if ($h -eq [IntPtr]::Zero) { Write-Error "SlimChat window not found"; exit 1 }
$r = New-Object W+R; [void][W]::GetWindowRect($h, [ref]$r)
$bmp = New-Object System.Drawing.Bitmap ($r.Rt - $r.L), ($r.B - $r.T)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$dc = $g.GetHdc(); [void][W]::PrintWindow($h, $dc, 2); $g.ReleaseHdc($dc)  # 2 = PW_RENDERFULLCONTENT
$bmp.Save($Out, [System.Drawing.Imaging.ImageFormat]::Png)
$Out
