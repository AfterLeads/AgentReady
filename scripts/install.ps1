<#
.SYNOPSIS
Install the agentready binary from a GitHub release, after checking its SHA-256 checksum.

.EXAMPLE
irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1 | iex

.EXAMPLE
& .\install.ps1 -Version 1.0.0 -Dir "$env:LOCALAPPDATA\agentready\bin"
#>
[CmdletBinding()]
param(
    # The release to install; the latest release when empty.
    [string]$Version = "",
    # Where to put agentready.exe.
    [string]$Dir = $(if ($env:AGENTREADY_INSTALL_DIR) { $env:AGENTREADY_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "agentready\bin" })
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest
$repo = "https://github.com/AfterLeads/AgentReady"

# Fail stops the script with a message. It throws rather than exits, so that a session running the script through
# Invoke-Expression stays open.
function Fail([string]$message) {
    throw "install: $message"
}

# Get-File downloads one release file; a file:// base (a local copy of the release, as the tests use) is copied.
function Get-File([string]$uri, [string]$outFile) {
    $u = [System.Uri]$uri
    if ($u.IsFile) {
        Copy-Item -LiteralPath $u.LocalPath -Destination $outFile
    }
    else {
        Invoke-WebRequest -Uri $uri -OutFile $outFile -UseBasicParsing
    }
}

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { Fail "unsupported processor $($env:PROCESSOR_ARCHITECTURE)" }
}

if (-not $Version) {
    if ($env:AGENTREADY_BASE_URL) { Fail "-Version is required with AGENTREADY_BASE_URL" }
    $latest = Invoke-RestMethod -Uri "https://api.github.com/repos/AfterLeads/AgentReady/releases/latest" -Headers @{ "User-Agent" = "agentready-installer" }
    $Version = $latest.tag_name
}
$Version = $Version.TrimStart("v")
$base = if ($env:AGENTREADY_BASE_URL) { $env:AGENTREADY_BASE_URL } else { "$repo/releases/download/v$Version" }
$name = "agentready_${Version}_windows_${arch}"

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("agentready-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Write-Host "Downloading agentready $Version for windows/$arch"
    $zip = Join-Path $tmp "$name.zip"
    $sums = Join-Path $tmp "SHA256SUMS"
    Get-File "$base/$name.zip" $zip
    Get-File "$base/SHA256SUMS" $sums

    $want = $null
    foreach ($line in Get-Content $sums) {
        $parts = $line -split "\s+"
        if ($parts.Count -ge 2 -and $parts[1] -eq "$name.zip") { $want = $parts[0].ToLowerInvariant() }
    }
    if (-not $want) { Fail "SHA256SUMS has no line for $name.zip" }
    $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
    if ($want -ne $got) { Fail "checksum mismatch for ${name}.zip: expected $want, got $got; nothing was installed" }
    Write-Host "Checksum verified ($got)"

    Expand-Archive -Path $zip -DestinationPath $tmp -Force
    $exe = Join-Path (Join-Path $tmp $name) "agentready.exe"
    if (-not (Test-Path $exe)) { Fail "the archive has no $name\agentready.exe" }
    New-Item -ItemType Directory -Force -Path $Dir | Out-Null
    $target = Join-Path $Dir "agentready.exe"
    Copy-Item -Force $exe "$target.new"
    Move-Item -Force "$target.new" $target
    Write-Host "Installed $target"
    & $target version
    if ($LASTEXITCODE -ne 0) { Fail "the installed binary does not run" }

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (-not ($userPath -split ";" | Where-Object { $_ -eq $Dir })) {
        Write-Host "Add $Dir to your PATH to run agentready from any folder:"
        Write-Host "  [Environment]::SetEnvironmentVariable('Path', `"$Dir;`" + [Environment]::GetEnvironmentVariable('Path', 'User'), 'User')"
    }
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
