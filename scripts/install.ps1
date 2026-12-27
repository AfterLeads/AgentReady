<#
.SYNOPSIS
Install the agentready binary from a GitHub release, after checking its SHA-256 checksum, and put its folder on your PATH.

.DESCRIPTION
What the PATH step changes, and how to undo it: docs/install.md. In short, it adds one entry to your own PATH (not the
computer's), in front of the others, and leaves the others exactly as they are.

.EXAMPLE
irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1 | iex

.EXAMPLE
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1))) -Version 1.1.0

.EXAMPLE
& .\install.ps1 -Dir "D:\Tools\agentready" -NoModifyPath
#>
[CmdletBinding()]
param(
    # The release to install; the latest release when empty.
    [string]$Version = "",
    # Where to put agentready.exe; $env:AGENTREADY_INSTALL_DIR, else %LOCALAPPDATA%\agentready\bin, when empty.
    [string]$Dir = "",
    # Leave PATH as it is. $env:AGENTREADY_NO_MODIFY_PATH = "1" does the same.
    [switch]$NoModifyPath
)

# The work is done inside this block, so that a window that runs the script through Invoke-Expression keeps its own
# settings (error handling, strict mode) and is left with none of the functions defined here. Only the three parameters
# above become variables of that window.
& {
    param([string]$Version, [string]$Dir, [bool]$ModifyPath)

    $ErrorActionPreference = "Stop"
    $ProgressPreference = "SilentlyContinue" # drawing the progress bar makes Windows PowerShell's download many times slower
    Set-StrictMode -Version Latest
    $repo = "https://github.com/AfterLeads/AgentReady"

    # Fail stops the script with a message. It throws rather than exits, so that a session running the script through
    # Invoke-Expression stays open.
    function Fail([string]$message) {
        throw "install: $message"
    }

    # Test-On reads a yes-or-no variable: empty, 0, false and no mean no.
    function Test-On([string]$value) {
        return -not (@("", "0", "false", "no") -contains $value.Trim())
    }

    # Get-File downloads one release file; a file:// base (a local copy of the release, as the tests use) is copied.
    function Get-File([string]$uri, [string]$outFile) {
        try {
            $u = [System.Uri]$uri
            if ($u.IsFile) {
                Copy-Item -LiteralPath $u.LocalPath -Destination $outFile -ErrorAction Stop
            }
            else {
                Invoke-WebRequest -Uri $uri -OutFile $outFile -UseBasicParsing
            }
        }
        catch {
            Fail "could not download $uri ($("$($_.Exception.Message)".Trim().TrimEnd("."))). Nothing was changed. Check the internet connection and the version, and run the same line again."
        }
    }

    # Install-Program puts the new program in its place and returns what it says about itself. Windows does not overwrite
    # a program that is running, such as an 'agentready ui' or an agent tool's 'agentready mcp serve', but lets it be
    # renamed: the old one steps aside. It is deleted only when the new one has run on this computer, and comes back
    # otherwise, because the git hooks of every project call it.
    function Install-Program([string]$from, [string]$to) {
        $folder = Split-Path -Parent $to
        $id = [System.Guid]::NewGuid().ToString("N").Substring(0, 8)
        $new = "$to.new.$id"
        $aside = "$to.old-$id"
        $had = $false
        $placed = $false
        try {
            Copy-Item -LiteralPath $from -Destination $new -Force -ErrorAction Stop
            if (Test-Path -LiteralPath $to) {
                Move-Item -LiteralPath $to -Destination $aside -ErrorAction Stop
                $had = $true
            }
            Move-Item -LiteralPath $new -Destination $to -ErrorAction Stop
            $placed = $true
            $about = @(& $to version)
            if ($LASTEXITCODE -ne 0) { throw "exit code $LASTEXITCODE" }
        }
        catch {
            $why = "$($_.Exception.Message)".Trim().TrimEnd(".")
            Remove-Item -LiteralPath $new -Force -ErrorAction SilentlyContinue
            if ($placed) {
                Remove-Item -LiteralPath $to -Force -ErrorAction SilentlyContinue
                if (Test-Path -LiteralPath $to) { Move-Item -LiteralPath $to -Destination "$to.old-x$id" -ErrorAction SilentlyContinue } # a virus scanner holds it
            }
            if ($had) { Move-Item -LiteralPath $aside -Destination $to -ErrorAction SilentlyContinue }
            $left = if (-not $had) { "Nothing was installed." } elseif (Test-Path -LiteralPath $to) { "The version you had is still there." } else { "The version you had is now $aside." }
            if ($placed) { Fail "the new version does not start on this computer ($why). $left An antivirus program or a rule of your company can be the reason." }
            Fail "cannot write to $folder ($why). $left Close the programs that use agentready and run the same line again."
        }
        $leaf = Split-Path -Leaf $to
        foreach ($old in @(Get-ChildItem -LiteralPath $folder -Filter "$leaf.*")) {
            # Another install may be at work on a new file of its own.
            if ($old.Name -like "$leaf.old-*" -or $old.Name -eq "$leaf.new" -or ($old.Name -like "$leaf.new.*" -and $old.CreationTime -lt (Get-Date).AddDays(-1))) {
                Remove-Item -LiteralPath $old.FullName -Force -ErrorAction SilentlyContinue
            }
        }
        return $about
    }

    # Get-EntryKey gives a PATH entry in the one form that every spelling of a folder shares: without quotes, with its
    # variables filled in, without a backslash at the end and in lower case.
    function Get-EntryKey([string]$entry) {
        $e = [System.Environment]::ExpandEnvironmentVariables($entry.Trim().Trim('"')).Replace("/", "\")
        if ($e.Length -gt 3) { $e = $e.TrimEnd("\") }
        return $e.ToLowerInvariant()
    }

    # Test-OnPath reports whether a PATH value names the folder.
    function Test-OnPath([string]$path, [string]$folder) {
        $want = Get-EntryKey $folder
        foreach ($entry in $path -split ";") {
            if ((Get-EntryKey $entry) -eq $want) { return $true }
        }
        return $false
    }

    # Add-UserPath puts the folder in front of the user's PATH in the registry. It returns "added", "present" or, when
    # it changed nothing, the reason. [Environment]::SetEnvironmentVariable is not used for it: that fills in the
    # variables of every other entry (%USERPROFILE%\bin) and stores the value as a type in which they no longer work.
    function Add-UserPath([string]$folder, [string]$keyName) {
        if ($folder -match "[;%]") { return "its name holds a ; or a %, which PATH reads as something else" }
        $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($keyName)
        try {
            $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
            $old = $key.GetValue("Path", $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            if ($null -ne $old) {
                $kind = $key.GetValueKind("Path")
                if (-not (@("String", "ExpandString") -contains "$kind")) { return "your PATH is stored as $kind, not as text" }
            }
            if (Test-OnPath "$old" $folder) { return "present" }
            $new = if ("$old") { "$folder;$old" } else { $folder }
            if ($new.Length -gt 32000) { return "your PATH is already as long as Windows allows" }
            $key.SetValue("Path", $new, $kind)
            return "added"
        }
        finally {
            $key.Close()
        }
    }

    # Send-PathChange tells the programs that are running, above all the desktop that starts new terminals, to read the
    # variables again. .NET does that whenever it changes a user variable; this one exists only for that moment.
    function Send-PathChange {
        $name = "agentready-" + [System.Guid]::NewGuid().ToString("N")
        [System.Environment]::SetEnvironmentVariable($name, "1", "User")
        [System.Environment]::SetEnvironmentVariable($name, [NullString]::Value, "User")
    }

    # Save-Entry notes the folder, so that 'agentready uninstall --global' takes out the entry this script made and no
    # other. Failing to is no error: it then leaves an entry it cannot be sure of, and says so.
    function Save-Entry([string]$folder) {
        try {
            $data = if ($env:AGENTREADY_HOME) { $env:AGENTREADY_HOME } else { Join-Path $env:LOCALAPPDATA "agentready" }
            [void][System.IO.Directory]::CreateDirectory($data)
            [System.IO.File]::AppendAllText((Join-Path $data "installer.txt"), "path-entry $folder`n")
        }
        catch {
            Write-Verbose "could not note the PATH entry: $_"
        }
    }

    # Set-InstallPath makes agentready run from any folder and says what it did and what is left to do. It returns whether
    # new terminals get the folder from the person's settings.
    function Set-InstallPath([string]$folder) {
        $here = Test-OnPath $env:Path $folder
        if (-not $ModifyPath) {
            if (-not $here) { Write-Host "Your PATH was left as it is. agentready runs as $folder\agentready.exe" }
            return $false
        }
        if ($env:GITHUB_PATH) {
            # GitHub Actions: the later steps of the job get what this file lists.
            if (-not $here) {
                [System.IO.File]::AppendAllText($env:GITHUB_PATH, "$folder`n")
                $env:Path = "$folder;$env:Path"
                Write-Host "The next steps of this job find agentready on their PATH."
            }
            return $false
        }
        if (Test-On "$env:CI") {
            if (-not $here) {
                $env:Path = "$folder;$env:Path"
                Write-Host "This is a CI machine, so your PATH setting was left as it is. Add $folder to PATH in the job."
            }
            return $false
        }
        $result = "present"
        if (-not (Test-OnPath ([System.Environment]::GetEnvironmentVariable("Path", "Machine")) $folder)) {
            try {
                $result = Add-UserPath $folder "Environment"
                if ($result -eq "added") {
                    Save-Entry $folder
                    Send-PathChange
                }
            }
            catch {
                $result = $_.Exception.Message
            }
        }
        if (-not $here -and $folder -notmatch ";") { $env:Path = "$folder;$env:Path" }
        if ($result -eq "added") {
            Write-Host "Added $folder to your PATH."
            Write-Host "agentready now runs from any folder, in this window and in every terminal you open from now on."
            Write-Host "Terminals and editors that were already open find it after you restart them."
        }
        elseif ($result -eq "present") {
            Write-Host "agentready runs from any folder: $folder is on your PATH."
        }
        else {
            Write-Host "Could not add $folder to your PATH: $result."
            Write-Host "Add it yourself: open the Start menu, type 'environment variables', choose the entry for your account, and edit Path."
            return $false
        }
        return $true
    }

    # Get-NewTerminalPath is the PATH a new terminal gets: Windows puts the computer's entries before the person's.
    function Get-NewTerminalPath {
        return [System.Environment]::GetEnvironmentVariable("Path", "Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path", "User")
    }

    # Show-OtherCopies names every other agentready on a PATH: which one runs would otherwise be a surprise. It is only
    # advice, so a folder it cannot look into is passed over.
    function Show-OtherCopies([string]$target, [string]$path) {
        $ours = (Get-FileHash -Algorithm SHA256 -LiteralPath $target -ErrorAction Stop).Hash
        $first = $null
        $list = @()
        foreach ($entry in $path -split ";") {
            try {
                $folder = [System.Environment]::ExpandEnvironmentVariables($entry.Trim().Trim('"'))
                if (-not $folder) { continue }
                $exe = Join-Path $folder "agentready.exe" -ErrorAction Stop
                if (-not (Test-Path -LiteralPath $exe -PathType Leaf -ErrorAction Stop)) { continue }
                $same = (Get-EntryKey $exe) -eq (Get-EntryKey $target)
                if (-not $first) { $first = if ($same) { "ours" } else { $exe } }
                if ($same -or $list -contains $exe) { continue }
                if ((Get-FileHash -Algorithm SHA256 -LiteralPath $exe -ErrorAction Stop).Hash -ne $ours) { $list += $exe }
            }
            catch {
                continue # a drive that is not there, a folder of somebody else's, a program that another one holds open
            }
        }
        if (-not $list) { return }
        Write-Host ""
        if ($first -eq "ours") {
            Write-Host "There is also another agentready on your PATH; the one installed now comes first:"
        }
        else {
            Write-Host "Another agentready comes first on your PATH, so that one runs when you type agentready:"
        }
        foreach ($exe in $list) { Write-Host "  $exe" }
        if ($first -ne "ours") { Write-Host "Delete it if you do not need it, or put $(Split-Path -Parent $target) before its folder in PATH." }
        Write-Host "If it is an older AgentReady, the projects set up with it keep calling it: run 'agentready hooks repair' and 'agentready adapter update' in each before you delete it."
    }

    # A 32-bit PowerShell on 64-bit Windows names the real processor in the second variable.
    $processor = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($processor) {
        "AMD64" { "amd64" }
        "ARM64" { "arm64" }
        default { Fail "unsupported processor $processor" }
    }

    if (-not $Dir) { $Dir = $env:AGENTREADY_INSTALL_DIR }
    if (-not $Dir) { $Dir = Join-Path $env:LOCALAPPDATA "agentready\bin" }
    $Dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Dir) # a PATH entry has to be a full path
    if ($Dir.Length -gt 3) { $Dir = $Dir.TrimEnd("\", "/") }

    if (-not $Version) {
        if ($env:AGENTREADY_BASE_URL) { Fail "-Version is required with AGENTREADY_BASE_URL" }
        try {
            $latest = Invoke-RestMethod -Uri "https://api.github.com/repos/AfterLeads/AgentReady/releases/latest" -Headers @{ "User-Agent" = "agentready-installer" }
        }
        catch {
            Fail "could not ask GitHub for the latest release ($("$($_.Exception.Message)".Trim().TrimEnd("."))). Nothing was changed. Check the internet connection and run the same line again; GitHub also refuses for up to an hour after many downloads from one network."
        }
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
        foreach ($line in Get-Content -LiteralPath $sums) {
            $parts = $line -split "\s+"
            if ($parts.Count -ge 2 -and $parts[1] -eq "$name.zip") { $want = $parts[0].ToLowerInvariant() }
        }
        if (-not $want) { Fail "SHA256SUMS has no line for $name.zip" }
        $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip -ErrorAction Stop).Hash.ToLowerInvariant()
        if ($want -ne $got) { Fail "checksum mismatch for ${name}.zip: expected $want, got $got; nothing was installed" }
        Write-Host "Checksum verified ($got)"

        # Not Expand-Archive: that one is a function of a module, which does not see the settings above, so it goes on
        # after an error and draws its progress bar.
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        try {
            [System.IO.Compression.ZipFile]::ExtractToDirectory($zip, $tmp)
        }
        catch {
            Fail "could not unpack $name.zip ($("$($_.Exception.Message)".Trim().TrimEnd("."))). Nothing was changed. Check the free space on your disk."
        }
        $exe = Join-Path (Join-Path $tmp $name) "agentready.exe"
        if (-not (Test-Path -LiteralPath $exe)) { Fail "the archive has no $name\agentready.exe" }
        try { [void][System.IO.Directory]::CreateDirectory($Dir) } catch { Fail "cannot create the folder $Dir" }
        $target = Join-Path $Dir "agentready.exe"
        $about = Install-Program $exe $target
        Write-Host "Installed $target"
        foreach ($line in $about) { Write-Host $line }

        Write-Host ""
        $path = $env:Path
        if (Set-InstallPath $Dir) { $path = Get-NewTerminalPath }
        Show-OtherCopies $target $path
    }
    finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }
} -Version $Version -Dir $Dir -ModifyPath (-not ($NoModifyPath -or (@("", "0", "false", "no") -notcontains "$env:AGENTREADY_NO_MODIFY_PATH".Trim())))
