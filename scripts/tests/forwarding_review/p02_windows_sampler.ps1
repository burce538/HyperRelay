param([Parameter(Mandatory=$true)][string]$Output, [int]$Seconds=4000)
$timer = [Diagnostics.Stopwatch]::StartNew()
while ($timer.Elapsed.TotalSeconds -lt $Seconds -and -not (Test-Path -LiteralPath ($Output + '.stop'))) {
    $row = @{time_ms=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds(); monotonic_seconds=$timer.Elapsed.TotalSeconds}
    try {
        $cpuSample = Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -ErrorAction Stop
        $osSample = Get-CimInstance Win32_OperatingSystem -ErrorAction Stop
        $row.cpu_busy_pct = [double]$cpuSample.PercentProcessorTime
        $row.free_physical_kib = [long]$osSample.FreePhysicalMemory
        $row.total_physical_kib = [long]$osSample.TotalVisibleMemorySize
    } catch { $row.error = $_.Exception.Message }
    [IO.File]::AppendAllText($Output, (($row | ConvertTo-Json -Compress) + [Environment]::NewLine), [Text.UTF8Encoding]::new($false))
    Start-Sleep -Seconds 5
}
