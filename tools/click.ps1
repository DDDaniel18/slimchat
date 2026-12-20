# Dev aid: posts a left click at client coordinates (X, Y) into the SlimChat
# WebView without moving the real mouse.
param([int]$X, [int]$Y)
Add-Type @"
using System; using System.Runtime.InteropServices; using System.Text;
public static class WC {
  public delegate bool EnumProc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] public static extern IntPtr FindWindow(string c, string t);
  [DllImport("user32.dll")] public static extern bool EnumChildWindows(IntPtr h, EnumProc f, IntPtr l);
  [DllImport("user32.dll")] public static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet = CharSet.Unicode, EntryPoint = "PostMessageW")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
  public static IntPtr Find(IntPtr top, string cls) {
    IntPtr found = IntPtr.Zero;
    EnumChildWindows(top, (h, l) => { var sb = new StringBuilder(256); GetClassName(h, sb, 256);
      if (sb.ToString() == cls) { found = h; return false; } return true; }, IntPtr.Zero);
    return found;
  }
}
"@
$top = [WC]::FindWindow("webview", "SlimChat demo")
$h = [WC]::Find($top, "Chrome_RenderWidgetHostHWND")
if ($h -eq [IntPtr]::Zero) { $h = [WC]::Find($top, "Chrome_WidgetWin_1") }  # newer WebView2 runtimes
if ($h -eq [IntPtr]::Zero) { Write-Error "render widget not found"; exit 1 }
if ($X -lt 0) { return }  # loaded only for its helpers (see type.ps1)
$lp = [IntPtr](($Y -shl 16) -bor ($X -band 0xFFFF))
[void][WC]::PostMessage($h, 0x0201, [IntPtr]1, $lp)  # WM_LBUTTONDOWN
[void][WC]::PostMessage($h, 0x0202, [IntPtr]0, $lp)  # WM_LBUTTONUP
"clicked $X,$Y"
