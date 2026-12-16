// Opt-in product acceptance. Only the model responses and storage fault are
// synthetic. No production Bot, Codex profile, account or auth env is used.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { on, once } from 'node:events';
import { mkdir, mkdtemp, readFile, readdir, realpath, rename, rmdir, stat, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { basename, join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { setTimeout as delay } from 'node:timers/promises';

const bot = await realpath(process.env.CAELIS_BOT_TEST_PRODUCT);
const codex = await realpath(process.env.CAELIS_BOT_TEST_CODEX);
const out = resolve('.cache/worker-report-resident');
await mkdir(out, { recursive: true, mode: 0o700 });
const root = await realpath(await mkdtemp('/tmp/bot-report-'));
const evidencePath = join(out, basename(root) + '.json');
const probe = join(root, 'version-probe');
await mkdir(probe, { mode: 0o700 });
const isolatedEnv = (home, profile) => ({
  PATH: process.env.PATH, HOME: home, CODEX_HOME: profile, CODEX_BIN: codex, TMPDIR: root, LANG: 'en_US.UTF-8',
});
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const key = (...parts) => sha(parts.join('\0')).slice(0, 32);
const readJSON = async path => JSON.parse(await readFile(path, 'utf8'));
const writeJSON = (path, data) => writeFile(path, JSON.stringify(data), { mode: 0o600 });
const recoveryPlan = 'event-store-recovery';
const evidence = {
  source: execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim(),
  sourceTree: execFileSync('git', ['rev-parse', 'HEAD^{tree}'], { encoding: 'utf8' }).trim(),
  sourceDirty: !!execFileSync('git', ['status', '--porcelain'], { encoding: 'utf8' }).trim(),
  platform: process.platform,
  arch: process.arch,
  botSHA256: sha(await readFile(bot)),
  codex: execFileSync(codex, ['--version'], { cwd: probe, env: isolatedEnv(probe, probe), encoding: 'utf8' }).trim(),
  cases: {},
};

async function until(label, check, timeout = 45000) {
  const deadline = Date.now() + timeout;
  let last;
  do {
    try {
      const result = await check();
      if (result) return result;
    } catch (error) {
      last = error;
    }
    await delay(60);
  } while (Date.now() < deadline);
  throw new Error(label, { cause: last });
}

async function nativeHistory(dir, thread) {
  for (const entry of await readdir(dir, { recursive: true })) {
    if (entry.endsWith(`-${thread}.jsonl`)) {
      return (await readFile(join(dir, entry), 'utf8')).trimEnd().split('\n').map(line => JSON.parse(line));
    }
  }
  return [];
}

async function startReadObserver(directory, env) {
  const child = spawn(codex, ['app-server', '--listen', 'stdio://'], {
    cwd: directory, env, stdio: ['pipe', 'pipe', 'ignore'],
  });
  const closed = once(child, 'close');
  closed.catch(() => {});
  const lines = createInterface({ input: child.stdout });
  let id = 0;
  async function call(method, params) {
    const request = ++id;
    const response = (async () => {
      for await (const [line] of on(lines, 'line', { signal: AbortSignal.timeout(8000) })) {
        const message = JSON.parse(line);
        if (message.id !== request) continue;
        assert.equal(message.error, undefined, method);
        return message.result;
      }
    })();
    child.stdin.write(JSON.stringify({ id: request, method, params }) + '\n');
    return response;
  }
  async function close() {
    lines.close();
    child.stdin.end();
    child.kill('SIGTERM');
    const force = setTimeout(() => child.kill('SIGKILL'), 3000);
    try { await closed; } finally { clearTimeout(force); }
  }
  try {
    await call('initialize', { clientInfo: { name: 'worker_report_observer', version: '1' }, capabilities: { experimentalApi: true } });
    child.stdin.write(JSON.stringify({ method: 'initialized' }) + '\n');
    return {
      close,
      async read(thread) {
        const result = await call('thread/list', { limit: 50 });
        assert.ok(result.readStates?.[thread], 'isolated App list omits Worker read state');
        return result.readStates[thread];
      },
    };
  } catch (error) {
    await close();
    throw error;
  }
}

const longResult = round => `WORKER_REPORT_NATIVE_RESULT_${round}\n` +
  `Worker ${round} synthetic verification details.\n`.repeat(round === 1 ? 400 : 900) +
  `WORKER_REPORT_FINAL_SENTINEL_${round}`;

function mcpData(output) {
  const prefix = '\nOutput:\n';
  const split = output.indexOf(prefix);
  const reply = JSON.parse(split < 0 ? output : output.slice(split + prefix.length));
  assert.equal(reply.ok, true, 'resident received a successful Worker tool result');
  return reply.data;
}

async function collectResult(report, latest, output, collections, readState) {
  let collection = collections.at(-1);
  if (!output) {
    collection = { task: report[1], pages: 0, chunks: 0, cursorReads: 0, texts: [], parts: [] };
    collections.push(collection);
    // An explicit folded preview must leave the native revision alone.
    collection.stage = collections.length === 1 ? 'preview' : 'full';
    collection.before = await readState(collection.task);
    assert.equal(collection.before.firstUnread?.type, 'turn');
  } else {
    const data = mcpData(output);
    if (collection.stage === 'preview') {
      const preview = data.messages.find(message => message.role === 'assistant').text;
      assert.match(preview, /已折叠/);
      assert.notEqual(preview, longResult(1));
      assert.deepEqual(await readState(collection.task), collection.before, 'preview cleared the original unread revision');
      collection.foldedPreview = true;
      collection.stage = 'full';
    } else {
      let page = data;
      // Parts survive only when the previous read requested the next cursor.
      const continuing = collection.parts.length > 0;
      if (continuing) assert.equal(data.encoding, 'json-chunk', 'a cursor must return the next chunk');
      if (data.encoding === 'json-chunk') {
        assert.ok(typeof data.json === 'string' && data.json.length > 0, 'each chunk must advance the read');
        assert.equal(data.offset, Buffer.byteLength(collection.parts.join('')), 'follow the actual cursor without gaps');
        collection.parts.push(data.json);
        collection.chunks++;
        if (continuing) collection.cursorReads++;
        if (data.nextCursor) {
          assert.equal(data.complete, false);
          return collectionRequest(collection, data.nextCursor);
        }
        assert.equal(data.complete, true);
        const joined = collection.parts.join('');
        assert.equal(Buffer.byteLength(joined), data.totalBytes);
        assert.equal(sha(joined), data.sha256);
        page = JSON.parse(joined);
        collection.parts = [];
      }
      collection.pages++;
      collection.texts.push(...page.messages.filter(message => message.role === 'assistant').map(message => message.text));
      assert.equal(page.verified, true);
      assert.equal(page.nextOffset, undefined);
      assert.deepEqual(collection.texts, [longResult(collections.length)]);
      collection.finished = true;
      return;
    }
  }
  if (collection.stage === 'full') {
    // A resident without the Skill still needs the full-read obligation.
    // Cursor mechanics belong to the installed reference and the real reply.
    assert.match(latest, /Verify each original result.*tasks read.*all pages/s);
    assert.doesNotMatch(latest, /data\.nextCursor/);
  }
  return collectionRequest(collection);
}

function collectionRequest(collection, cursor) {
  return {
    type: 'read', task: collection.task, ...(collection.stage === 'preview' && { view: 'preview' }), ...(cursor && { cursor }),
  };
}

function responses(mode, readState) {
  const calls = [];
  const collections = [];
  let fixtureError;
  const server = createServer(async (req, res) => {
    if (req.method !== 'POST' || !req.url.endsWith('/responses')) {
      res.writeHead(404).end();
      return;
    }
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const input = JSON.parse(raw).input;
    const user = input.findLastIndex(item => item.role === 'user');
    const latest = (input[user]?.content ?? []).map(item => item.text ?? '').join('\n');
    const report = latest.match(/Bot system event: worker_result.*?Task (task-[a-f0-9]+) is completed\./s);
    const recovery = latest.match(/Bot system event: callback.*?(occurrence:[A-Z0-9]+)\b/s);
    const role = raw.includes('risk_level') && raw.includes('user_authorization') ? 'guardian'
      : report ? 'report'
      : recovery ? 'recovery'
      : latest.includes('WORKER_REPORT_ASSIGNMENT') ? 'worker'
      : latest.includes('WORKER_REPORT_FOLLOW_UP') ? 'follow-up'
      : latest.includes('WORKER_REPORT_REQUEST') ? 'delegate'
      : 'unexpected';
    calls.push({ role, ...(report && { task: report[1] }), ...(recovery && { occurrence: recovery[1] }) });
    const id = `${mode}-${role}-${calls.length}`;
    const text = {
      guardian: JSON.stringify({ risk_level: 'low', user_authorization: 'high', outcome: 'allow', rationale: 'Synthetic local acceptance' }),
      worker: mode === 'normal' ? longResult(calls.filter(call => call.role === 'worker').length) : 'WORKER_REPORT_NATIVE_RESULT',
      report: 'WORKER_REPORT_RECEIVED_BY_RESIDENT',
      recovery: 'EVENT_STORE_RECOVERY_RECEIVED_BY_RESIDENT',
      delegate: 'WORKER_REPORT_REQUEST_ACCEPTED',
      'follow-up': 'WORKER_REPORT_CONTINUATION_ACCEPTED',
      unexpected: 'UNEXPECTED_FIXTURE_REQUEST',
    }[role];
    let item = { id, type: 'message', role: 'assistant', status: 'completed', phase: 'final_answer', content: [{ type: 'output_text', text, annotations: [] }] };
    const output = input.slice(user + 1).findLast(entry => entry.type === 'function_call_output')?.output;
    const tool = (name, args) => ({ id, type: 'function_call', namespace: 'mcp__caelis_bot', name, call_id: id, arguments: JSON.stringify(args) });
    if (!output && role === 'delegate') {
      item = tool('delegate', { title: 'Worker report acceptance', prompt: 'WORKER_REPORT_ASSIGNMENT' });
    }
    if (!output && role === 'follow-up') {
      item = tool('delegate', { task: collections[0].task, prompt: 'WORKER_REPORT_ASSIGNMENT' });
    }
    if (role === 'report' && mode === 'normal') {
      try {
        const request = await collectResult(report, latest, output, collections, readState);
        if (request) item = tool('tasks', { request });
      } catch (error) {
        fixtureError = error;
        res.writeHead(500).end();
        return;
      }
    }
    res.writeHead(200, { 'content-type': 'text/event-stream' });
    const emit = event => res.write(`data: ${JSON.stringify(event)}\n\n`);
    emit({ type: 'response.created', response: { id, status: 'in_progress', output: [] } });
    emit({ type: 'response.output_item.done', output_index: 0, item });
    emit({ type: 'response.completed', response: { id, status: 'completed', output: [item], usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 } } });
    res.end();
  });
  return { server, calls, collections, check: () => { if (fixtureError) throw fixtureError; } };
}

async function scenario(mode) {
  const directory = join(root, mode);
  const home = join(directory, 'home');
  const profile = join(directory, 'codex');
  await mkdir(home, { recursive: true, mode: 0o700 });
  await mkdir(profile, { mode: 0o700 });
  let observer;
  const { server, calls, collections, check } = responses(mode, async task => {
    const native = await readJSON(join(directory, 'conversation.json'));
    return observer.read(native.tasks[task].thread);
  });
  await new Promise((done, fail) => server.once('error', fail).listen(0, '127.0.0.1', done));
  await writeJSON(join(directory, 'runtime.json'), { version: 1, runtime: 'codex', cliPath: codex });
  await mkdir(join(directory, 'runtime-profiles'), { mode: 0o700 });
  await writeJSON(join(directory, 'runtime-profiles/caelis.json'), {
    version: 1, runtime: 'caelis', cliPath: join(directory, 'unused-caelis'), caelisStore: join(directory, 'unused-caelis-store'),
  });
  const model = 'worker-report-model';
  await writeJSON(join(directory, 'execution.json'), { model, effort: 'medium', approvalMode: 'auto' });
  const catalog = join(profile, 'models.json');
  await writeJSON(catalog, { models: [{
    slug: model, display_name: 'Isolated acceptance model', description: 'Controlled local responses',
    default_reasoning_level: 'medium', supported_reasoning_levels: [{ effort: 'medium', description: 'Synthetic' }],
    shell_type: 'disabled', visibility: 'list', supported_in_api: true, priority: 0, support_verbosity: false,
    truncation_policy: { mode: 'tokens', limit: 10000 }, experimental_supported_tools: [],
    base_instructions: 'This is an isolated test with synthetic inputs.',
  }] });
  await writeFile(join(profile, 'config.toml'), [
    `model_catalog_json = ${JSON.stringify(catalog)}`, `model = "${model}"`, 'model_provider = "fixture"', '[model_providers.fixture]', 'name = "Local fixture"',
    `base_url = "http://127.0.0.1:${server.address().port}/v1"`, 'wire_api = "responses"',
    'requires_openai_auth = false', 'request_max_retries = 0', 'stream_max_retries = 0', 'supports_websockets = false',
  ].join('\n'), { mode: 0o600 });
  const ledger = join(directory, 'events-codex.json');
  const due = Date.now() + 15000;
  const created = new Date().toISOString();
  const migration = { version: 1, digest: 'absent', completed: created };
  const originalLedger = mode === 'fault' ? {
    version: 3, migration, occurrences: [],
    events: [{ id: recoveryPlan, label: 'Isolated recovery wake', context: recoveryPlan, kind: 'wake', created }],
    plans: [{
      id: recoveryPlan, event: recoveryPlan, kind: 'after', seconds: 1,
      created, next: new Date(due).toISOString(), expires: new Date(due + 3600000).toISOString(), status: 'active',
    }],
  } : {
    version: 1, migration, policy: { maximumInterruptionsPer24Hours: 1, minimumGapSeconds: 300 },
    wakeAttempts: [created], events: [], plans: [], occurrences: [],
  };
  await writeJSON(ledger, originalLedger);
  const original = await stat(ledger);
  const child = spawn(bot, ['serve', '--data-dir', directory, '--listen', '127.0.0.1:0'], {
    cwd: directory, env: isolatedEnv(home, profile),
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let stdout = '';
  child.stdout.on('data', chunk => { stdout += chunk; });
  let stderr = '';
  child.stderr.on('data', chunk => { stderr = (stderr + chunk).slice(-4000); });
  let spawnError;
  const exited = new Promise(done => {
    child.once('exit', done);
    child.once('error', error => { spawnError = error; done(); });
  });
  try {
    const url = await until('isolated Bot listener', () => {
      if (spawnError) throw spawnError;
      assert.equal(child.exitCode, null, 'isolated Bot exited before listening');
      return stdout.match(/CaelisBot: (http:\/\/[^\s]+)/)?.[1];
    });
    let cookie = '', csrf = '', epoch = '';
    async function post(route, body = {}) {
      const response = await fetch(`${url}/api/v1/${route}`, {
        method: 'POST',
        headers: { Origin: url, 'Content-Type': 'application/json', 'X-Caelis-Request': '1', 'X-CSRF-Token': csrf,
          'X-Caelis-Tab': 'worker-report-acceptance', 'X-Caelis-Edit-Epoch': epoch, Cookie: cookie },
        body: JSON.stringify(body), signal: AbortSignal.timeout(20000),
      });
      cookie = response.headers.get('set-cookie')?.split(';')[0] ?? cookie;
      const value = await response.json();
      assert.equal(response.status, 200, `host ${route}: ${value.error ?? ''}`);
      return value;
    }
    ({ csrf } = await post('bootstrap'));
    await until('resident ready', async () => (await post('conversation/snapshot', { args: [] })).value?.canSend);
    if (mode === 'normal') {
      const tasksGuide = join(directory, 'Notebook', '.agents', 'skills', 'caelis-bot-core', 'references', 'tasks.md');
      assert.match(await readFile(tasksGuide, 'utf8'), /pass `data\.nextCursor` as `cursor`.*until complete.*Join `data\.json` in order/s);
      observer = await startReadObserver(directory, isolatedEnv(home, profile));
    }
    const logs = async () => (await readFile(join(directory, 'Logs', 'error.jsonl'), 'utf8'))
      .trimEnd().split('\n').map(line => JSON.parse(line));
    let fault;
    if (mode === 'fault') {
      assert.ok(Date.now() < due, 'inject before the original arrangement is due');
      await rename(ledger, ledger + '.saved');
      await mkdir(ledger, { mode: 0o700 });
      fault = await until('real scheduler first write fault', async () =>
        (await logs()).find(record => record.component === 'eventplan' && record.code === 'storage_write_failed'));
      assert.equal(fault.phase, 'rename');
      assert.match(fault.reason, /kind=filesystem.*os_code=[1-9]\d*.*outcome=failed/);
      assert.deepEqual(await readJSON(ledger + '.saved'), originalLedger);
    } else {
      await until('legacy ledger upgraded', async () => (await readJSON(ledger)).version === 3);
      assert.equal((await readJSON(ledger)).wakeAttempts, undefined, 'the obsolete budget must leave the ledger');
      const cleaned = await stat(ledger);
      assert.notEqual(cleaned.ino, original.ino, 'upgrade should atomically replace the document');
      await delay(2100);
      const idle = await stat(ledger);
      assert.equal(idle.ino, cleaned.ino);
      assert.equal(idle.mtimeMs, cleaned.mtimeMs);
      assert.equal(calls.length, 0, 'idle cleanup should cause no inference');
    }
    ({ epoch } = await post('composer/claim'));
    assert.ok(epoch, 'test composer owns its isolated input');
    const result = await post('conversation/submit', {
      id: 'worker-report-http-request', args: [{ id: 'worker-report-native-request', text: 'WORKER_REPORT_REQUEST' }],
    });
    assert.equal(result.value?.outcome, 'accepted');

    async function awaitReport(previousReport) {
      return until('native Worker and resident report turns', async () => {
        check();
        const tasks = Object.values((await readJSON(join(directory, 'tasks.json'))).records);
        assert.ok(tasks.length <= 1, 'a second Worker was created');
        const record = tasks.find(task => task.reportId !== previousReport && task.view.status === 'completed' && task.reportState === 'delivered');
        if (!record) return;
        const native = await readJSON(join(directory, 'conversation.json'));
        const worker = native.tasks?.[record.view.id];
        const notice = native.hostReportTurns?.[record.reportId];
        if (worker?.run && notice?.turn && notice.phase === 'completed') return { record, worker, notice, resident: native.threadId };
      }, 15000);
    }
    const binding = await awaitReport();
    const task = binding.record, id = task.view.id;
    assert.equal(task.execution, key(binding.worker.thread, binding.worker.run));
    assert.equal(task.reportId, 'task-report-' + key('codex', id, task.execution));
    assert.equal(binding.notice.thread, binding.resident);
    const durable = (await readJSON(join(directory, 'system-deliveries.json'))).records[task.reportId];
    assert.equal(durable?.source, 'worker_result');
    assert.equal(durable?.outcome, 'accepted');
    const histories = join(profile, 'sessions');
    const workerHistory = await nativeHistory(histories, binding.worker.thread);
    assert.ok(workerHistory.some(row => row.payload.type === 'task_complete' && row.payload.turn_id === binding.worker.run));
    let recovered, callbackTurn;
    if (fault) {
      assert.ok((await stat(ledger)).isDirectory(), 'Worker report arrived while Event writes were obstructed');
      assert.equal(calls.filter(call => call.role === 'recovery').length, 0);
      await rmdir(ledger);
      await rename(ledger + '.saved', ledger);
      recovered = await until('existing Event plan settled after storage recovered', async () =>
        (await readJSON(ledger)).occurrences.find(o => o.plan === recoveryPlan && o.status === 'completed'));
      const settled = await readJSON(ledger);
      assert.deepEqual(settled.occurrences.map(o => o.id), [recovered.id]);
      assert.equal(settled.plans.find(p => p.id === recoveryPlan)?.status, 'completed');
      assert.ok(!settled.events?.some(event => event.id === recoveryPlan), 'settled inline event must be released');
      await until('original callback receipt compacted', async () => {
        const { records } = await readJSON(join(directory, 'system-deliveries.json'));
        assert.equal(records[task.reportId]?.outcome, 'accepted', 'Worker report receipt survived callback cleanup');
        return records[recovered.id] === undefined;
      });
      callbackTurn = await until('original native callback completed', async () => {
        const native = await readJSON(join(directory, 'conversation.json'));
        const turn = native.scheduled?.[recovered.id];
        if (!turn) return;
        const history = await nativeHistory(histories, binding.resident);
        if (history.some(row => row.payload.type === 'task_complete' && row.payload.turn_id === turn)) return turn;
      });
    }
    await delay(2100);
    const residentHistory = await nativeHistory(histories, binding.resident);
    let turn, nativeReceives = 0, recoveryReceives = 0;
    for (const row of residentHistory) {
      const p = row.payload;
      if (p.type === 'task_started') turn = p.turn_id;
      if (row.type === 'response_item' && p.type === 'message' && p.role === 'user' &&
          JSON.stringify(p.content).includes('Bot system event: worker_result') && JSON.stringify(p.content).includes(id)) {
        assert.equal(turn, binding.notice.turn);
        nativeReceives++;
      }
      if (recovered && row.type === 'response_item' && p.type === 'message' && p.role === 'user' &&
          JSON.stringify(p.content).includes('Bot system event: callback') && JSON.stringify(p.content).includes(recovered.id)) {
        assert.equal(turn, callbackTurn);
        recoveryReceives++;
      }
    }
    assert.equal(nativeReceives, 1);
    const reportCalls = calls.filter(call => call.role === 'report');
    assert.ok(reportCalls.length >= 1 && reportCalls.every(call => call.task === id));
    if (!observer) assert.equal(reportCalls.length, 1);
    assert.equal(calls.filter(call => call.role === 'worker').length, 1);
    assert.equal(calls.filter(call => call.role === 'unexpected').length, 0);
    if (recovered) {
      assert.equal(recoveryReceives, 1);
      assert.deepEqual(calls.filter(call => call.role === 'recovery'), [{ role: 'recovery', occurrence: recovered.id }]);
    }
    if (fault) assert.equal((await logs()).filter(record => record.code === fault.code && record.component === fault.component).length, 1);
    let resultCollection;
    if (observer) {
      async function assertCollection(index, native) {
        const iteration = collections[index];
        assert.equal(iteration.finished, true, 'resident fully collected before reporting');
        assert.equal(iteration.pages, 1);
        if (index === 0) assert.equal(iteration.chunks, 0, 'the completed result fits in one response');
        else assert.ok(iteration.cursorReads > 0, 'the resident followed native chunk cursors');
        assert.equal(iteration.before.firstUnread.turnId, native.worker.run);
        const after = await until('original owner acknowledged the complete collection', async () => {
          const state = await observer.read(native.worker.thread);
          return state.firstUnread === null && state.revision !== iteration.before.revision && state;
        }, 8000);
        return { report: native.record.reportId, run: native.worker.run, pages: iteration.pages, chunks: iteration.chunks,
          cursorReads: iteration.cursorReads, foldedPreview: iteration.foldedPreview ?? false,
          before: iteration.before.revision, after: after.revision };
      }
      const firstRead = await assertCollection(0, binding);
      const continued = await post('conversation/submit', {
        id: 'worker-report-http-follow-up', args: [{ id: 'worker-report-native-follow-up', text: 'WORKER_REPORT_FOLLOW_UP' }],
      });
      assert.equal(continued.value?.outcome, 'accepted');
      const next = await awaitReport(task.reportId);
      assert.equal(next.record.view.id, id);
      assert.equal(next.resident, binding.resident);
      assert.equal(next.worker.thread, binding.worker.thread);
      assert.ok(binding.worker.owner, 'first Worker execution has a recorded owner');
      assert.equal(next.worker.owner, binding.worker.owner);
      assert.notEqual(next.worker.run, binding.worker.run);
      resultCollection = [firstRead, await assertCollection(1, next)];
      assert.equal(firstRead.foldedPreview, true);
      assert.equal(calls.filter(call => call.role === 'worker').length, 2);
      assert.equal(calls.filter(call => call.role === 'unexpected').length, 0);
    }
    return { task: id, execution: task.execution, workerThread: binding.worker.thread, workerTurn: binding.worker.run,
      report: task.reportId, residentThread: binding.resident, residentTurn: binding.notice.turn, nativeReceives,
      firstReportModelRequests: reportCalls.length, ...(resultCollection && { resultCollection }),
      receipt: durable.outcome, ...(fault && { fault: { phase: fault.phase, reason: fault.reason } }),
      ...(recovered && { recovered: { occurrence: recovered.id, nativeTurn: callbackTurn, nativeReceives: recoveryReceives, status: recovered.status } }) };
  } catch (error) {
    evidence.failure = { mode, cause: error.message, detail: checkFailure(error, check), calls, stderr };
    await writeJSON(evidencePath, evidence);
    throw error;
  } finally {
    child.kill('SIGTERM');
    if (observer) await observer.close();
    server.closeAllConnections();
    server.close();
    const force = setTimeout(() => child.kill('SIGKILL'), 12000);
    try {
      await exited;
    } finally {
      clearTimeout(force);
    }
  }
}

function checkFailure(error, check) {
  try { check(); } catch (fixtureError) { return fixtureError.message; }
  return error.cause?.message;
}

for (const mode of ['normal', 'fault']) {
  evidence.cases[mode] = await scenario(mode);
  await writeJSON(evidencePath, evidence);
  console.log(JSON.stringify({ mode, ...evidence.cases[mode] }));
}
console.log('isolated evidence:', evidencePath);
