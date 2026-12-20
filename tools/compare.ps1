# Measures an app the same way for comparisons: memory (private working set
# of the process tree), process count and CPU time, sampled over time.
# Usage: compare.ps1 -Name WhatsApp.Root -Seconds 60
param([string]$Name, [int]$Seconds = 60)

function Get-Tree([string]$n) {
    $all = Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId, Name
    $ids = New-Object System.Collections.Generic.HashSet[int]
    $q = New-Object System.Collections.Generic.Queue[int]
    foreach ($r in ($all | Where-Object { $_.Name -eq "$n.exe" })) { [void]$ids.Add($r.ProcessId); $q.Enqueue($r.ProcessId) }
    while ($q.Count) { $p = $q.Dequeue(); foreach ($c in ($all | Where-Object { $_.ParentProcessId -eq $p })) { if ($ids.Add($c.ProcessId)) { $q.Enqueue($c.ProcessId) } } }
    ,$ids
}

function Measure-Tree([string]$n) {
    $ids = Get-Tree $n
    $mem = 0; $cpu = 0.0
    foreach ($id in $ids) {
        $p = Get-Process -Id $id -ErrorAction SilentlyContinue
        if ($p) { $cpu += $p.TotalProcessorTime.TotalSeconds }
    }
    foreach ($pf in (Get-CimInstance Win32_PerfFormattedData_PerfProc_Process | Where-Object { $ids.Contains([int]$_.IDProcess) })) { $mem += $pf.WorkingSetPrivate }
    [pscustomobject]@{ MB = [math]::Round($mem / 1MB, 1); Procs = $ids.Count; CPU = [math]::Round($cpu, 2) }
}

$a = Measure-Tree $Name
Start-Sleep -Seconds $Seconds
$b = Measure-Tree $Name
"MB=$($b.MB) PROCS=$($b.Procs) CPU_SECONDS_IN_WINDOW=$([math]::Round($b.CPU - $a.CPU, 2)) TOTAL_CPU=$($b.CPU)"
