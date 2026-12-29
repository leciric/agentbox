# Installs AgentBox on Windows, in PowerShell:
#
#   irm https://github.com/leciric/agentbox/releases/latest/download/install.ps1 | iex
#
# It checks this computer first and downloads nothing until every check
# passes: 64-bit Windows 10 version 2004 or later (or Windows 11), 8 GB of
# memory, and 30 GB free where AgentBox keeps its WSL distro. Then it
# downloads the latest release's installer, checks it against the release's
# SHA256SUMS, installs it for your user alone (no administrator), and gets
# WSL 2 ready the way the app's Setup does, with the agentbox.exe it just
# installed: `agentbox wsl status` says what's in the way, and `agentbox wsl
# fix` fixes what Windows can, behind one administrator prompt (WSL, the
# Virtual Machine Platform, wsl --update). Then it opens AgentBox, which
# downloads and sets up the distro your agents run in by itself (about 2 GB),
# or shows what's left: a restart
# (after which it carries on by itself), or virtualization to turn on in the
# BIOS/UEFI. You never install Ubuntu yourself: AgentBox imports its own.
#
# A download made by PowerShell isn't marked as coming from the internet, so
# SmartScreen doesn't stop the installer, which isn't signed yet.
#
# Options are parameters when the script is run from a file, and environment
# variables when it is piped into iex, which takes none:
#
#   -Check     $env:AGENTBOX_INSTALL_CHECK = 1      only the checks
#   -Native    $env:AGENTBOX_INSTALL_NATIVE = 1     the native app (experimental) instead
#   -Channel   $env:AGENTBOX_CHANNEL = 'nightly'    the newest nightly, not the newest release
#   -NoOpen    $env:AGENTBOX_INSTALL_NO_OPEN = 1    don't open AgentBox afterwards
#   -NoSetup   $env:AGENTBOX_INSTALL_NO_SETUP = 1   don't set anything up: WSL and the distro
#                                                   wait for you to start them in the app's Setup
#
#   & ([scriptblock]::Create((irm https://github.com/leciric/agentbox/releases/latest/download/install.ps1))) -Check
#
# $env:RELEASES_URL points it at another list of releases, and
# $env:DOWNLOADS_URL at another copy of their files (<url>/<tag>/<file>). It runs in
# Windows PowerShell 5.1, which every Windows has, and in PowerShell 7.
#
# All of it is one function, called on the last line: a download cut off
# half-way runs nothing.
param(
    [switch]$Check,
    [switch]$Native,
    [switch]$NoOpen,
    [switch]$NoSetup,
    [string]$Channel
)

# Find-AgentBoxCli is the agentbox.exe the app installed, or $null.
function Find-AgentBoxCli {
    param([string]$Shortcut)

    $exe = $null
    try {
        $target = (New-Object -ComObject WScript.Shell).CreateShortcut($Shortcut).TargetPath
        $exe = Join-Path (Split-Path $target) 'resources\bin\agentbox.exe'
    } catch { }
    if ($exe -and (Test-Path $exe)) { return $exe }
    foreach ($dir in @('agentbox-desktop', 'AgentBox', 'agentbox-native')) {
        $p = "$env:LOCALAPPDATA\Programs\$dir\resources\bin\agentbox.exe"
        if (Test-Path $p) { return $p }
    }
    return $null
}

# Set-AutoSetup tells the app whether to set the distro up by itself, with
# `agentbox wsl auto-setup`: off for -NoSetup, and on again without it. It
# returns whether it could.
function Set-AutoSetup {
    param($Machine, [string]$Shortcut, [string]$Value)

    if ($Machine.calls) {
        Add-Content -Path $Machine.calls -Value "agentbox.exe wsl auto-setup $Value"
        return (-not $Machine.autoSetupFails)
    }
    $exe = Find-AgentBoxCli -Shortcut $Shortcut
    if (-not $exe) { return $false }
    # Windows PowerShell turns what a program says on stderr into an error.
    try { & $exe wsl auto-setup $Value 2>$null | Out-Null } catch { return $false }
    return ($LASTEXITCODE -eq 0)
}

# Initialize-WSL runs `agentbox wsl status` with the agentbox.exe the app
# installed and, when WSL needs anything Windows can do, `agentbox wsl fix`:
# the app's Setup button, behind the same one administrator prompt. It says
# what's left, and returns whether Windows has to restart. A fake machine
# (AGENTBOX_INSTALL_FAKE) gives the step in wslStep and fix's exit status in
# wslFix, and what would run goes to its calls. The native app has no setup that
# starts by itself, so it is never said to carry on.
function Initialize-WSL {
    param($Machine, [string]$Shortcut, [bool]$Native)

    if ($Machine.calls) {
        $step = [string]$Machine.wslStep
        $fixable = $step -in @('wsl-missing', 'wsl-old', 'features-off', 'wsl2-unavailable')
        if (-not $fixable) { return $false }
        Add-Content -Path $Machine.calls -Value 'agentbox.exe wsl fix'
        $code = [int]$Machine.wslFix
    } else {
        $exe = Find-AgentBoxCli -Shortcut $Shortcut
        if (-not $exe) { return $false }
        $status = $null
        try { $status = (& $exe wsl status --json 2>$null | Out-String) | ConvertFrom-Json } catch { }
        if (-not $status -or -not $status.setup -or -not $status.setup.fixable) {
            if ($status -and $status.setup -and $status.setup.message) { Write-Host "Note: $($status.setup.message)" }
            return [bool]($status -and $status.setup -and $status.setup.step -eq 'restart')
        }
        $step = $status.setup.step
        Write-Host "==> Setting up WSL 2 (agentbox wsl fix): answer yes to Windows' administrator prompt"
        & $exe wsl fix | Out-Host
        $code = $LASTEXITCODE
    }
    switch ($code) {
        0 { Write-Host '==> WSL 2 is ready' }
        3 {
            $then = 'AgentBox opens and carries on by itself.'
            if ($Native) { $then = 'AgentBox opens: go on with the button in its Setup.' }
            Write-Host "==> WSL is set up, and Windows has to restart to finish. Restart it, and $then"
        }
        4 { Write-Host "==> WSL is set up as far as Windows can. What's left is outside Windows: AgentBox's Setup shows how." }
        default { Write-Host "==> Setting up WSL didn't finish (exit status $code): AgentBox's Setup can try again, with the same button." }
    }
    return ($code -eq 3)
}

function Install-AgentBox {
    param([bool]$Check, [bool]$Native, [bool]$NoOpen, [bool]$NoSetup, [string]$Channel)

    $ErrorActionPreference = 'Stop'
    # Invoke-WebRequest draws a progress bar that makes a download many times
    # slower in Windows PowerShell.
    $ProgressPreference = 'SilentlyContinue'
    try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12 } catch { }

    # The list of releases is on our own site (internal/update's
    # DefaultReleasesURL); their files are on GitHub.
    $releasesUrl = 'https://downloads.useagentbox.dev/releases.json'
    if ($env:RELEASES_URL) { $releasesUrl = $env:RELEASES_URL }
    $downloads = 'https://github.com/leciric/agentbox/releases/download'
    if ($env:DOWNLOADS_URL) { $downloads = $env:DOWNLOADS_URL.TrimEnd('/') }
    if (-not $Channel) { $Channel = $env:AGENTBOX_CHANNEL }
    if (-not $Channel) { $Channel = 'stable' }
    if ($env:AGENTBOX_INSTALL_CHECK) { $Check = $true }
    if ($env:AGENTBOX_INSTALL_NATIVE) { $Native = $true }
    if ($env:AGENTBOX_INSTALL_NO_OPEN) { $NoOpen = $true }
    if ($env:AGENTBOX_INSTALL_NO_SETUP) { $NoSetup = $true }

    # --- This computer ------------------------------------------------------

    # What the checks go by. AGENTBOX_INSTALL_FAKE is a JSON file with the
    # same fields, for the tests, which run where there is no Windows to ask.
    if ($env:AGENTBOX_INSTALL_FAKE) {
        $machine = Get-Content -Raw $env:AGENTBOX_INSTALL_FAKE | ConvertFrom-Json
    } else {
        $onWindows = [Environment]::OSVersion.Platform -eq 'Win32NT'
        if (-not $onWindows) {
            Write-Host "This script installs AgentBox on Windows. On Linux and on a Mac:"
            Write-Host "  curl -fsSL https://github.com/leciric/agentbox/releases/latest/download/install.sh | sh"
            return 1
        }
        $system = Get-CimInstance Win32_ComputerSystem
        $cpu = @(Get-CimInstance Win32_Processor)[0]
        $data = $env:LOCALAPPDATA
        $drive = Get-CimInstance Win32_LogicalDisk -Filter ("DeviceID='{0}'" -f $data.Substring(0, 2))
        $wsl = $false
        try {
            # Only the Store's WSL answers --version; the stub Windows ships
            # before WSL is installed fails it.
            & "$env:SystemRoot\System32\wsl.exe" --version *> $null
            $wsl = ($LASTEXITCODE -eq 0)
        } catch { }
        $machine = [pscustomobject]@{
            arch           = $env:PROCESSOR_ARCHITECTURE
            build          = [Environment]::OSVersion.Version.Build
            memory         = [double]$system.TotalPhysicalMemory
            free           = [double]$drive.FreeSpace
            data           = $data
            # Windows reports the firmware's virtualization as off once a
            # hypervisor (Hyper-V, WSL 2) is using it.
            virtualization = [bool]($cpu.VirtualizationFirmwareEnabled -or $system.HypervisorPresent)
            vmx            = [bool]$cpu.VMMonitorModeExtensions
            cpu            = [string]$cpu.Manufacturer
            model          = ("{0} {1}" -f $system.Manufacturer, $system.Model)
            wsl            = $wsl
            startMenu      = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs'
            calls          = ''
        }
    }

    # --- The checks ---------------------------------------------------------

    $problems = @()
    $notes = @()
    if ($machine.arch -eq 'ARM64') {
        $problems += 'This is an ARM (arm64) computer. AgentBox runs only on x64 Windows for now.'
    } elseif ($machine.arch -ne 'AMD64') {
        $problems += "This computer's processor is $($machine.arch). AgentBox runs only on 64-bit (x64) Windows."
    }
    # WSL 2 with `wsl --install`, which AgentBox's Setup runs, came with
    # Windows 10 version 2004 (build 19041).
    if ($machine.build -lt 19041) {
        $problems += "This is Windows build $($machine.build), and AgentBox needs Windows 10 version 2004 (build 19041) or later, or Windows 11: it runs in WSL 2. Update Windows first."
    }
    $gb = 1024 * 1024 * 1024
    # 8 GB, a little under, since 8 GB computers report less.
    if ($machine.memory -lt 7.2 * $gb) {
        $problems += "This computer has $([math]::Round($machine.memory / $gb)) GB of memory, and AgentBox needs at least 8 GB: its agents take their memory from it."
    }
    if ($machine.free -lt 30 * 1000 * 1000 * 1000) {
        $problems += "The drive with $($machine.data) has $([math]::Floor($machine.free / 1000 / 1000 / 1000)) GB free, and AgentBox needs at least 30 GB: its WSL distro, and every agent's machine, go there."
    }
    # The same signals as `agentbox wsl status` (internal/hostwsl's
    # diagnose.go): in a virtual machine HypervisorPresent is the host's, and
    # VMMonitorModeExtensions says whether the host passes virtualization on.
    $vm = $machine.model -match 'VMware|VirtualBox|innotek|Parallels|QEMU|KVM|Standard PC \(|Xen|HVM domU|Google Compute Engine|Amazon EC2|^Microsoft Corporation Virtual Machine$'
    $setting = 'Intel Virtualization Technology (VT-x) or SVM Mode (AMD-V)'
    if ($machine.cpu -match 'Intel') { $setting = 'Intel Virtualization Technology (VT-x)' }
    if ($machine.cpu -match 'AMD') { $setting = 'SVM Mode (AMD-V)' }
    if ($vm -and -not $machine.vmx -and -not $machine.virtualization) {
        $notes += "This Windows is a virtual machine ($($machine.model)) whose host doesn't seem to pass virtualization on, which WSL 2 needs. If AgentBox's Setup says so too, turn on nested virtualization for it on the host, with the virtual machine off."
    } elseif (-not $vm -and -not $machine.virtualization) {
        $notes += "Virtualization is off in this computer's BIOS/UEFI settings, and WSL 2 needs it: restart into them (AgentBox's Setup has a button for it, or hold F2, Del, F10 or Esc as the computer starts), turn on $setting, save and restart. AgentBox carries on by itself afterwards."
    }
    if (-not $machine.wsl) {
        $notes += "WSL isn't installed yet. That's fine: this installs it, with one administrator prompt, and Windows may need a restart to finish. You don't need to install Ubuntu: AgentBox brings its own."
    }

    if ($notes.Count -gt 0) {
        Write-Host 'Note:'
        foreach ($n in $notes) { Write-Host "  - $n" }
    }
    if ($problems.Count -gt 0) {
        Write-Host "AgentBox can't be installed on this computer yet:"
        foreach ($p in $problems) { Write-Host "  - $p" }
        return 1
    }
    $what = 'AgentBox'
    if ($Native) { $what = "AgentBox's native app (experimental)" }
    Write-Host "This computer can run AgentBox: it would install $what, for your user alone, with no administrator."
    if ($Check) { return 0 }

    # --- Download and check -------------------------------------------------

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("agentbox-install-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        # releases.json is newest first, in GitHub's shape. A nightly is a
        # prerelease whose tag says nightly.
        $releases = Invoke-RestMethod -Uri $releasesUrl -UseBasicParsing
        $tag = $null
        foreach ($r in @($releases)) {
            $nightly = [bool]$r.prerelease -and ($r.tag_name -match '-nightly\.')
            if (($Channel -eq 'nightly' -and $nightly) -or ($Channel -ne 'nightly' -and -not $r.prerelease)) {
                $tag = $r.tag_name
                break
            }
        }
        if (-not $tag) {
            Write-Host "Couldn't find a $Channel release in $releasesUrl."
            return 1
        }
        $version = $tag.TrimStart('v')
        $asset = "AgentBox-$version-x64-setup.exe"
        if ($Native) { $asset = "AgentBox-Native-experimental-$version-windows-x64-setup.exe" }

        Write-Host "==> Downloading AgentBox $version ($asset)"
        $sums = (Invoke-WebRequest -Uri "$downloads/$tag/SHA256SUMS" -UseBasicParsing).Content
        if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
        $want = $null
        foreach ($line in ($sums -split "`n")) {
            $fields = $line.Trim() -split '\s+', 2
            if ($fields.Count -eq 2 -and $fields[1].TrimStart('*') -eq $asset) { $want = $fields[0].ToLower() }
        }
        if (-not $want) {
            if ($Native) {
                Write-Host "AgentBox $version has no native app for Windows ($asset isn't in its SHA256SUMS): try the nightly, with `$env:AGENTBOX_CHANNEL = 'nightly'. Nothing was installed."
            } else {
                Write-Host "The release's SHA256SUMS has no line for $asset`: nothing was installed."
            }
            return 1
        }
        $setup = Join-Path $tmp $asset
        Invoke-WebRequest -Uri "$downloads/$tag/$asset" -OutFile $setup -UseBasicParsing
        $got = (Get-FileHash -Algorithm SHA256 -Path $setup).Hash.ToLower()
        if ($got -ne $want) {
            Write-Host "The download doesn't match the release's SHA256SUMS (want $want, got $got): nothing was installed."
            return 1
        }
        Write-Host "==> Checked against the release's SHA256SUMS"

        # --- Install --------------------------------------------------------

        # /S: silently, which neither installer follows by opening the app.
        Write-Host '==> Installing it, for your user alone'
        if ($machine.calls) {
            Add-Content -Path $machine.calls -Value "$asset /S"
        } else {
            $run = Start-Process -FilePath $setup -ArgumentList '/S' -Wait -PassThru
            if ($run.ExitCode -ne 0) {
                Write-Host "The installer failed (exit status $($run.ExitCode)): nothing was installed. Run it yourself to see why: $downloads/$tag/$asset"
                return 1
            }
        }

        $name = 'AgentBox'
        if ($Native) { $name = 'AgentBox Native (experimental)' }
        $shortcut = Join-Path $machine.startMenu "$name.lnk"

        # --- WSL ------------------------------------------------------------

        # What the app's Setup does first, with the agentbox.exe beside it.
        $does = 'it downloads and sets up the WSL distro your agents run in by itself (about 2 GB).'
        if ($Native) { $does = "press the button in its Setup to make the WSL distro your agents run in (about 2 GB)." }
        if ($NoSetup) {
            $does = "nothing is set up until you start it in AgentBox's Setup."
            if (-not (Set-AutoSetup -Machine $machine -Shortcut $shortcut -Value 'off')) {
                # Opened now, it could start the setup that was asked not to.
                $cli = Find-AgentBoxCli -Shortcut $shortcut
                if (-not $cli) { $cli = "$env:LOCALAPPDATA\Programs\agentbox-desktop\resources\bin\agentbox.exe" }
                Write-Host "AgentBox $version is installed, but -NoSetup couldn't be saved, so it wasn't opened: opening it can start setting up the WSL distro. Before you open it, run this in PowerShell, and again if it says a setup is running:"
                Write-Host "  & '$($cli -replace "'", "''")' wsl auto-setup off"
                return 0
            }
        } else {
            if (-not (Set-AutoSetup -Machine $machine -Shortcut $shortcut -Value 'on') -and -not $Native) {
                $does = "if it doesn't start setting up the WSL distro your agents run in, press the button in its Setup (about 2 GB)."
            }
            $restart = Initialize-WSL -Machine $machine -Shortcut $shortcut -Native $Native
            if ($restart -and (Test-Path $shortcut) -and -not $machine.calls) {
                # Open AgentBox once you sign in again, where setup carries on.
                try {
                    New-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\RunOnce' -Force | Out-Null
                    $target = (New-Object -ComObject WScript.Shell).CreateShortcut($shortcut).TargetPath
                    Set-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\RunOnce' -Name 'AgentBoxSetup' -Value "`"$target`""
                } catch { }
            }
        }

        if ($NoOpen -or -not (Test-Path $shortcut)) {
            Write-Host "AgentBox $version is installed. Open $name from the Start menu: $does"
            return 0
        }
        Write-Host "AgentBox $version is installed, and opening: $does"
        if ($machine.calls) {
            Add-Content -Path $machine.calls -Value "open $name.lnk"
        } else {
            Start-Process -FilePath $shortcut
        }
        return 0
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}

$agentboxInstallExit = Install-AgentBox -Check $Check.IsPresent -Native $Native.IsPresent -NoOpen $NoOpen.IsPresent -NoSetup $NoSetup.IsPresent -Channel $Channel
# Piped into iex this is the user's own session: say how it ended, and leave
# the session open. Run as a file, it is the exit status.
if ($MyInvocation.MyCommand.Path) { exit $agentboxInstallExit }
$global:LASTEXITCODE = $agentboxInstallExit
