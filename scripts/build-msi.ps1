# Build MSI installer for Windows using WiX Toolset
# This script should be run on Windows with WiX installed

param(
    [string]$Version = "1.1.10",
    [string]$OutputDir = ".",
    [string]$WiXPath = "",
    [string]$CandleExe = "",
    [string]$LightExe = "",
    [string]$WintunZipPath = ""
)

$ErrorActionPreference = "Stop"

$BINARY_NAME = "aliang.exe"
# Keep in sync with processor/setup.GetServiceName()
$SERVICE_NAME = "alianggate"
$SERVICE_DISPLAY_NAME = "Aliang Gateway System Service"
$SERVICE_DESCRIPTION = "Aliang background proxy service with automatic startup"
$MANUFACTURER = "Aliang"
$UPGRADE_CODE = "A1B2C3D4-E5F6-7890-ABCD-EF1234567890"  # Should be generated once per product
$ICON_FILE = "desktop-logo.ico"
$WINTUN_DLL_NAME = "wintun.dll"
$WINTUN_ARCHIVE_NAME = "wintun-0.14.1.zip"
$WINTUN_DOWNLOAD_URL = "https://www.wintun.net/builds/wintun-0.14.1.zip"
$ENV_COMPONENT_GUID = "64E4CB9B-2509-4EFA-8A58-5DFAF5DD17E8"

Write-Host "=== Building Aliang MSI Installer ===" -ForegroundColor Cyan
Write-Host "Version: $Version"

function Resolve-WintunSourceSubdir {
    param(
        [Parameter(Mandatory = $true)]
        [string]$GoArch
    )

    switch ($GoArch.Trim().ToLowerInvariant()) {
        "amd64" { return "amd64" }
        "386" { return "x86" }
        "arm64" { return "arm64" }
        "arm" { return "arm" }
        default { throw "Unsupported GOARCH for Wintun packaging: $GoArch" }
    }
}

$targetGoArch = if ($env:GOARCH) { $env:GOARCH } else { "amd64" }
$wintunSourceSubdir = Resolve-WintunSourceSubdir -GoArch $targetGoArch
if ($targetGoArch -ne "amd64") {
    throw "The current MSI packaging flow supports only GOARCH=amd64. Received: $targetGoArch"
}

# Resolve output directory to absolute path before changing working directory
$currentDir = (Get-Location).Path
if ([System.IO.Path]::IsPathRooted($OutputDir)) {
    $resolvedOutputDir = $OutputDir
} else {
    $resolvedOutputDir = Join-Path $currentDir $OutputDir
}
New-Item -ItemType Directory -Force -Path $resolvedOutputDir | Out-Null
Write-Host "Output: $resolvedOutputDir"

# Check if WiX is installed
if (-not $WiXPath) {
    $wixPath = $null
    if (Test-Path "C:\Program Files (x86)\WiX Toolset v3.11\bin\candle.exe") {
        $wixPath = "C:\Program Files (x86)\WiX Toolset v3.11\bin"
    } elseif (Test-Path "C:\Program Files (x86)\WiX Toolset v3\bin\candle.exe") {
        $wixPath = "C:\Program Files (x86)\WiX Toolset v3\bin"
    } elseif (Get-Command candle.exe -ErrorAction SilentlyContinue) {
        $wixPath = Split-Path (Get-Command candle.exe).Source
    }

    if (-not $wixPath) {
        Write-Host "WiX Toolset not found. Installing via NuGet..." -ForegroundColor Yellow

        # Download nuget.exe if not present
        $nugetExe = "$env:TEMP\nuget.exe"
        if (!(Test-Path $nugetExe)) {
            Write-Host "Downloading nuget.exe..." -ForegroundColor Yellow
            Invoke-WebRequest -Uri "https://dist.nuget.org/win-x86-commandline/latest/nuget.exe" -OutFile $nugetExe
        }

        $wixPath = "$env:TEMP\wix"
        New-Item -ItemType Directory -Force -Path $wixPath | Out-Null
        & $nugetExe install WiX -Version 3.11.2 -OutputDirectory $wixPath -NoHttpCache

        # Find candle.exe dynamically instead of guessing the folder structure
        $wixBin = Get-ChildItem -Path "$wixPath" -Recurse -Filter "candle.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
        if (-not $wixBin) {
            Write-Host "ERROR: Could not find candle.exe after WiX installation" -ForegroundColor Red
            exit 1
        }
        $wixPath = $wixBin.DirectoryName
    }
} else {
    $wixPath = $WiXPath
}

Write-Host "Using WiX from: $wixPath" -ForegroundColor Green

# Create build directory
$buildDir = "$env:TEMP\aliang-msi-build"
$sourceDir = "$buildDir\source"
$payloadDir = "$buildDir\payload"
$wintunExtractDir = "$buildDir\wintun"

# Clean build directory
Remove-Item -Path $buildDir -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $sourceDir | Out-Null
New-Item -ItemType Directory -Force -Path $payloadDir | Out-Null

# Copy binary and icon
Write-Host "Copying binary and icon..." -ForegroundColor Cyan
$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
Copy-Item ".\dist\$BINARY_NAME" -Destination "$payloadDir\" -Force

# HKCU Run 自启(2026-11-27)对 PE 子系统有硬要求:console 子系统的二进制每次
# 登录都会闪一个控制台窗。CI(tag-build-release.yml)的 Windows 矩阵带
# -H=windowsgui,但本地手搓构建容易漏;fail-loud 与 GOARCH 白名单检查同型。
function Assert-WindowsGuiSubsystem {
    param([string]$Path)
    $bytes = [System.IO.File]::ReadAllBytes($Path)
    if ($bytes.Length -lt 0x40 -or ($bytes[0] -ne 0x4D) -or ($bytes[1] -ne 0x5A)) {
        throw "Not a PE executable: $Path"
    }
    $peOffset = [System.BitConverter]::ToInt32($bytes, 0x3C)
    if ($peOffset -le 0 -or ($peOffset + 4) -gt $bytes.Length) {
        throw "Malformed PE header (bad e_lfanew): $Path"
    }
    if (($bytes[$peOffset] -ne 0x50) -or ($bytes[$peOffset + 1] -ne 0x45)) {
        throw "Malformed PE header (no PE signature): $Path"
    }
    # Subsystem 字段:COFF 头(PE 签名后 20 字节)+ 可选头偏移 68(PE32/PE32+ 同值)
    # = PE+0x5C。2=GUI,3=console。
    $subsystemOffset = $peOffset + 0x5C
    if (($subsystemOffset + 2) -gt $bytes.Length) {
        throw "Truncated PE header: $Path"
    }
    $subsystem = [System.BitConverter]::ToUInt16($bytes, $subsystemOffset)
    if ($subsystem -ne 2) {
        throw "dist\$BINARY_NAME is not a GUI-subsystem executable (Subsystem=$subsystem, expected 2). The login autostart entry would flash a console window on every boot. Build with -ldflags '-H=windowsgui' (the release CI matrix does this)."
    }
    Write-Host "PE subsystem check passed (GUI)." -ForegroundColor Green
}
Assert-WindowsGuiSubsystem -Path "$payloadDir\$BINARY_NAME"

$iconPath = Join-Path $scriptDir $ICON_FILE
if (Test-Path $iconPath) {
    Copy-Item $iconPath -Destination "$payloadDir\" -Force
} else {
    Write-Host "Warning: Icon file $iconPath not found, shortcuts will use default icon" -ForegroundColor Yellow
}

$wintunArchiveDestination = "$buildDir\$WINTUN_ARCHIVE_NAME"
if ($WintunZipPath) {
    if ([System.IO.Path]::IsPathRooted($WintunZipPath)) {
        $resolvedWintunZipPath = $WintunZipPath
    } else {
        $resolvedWintunZipPath = Join-Path $currentDir $WintunZipPath
    }
    if (-not (Test-Path $resolvedWintunZipPath)) {
        throw "Specified Wintun archive not found: $resolvedWintunZipPath"
    }
    Write-Host "Using local Wintun archive: $resolvedWintunZipPath" -ForegroundColor Cyan
    Copy-Item $resolvedWintunZipPath -Destination $wintunArchiveDestination -Force
} else {
    Write-Host "Downloading Wintun archive from $WINTUN_DOWNLOAD_URL" -ForegroundColor Cyan
    Invoke-WebRequest -Uri $WINTUN_DOWNLOAD_URL -OutFile $wintunArchiveDestination
}

Write-Host "Extracting Wintun payload for $targetGoArch..." -ForegroundColor Cyan
Expand-Archive -LiteralPath $wintunArchiveDestination -DestinationPath $wintunExtractDir -Force

$wintunSourcePath = Join-Path $wintunExtractDir "wintun\bin\$wintunSourceSubdir\$WINTUN_DLL_NAME"
if (-not (Test-Path $wintunSourcePath)) {
    throw "Required Wintun DLL not found in archive: $wintunSourcePath"
}
Copy-Item $wintunSourcePath -Destination "$payloadDir\$WINTUN_DLL_NAME" -Force

# Build icon-related XML fragments (conditioned on $iconAvailable)
$iconAvailable = Test-Path $iconPath
$iconDefXml = ""
$shortcutIconAttr = ""
if ($iconAvailable) {
    $iconDefXml = @"

        <!-- Icon Definition -->
        <Icon Id="AliangIcon" SourceFile="$payloadDir\$ICON_FILE"/>
        <Property Id="ARPPRODUCTICON" Value="AliangIcon"/>
"@
    $shortcutIconAttr = 'Icon="AliangIcon"'
}

# Create WiX source file
Write-Host "Creating WiX source..." -ForegroundColor Cyan

$wxsContent = @"
<?xml version="1.0" encoding="UTF-8"?>
<Wix xmlns="http://schemas.microsoft.com/wix/2006/wi">
    <Product Id="*" Name="Aliang" Language="1033" Version="$Version" Manufacturer="$MANUFACTURER" UpgradeCode="$UPGRADE_CODE">
        <Package InstallerVersion="500" Compressed="yes" InstallScope="perMachine" Platform="x64" Description="Aliang Gateway Proxy Client" Manufacturer="$MANUFACTURER"/>

        <MajorUpgrade DowngradeErrorMessage="A newer version of [ProductName] is already installed."/>
        <MediaTemplate EmbedCab="yes"/>
        <!-- util:CloseApplication(升级时自动关闭常驻 companion/agent)已暂时移除:
             v1.1.127 CI 实证 WiX 3.11.2 nuget 包在同 runner 上 candle 无法绑定
             WixUtilExtension(CNDL0200,无加载告警;WixUIExtension 同机制却正常,
             谜团未解),该扩展未在 CI 实证过。恢复前需先在 CI 验证扩展绑定。
             升级时请按发布说明先退出托盘;未退出时文件替换延后到下次重启。 -->
$iconDefXml
        <!-- Directory Structure -->
        <Directory Id="TARGETDIR" Name="SourceDir">
            <Directory Id="System64Folder">
                <Component Id="WintunDriverComponent" Guid="*" Win64="yes" Permanent="yes" NeverOverwrite="yes">
                    <File Id="WintunDll" Source="$payloadDir\$WINTUN_DLL_NAME" KeyPath="yes"/>
                </Component>
            </Directory>
            <Directory Id="ProgramFiles64Folder">
                <Directory Id="INSTALLFOLDER" Name="Aliang">
                    <Component Id="MainBinary" Guid="*" Win64="yes">
                        <File Id="Aliangexe" Source="$payloadDir\$BINARY_NAME" KeyPath="yes"/>
                        <ServiceInstall Id="AliangServiceInstall"
                                        Type="ownProcess"
                                        Name="$SERVICE_NAME"
                                        DisplayName="$SERVICE_DISPLAY_NAME"
                                        Description="$SERVICE_DESCRIPTION"
                                        Start="auto"
                                        ErrorControl="normal"
                                        Vital="yes"
                                        Account="LocalSystem"
                                        Arguments="core">
                        </ServiceInstall>
                        <ServiceControl Id="AliangServiceControl"
                                        Name="$SERVICE_NAME"
                                        Stop="both"
                                        Remove="uninstall"
                                        Wait="yes"/>
                        <RegistryValue Root="HKLM" Key="Software\Aliang" Name="InstallDir" Type="string" Value="[INSTALLFOLDER]"/>
                    </Component>
                </Directory>
            </Directory>
            <Directory Id="CommonAppDataFolder" Name="CommonAppData">
                <Directory Id="AliangData" Name="Aliang">
                    <Component Id="DataDirectory" Guid="*" Win64="yes">
                        <CreateFolder/>
                        <RegistryValue Root="HKLM" Key="Software\Aliang" Name="DataDir" Type="string" Value="[AliangData]" KeyPath="yes"/>
                    </Component>
                </Directory>
            </Directory>
            <Directory Id="ProgramMenuFolder">
                <Directory Id="ApplicationProgramsFolder" Name="Aliang">
                    <Component Id="StartMenuShortcut" Guid="*" Win64="yes">
                        <Shortcut Id="ApplicationStartMenuShortcut" Name="Aliang" Description="Aliang Gateway Proxy Client" Target="[INSTALLFOLDER]$BINARY_NAME" Arguments="companion" WorkingDirectory="INSTALLFOLDER" $shortcutIconAttr/>
                        <RemoveFolder Id="CleanUpShortCut" On="uninstall"/>
                        <RegistryValue Root="HKCU" Key="Software\Aliang" Name="StartMenuInstalled" Type="integer" Value="1" KeyPath="yes"/>
                    </Component>
                </Directory>
            </Directory>
            <Directory Id="DesktopFolder" Name="Desktop">
                <Component Id="DesktopShortcut" Guid="*" Win64="yes">
                    <Shortcut Id="ApplicationDesktopShortcut" Name="Aliang" Description="Aliang Gateway Proxy Client" Target="[INSTALLFOLDER]$BINARY_NAME" Arguments="companion" WorkingDirectory="INSTALLFOLDER" $shortcutIconAttr/>
                    <RegistryValue Root="HKCU" Key="Software\Aliang" Name="DesktopShortcutInstalled" Type="integer" Value="1" KeyPath="yes"/>
                </Component>
            </Directory>
        </Directory>

        <!-- Features -->
        <Feature Id="ProductFeature" Title="Aliang" Level="1">
            <ComponentRef Id="MainBinary"/>
            <ComponentRef Id="WintunDriverComponent"/>
            <ComponentRef Id="DataDirectory"/>
            <ComponentRef Id="EnvironmentComponent"/>
            <ComponentRef Id="StartMenuShortcut"/>
            <ComponentRef Id="DesktopShortcut"/>
            <ComponentRef Id="AutoStartRunKey"/>
        </Feature>

        <!-- Environment Variables (must be inside a Component) -->
        <DirectoryRef Id="INSTALLFOLDER">
            <Component Id="EnvironmentComponent" Guid="$ENV_COMPONENT_GUID" Win64="yes">
                <RegistryValue Root="HKLM" Key="Software\Aliang" Name="EnvironmentInstalled" Type="integer" Value="1" KeyPath="yes"/>
                <Environment Id="ALIANG_DATA_DIR" Name="ALIANG_DATA_DIR" Value="[AliangData]" Permanent="yes" Part="last" Action="set" System="yes"/>
                <Environment Id="ALIANG_LOG_DIR" Name="ALIANG_LOG_DIR" Value="[AliangData]\logs" Permanent="yes" Part="last" Action="set" System="yes"/>
                <Environment Id="ALIANG_SOCKET_PATH" Name="ALIANG_SOCKET_PATH" Value="\\.\pipe\aliang-core" Permanent="yes" Part="last" Action="set" System="yes"/>
            </Component>
            <!-- Companion 登录自启（2026-11-27 客户案 F1 根因修复）：此前 MSI 只装
                 开始菜单/桌面两个手动快捷方式，Windows 重启/注销后 core 服务（SCM
                 自启）会自动拉起仪表盘（startCoreDashboardIfHeadless）但从不 spawn
                 user agent——user agent 的 spawn 与看护唯一住在 companion 托盘进程
                 里。用户不手动双击快捷方式，56433 永远没人听，仪表盘 agent 页/
                 aliangcode 全族端点弹「读取失败：设备 agent 可能未运行」。
                 HKCU Run 键与既有两个快捷方式组件同为 per-user 形态（HKCU
                 KeyPath），装机用户登录即自动拉起 companion（binary 为
                 windowsgui 子系统，无控制台闪窗；单实例守卫防与手动双击双开），
                 companion 冷启动 EnsureStarted + watchdog 负责拉起并看护 user
                 agent。卸载随组件自动清除。
                 命令行追加 autostart 标记参数让 companion 走无人值守形态（不自动
                 弹仪表盘浏览器、失败不弹模态错误框——对抗评审 blocker 修复）；
                 perMachine 包内 HKCU 只落装机（管理员）账户 hive，与既有快捷方式
                 组件同款已知取舍：装机账户≠登录账户时自启不生效，手动双击一次
                 即可补位。 -->
            <Component Id="AutoStartRunKey" Guid="*" Win64="yes">
                <RegistryValue Root="HKCU" Key="Software\Microsoft\Windows\CurrentVersion\Run" Name="Aliang" Type="string" Value="&quot;[INSTALLFOLDER]$BINARY_NAME&quot; companion --autostart" KeyPath="yes"/>
            </Component>
        </DirectoryRef>
        <!-- RUN-11:服务异常退出自动恢复(三次失败均重启,间隔 30s,恢复计数
             1 天后清零)。Windows 服务恢复只对非零退出生效,主动 net stop
             保持停止——验收「正常主动停止时保持停止」由系统语义保证。
             不用 util:ServiceConfig:该元素属 WixUtilExtension,v1.1.127
             CI 实证 candle 无法绑定该扩展(CNDL0200);去掉 util: 前缀后
             又会落到核心 wix 命名空间的另一张 MsiServiceConfig 表
             (OnInstall/DelayedAutoStart 等),v1.1.181 因此 CNDL0004/
             CNDL0044 挂掉 Windows 构建。故改用核心 WiX 延迟自定义动作
             在 StartServices 之后(服务已创建)以 LocalSystem 执行
             sc.exe failure——与真机(0.196)验证过的同款命令(reset=86400s
             即 1 天,restart/30000 即 30s)。Return="ignore":恢复策略
             配置失败不阻断安装,服务本身仍正常安装与自启。条件
             NOT REMOVE 仅在安装时执行(REMOVE 未设置),卸载时服务已移除不再调用。
             不用 REMOVE~:WiX 3.11 light 的 ICE03 校验会报 Bad conditional string。 -->
        <CustomAction Id="ConfigureServiceRecovery"
                      Directory="System64Folder"
                      ExeCommand="sc.exe failure $SERVICE_NAME reset= 86400 actions= restart/30000,restart/30000,restart/30000"
                      Execute="deferred"
                      Impersonate="no"
                      Return="ignore"/>
        <InstallExecuteSequence>
            <Custom Action="ConfigureServiceRecovery" After="StartServices">NOT REMOVE</Custom>
        </InstallExecuteSequence>
    </Product>
</Wix>
"@

$wxsPath = "$sourceDir\aliang.wxs"
$wxsContent | Out-File -FilePath $wxsPath -Encoding UTF8

# Build MSI using WiX
Write-Host "Building MSI..." -ForegroundColor Cyan
Push-Location $sourceDir

try {
    # Determine WiX executables to use
    if ($CandleExe -and (Test-Path $CandleExe)) {
        $useCandleExe = $CandleExe
    } else {
        $useCandleExe = "$wixPath\candle.exe"
    }
    if ($LightExe -and (Test-Path $LightExe)) {
        $useLightExe = $LightExe
    } else {
        $useLightExe = "$wixPath\light.exe"
    }

    # Compile WiX source
    Write-Host "Compiling WiX source with: $useCandleExe" -ForegroundColor Yellow
    & $useCandleExe -nologo -ext WixUIExtension -out "$sourceDir\aliang.wixobj" "$wxsPath"
    if ($LASTEXITCODE -ne 0) {
        throw "candle.exe failed with exit code $LASTEXITCODE"
    }

    # Link/Combine into MSI
    Write-Host "Linking into MSI with: $useLightExe" -ForegroundColor Yellow
    & $useLightExe -nologo -ext WixUIExtension -o "$resolvedOutputDir\aliang-$Version.msi" "$sourceDir\aliang.wixobj"
    if ($LASTEXITCODE -ne 0) {
        throw "light.exe failed with exit code $LASTEXITCODE"
    }

    Write-Host "MSI created successfully!" -ForegroundColor Green
    Write-Host "Output: $resolvedOutputDir\aliang-$Version.msi" -ForegroundColor Cyan
}
catch {
    Write-Host "Error building MSI: $_" -ForegroundColor Red
    throw
}
finally {
    Pop-Location
}

# Cleanup
Remove-Item -Path "$buildDir" -Recurse -Force -ErrorAction SilentlyContinue

Write-Host ""
Write-Host "=== Build Complete ===" -ForegroundColor Cyan
Write-Host "MSI Installer: $resolvedOutputDir\aliang-$Version.msi"
Write-Host ""
Write-Host "Note: To install, run: msiexec /i aliang-$Version.msi"
