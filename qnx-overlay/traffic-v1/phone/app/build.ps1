# 构建 AMap Light Bridge（无 Gradle，直接 javac + aapt2 + d8 + apksigner）
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File .\app\build.ps1
# 可选环境变量：
#   ANDROID_SDK_ROOT / ANDROID_HOME  Android SDK 路径
#   JAVA_HOME                        JDK 17+ 路径
#   SDK_PLATFORM                     默认 android-36
#   BUILD_TOOLS                      默认 36.0.0
param(
    [string]$Version = "2.0",
    [string]$SigningKey = $env:ID_TRAFFIC_KEYSTORE,
    [switch]$Vehicle
)

$ErrorActionPreference = "Stop"
$app = $PSScriptRoot
$root = Split-Path -Parent $app
$outputName = if ($Vehicle) { "build-vehicle" } else { "build" }
$out = Join-Path $app $outputName
$dist = Join-Path $root "dist"
$manifest = if ($Vehicle) { "AndroidManifest.vehicle.xml" } else { "AndroidManifest.xml" }

function Find-Sdk {
    $candidates = @()
    if ($env:ANDROID_SDK_ROOT) { $candidates += $env:ANDROID_SDK_ROOT }
    if ($env:ANDROID_HOME) { $candidates += $env:ANDROID_HOME }
    $candidates += "$env:LOCALAPPDATA\Android\Sdk"
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path (Join-Path $candidate "platforms"))) {
            return $candidate
        }
    }
    throw "找不到 Android SDK。设置 ANDROID_SDK_ROOT 或修改本脚本的候选路径。"
}

function Find-Jdk {
    if ($env:JAVA_HOME -and (Test-Path (Join-Path $env:JAVA_HOME "bin\javac.exe"))) {
        return $env:JAVA_HOME
    }
    $candidates = @(
        "C:\Program Files\Java\jdk-21",
        "C:\Program Files\Android\Android Studio\jbr"
    )
    foreach ($candidate in $candidates) {
        if (Test-Path (Join-Path $candidate "bin\javac.exe")) {
            return $candidate
        }
    }
    throw "找不到 JDK 17+。设置 JAVA_HOME。"
}

$sdk = Find-Sdk
$jdk = Find-Jdk
$platform = if ($env:SDK_PLATFORM) { $env:SDK_PLATFORM } else { "android-36" }
$buildToolsVersion = if ($env:BUILD_TOOLS) { $env:BUILD_TOOLS } else { "36.0.0" }
$androidJar = Join-Path $sdk "platforms\$platform\android.jar"
$buildTools = Join-Path $sdk "build-tools\$buildToolsVersion"
if (-not (Test-Path $androidJar)) { throw "找不到 $androidJar" }
if (-not (Test-Path (Join-Path $buildTools "aapt2.exe"))) { throw "找不到 build-tools $buildToolsVersion" }

$env:JAVA_HOME = $jdk
$env:PATH = "$jdk\bin;$buildTools;$env:PATH"

Write-Host "SDK       : $sdk"
Write-Host "JDK       : $jdk"
Write-Host "platform  : $platform"
Write-Host "buildTools: $buildToolsVersion"

if (Test-Path -LiteralPath $out) {
    $actual = (Resolve-Path -LiteralPath $out).Path
    $expected = Join-Path (Resolve-Path -LiteralPath $app).Path $outputName
    if ($actual -ne $expected) { throw "Unexpected Android build directory" }
    Remove-Item -LiteralPath $actual -Recurse -Force
}
New-Item -ItemType Directory -Force (Join-Path $out "classes"), (Join-Path $out "gen"), (Join-Path $out "dex") | Out-Null
New-Item -ItemType Directory -Force $dist | Out-Null

Write-Host "== 1/7 资源 =="
& (Join-Path $buildTools "aapt2.exe") compile --dir (Join-Path $app "res") -o (Join-Path $out "res.zip")
if ($LASTEXITCODE -ne 0) { throw "aapt2 compile 失败" }

& (Join-Path $buildTools "aapt2.exe") link -I $androidJar `
    --manifest (Join-Path $app $manifest) `
    --custom-package com.id6x.lightbridge `
    -o (Join-Path $out "base.apk") `
    --java (Join-Path $out "gen") `
    --auto-add-overlay `
    (Join-Path $out "res.zip")
if ($LASTEXITCODE -ne 0) { throw "aapt2 link 失败" }

Write-Host "== 2/7 Java =="
$sources = @(Get-ChildItem (Join-Path $app "src"), (Join-Path $out "gen") -Recurse -Filter "*.java" |
    Select-Object -ExpandProperty FullName)
& (Join-Path $jdk "bin\javac.exe") --release 8 -encoding UTF-8 -nowarn `
    -cp $androidJar -d (Join-Path $out "classes") $sources
if ($LASTEXITCODE -ne 0) { throw "javac 失败" }

Write-Host "== 3/7 dex =="
& (Join-Path $jdk "bin\jar.exe") cf (Join-Path $out "classes.jar") -C (Join-Path $out "classes") .
& (Join-Path $buildTools "d8.bat") --release --lib $androidJar --min-api 26 `
    --output (Join-Path $out "dex") (Join-Path $out "classes.jar")
if ($LASTEXITCODE -ne 0) { throw "d8 失败" }

Write-Host "== 4/7 打包 =="
Copy-Item (Join-Path $out "base.apk") (Join-Path $out "unsigned.apk") -Force
& (Join-Path $jdk "bin\jar.exe") uf (Join-Path $out "unsigned.apk") -C (Join-Path $out "dex") classes.dex
if ($LASTEXITCODE -ne 0) { throw "jar 打包失败" }

Write-Host "== 5/7 zipalign =="
& (Join-Path $buildTools "zipalign.exe") -f 4 (Join-Path $out "unsigned.apk") (Join-Path $out "aligned.apk")
if ($LASTEXITCODE -ne 0) { throw "zipalign 失败" }

Write-Host "== 6/7 签名 =="
if (!$SigningKey -or !$env:ID_TRAFFIC_STORE_PASS -or !$env:ID_TRAFFIC_KEY_PASS) {
    throw "Provide -SigningKey or ID_TRAFFIC_KEYSTORE and set ID_TRAFFIC_STORE_PASS and ID_TRAFFIC_KEY_PASS."
}
$ks = $SigningKey
if (-not (Test-Path -LiteralPath $ks -PathType Leaf)) { throw "Existing bridge signing key required" }
$artifact = if ($Vehicle) { "AMapLightBridge-Vehicle" } else { "AMapLightBridge" }
$apk = Join-Path $dist "$artifact-$Version.apk"
& (Join-Path $buildTools "apksigner.bat") sign `
    --ks $ks --ks-pass env:ID_TRAFFIC_STORE_PASS --key-pass env:ID_TRAFFIC_KEY_PASS `
    --ks-key-alias lightbridge --out $apk (Join-Path $out "aligned.apk")
if ($LASTEXITCODE -ne 0) { throw "apksigner 失败" }

Write-Host "== 7/7 校验 =="
& (Join-Path $buildTools "apksigner.bat") verify --verbose $apk | Select-Object -First 8
if ($LASTEXITCODE) { throw "APK signature verification failed" }
& (Join-Path $buildTools "aapt2.exe") dump badging $apk | Select-Object -First 6

$hash = (Get-FileHash $apk -Algorithm SHA256).Hash
Write-Host ""
Write-Host "APK : $apk"
Write-Host "size: $((Get-Item $apk).Length) bytes"
Write-Host "sha256: $hash"
