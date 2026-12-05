; all2api Windows 安装包脚本（Inno Setup 6）。
; 用法：先运行 scripts/build-windows.ps1 生成 bin\all2api.exe，再用 ISCC 编译本脚本。
; 未安装 Inno Setup 时可直接使用 bin\all2api.exe（单文件便携版）。

[Setup]
AppId={{8C3B2A51-7E9D-4F6A-B1E4-ALL2API0001}
AppName=all2api
AppVersion=0.1.0
AppPublisher=all2api
DefaultDirName={autopf}\all2api
DefaultGroupName=all2api
UninstallDisplayIcon={app}\all2api.exe
OutputBaseFilename=all2api-setup-0.1.0
OutputDir=..\bin
Compression=lzma2
SolidCompression=yes
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
; 允许普通用户卸载
ChangesEnvironment=no

[Files]
Source: "..\bin\all2api.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\configs\config.example.json"; DestDir: "{app}\configs"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\SECURITY.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\all2api"; Filename: "{app}\all2api.exe"; Parameters: "-config ""{app}\configs\config.example.json"""; WorkingDir: "{app}"
Name: "{group}\all2api 数据目录"; Filename: "{app}\data"

[Run]
Filename: "{app}\all2api.exe"; Parameters: "-version"; Flags: runhidden skipifsilent; StatusMsg: "验证安装..."

[UninstallDelete]
; 卸载时保留用户数据目录（data/），不自动删除账号数据。
Type: filesandordirs; Name: "{app}\bin"
