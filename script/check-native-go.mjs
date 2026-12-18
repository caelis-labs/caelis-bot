import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {join} from 'node:path';

const platform = {darwin: 'darwin', win32: 'windows'}[process.platform];
if (!platform) throw new Error('Native desktop checks require Darwin or Windows');
const tags = platform === 'darwin' ? ['-tags', 'private_mac_apis'] : [];
const go = (args, options) => platform==='windows' && args[0]==='test'
  ? execFileSync('python', ['script/windows-go.py', ...args], options)
  : execFileSync('go', args, options);
const packages = go(['list', ...tags, '-f',
  '{{.ImportPath}}\t{{.Dir}}\t{{join .TestGoFiles " "}} {{join .XTestGoFiles " "}}',
  './internal/...', './cmd/...'], {encoding: 'utf8'}).replace(/\r?\n$/, '').split(/\r?\n/);

// Desktop and terminal contracts exercise native adapters through shared APIs.
const full = ['./internal/desktop', './internal/taskterminal'];
const cases = new Set();
const targeted = new Set();
const nativeFile = new RegExp(`_${platform}(?:_live)?_test\\.go$`);
const nativeBuild = new RegExp(`^//go:build ${platform}\\b`, 'm');
for (const line of packages) {
  const [pkg, directory, names] = line.split('\t');
  for (const file of names.trim().split(/ +/).filter(Boolean)) {
    const source = readFileSync(join(directory, file), 'utf8');
    if (!nativeFile.test(file) && !nativeBuild.test(source)) continue;
    for (const [, name] of source.matchAll(/^func (Test\w+)\(\w+ \*testing\.T\)/gm)) {
      cases.add(name);
      targeted.add(pkg);
    }
  }
}
if (platform === 'windows') {
  full.push('./internal/windowsupdate');
  // Exercise the Windows atomic-write and process restart paths through the
  // same state owners as production. Keep the original deadlines and assertions.
  targeted.add('./internal/chatlog').add('./internal/textchannel').add('./internal/weixin').add('./internal/workerpeer');
  for (const name of [
    'TestHistoryArchiveBatchesCommittedUpdatesAndSkipsIdleWrites',
    'TestHistoryArchiveUpgradeRetiresOnlyVerifiedCopiesAfterCatchUp',
    'TestHistoryArchiveRecoversPublishedFileBeforeSQLiteAcknowledgement',
    'TestRealAnswerReceiptsSettleRecycleAndRestartWithoutAccumulation',
    'TestAnswerSaveFailureRetainsOriginalReceiptAcrossRestart',
    'TestDeliveryPartialRestartAndNewWindowKeepOriginalPartReceipts',
    'TestURLReceiptSurvivesOwnerExitWithoutConnectOrSourceEscape',
  ]) cases.add(name);
}
const selected = [...targeted].filter(pkg => !full.some(path => pkg.endsWith(path.slice(1))));
if (!cases.size || !selected.length) throw new Error('No platform Go tests discovered');
const options = {stdio: 'inherit'};
// Precompile across all available CPUs so -p 1 serializes test execution
// without throttling compilation of native packages and dependencies to 1 core.
go(['test', ...tags, '-run', '^$', ...full, ...selected], options);
go(['test', ...tags, '-p', '1', '-timeout', '180s', ...full], options);
go(['test', ...tags, '-p', '1', '-timeout', '180s', '-count=1', '-run', `^(${[...cases].join('|')})$`, ...selected], options);
