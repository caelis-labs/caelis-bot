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
    Invoke-BotCommand node script/check-caelis-protocol.mjs --release
    Invoke-BotCommand python script/caelis-runtime.py stage-windows $bundle.FullName
    Invoke-BotCommand python script/caelis-runtime.py verify-windows $bundle.FullName
    $pin = Get-Content -Raw -LiteralPath (Join-Path $bundle.FullName 'Resources/Caelis-Runtime.json') | ConvertFrom-Json
    Write-Host "Verified Windows Core $($pin.version) at $($pin.commit)"
    $env:CAELIS_BOT_TEST_BINARY = Join-Path $bundle.FullName 'Helpers/caelis.exe'
    Invoke-RequiredGoTests -Packages './internal/backend/caelis' -Tests 'TestNativeIdleResidentRenewal' -Subtests @(
      'TestNativeIdleResidentRenewal/desktop'
      'TestNativeIdleResidentRenewal/telegram'
    )
  } finally {
    $env:CAELIS_BOT_TEST_BINARY = $previousBinary
    $bundle.Delete($true)
  }
}
