# These portable tests exercise handle-relative publication on Windows.
# Require a pass for each case. Go exits successfully for a skip or no match.
$ErrorActionPreference = 'Stop'
$required = @(
  'TestNotebookRulesCreateUpgradeAndPreserveUserBytes'
  'TestConcurrentRuleInstallationKeepsNotebookData'
  'TestCodexPluginProjectionPreservesNativeSettings'
  'TestCodexPluginProjectionIgnoresMarkersInMultilineValues'
  'TestCodexRollbackRestoresNativeConfiguration'
  'TestScriptSharesNativeConfigLock'
  'TestBotProjectProjectionAndWorkerIsolation'
)
$pattern = '^(' + ($required -join '|') + ')$'
go test -json -count=1 -p 1 -parallel 1 -timeout 180s -run $pattern ./internal/botworkspace ./internal/backend/codex |
  ForEach-Object {
    $event = $_ | ConvertFrom-Json
    if ($event.Output) { Write-Host -NoNewline $event.Output }
    if ($event.Action -eq 'pass' -and $event.Test) {
      $required = @($required -cne $event.Test)
    }
  }
if ($LASTEXITCODE -ne 0) { throw "Windows workspace tests failed ($LASTEXITCODE)" }
if ($required.Count) { throw "Windows workspace tests did not pass: $($required -join ', ')" }
