# Called from build.ps1 with the repository root as the working directory.
$ErrorActionPreference = 'Stop'
$project = 'tools/MonitorSensors/MonitorSensors.csproj'
$publish = Join-Path $PWD ('bin/sensor-publish-' + [Guid]::NewGuid())
$archive = Join-Path $PWD 'cmd/monitor/sensor-runtime.zip'
& dotnet restore $project --locked-mode --source https://api.nuget.org/v3/index.json
if ($LASTEXITCODE) { throw 'Sensor dependency restore failed.' }
& dotnet publish $project --no-restore -c Release -o $publish
if ($LASTEXITCODE) { throw 'Sensor publish failed.' }
try {
    $assets = Get-Content 'tools/MonitorSensors/obj/project.assets.json' -Raw | ConvertFrom-Json
    $runtime = $assets.project.frameworks.'net8.0-windows7.0'.downloadDependencies |
        Where-Object name -eq 'Microsoft.NETCore.App.Runtime.win-x64'
    $version = $runtime.version.Split(',')[0].TrimStart('[')
    $packages = $assets.packageFolders.PSObject.Properties.Name | Select-Object -First 1
    $runtimeRoot = Join-Path $packages "microsoft.netcore.app.runtime.win-x64/$version"
    Copy-Item "$runtimeRoot/LICENSE.TXT","$runtimeRoot/THIRD-PARTY-NOTICES.TXT",'tools/MonitorSensors/NOTICE.txt' $publish
    $hashes = [ordered]@{}
    foreach ($file in (Get-ChildItem $publish -File | Sort-Object Name)) {
        $hashes[$file.Name] = (Get-FileHash -LiteralPath $file.FullName).Hash
    }
    [IO.File]::WriteAllText((Join-Path $publish 'hashes.json'), ($hashes | ConvertTo-Json))
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $tempZip = "$archive.$([Guid]::NewGuid()).tmp"
    $zip = [IO.Compression.ZipFile]::Open($tempZip, [IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($file in (Get-ChildItem $publish -File | Sort-Object Name)) {
            $entry = $zip.CreateEntry($file.Name)
            $entry.LastWriteTime = [DateTimeOffset]::new(2000,1,1,0,0,0,[TimeSpan]::Zero)
            $stream = $entry.Open()
            try {
                $inputFile = $file.OpenRead()
                try { $inputFile.CopyTo($stream) } finally { $inputFile.Dispose() }
            } finally { $stream.Dispose() }
        }
    } finally { $zip.Dispose() }
    Move-Item -LiteralPath $tempZip -Destination $archive -Force
} finally {
    if ((Split-Path (Resolve-Path $publish).Path -Parent) -eq (Resolve-Path 'bin').Path) {
        Remove-Item -LiteralPath $publish -Recurse -Force
    }
}
