param(
  [Parameter(Mandatory=$true)][string]$Version,
  [string]$BaseUrl,
  [string]$ReleaseDir,
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'MatwingsVenus\bin'),
  [switch]$UpdatePath
)
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
if ($Version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { throw 'A fixed version is required' }
if ([bool]$BaseUrl -eq [bool]$ReleaseDir) { throw 'Select HTTPS BaseUrl or local ReleaseDir' }
if ($BaseUrl) {
  $uri = [Uri]$BaseUrl
  if ($uri.Scheme -ne 'https' -or $uri.UserInfo -or $uri.Query -or $uri.Fragment) { throw 'Release source must be an HTTPS origin/path' }
}
if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { throw 'This installer targets native Windows' }
if ([Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture -ne [Runtime.InteropServices.Architecture]::X64 -or
    [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne [Runtime.InteropServices.Architecture]::X64) {
  throw 'The first release requires native Windows amd64 PowerShell'
}
if (-not [IO.Path]::IsPathRooted($InstallDir)) { throw 'InstallDir must be absolute' }
if ($InstallDir -match '[;\r\n]') { throw 'InstallDir cannot contain PATH separators or newlines' }
$publicXml = '@@PUBLIC_KEY_XML@@'
$work = Join-Path ([IO.Path]::GetTempPath()) ('matvenus-install-' + [Guid]::NewGuid().ToString('N'))
$stage = $null
[IO.Directory]::CreateDirectory($work) | Out-Null
function Fetch([string]$Name) {
  $target = Join-Path $work $Name
  if ($ReleaseDir) {
    $source = Join-Path $ReleaseDir $Name
    $item = Get-Item -LiteralPath $source
    if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Release artifacts must be regular files' }
    [IO.File]::Copy($source,$target,$false)
  } else {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $address = [Uri]($BaseUrl.TrimEnd('/') + '/' + $Name)
    for ($redirect = 0; $redirect -le 5; $redirect++) {
      if ($address.Scheme -ne 'https' -or $address.UserInfo -or $address.Fragment) { throw 'Unsafe release redirect' }
      $request = [Net.HttpWebRequest]::Create($address)
      $request.AllowAutoRedirect = $false
      $request.Timeout = 60000
      $request.ReadWriteTimeout = 60000
      $response = $request.GetResponse()
      try {
        if ([int]$response.StatusCode -ge 300 -and [int]$response.StatusCode -lt 400) {
          if (-not $response.Headers['Location'] -or $redirect -eq 5) { throw 'Release redirect limit exceeded' }
          $address = [Uri]::new($address,$response.Headers['Location'])
          continue
        }
        if ([int]$response.StatusCode -ne 200) { throw 'Release download failed' }
        $stream = $response.GetResponseStream()
        $file = [IO.File]::Open($target,[IO.FileMode]::CreateNew)
        try { $stream.CopyTo($file) } finally { $file.Dispose(); $stream.Dispose() }
        break
      } finally { $response.Dispose() }
    }
  }
}
try {
  Fetch 'SHA256SUMS'
  Fetch 'SHA256SUMS.sig'
  $rsa = New-Object Security.Cryptography.RSACryptoServiceProvider
  $rsa.PersistKeyInCsp = $false
  try {
    $rsa.FromXmlString($publicXml)
    if (-not $rsa.VerifyData([IO.File]::ReadAllBytes((Join-Path $work 'SHA256SUMS')),'SHA256',[IO.File]::ReadAllBytes((Join-Path $work 'SHA256SUMS.sig')))) { throw 'Release signature verification failed' }
  } finally { $rsa.Dispose() }
  $name = "matvenus-$Version-windows-amd64.exe"
  $entries = @([IO.File]::ReadAllLines((Join-Path $work 'SHA256SUMS')) | Where-Object { $_ -match ('^[0-9a-f]{64}  ' + [Regex]::Escape($name) + '$') })
  if ($entries.Count -ne 1) { throw 'Requested fixed version is absent or ambiguous' }
  $expected = $entries[0].Substring(0,64)
  Fetch $name
  $binary = Join-Path $work $name
  $sha256 = [Security.Cryptography.SHA256]::Create()
  try {
    $stream = [IO.File]::OpenRead($binary)
    try {
      $actual = [BitConverter]::ToString($sha256.ComputeHash($stream)).Replace('-', '').ToLowerInvariant()
    } finally { $stream.Dispose() }
  } finally { $sha256.Dispose() }
  if ($actual -ne $expected) { throw 'Release digest mismatch' }
  if ((& $binary --version) -ne "MatwingsVenus Open Platform CLI $Version" -or $LASTEXITCODE -ne 0) { throw 'Release version probe failed' }
  if (Test-Path -LiteralPath $InstallDir) {
    if ((Get-Item -LiteralPath $InstallDir).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'InstallDir cannot be a reparse point' }
  }
  [IO.Directory]::CreateDirectory($InstallDir) | Out-Null
  $target = Join-Path $InstallDir 'matvenus.exe'
  if ((Test-Path -LiteralPath $target) -and ((Get-Item -LiteralPath $target).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Existing executable cannot be a reparse point' }
  if ((Test-Path -LiteralPath $target) -and (Get-Item -LiteralPath $target).PSIsContainer) { throw 'Existing executable must be a regular file' }
  $stage = Join-Path $InstallDir ('.matvenus-' + [Guid]::NewGuid().ToString('N') + '.exe')
  [IO.File]::Copy($binary,$stage,$false)
  if ((& $stage --version) -ne "MatwingsVenus Open Platform CLI $Version" -or $LASTEXITCODE -ne 0) { throw 'Staged version probe failed' }
  if ($UpdatePath) {
    $old = [Environment]::GetEnvironmentVariable('Path','User')
    if (@($old -split ';' | Where-Object { $_.TrimEnd('\') -ieq $InstallDir.TrimEnd('\') }).Count -eq 0) {
      $newPath = $InstallDir
      if ($old) { $newPath += ';' + $old }
      [Environment]::SetEnvironmentVariable('Path',$newPath,'User')
    }
  }
  if (Test-Path -LiteralPath $target) { [IO.File]::Replace($stage,$target,[NullString]::Value) } else { [IO.File]::Move($stage,$target) }
  $stage = $null
  Write-Output $target
} finally {
  if ($stage -and (Test-Path -LiteralPath $stage)) { Remove-Item -LiteralPath $stage -Force }
  if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
}
