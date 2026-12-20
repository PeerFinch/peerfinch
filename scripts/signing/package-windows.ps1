# Validate both native signatures before producing any distribution ZIP.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Signed,
    [Parameter(Mandatory)][string]$Notices,
    [Parameter(Mandatory)][string]$Destination,
    [Parameter(Mandatory)][ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$Version
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if (-not $IsWindows) { throw 'Windows and native Authenticode validation are required.' }
if (Test-Path -LiteralPath $Destination) { throw 'Choose a new output directory.' }
$root = (Resolve-Path -LiteralPath "$PSScriptRoot/../..").Path
if ((Get-Content -Raw -LiteralPath "$root/package.json" | ConvertFrom-Json).version -cne $Version) {
    throw 'Release version mismatch.'
}

$machines = [ordered]@{amd64 = 0x8664; arm64 = 0xaa64}
foreach ($arch in $machines.Keys) {
    $exe = Get-Item -LiteralPath "$Signed/windows-$arch/peerfinch.exe"
    if ($exe.LinkType -or $exe.PSIsContainer) { throw 'Expected a regular executable.' }
    $info = $exe.VersionInfo
    if ($info.ProductName -cne 'PeerFinch' -or $info.OriginalFilename -cne 'peerfinch.exe' -or
        $info.ProductVersion -cne "$Version.0" -or $info.FileVersion -cne "$Version.0") {
        throw "Unexpected product or version in $arch"
    }
    $reader = [IO.BinaryReader]::new([IO.File]::OpenRead($exe.FullName))
    try {
        $reader.BaseStream.Position = 0x3c
        $reader.BaseStream.Position = $reader.ReadUInt32()
        if ($reader.ReadUInt32() -ne 0x4550 -or $reader.ReadUInt16() -ne $machines[$arch]) {
            throw "Unexpected PE architecture for $arch"
        }
    } finally { $reader.Dispose() }
    $signature = Get-AuthenticodeSignature -LiteralPath $exe.FullName
    if ($signature.Status -ne 'Valid' -or $signature.SignatureType -ne 'Authenticode' -or
        -not $signature.TimeStamperCertificate -or
        $signature.SignerCertificate.GetNameInfo('SimpleName', $false) -cne 'SignPath Foundation') {
        throw "Missing or invalid timestamped SignPath Foundation signature on $arch"
    }
    Write-Host "Verified $arch via Windows Authenticode."
}

$stage = New-Item -ItemType Directory -Path $Destination -ErrorAction Stop
$checksums = foreach ($arch in $machines.Keys) {
    $filename = "peerfinch-v$Version-windows-$arch-signed.zip"
    $zip = Join-Path $stage.FullName $filename
    $files = @("$Signed/windows-$arch/peerfinch.exe", "$root/LICENSE",
               "$root/scripts/signing/START-HERE.txt", "$Notices/windows-$arch/THIRD-PARTY.txt")
    Compress-Archive -LiteralPath $files -DestinationPath $zip -CompressionLevel Optimal
    $audit = Join-Path $stage.FullName "audit-$arch"
    Expand-Archive -LiteralPath $zip -DestinationPath $audit
    foreach ($file in $files) {
        $packed = Join-Path $audit (Split-Path -Leaf $file)
        if ((Get-FileHash -LiteralPath $file).Hash -cne (Get-FileHash -LiteralPath $packed).Hash) {
            throw "Archive differs from the verified $arch source."
        }
    }
    Remove-Item -LiteralPath $audit -Recurse
    (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant() + '  ' + $filename
}
$checksums | Set-Content -LiteralPath "$Destination/SHA256SUMS" -Encoding ascii
