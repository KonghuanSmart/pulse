# 把 examples/ 下的示例任务编译到 tasks/ 目录，pulse 扫描该目录即可发现任务。
param(
    [string]$OutDir = ""
)

$ErrorActionPreference = 'Stop'

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
if ([string]::IsNullOrWhiteSpace($OutDir)) {
    $OutDir = Join-Path $root 'tasks'
}

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

$examples = @('exec-basic', 'serve-precise')
foreach ($name in $examples) {
    $target = Join-Path (Resolve-Path $OutDir) "$name.exe"
    Write-Host "构建 tasks/$name.exe"
    & go build -C $root -o $target "./examples/$name"
    if ($LASTEXITCODE -ne 0) {
        throw "构建 $name 失败（退出码 $LASTEXITCODE）"
    }
}

Write-Host "示例任务已输出到 $OutDir"
