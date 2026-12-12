# Dev aid: types text (then optionally Enter) into the focused element of the
# SlimChat WebView via WM_CHAR, without touching the real keyboard.
param([string]$Text, [switch]$Enter)
. "$PSScriptRoot\click.ps1" -X -1 -Y -1 | Out-Null
$top = [WC]::FindWindow("webview", "SlimChat demo")
$h = [WC]::Find($top, "Chrome_RenderWidgetHostHWND")
foreach ($ch in $Text.ToCharArray()) { [void][WC]::PostMessage($h, 0x0102, [IntPtr][int]$ch, [IntPtr]1) }
if ($Enter) {
  [void][WC]::PostMessage($h, 0x0100, [IntPtr]0x0D, [IntPtr]1)          # WM_KEYDOWN Enter
  [void][WC]::PostMessage($h, 0x0101, [IntPtr]0x0D, [IntPtr]0xC0000001) # WM_KEYUP
}
"typed"
