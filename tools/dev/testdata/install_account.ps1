# Installs the candidate in .\candidate twice, as a person does, and looks for it with the PATH a new terminal gets. It
# changes the PATH of the account that runs it, so only the rc workflow runs it, on machines that are thrown away.
param([Parameter(Mandatory = $true)][string]$Version)
$ErrorActionPreference = "Stop"
if (-not $env:GITHUB_ACTIONS) { throw "this changes the PATH of your account; it is only for the rc workflow" }
$env:AGENTREADY_BASE_URL = ([System.Uri](Resolve-Path -LiteralPath "candidate").ProviderPath).AbsoluteUri
$env:CI = ""; $env:GITHUB_PATH = ""
function Get-UserPath {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment")
    try { "$($key.GetValue('Path', '', 'DoNotExpandEnvironmentNames'))" } finally { $key.Close() }
}
$folder = Join-Path $env:LOCALAPPDATA "agentready\bin"
$rest = ((Get-UserPath) -split ";" | Where-Object { $_ -ne $folder }) -join ";"
foreach ($round in 1, 2) {
    & ([scriptblock]::Create((Get-Content -Raw scripts/install.ps1))) -Version $Version
    $want = if ($rest) { "$folder;$rest" } else { $folder }
    if ((Get-UserPath) -ne $want) { throw "PATH after install ${round}: $(Get-UserPath)" }
}
if ((Get-Command agentready).Source -ne "$folder\agentready.exe") { throw "this window finds $((Get-Command agentready).Source)" }
# A new terminal gets the two values the registry holds.
$env:Path = [Environment]::GetEnvironmentVariable("Path", "Machine") + ";" + [Environment]::GetEnvironmentVariable("Path", "User")
if (-not ((agentready version) -match [regex]::Escape($Version))) { throw "a new terminal does not find it" }
$plan = agentready uninstall --global --dry-run | Out-String
$plan
if (-not $plan.Contains("$folder from the PATH of your Windows account")) { throw "the uninstaller does not find the PATH entry" }
