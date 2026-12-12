# Launches SlimChat N times and reports ms from launch to UI ready (measured
# inside the app via --measure). Prints each run and MEDIAN_MS=<n>.
param([int]$Runs = 5, [string]$Exe = "$PSScriptRoot\..\SlimChat.exe")

$results = @()
for ($i = 1; $i -le $Runs; $i++) {
    $out = Join-Path $env:TEMP "slimchat-start-$i.txt"
    Remove-Item $out -ErrorAction SilentlyContinue
    $p = Start-Process $Exe -ArgumentList "--measure", $out -PassThru
    $deadline = (Get-Date).AddSeconds(15)
    while (-not (Test-Path $out) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
    if (Test-Path $out) { $ms = [int](Get-Content $out); $results += $ms; "run $i : $ms ms" } else { "run $i : timeout" }
    Stop-Process -Id $p.Id
    Start-Sleep 2
}
$sorted = $results | Sort-Object
"MEDIAN_MS=" + $sorted[[math]::Floor($sorted.Count / 2)]
