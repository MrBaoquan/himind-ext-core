#requires -Version 7.0
[CmdletBinding()]
param(
    [string]$Groups = 'directx,nvidia,tool-temp',
    [switch]$Apply,
    [long]$AsOf = 0,
    [string]$PlanID
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$WarningPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)

$driveRoot = 'C:\'
$localAppData = [Environment]::GetFolderPath('LocalApplicationData')
if (-not $localAppData -or [IO.Path]::GetPathRoot($localAppData) -ine $driveRoot) {
    throw 'DISK_SCOPE_UNAVAILABLE'
}

$selected = $Groups.Split(',')
$allowed = @('directx', 'nvidia', 'tool-temp')
foreach ($group in $selected) {
    if ($group -cnotin $allowed) { throw 'DISK_SCOPE_UNAVAILABLE' }
}
$now = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
if ($Apply) {
    if ($AsOf -gt $now -or $AsOf -lt ($now - 600) -or $PlanID -cnotmatch '\A[a-f0-9]{64}\z') {
        throw 'DISK_PLAN_CHANGED'
    }
} else {
    $AsOf = $now
}

$cutoff = [DateTimeOffset]::FromUnixTimeSeconds($AsOf).UtcDateTime.AddDays(-14)
$drive = [IO.DriveInfo]::new($driveRoot)
$skipEntries = [IO.FileAttributes]::ReparsePoint -bor [IO.FileAttributes]::Offline
$skipFiles = $skipEntries -bor [IO.FileAttributes]::System -bor [IO.FileAttributes]::ReadOnly

function Test-LocalDirectory([IO.DirectoryInfo]$Directory) {
    if (-not $Directory.FullName.StartsWith($driveRoot, [StringComparison]::OrdinalIgnoreCase)) {
        return $false
    }
    for ($parent = $Directory; $parent.FullName -ine $driveRoot; $parent = $parent.Parent) {
        $parent.Refresh()
        if (-not $parent.Exists -or ($parent.Attributes -band $skipEntries)) { return $false }
    }
    return $true
}

$targets = [Collections.Generic.List[object]]::new()
if ('directx' -cin $selected) {
    $targets.Add(@{ Group = 'directx'; Path = (Join-Path $localAppData 'D3DSCache') })
}
if ('nvidia' -cin $selected) {
    foreach ($path in @('NVIDIA\DXCache', 'NVIDIA\GLCache')) {
        $targets.Add(@{ Group = 'nvidia'; Path = (Join-Path $localAppData $path) })
    }
}
if ('tool-temp' -cin $selected) {
    $temp = [IO.DirectoryInfo]::new((Join-Path $localAppData 'Temp'))
    if (Test-LocalDirectory $temp) {
        foreach ($directory in $temp.EnumerateDirectories()) {
            if ($directory.Name -cmatch '\A(?:go-build[0-9]+|trivy-[0-9]+)\z') {
                $targets.Add(@{ Group = 'tool-temp'; Path = $directory.FullName })
            }
        }
    }
}

$options = [IO.EnumerationOptions]@{
    RecurseSubdirectories = $true
    AttributesToSkip = $skipFiles
    IgnoreInaccessible = $false
}
$rows = [Collections.Generic.List[object]]::new()
$candidates = [Collections.Generic.List[object]]::new()
$unreadable = 0
foreach ($target in ($targets | Sort-Object -Property { $_.Path })) {
    $directory = [IO.DirectoryInfo]::new($target.Path)
    if (-not (Test-LocalDirectory $directory)) { continue }

    $files = [Collections.Generic.List[object]]::new()
    $bytes = 0L
    try {
        foreach ($file in $directory.EnumerateFiles('*', $options)) {
            if ($file.CreationTimeUtc -le $cutoff -and $file.LastWriteTimeUtc -le $cutoff) {
                $files.Add([pscustomobject]@{
                    File = $file; Path = $file.FullName; Bytes = $file.Length
                    Created = $file.CreationTimeUtc; Modified = $file.LastWriteTimeUtc
                })
                $bytes += $file.Length
            }
        }
    } catch [IO.IOException], [UnauthorizedAccessException] {
        $unreadable++
        continue
    }
    foreach ($item in $files) { $candidates.Add($item) }
    if ($files.Count -gt 0) {
        $rows.Add([ordered]@{ group = $target.Group; path = $target.Path; count = $files.Count; bytes = $bytes })
    }
}

# Bind approval to the exact sorted file list and its observed metadata.
$hash = [Security.Cryptography.IncrementalHash]::CreateHash([Security.Cryptography.HashAlgorithmName]::SHA256)
try {
    $hash.AppendData([Text.Encoding]::UTF8.GetBytes("v1|$AsOf|$(($selected | Sort-Object) -join ',')"))
    foreach ($item in ($candidates | Sort-Object -Property Path -CaseSensitive)) {
        $line = [string]::Join('|', @($item.Path, $item.Bytes, $item.Created.Ticks, $item.Modified.Ticks))
        $hash.AppendData([Text.Encoding]::UTF8.GetBytes("" + [char]0 + $line))
    }
    $digest = [Convert]::ToHexString($hash.GetHashAndReset()).ToLowerInvariant()
} finally {
    $hash.Dispose()
}

if (-not $Apply) {
    [ordered]@{ as_of = $AsOf; plan_id = $digest; rows = $rows; unreadable = $unreadable } | ConvertTo-Json -Depth 6 -Compress
    return
}
if ($digest -cne $PlanID) { throw 'DISK_PLAN_CHANGED' }

$freeBefore = $drive.TotalFreeSpace
$deleted = 0L
$deletedBytes = 0L
$skipped = 0L
foreach ($item in $candidates) {
    $file = $item.File
    try {
        if (-not (Test-LocalDirectory $file.Directory)) {
            $skipped++
            continue
        }
        $stream = [IO.File]::Open($file.FullName, 'Open', 'Read', 'Delete')
        try {
            $file.Refresh()
            if (-not $file.Exists -or ($file.Attributes -band $skipFiles) -or
                $file.CreationTimeUtc -ne $item.Created -or $file.LastWriteTimeUtc -ne $item.Modified -or
                $file.Length -ne $item.Bytes -or -not (Test-LocalDirectory $file.Directory)) {
                $skipped++
                continue
            }
            $file.Delete()
            $deleted++
            $deletedBytes += $item.Bytes
        } finally {
            $stream.Dispose()
        }
    } catch [IO.IOException], [UnauthorizedAccessException] {
        $skipped++
    }
}
$freeAfter = $drive.TotalFreeSpace
[ordered]@{
    deleted = $deleted; deleted_bytes = $deletedBytes; skipped = $skipped
    free = $freeAfter; free_delta = ($freeAfter - $freeBefore)
} | ConvertTo-Json -Compress