$ErrorActionPreference='Stop'
$previousGOOS,$previousGOARCH,$previousCGO=$env:GOOS,$env:GOARCH,$env:CGO_ENABLED
Push-Location $PSScriptRoot
try {
  Set-Location frontend
  if (-not (Test-Path node_modules)) { npm ci --legacy-peer-deps; if ($LASTEXITCODE) { throw 'npm ci' } }
  npm run build
  if ($LASTEXITCODE) { throw 'frontend' }
  Set-Location ../backend
  go test -count=1 ./...
  if ($LASTEXITCODE) { throw 'go test' }
  go vet ./...
  if ($LASTEXITCODE) { throw 'go vet' }
  go run github.com/akavel/rsrc@v0.10.2 -ico ../frontend/public/favicon.ico -o icon_windows_amd64.syso -arch amd64
  if ($LASTEXITCODE) { throw 'Windows icon' }
  $env:CGO_ENABLED='0'
  foreach ($target in 'windows/amd64','linux/amd64','linux/arm64') {
    $env:GOOS,$env:GOARCH=$target.Split('/')
    $name=if ($env:GOOS -eq 'windows') {'databass.exe'} else {"databass-linux-$env:GOARCH"}
    go build -trimpath -ldflags '-s -w' -o "../bin/$name" .
    if ($LASTEXITCODE) { throw $target }
  }
} finally {
  $env:GOOS,$env:GOARCH,$env:CGO_ENABLED=$previousGOOS,$previousGOARCH,$previousCGO
  Pop-Location
}
