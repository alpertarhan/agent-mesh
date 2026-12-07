param(
    [Parameter(Mandatory)][ValidateSet('accounts', 'defender', 'guest')][string]$Mode,
    [string]$Stage,
    [string]$ExpectedSid
)

$ErrorActionPreference = 'Stop'

function Set-FixtureHome([string]$Root) {
    $homeDir = New-Item -ItemType Directory -Path "$Root/home"
    $env:HOME = $homeDir.FullName
    $env:USERPROFILE = $homeDir.FullName
    $env:AGM_SOCKET = Join-Path $homeDir.FullName '.agent-mesh/agm.sock'
    $env:TEMP = $Root
    $env:TMP = $Root
}

if ($Mode -eq 'guest') {
    $result = Join-Path $Stage 'result/guest.log'
    $fixture = $null
    $rc = 1
    try {
        $user = [Security.Principal.WindowsIdentity]::GetCurrent()
        $principal = [Security.Principal.WindowsPrincipal]::new($user)
        $admin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
        $profileDir = [Environment]::GetFolderPath([Environment+SpecialFolder]::UserProfile)
        "GUEST name=$($user.Name) admin=$admin profile=$profileDir" | Set-Content -LiteralPath $result
        if ($user.User.Value -ne $ExpectedSid -or $admin -or -not $profileDir -or -not (Test-Path -LiteralPath $profileDir)) {
            throw 'not running under the intended standard account with a loaded profile'
        }
        $fixture = New-Item -ItemType Directory -Path (Join-Path $profileDir ('agw-' + [guid]::NewGuid().ToString('N').Substring(0, 6)))
        Set-FixtureHome $fixture.FullName
        $env:AGM_CLIENT_PROBE = 'guest'
        $env:AGM_FOREIGN_DIR = Join-Path $Stage 'owner'
        $env:AGM_PROBE_EXE = Join-Path $Stage 'agm.exe'
        & (Join-Path $Stage 'mesh.test.exe') '-test.v' '-test.run=^TestClientProbeGuest$' >> $result
        $rc = $LASTEXITCODE
    } catch {
        $_.ToString() | Add-Content -LiteralPath $result
    } finally {
        if ($fixture) { Remove-Item -LiteralPath $fixture.FullName -Recurse -Force -ErrorAction Continue }
    }
    exit $rc
}

if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or -not $env:RUNNER_TEMP) {
    throw 'Run only on a disposable GitHub-hosted Windows runner'
}
$PSNativeCommandUseErrorActionPreference = $true
$root = New-Item -ItemType Directory -Path (Join-Path $env:RUNNER_TEMP ('agw-' + $Mode))
Set-FixtureHome $root.FullName

function Measure-Compaction([string]$Protection) {
    $env:AGM_CLIENT_PROBE = 'defender'
    $env:AGM_DEFENDER_MODE = $Protection
    & "$root/mesh.test.exe" '-test.v' '-test.run=^TestClientProbeCompaction$'
}

if ($Mode -eq 'defender') {
    go test -c -o "$root/mesh.test.exe" ./internal/mesh
    try {
        $status = Get-MpComputerStatus
    } catch {
        Write-Output "DEFENDER unavailable: $_"
        exit 0
    }
    Write-Output "DEFENDER initial installed=$($status.AntivirusEnabled) real_time=$($status.RealTimeProtectionEnabled) service=$($status.AMServiceEnabled)"
    if ($null -eq $status.RealTimeProtectionEnabled) {
        Write-Output 'DEFENDER no real-time status; not measured'
        exit 0
    }
    if ($status.RealTimeProtectionEnabled) {
        Measure-Compaction 'on'
        Write-Output 'DEFENDER off baseline not measured; protection was already enabled'
        exit 0
    }
    Measure-Compaction 'off'
    try {
        Set-MpPreference -DisableRealtimeMonitoring $false
        for ($i = 0; $i -lt 15; $i++) {
            if ((Get-MpComputerStatus).RealTimeProtectionEnabled) { break }
            Start-Sleep -Seconds 1
        }
        $status = Get-MpComputerStatus
    } catch {
        Write-Output "DEFENDER could not enable real-time protection: $_"
        exit 0
    }
    Write-Output "DEFENDER after enable real_time=$($status.RealTimeProtectionEnabled) service=$($status.AMServiceEnabled)"
    if ($status.RealTimeProtectionEnabled) {
        Measure-Compaction 'on'
    } else {
        Write-Output 'DEFENDER on sample not measured; the runner kept protection off'
    }
    exit 0
}

function Allow-Fixture($Acl, $Sid, [Security.AccessControl.FileSystemRights]$Rights) {
    $rule = [Security.AccessControl.FileSystemAccessRule]::new(
        $Sid, $Rights, 'ContainerInherit,ObjectInherit', 'None', 'Allow'
    )
    $Acl.AddAccessRule($rule)
}

$name = 'agm' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$password = ConvertTo-SecureString ([guid]::NewGuid().ToString('N') + 'a!7A') -AsPlainText -Force
$guest = $null
$owner = $null
$account = $null
$shared = $null
try {
    $account = New-LocalUser -Name $name -Password $password -Description 'Disposable agent-mesh test account'
    $users = [Security.Principal.SecurityIdentifier]::new('S-1-5-32-545')
    if ($account.SID -notin (Get-LocalGroupMember -SID $users).SID) {
        Add-LocalGroupMember -SID $users -Member $account
    }
    $shared = New-Item -ItemType Directory -Path (Join-Path $env:PUBLIC $name)
    $stageDir = $shared.FullName
    $acl = Get-Acl -LiteralPath $stageDir
    $acl.SetAccessRuleProtection($true, $false)
    Allow-Fixture $acl ([Security.Principal.WindowsIdentity]::GetCurrent().User) 'FullControl'
    Allow-Fixture $acl ([Security.Principal.SecurityIdentifier]::new('S-1-5-18')) 'FullControl'
    Allow-Fixture $acl $account.SID 'ReadAndExecute'
    Set-Acl -LiteralPath $stageDir -AclObject $acl
    $output = New-Item -ItemType Directory -Path "$stageDir/result"
    $acl = Get-Acl -LiteralPath $output.FullName
    Allow-Fixture $acl $account.SID 'Modify'
    Set-Acl -LiteralPath $output.FullName -AclObject $acl

    go test -c -o "$stageDir/mesh.test.exe" ./internal/mesh
    go build -o "$stageDir/agm.exe" ./cmd/agm
    Copy-Item -LiteralPath $PSCommandPath -Destination "$stageDir/guest.ps1"
    $env:AGM_CLIENT_PROBE = 'owner'
    $env:AGM_SOCKET = Join-Path $stageDir 'owner/agm.sock'
    $env:AGM_OWNER_READY = "$stageDir/ready"
    $owner = Start-Process -FilePath "$stageDir/mesh.test.exe" -ArgumentList '-test.v','-test.run=^TestClientProbeOwner$' `
        -RedirectStandardOutput "$root/owner.log" -RedirectStandardError "$root/owner.err" -PassThru
    for ($i = 0; $i -lt 100 -and -not (Test-Path -LiteralPath $env:AGM_OWNER_READY); $i++) {
        if ($owner.HasExited) { break }
        Start-Sleep -Milliseconds 100
    }
    if (-not (Test-Path -LiteralPath $env:AGM_OWNER_READY)) {
        Get-Content -LiteralPath "$root/owner.log","$root/owner.err"
        throw 'owner socket and state files did not become ready'
    }
    Write-Output 'OWNER socket/list/state.log/state.json verified'
    $credential = [pscredential]::new("$env:COMPUTERNAME\$name", $password)
    $guest = Start-Process -FilePath "$env:WINDIR/System32/WindowsPowerShell/v1.0/powershell.exe" `
        -ArgumentList '-NoProfile','-NonInteractive','-File',('"{0}"' -f "$stageDir/guest.ps1"),'-Mode','guest', `
            '-Stage',('"{0}"' -f $stageDir),'-ExpectedSid',$account.SID.Value `
        -LoadUserProfile -Credential $credential -WorkingDirectory $stageDir -PassThru
    if (-not $guest.WaitForExit(60000)) { throw 'standard user probe timed out' }
    Get-Content -LiteralPath "$stageDir/result/guest.log"
    if ($guest.ExitCode -ne 0) { throw "standard user probe returned $($guest.ExitCode)" }
} finally {
    foreach ($process in @($guest, $owner)) {
        if ($process -and -not $process.HasExited) {
            $process.Kill()
            $process.WaitForExit()
        }
    }
    if ($shared) { Remove-Item -LiteralPath $shared.FullName -Recurse -Force -ErrorAction Continue }
    if ($account) {
        Remove-LocalUser -SID $account.SID -ErrorAction Continue
        Get-CimInstance -ClassName Win32_UserProfile -Filter "SID='$($account.SID.Value)'" | Remove-CimInstance -ErrorAction Continue
    }
}
