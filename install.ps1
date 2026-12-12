# Installs fiso on Windows:
#   irm https://raw.githubusercontent.com/lhladky/fiso/main/install.ps1 | iex
# $env:FISO_VERSION = 'v0.1.0' picks a version, $env:FISO_INSTALL_DIR the folder.

# A function, so errors stop the install without closing the user's window (irm | iex runs in their session).
function Install-Fiso {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $base = if ($env:FISO_BASE_URL) { $env:FISO_BASE_URL } else { 'https://github.com/lhladky/fiso/releases' }
    $url = if ($env:FISO_VERSION) { "$base/download/$env:FISO_VERSION" } else { "$base/latest/download" }
    $dir = if ($env:FISO_INSTALL_DIR) { $env:FISO_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\fiso' }

    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "fiso install: unsupported CPU $cpu" }
    }
    $asset = "fiso-windows-$arch.exe"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("fiso-" + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "Downloading $asset..."
        Invoke-WebRequest -UseBasicParsing -Uri "$url/$asset" -OutFile "$tmp\fiso.exe"
        Invoke-WebRequest -UseBasicParsing -Uri "$url/sha256sums.txt" -OutFile "$tmp\sums.txt"

        $want = (Get-Content "$tmp\sums.txt" | Where-Object { "$(($_ -split '\s+')[1])".TrimStart('*') -eq $asset } | ForEach-Object { ($_ -split '\s+')[0] })
        $have = (Get-FileHash "$tmp\fiso.exe" -Algorithm SHA256).Hash
        if (-not $want -or $want -ne $have.ToLower()) { throw "fiso install: checksum mismatch for $asset" }

        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        Move-Item -Force "$tmp\fiso.exe" "$dir\fiso.exe"
        Unblock-File "$dir\fiso.exe"
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
    Write-Host "Installed $(& "$dir\fiso.exe" version) to $dir\fiso.exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($userPath -split ';') -notcontains $dir) {
        $newPath = if ($userPath) { "$userPath;$dir" } else { $dir }
        [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
        Write-Host "Added $dir to your PATH."
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }
    Write-Host 'Run: fiso'
}

Install-Fiso
