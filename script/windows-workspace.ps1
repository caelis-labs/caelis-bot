param([switch]$PinnedHost)

$ErrorActionPreference = 'Stop'

# Go exits successfully for skipped tests and empty selectors.
function Invoke-RequiredGoTests {
  param([string[]]$Packages, [string[]]$Tests, [string[]]$Subtests = @())
  $pattern = '^(' + ($Tests -join '|') + ')$'
  $required = $Tests + $Subtests
  go test -json -count=1 -p 1 -parallel 1 -timeout 180s -run $pattern @Packages |
    ForEach-Object {
      $event = $_ | ConvertFrom-Json
      if ($event.Output) { Write-Host -NoNewline $event.Output }
      if ($event.Action -eq 'pass' -and $event.Test) {
        $required = @($required -cne $event.Test)
      }
    }
  if ($LASTEXITCODE -ne 0) { throw "Windows workspace tests failed ($LASTEXITCODE)" }
  if ($required.Count) { throw "Windows workspace tests did not pass: $($required -join ', ')" }
}

# Exercise handle-relative publication before staging the external CLI.
Invoke-RequiredGoTests -Packages './internal/botworkspace','./internal/backend/codex' -Tests @(
  'TestNotebookRulesCreateUpgradeAndPreserveUserBytes'
  'TestConcurrentRuleInstallationKeepsNotebookData'
  'TestCodexPluginProjectionPreservesNativeSettings'
  'TestCodexPluginProjectionIgnoresMarkersInMultilineValues'
  'TestCodexRollbackRestoresNativeConfiguration'
  'TestScriptSharesNativeConfigLock'
  'TestBotProjectProjectionAndWorkerIsolation'
)

if ($PinnedHost) {
  $bundle = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ('bot-core-' + [Guid]::NewGuid().ToString('N')))
  $previousBinary = $env:CAELIS_BOT_TEST_BINARY
  try {
    Invoke-BotCommand python script/caelis-runtime.py stage-windows $bundle.FullName
    Invoke-BotCommand python script/caelis-runtime.py verify-windows $bundle.FullName
    $pin = Get-Content -Raw -LiteralPath (Join-Path $bundle.FullName 'Resources/Caelis-Runtime.json') | ConvertFrom-Json
    Write-Host "Verified Windows Core $($pin.version) at $($pin.commit)"
    $env:CAELIS_BOT_TEST_BINARY = Join-Path $bundle.FullName 'Helpers/caelis.exe'
    # A development contract has no corresponding release binary yet. Keep
    # the verified release intact and run the same cases on its pinned peer.
    Invoke-BotCommand node script/check-caelis-protocol.mjs
    $contract = Get-Content -Raw -LiteralPath 'protocol/caelis/manifest.json' | ConvertFrom-Json
    if ($contract.source) {
      $commit = $contract.source.commit
      $source = Join-Path $bundle.FullName 'source'
      $env:CAELIS_BOT_TEST_BINARY = Join-Path $bundle.FullName 'caelis-dev.exe'
      Invoke-BotCommand git init --quiet $source
      Push-Location -LiteralPath $source
      try {
        Invoke-BotCommand git fetch --no-tags --depth=1 https://github.com/caelis-labs/caelis.git $commit
        Invoke-BotCommand git -c core.autocrlf=false -c core.longpaths=true checkout --detach FETCH_HEAD
        if ((git rev-parse HEAD) -cne $commit) { throw 'Unexpected Core source revision' }
        if ((Get-FileHash -Algorithm SHA256 -LiteralPath 'api/control/v1/openapi.json').Hash -ne $contract.source.schemaSha256) {
          throw 'Windows Core source does not match the development contract'
        }
        Invoke-BotCommand python scripts/prepare_builtin_dtw.py
        Invoke-BotCommand python scripts/prepare_builtin_mxc.py
        Invoke-BotCommand go build -tags=caelis_mxc -o $env:CAELIS_BOT_TEST_BINARY ./cmd/caelis
        Write-Host "Built Windows development Core at $commit"
      } finally {
        Pop-Location
      }
    }
    Invoke-RequiredGoTests -Packages './internal/backend/caelis' -Tests 'TestNativeIdleResidentRenewal' -Subtests @(
      'TestNativeIdleResidentRenewal/desktop'
      'TestNativeIdleResidentRenewal/telegram'
    )
  } finally {
    $env:CAELIS_BOT_TEST_BINARY = $previousBinary
    $bundle.Delete($true)
  }
}
