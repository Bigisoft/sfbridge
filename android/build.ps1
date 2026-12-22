$ErrorActionPreference = 'Stop'
$here = $PSScriptRoot
# Android SDK: set ANDROID_SDK_ROOT, or edit the default below
$sdk  = if ($env:ANDROID_SDK_ROOT) { $env:ANDROID_SDK_ROOT } else { "$env:LOCALAPPDATA\Android\Sdk" }
$bt   = "$sdk\build-tools\35.0.0"
$jar  = "$sdk\platforms\android-35\android.jar"
# JDK 17 or newer: set JAVA_HOME before running
if (-not $env:JAVA_HOME) { throw 'set JAVA_HOME to a JDK 17+ folder' }
$jdk  = "$env:JAVA_HOME\bin"
$out  = "$here\out"

Remove-Item -Recurse -Force $out -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force "$out\classes", "$out\dex" | Out-Null

& "$bt\aapt2.exe" link -o "$out\base.apk" --manifest "$here\AndroidManifest.xml" -I $jar `
    --min-sdk-version 26 --target-sdk-version 35 --version-code 4 --version-name 1.3
if ($LASTEXITCODE) { throw 'aapt2 failed' }

& "$jdk\javac.exe" --release 11 -Xlint:-options -cp $jar -d "$out\classes" (Get-ChildItem -Recurse "$here\src" -Filter *.java).FullName
if ($LASTEXITCODE) { throw 'javac failed' }

& "$bt\d8.bat" --release --min-api 26 --lib $jar --output "$out\dex" (Get-ChildItem -Recurse "$out\classes" -Filter *.class).FullName
if ($LASTEXITCODE) { throw 'd8 failed' }

Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [System.IO.Compression.ZipFile]::Open("$out\base.apk", 'Update')
[System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, "$out\dex\classes.dex", 'classes.dex') | Out-Null
$zip.Dispose()

& "$bt\zipalign.exe" -f -p 4 "$out\base.apk" "$out\aligned.apk"
if ($LASTEXITCODE) { throw 'zipalign failed' }

# Signing key: never in the repo. The key file is gitignored, and its password
# is kept outside the repo, encrypted for this Windows account (DPAPI), in
# %USERPROFILE%\.sfbridge\keystore-pass.dpapi (or given in SFBRIDGE_KEYSTORE_PASS,
# as GitHub Actions does from the repository secrets). A new key would stop
# installed copies from updating, so a missing key is an error, not a new key.
$ks = "$here\sfbridge.keystore"
if (-not (Test-Path $ks)) { throw "signing key missing: restore $ks from %USERPROFILE%\.sfbridge\sfbridge.keystore.backup" }
if (-not $env:SFBRIDGE_KEYSTORE_PASS) {
    $pf = Join-Path $env:USERPROFILE '.sfbridge\keystore-pass.dpapi'
    if (-not (Test-Path $pf)) { throw "signing key password missing: $pf" }
    $env:SFBRIDGE_KEYSTORE_PASS = [Net.NetworkCredential]::new('', (Get-Content $pf | ConvertTo-SecureString)).Password
}
& "$bt\apksigner.bat" sign --ks $ks --ks-pass env:SFBRIDGE_KEYSTORE_PASS --key-pass env:SFBRIDGE_KEYSTORE_PASS --out "$out\sfbridge.apk" "$out\aligned.apk"
$signed = $LASTEXITCODE
Remove-Item Env:SFBRIDGE_KEYSTORE_PASS
if ($signed) { throw 'apksigner failed' }
& "$bt\apksigner.bat" verify "$out\sfbridge.apk"
if ($LASTEXITCODE) { throw 'verify failed' }
Get-Item "$out\sfbridge.apk" | Select-Object Name, Length
