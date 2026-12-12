# Sums the private working set of a process and all its descendants
# (SlimChat.exe + msedgewebview2.exe children). Prints per-process lines and TOTAL_MB=<n>.
param([string]$Name = "SlimChat", [int]$RootPid = 0)

$all = Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId, Name
$roots = if ($RootPid) { $all | Where-Object { $_.ProcessId -eq $RootPid } } else { $all | Where-Object { $_.Name -eq "$Name.exe" } }
if (-not $roots) { Write-Error "$Name.exe is not running"; exit 1 }

$ids = New-Object System.Collections.Generic.HashSet[int]
$queue = New-Object System.Collections.Generic.Queue[int]
foreach ($r in $roots) { [void]$ids.Add($r.ProcessId); $queue.Enqueue($r.ProcessId) }
while ($queue.Count -gt 0) {
    $p = $queue.Dequeue()
    foreach ($c in ($all | Where-Object { $_.ParentProcessId -eq $p })) {
        if ($ids.Add($c.ProcessId)) { $queue.Enqueue($c.ProcessId) }
    }
}

$perf = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process |
    Where-Object { $ids.Contains([int]$_.IDProcess) }
$total = 0
foreach ($p in $perf) {
    $mb = [math]::Round($p.WorkingSetPrivate / 1MB, 1)
    $total += $p.WorkingSetPrivate
    "{0,-28} pid {1,6}  {2,7} MB" -f $p.Name, $p.IDProcess, $mb
}
"TOTAL_MB=" + [math]::Round($total / 1MB, 1)
