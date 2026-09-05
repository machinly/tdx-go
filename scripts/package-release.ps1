[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^v[0-9]+\.[0-9]+\.[0-9]+$')]
    [string]$Version,

    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[0-9]+\.[0-9]+$')]
    [string]$TDXVersion,

    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')]
    [string]$TQCenterVersion,

    [string]$OutputDirectory = 'dist'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Get-FileRecord {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,

        [Parameter(Mandatory = $true)]
        [string]$RelativePath
    )

    $item = Get-Item -LiteralPath $Path
    [ordered]@{
        path = $RelativePath
        size = $item.Length
        sha256 = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    }
}

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$sdkVersion = $Version.Substring(1)
$releaseName = "tdx-go-$Version-windows-amd64"
$releaseRoot = Join-Path (Join-Path $repoRoot $OutputDirectory) $releaseName
$payloadRoot = Join-Path $releaseRoot $releaseName
$zipPath = Join-Path $releaseRoot "$releaseName.zip"
$externalManifestPath = Join-Path $releaseRoot "$releaseName-manifest.json"
$checksumsPath = Join-Path $releaseRoot 'SHA256SUMS'
$tqcenterSnapshot = Join-Path $repoRoot "reference\tqcenter\$TQCenterVersion\tqcenter.py"

$oldGOOS = $env:GOOS
$oldGOARCH = $env:GOARCH
$oldCGOEnabled = $env:CGO_ENABLED

Push-Location $repoRoot
try {
    $status = & git status --porcelain=v1 --untracked-files=normal
    if ($LASTEXITCODE -ne 0) {
        throw 'Unable to inspect the Git worktree'
    }
    if ($status) {
        $details = $status -join [Environment]::NewLine
        throw ('Release builds require a clean, committed worktree:' + [Environment]::NewLine + $details)
    }
    if (Test-Path -LiteralPath $releaseRoot) {
        throw "Release output already exists and will not be overwritten: $releaseRoot"
    }
    if (-not (Test-Path -LiteralPath $tqcenterSnapshot)) {
        throw "The versioned tqcenter.py snapshot is missing: $tqcenterSnapshot"
    }

    $sourceRevision = (& git rev-parse HEAD).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw 'Unable to resolve the Git revision'
    }
    $sourceTree = (& git rev-parse 'HEAD^{tree}').Trim()
    if ($LASTEXITCODE -ne 0) {
        throw 'Unable to resolve the Git tree'
    }
    $sourceDate = (& git show -s --format=%cI HEAD).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw 'Unable to resolve the Git commit time'
    }
    $goVersion = (& go version).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw 'Unable to read the Go toolchain version'
    }

    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'

    & go test -mod=readonly ./...
    if ($LASTEXITCODE -ne 0) {
        throw "Go tests failed with exit code $LASTEXITCODE"
    }

    New-Item -ItemType Directory -Path $payloadRoot | Out-Null

    $workerPath = Join-Path $payloadRoot 'tdx-worker.exe'
    & go build -mod=readonly -trimpath -buildvcs=true -ldflags '-s -w' -o $workerPath ./cmd/tdx-worker
    if ($LASTEXITCODE -ne 0) {
        throw "Go build failed with exit code $LASTEXITCODE"
    }

    $actualVersion = (& $workerPath --version).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw 'The packaged worker did not report its version'
    }
    $expectedVersion = "tdx-worker $sdkVersion (TDX V$TDXVersion, tqcenter $TQCenterVersion)"
    if ($actualVersion -ne $expectedVersion) {
        throw "Worker version mismatch: got '$actualVersion', want '$expectedVersion'"
    }

    Copy-Item -LiteralPath (Join-Path $repoRoot 'README.md') -Destination $payloadRoot
    Copy-Item -LiteralPath (Join-Path $repoRoot 'CHANGELOG.md') -Destination $payloadRoot

    $payloadFiles = @(
        Get-FileRecord -Path $workerPath -RelativePath 'tdx-worker.exe'
        Get-FileRecord -Path (Join-Path $payloadRoot 'README.md') -RelativePath 'README.md'
        Get-FileRecord -Path (Join-Path $payloadRoot 'CHANGELOG.md') -RelativePath 'CHANGELOG.md'
    )
    $snapshotItem = Get-Item -LiteralPath $tqcenterSnapshot
    $snapshotHash = (Get-FileHash -LiteralPath $tqcenterSnapshot -Algorithm SHA256).Hash.ToLowerInvariant()

    $manifest = [ordered]@{
        schema_version = 1
        release = $Version
        sdk_version = $sdkVersion
        compatibility = [ordered]@{
            tdx_terminal = $TDXVersion
            tqcenter = $TQCenterVersion
            tqcenter_snapshot = "reference/tqcenter/$TQCenterVersion/tqcenter.py"
            tqcenter_sha256 = $snapshotHash
            tqcenter_size = $snapshotItem.Length
            dll_abi_python_version = 314
        }
        target = [ordered]@{
            os = 'windows'
            arch = 'amd64'
        }
        source = [ordered]@{
            repository = 'https://github.com/machinly/tdx-go'
            revision = $sourceRevision
            tree = $sourceTree
            committed_at = $sourceDate
        }
        build = [ordered]@{
            toolchain = $goVersion
            cgo_enabled = $false
            command = 'go build -mod=readonly -trimpath -buildvcs=true -ldflags "-s -w" ./cmd/tdx-worker'
        }
        includes_proprietary_dll = $false
        files = $payloadFiles
    }

    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    $manifestPath = Join-Path $payloadRoot 'release-manifest.json'
    $manifestJSON = $manifest | ConvertTo-Json -Depth 8
    [System.IO.File]::WriteAllText($manifestPath, $manifestJSON + [Environment]::NewLine, $utf8NoBom)
    Copy-Item -LiteralPath $manifestPath -Destination $externalManifestPath

    Compress-Archive -Path (Join-Path $payloadRoot '*') -DestinationPath $zipPath -CompressionLevel Optimal

    $zipHash = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    $manifestHash = (Get-FileHash -LiteralPath $externalManifestPath -Algorithm SHA256).Hash.ToLowerInvariant()
    $checksumText = @(
        "$zipHash  $releaseName.zip"
        "$manifestHash  $releaseName-manifest.json"
    ) -join [Environment]::NewLine
    [System.IO.File]::WriteAllText($checksumsPath, $checksumText + [Environment]::NewLine, $utf8NoBom)

    Write-Output $releaseRoot
}
finally {
    if ($null -eq $oldGOOS) {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    } else {
        $env:GOOS = $oldGOOS
    }
    if ($null -eq $oldGOARCH) {
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    } else {
        $env:GOARCH = $oldGOARCH
    }
    if ($null -eq $oldCGOEnabled) {
        Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    } else {
        $env:CGO_ENABLED = $oldCGOEnabled
    }
    Pop-Location
}
