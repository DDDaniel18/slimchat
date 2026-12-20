Add-Type @"
using System; using System.Runtime.InteropServices;
public static class F { [DllImport("user32.dll")] public static extern IntPtr FindWindow(string c, string t);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n); [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h); }
"@
$h=[F]::FindWindow("webview","SlimChat demo"); [void][F]::ShowWindow($h,9); [void][F]::SetForegroundWindow($h); "front $h"
