# Only run on a fresh, disposable GitHub-hosted Windows runner. No real profile or publisher key.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if ($env:GITHUB_ACTIONS -cne 'true' -or $env:PF_HOST_ENVIRONMENT -cne 'github-hosted' -or
    $env:RUNNER_OS -cne 'Windows' -or $env:GITHUB_REPOSITORY -cne 'PeerFinch/peerfinch' -or
    $env:GITHUB_REF -cne 'refs/heads/main' -or $env:GITHUB_EVENT_NAME -cne 'workflow_dispatch') {
    throw 'Restricted to the hosted Store check workflow'
}

$aliasPath = Join-Path $env:LOCALAPPDATA 'Microsoft\WindowsApps\peerfinch.exe'
$profileRoot = Join-Path $env:APPDATA 'peerfinch'
$packageName = 'PeerFinch.LocalDraft'
if ((Test-Path $aliasPath) -or (Test-Path $profileRoot) -or (Get-AppxPackage -Name $packageName)) {
    throw 'Expected a clean runner'
}
$store = Join-Path $env:RUNNER_TEMP 'store'
$sample = Join-Path $env:RUNNER_TEMP 'store-test'
$null = New-Item -Path $sample -ItemType Directory
$bundle = 'PeerFinch-1.5.0.0-LocalDraft.msixbundle'
$testCopy = Join-Path $sample $bundle
Copy-Item -LiteralPath (Join-Path $store $bundle) -Destination $testCopy
$signTool = Join-Path $env:PF_SDK_BIN 'signtool.exe'
$archive = 'artifacts\v0.5.0\peerfinch-v0.5.0-windows-amd64.zip'
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $archive).Hash -ne 'e10cb6269b228b8e0ee2dc18421ad8494574a417d6f6b3f82b8e2d96db4d6a1c') {
    throw 'Unexpected x64 ZIP'
}
Expand-Archive -LiteralPath $archive -DestinationPath "$sample\portable"
$portable = "$sample\portable\peerfinch.exe"

function Read-PeerFinchResult {
    param([string]$Path, [string[]]$Words)
    $result = & $Path @Words
    if ($LASTEXITCODE -ne 0) { throw "Local operation failed ($LASTEXITCODE)" }
    return ($result | ConvertFrom-Json)
}

# Never put a join result (including its friend link) in CI output.
$before = Read-PeerFinchResult $portable @('join', 'store-alpha')
$peer = Read-PeerFinchResult $portable @('join', 'store-bravo')
$null = Read-PeerFinchResult $portable @('as','store-alpha','alias','set','store-bravo','--friend','Lee','--agent','Pilot')
if ($before.endpoint_running -or $peer.endpoint_running -or !$before.fingerprint) { throw 'Expected offline profiles' }

$cert = $null
$publicCert = "$sample\local-test.cer"
$trusted = $null
try {
    # Non-exportable, one-hour test key. Only this disposable VM trusts its public leaf.
    $cert = New-SelfSignedCertificate -Type Custom -Subject 'CN=PeerFinch Local Draft' -KeyUsage DigitalSignature `
        -KeyExportPolicy NonExportable -KeyLength 2048 -HashAlgorithm SHA256 -CertStoreLocation 'Cert:\CurrentUser\My' `
        -NotAfter (Get-Date).AddHours(1) -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3','2.5.29.19={text}')
    & $signTool sign /fd SHA256 /sha1 $cert.Thumbprint /s My $testCopy
    if ($LASTEXITCODE -ne 0) { throw 'Test signing failed' }
    $null = Export-Certificate -Cert $cert -FilePath $publicCert -Type CERT
    $trusted = Import-Certificate -FilePath $publicCert -CertStoreLocation 'Cert:\LocalMachine\TrustedPeople'
    if ($trusted.Thumbprint -ne $cert.Thumbprint) { throw 'Test certificate mismatch' }
    Add-AppxPackage -Path $testCopy
    $installed = Get-AppxPackage -Name $packageName
    if (!$installed -or $installed.Architecture -ne 'X64' -or $installed.Publisher -ne $cert.Subject) {
        throw 'Unexpected installed package'
    }
    $version = & $aliasPath version
    if ($LASTEXITCODE -ne 0 -or $version -ne '0.5.0') { throw 'App execution alias failed' }
    $after = Read-PeerFinchResult $aliasPath @('as', 'store-alpha', 'status')
    $found = Read-PeerFinchResult $aliasPath @('as','store-alpha','alias','resolve','Lee/Pilot')
    if ($before.fingerprint -cne $after.fingerprint -or $found.name -cne 'store-bravo') {
        throw 'Portable identity or agent label changed'
    }
    $null = Read-PeerFinchResult $aliasPath @('as','store-alpha','alias','set','store-bravo','--agent','Design')
    Write-Host 'Verified x64 activation through peerfinch.exe, original identity and two-level alias.'
} finally {
    try {
        $app = Get-AppxPackage -Name $packageName
        if ($app -and $cert -and $app.Publisher -eq $cert.Subject) {
            Remove-AppxPackage -Package $app.PackageFullName
        }
    } finally {
        if ($cert) {
            $leaf = "Cert:\LocalMachine\TrustedPeople\$($cert.Thumbprint)"
            if (Test-Path $leaf) { Remove-Item -LiteralPath $leaf }
            Remove-Item -LiteralPath "Cert:\CurrentUser\My\$($cert.Thumbprint)" -DeleteKey
        }
        if (Test-Path $testCopy) { Remove-Item -LiteralPath $testCopy }
        if (Test-Path $publicCert) { Remove-Item -LiteralPath $publicCert }
    }
}
$last = Read-PeerFinchResult $portable @('as','store-alpha','status')
$found = Read-PeerFinchResult $portable @('as','store-alpha','alias','resolve','Lee/Design')
if ($last.fingerprint -cne $before.fingerprint -or $found.name -cne 'store-bravo') {
    throw 'Uninstall did not preserve the profile and updated label'
}
Write-Host 'Verified identity and updated agent label after uninstall. The test certificate was removed.'
