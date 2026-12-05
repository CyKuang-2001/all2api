# all2api Windows 构建与打包脚本。
# 用法：
#   pwsh scripts/build-windows.ps1              # 仅编译 exe 到 bin/
#   pwsh scripts/build-windows.ps1 -Installer   # 编译并用 Inno Setup 打包（需 ISCC）
param(
    [switch]$Installer
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

Write-Host '=== 前端构建 ==='
Push-Location (Join-Path $root 'frontend')
npm install
npm run build
Pop-Location

Write-Host '=== 同步前端产物到 webui ==='
$webuiDist = Join-Path $root 'internal\webui\dist'
Get-ChildItem $webuiDist -ErrorAction Ignore | Remove-Item -Recurse -Force -ErrorAction Ignore
Copy-Item (Join-Path $root 'frontend\dist\*') $webuiDist -Recurse -Force

Write-Host '=== 交叉编译 Windows exe（容器内） ==='
New-Item -ItemType Directory -Force -Path (Join-Path $root 'bin') | Out-Null
$mount = $root + ':/src'
docker run --rm -v $mount -w /src golang:1.22-alpine sh -c 'CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o /src/bin/all2api.exe ./cmd/all2api'
if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
Write-Host "exe 已生成: bin\all2api.exe"

if ($Installer) {
    $iscc = @('C:\Program Files (x86)\Inno Setup 6\ISCC.exe', 'C:\Program Files\Inno Setup 6\ISCC.exe') |
        Where-Object { Test-Path $_ } | Select-Object -First 1
    if (-not $iscc) {
        Write-Warning '未找到 Inno Setup 6（ISCC.exe）。请安装后重试，或直接分发 bin\all2api.exe 便携版。'
        exit 1
    }
    & $iscc (Join-Path $root 'deploy\windows\installer.iss')
    Write-Host "安装包已生成: bin\all2api-setup-0.1.0.exe"
}
