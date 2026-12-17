# Read only. Do not execute installed binaries or print configuration contents.
$roots = @("$HOME/.codex", "$HOME/.claude")
if ($env:CODEX_HOME) { $roots[0] = $env:CODEX_HOME }
$paths = @(Get-Command lite-skill.exe,lite-transfer.exe -All -CommandType Application -ErrorAction SilentlyContinue | ForEach-Object { $_.Source })
if (!$paths.Count) { Write-Warning 'No Lite Skill binaries on PATH' }
foreach ($root in $roots) {
    foreach ($name in 'SKILL.md','guide.md','lite-skill.yaml') {
        $paths += Join-Path $root "skills/lite-skill/$name"
    }
}
foreach ($path in $paths) {
    if (Test-Path -LiteralPath $path -PathType Leaf) {
        Get-FileHash -LiteralPath $path -Algorithm SHA256
    } else { Write-Warning "Missing $path" }
}
foreach ($name in 'backups','transfer/private.db','transfer/private.db-wal','transfer/private.db-shm','transfer/recovery.pub') {
    $path = Join-Path "$HOME/.lite-skill" $name
    Write-Output "$path present=$(Test-Path -LiteralPath $path)"
}
