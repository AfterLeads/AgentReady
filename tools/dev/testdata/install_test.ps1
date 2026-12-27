# Tests of scripts/install.ps1, run by install_test.go in every PowerShell the machine has. Nothing here touches the
# person's own PATH: the registry functions get a key of their own, and the runs of the whole script are told, by one of
# the ways the script knows, to leave PATH alone.
param(
    [Parameter(Mandatory)][string]$Script,  # scripts/install.ps1
    [Parameter(Mandatory)][string]$Release, # a folder with SHA256SUMS and the archives of versions 9.9.7 (its program does not start), 9.9.8 and 9.9.9
    [Parameter(Mandatory)][string]$Work     # an empty folder
)
$ErrorActionPreference = "Stop"
$failures = 0
function Check([string]$what, $got, $want) {
    if ("$got" -cne "$want") {
        Write-Host "FAIL $what`n  got:  $got`n  want: $want"
        $script:failures++
    }
}

# --- The functions, one by one ---
$errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($Script, [ref]$null, [ref]$errors)
Check "syntax errors" $errors.Count 0
foreach ($f in $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) {
    if (@("Get-EntryKey", "Test-OnPath", "Add-UserPath", "Test-On", "Install-Program", "Show-OtherCopies", "Get-NewTerminalPath") -contains $f.Name) {
        . ([scriptblock]::Create($f.Extent.Text))
    }
}
$keyName = "Software\AgentReady-Test-" + [System.Guid]::NewGuid().ToString("N")
$key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($keyName)
function Read-Path { "[" + $key.GetValueKind("Path") + "] " + $key.GetValue("Path", $null, "DoNotExpandEnvironmentNames") }
try {
    $dir = "C:\Users\me\AppData\Local\agentready\bin"
    Check "a user without a PATH" (Add-UserPath $dir $keyName) "added"
    Check "the first entry" (Read-Path) "[ExpandString] $dir"
    Check "a second time" (Add-UserPath $dir $keyName) "present"
    Check "nothing twice" (Read-Path) "[ExpandString] $dir"

    $key.SetValue("Path", '%USERPROFILE%\bin;;"C:\with space";C:\go\bin\;', "ExpandString")
    Check "beside other entries" (Add-UserPath $dir $keyName) "added"
    Check "the other entries, their variables and the type stay" (Read-Path) "[ExpandString] $dir;%USERPROFILE%\bin;;`"C:\with space`";C:\go\bin\;"

    $key.SetValue("Path", 'C:\a;%NOT_A_VARIABLE%\b', "String")
    Check "a PATH stored as plain text" (Add-UserPath $dir $keyName) "added"
    Check "stays plain text" (Read-Path) "[String] $dir;C:\a;%NOT_A_VARIABLE%\b"

    $env:AR_TEST_ROOT = "C:\Users\me"
    foreach ($same in "c:\users\ME\appdata\local\agentready\BIN", "$dir\", "`"$dir`"", " $dir ", "C:/Users/me/AppData/Local/agentready/bin", "%AR_TEST_ROOT%\AppData\Local\agentready\bin") {
        $key.SetValue("Path", "C:\a;$same", "ExpandString")
        Check "already there as $same" (Add-UserPath $dir $keyName) "present"
        Check "left as it is" (Read-Path) "[ExpandString] C:\a;$same"
    }
    $key.SetValue("Path", "$dir\sub;C:\x$dir", "ExpandString")
    Check "a folder that only looks alike" (Add-UserPath $dir $keyName) "added"

    $key.SetValue("Path", [string[]]@("C:\a", "C:\b"), "MultiString")
    Check "a PATH of another type" (Add-UserPath $dir $keyName) "your PATH is stored as MultiString, not as text"
    Check "is not touched" $key.GetValueKind("Path") "MultiString"
    $key.SetValue("Path", "C:\a;" + ("x" * 32000), "ExpandString")
    Check "a full PATH" (Add-UserPath $dir $keyName) "your PATH is already as long as Windows allows"
    $key.SetValue("Path", "C:\a", "ExpandString")
    foreach ($odd in "C:\one;two", "C:\100%\x") { Check "the folder $odd" (Add-UserPath $odd $keyName) "its name holds a ; or a %, which PATH reads as something else" }
    Check "after the refusals" (Read-Path) "[ExpandString] C:\a"
}
finally {
    $key.Close()
    [Microsoft.Win32.Registry]::CurrentUser.DeleteSubKeyTree($keyName)
}
Check "the root of a drive" (Get-EntryKey "D:\") "d:\"
foreach ($no in "", "0", "false", "False", "no") { Check "'$no' means no" (Test-On $no) $false }
foreach ($yes in "1", "true", "yes") { Check "'$yes' means yes" (Test-On $yes) $true }

# --- The whole script ---
$own = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey("Environment")
$before = $own.GetValue("Path", $null, "DoNotExpandEnvironmentNames")
$beforeKind = if ($null -ne $before) { $own.GetValueKind("Path") }
$processPath = $env:Path
foreach ($v in "AGENTREADY_INSTALL_DIR", "AGENTREADY_NO_MODIFY_PATH", "GITHUB_PATH", "CI", "AGENTREADY_HOME") { [Environment]::SetEnvironmentVariable($v, [NullString]::Value) }
$env:AGENTREADY_BASE_URL = ([System.Uri]$Release).AbsoluteUri
$env:AGENTREADY_HOME = Join-Path $Work "home"

# Run starts the script and returns all it says.
function Run([scriptblock]$start) { (& $start *>&1 | ForEach-Object { "$_" }) -join "`n" }
function Has([string]$what, [string]$text, [string]$part) {
    if (-not $text.Contains($part)) { Write-Host "FAIL ${what}: no '$part' in:`n$text"; $script:failures++ }
}

$d1 = Join-Path $Work "with space [1]"
$out = Run { & $Script -Version 9.9.8 -Dir "$d1\" -NoModifyPath }
Has "-NoModifyPath" $out "Your PATH was left as it is. agentready runs as $d1\agentready.exe"
Has "the version" $out "agentready 9.9.8"
Check "-NoModifyPath leaves the window's PATH" $env:Path $processPath

$env:AGENTREADY_NO_MODIFY_PATH = "1"
$out = Run { & $Script -Version v9.9.9 -Dir $d1 }
Has "AGENTREADY_NO_MODIFY_PATH" $out "Your PATH was left as it is."
Has "a newer version over the old one" ((& (Join-Path $d1 "agentready.exe") version) -join "`n") "9.9.9"
Check "nothing else stays in the folder" ((Get-ChildItem -LiteralPath $d1 | ForEach-Object { $_.Name }) -join ",") "agentready.exe"

# The way the README runs it. The window must keep its settings.
$text = [System.IO.File]::ReadAllText($Script)
$env:AGENTREADY_INSTALL_DIR = Join-Path $Work "iex"
$kept = $ErrorActionPreference
$ErrorActionPreference = "Continue"
Invoke-Expression ($text.Replace('[string]$Version = ""', '[string]$Version = "9.9.8"')) *>&1 | Out-Null
Check "error handling after Invoke-Expression" $ErrorActionPreference "Continue"
$ErrorActionPreference = $kept
Check "strict mode after Invoke-Expression" (& { try { $null = $notDefined; "off" } catch { "on" } }) "off"
Check "names left after Invoke-Expression" @(Get-Command Set-InstallPath, Fail -ErrorAction SilentlyContinue).Count 0
Check "Invoke-Expression installed it" (Test-Path -LiteralPath (Join-Path $env:AGENTREADY_INSTALL_DIR "agentready.exe")) $true
$out = Run { & ([scriptblock]::Create($text)) -Version 9.9.9 -NoModifyPath }
Has "as a script block with parameters" $out "agentready 9.9.9"
$env:AGENTREADY_INSTALL_DIR = $null
$env:AGENTREADY_NO_MODIFY_PATH = "0"

# GitHub Actions and other build machines.
$env:GITHUB_PATH = Join-Path $Work "github-path"
$d2 = Join-Path $Work "ci"
$out = Run { & $Script -Version 9.9.8 -Dir $d2 }
Has "GITHUB_PATH" $out "The next steps of this job find agentready on their PATH."
Check "the file GitHub reads" ([System.IO.File]::ReadAllText($env:GITHUB_PATH)) "$d2`n"
$out = Run { & $Script -Version 9.9.8 -Dir $d2 }
Check "a second time" ([System.IO.File]::ReadAllText($env:GITHUB_PATH)) "$d2`n"
$env:GITHUB_PATH = $null
$env:Path = $processPath
$env:CI = "true"
$out = Run { & $Script -Version 9.9.9 -Dir $d2 }
Has "CI" $out "This is a CI machine, so your PATH setting was left as it is. Add $d2 to PATH in the job."
Check "CI: this window finds it" (Get-Command agentready -CommandType Application | Select-Object -First 1).Source "$d2\agentready.exe"

# Another copy that comes first is named.
$env:Path = "$d1;$d2;$processPath"
& $Script -Version 9.9.8 -Dir $d1 -NoModifyPath *>&1 | Out-Null
$out = Run { & $Script -Version 9.9.9 -Dir $d2 }
Has "another copy first" $out "Another agentready comes first on your PATH, so that one runs when you type agentready:`n  $d1\agentready.exe"
$env:Path = "$d2;$d1;$processPath"
$out = Run { & $Script -Version 9.9.9 -Dir $d2 }
Has "another copy later" $out "There is also another agentready on your PATH; the one installed now comes first:`n  $d1\agentready.exe"
$env:Path = $processPath

# A program that is running steps aside.
$busy = Join-Path $Work "busy"
[void][System.IO.Directory]::CreateDirectory($busy)
Copy-Item -LiteralPath (Join-Path $env:SystemRoot "System32\cmd.exe") -Destination (Join-Path $busy "agentready.exe")
$start = New-Object System.Diagnostics.ProcessStartInfo (Join-Path $busy "agentready.exe"), "/k"
$start.UseShellExecute = $false
$start.CreateNoWindow = $true
$start.RedirectStandardInput = $true # it waits for a line that never comes
$running = [System.Diagnostics.Process]::Start($start)
try {
    Start-Sleep -Milliseconds 500
    Check "the old program is running" $running.HasExited $false
    $out = Run { & $Script -Version 9.9.9 -Dir $busy }
    Has "over a running program" $out "agentready 9.9.9"
}
finally {
    if (-not $running.HasExited) { $running.Kill() }
    $running.WaitForExit()
}
$out = Run { & $Script -Version 9.9.9 -Dir $busy }
Check "the next install clears up" ((Get-ChildItem -LiteralPath $busy | ForEach-Object { $_.Name }) -join ",") "agentready.exe"

# A new version that does not start never costs the person the one that works.
$message = try { & $Script -Version 9.9.7 -Dir $busy *>&1 | Out-Null; "accepted" } catch { "$_" }
Has "a version that does not start" $message "install: the new version does not start on this computer ("
Has "a version that does not start" $message "The version you had is still there."
Has "the old version is back" ((& (Join-Path $busy "agentready.exe") version) -join "`n") "9.9.9"
Check "nothing of it stays" ((Get-ChildItem -LiteralPath $busy | ForEach-Object { $_.Name }) -join ",") "agentready.exe"
$fresh = Join-Path $Work "fresh"
$message = try { & $Script -Version 9.9.7 -Dir $fresh *>&1 | Out-Null; "accepted" } catch { "$_" }
Has "a first version that does not start" $message "Nothing was installed."
Check "nothing of a first one stays" @(Get-ChildItem -LiteralPath $fresh).Count 0

# A program that another one holds open: the installer says what to do, and keeps it.
$file = [System.IO.File]::Open((Join-Path $busy "agentready.exe"), "Open", "Read", "None")
try {
    $message = try { & $Script -Version 9.9.8 -Dir $busy *>&1 | Out-Null; "accepted" } catch { "$_" }
    # The same as another copy on PATH: a finished install must not end in an error.
    $env:Path = "$busy;$d2;$processPath"
    $out = Run { & $Script -Version 9.9.9 -Dir $d2 }
}
finally {
    $file.Close()
    $env:Path = $processPath
}
Has "a program that is held open" $message "Close the programs that use agentready and run the same line again."
Has "a copy that cannot be read" $out "agentready 9.9.9"
Has "the program that was held open" ((& (Join-Path $busy "agentready.exe") version) -join "`n") "9.9.9"
Check "its folder" ((Get-ChildItem -LiteralPath $busy | ForEach-Object { $_.Name }) -join ",") "agentready.exe"

# Which copy new terminals run is told by the PATH they get, not by this window's.
$out = Run { Show-OtherCopies (Join-Path $d2 "agentready.exe") "$d1;$d2" }
Has "an older copy that comes first in new terminals" $out "Another agentready comes first on your PATH, so that one runs when you type agentready:`n  $d1\agentready.exe"
Has "both kinds of files are named" $out "'agentready hooks repair' and 'agentready adapter update'"
$out = Run { Show-OtherCopies (Join-Path $d2 "agentready.exe") "Q:\none;C:\a|b<c>`"d;$d2;$d1" }
Has "odd entries" $out "the one installed now comes first:`n  $d1\agentready.exe"
Check "a new terminal's PATH" (Get-NewTerminalPath) ([Environment]::GetEnvironmentVariable("Path", "Machine") + ";" + [Environment]::GetEnvironmentVariable("Path", "User"))

# A download that fails says so in words.
$message = try { & $Script -Version 9.9.6 -Dir $d2 *>&1 | Out-Null; "accepted" } catch { "$_" }
Has "a version that does not exist" $message "install: could not download "
Has "a version that does not exist" $message "Nothing was changed."

# A tampered archive is refused, and what is installed stays.
$bad = Join-Path $Work "tampered"
Copy-Item -LiteralPath $Release -Destination $bad -Recurse
[System.IO.File]::AppendAllText((Join-Path $bad "agentready_9.9.8_windows_$(if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }).zip"), "x")
$env:AGENTREADY_BASE_URL = ([System.Uri]$bad).AbsoluteUri
$message = try { & $Script -Version 9.9.8 -Dir $d2 *>&1 | Out-Null; "accepted" } catch { "$_" }
Has "a tampered archive" $message "checksum mismatch for agentready_9.9.8_windows_"
Has "what was there still runs" ((& (Join-Path $d2 "agentready.exe") version) -join "`n") "9.9.9"

$after = $own.GetValue("Path", $null, "DoNotExpandEnvironmentNames")
Check "the person's own PATH" $after $before
if ("$after" -cne "$before" -and "$after".Contains($Work)) { # a fault in the script must not outlive the test, and a change of the person's own must
    if ($null -eq $before) { $own.DeleteValue("Path") } else { $own.SetValue("Path", $before, $beforeKind) }
}
$own.Close()
if ($failures) { Write-Host "$failures failed"; exit 1 }
Write-Host "install.ps1 ok in PowerShell $($PSVersionTable.PSVersion)"
