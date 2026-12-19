// Local-only configuration. No API key, service URL or user model enters the published workflow.
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { createInterface } from 'node:readline/promises';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const choices = ['tech-radar', 'daily-work-log'];
const local = join(root, '.himind-data', 'workflow-models');
const read = file => readFileSync(file, 'utf8').trim();
const json = value => JSON.stringify(value, null, 2) + '\n';

export function selectModel(manifest, selection) {
  const inference = manifest.steps.filter(step => step.runtime?.provider === 'himind.ai-service');
  if (inference.length !== 1) throw new Error('工作流需要一个独立的 AI 服务步骤');
  const { runtime } = inference[0];
  if (selection) {
    const { service, model } = selection;
    if (!service?.trim() || service.includes(':') || !model?.trim()) throw new Error('请选择服务和模型');
    runtime.model = 'himind:' + service + ':' + model;
  } else {
    delete runtime.model;
  }
  return manifest;
}

function prepare(name, selection) {
  const src = join(root, 'workflows', name);
  const manifest = selectModel(JSON.parse(read(join(src, 'workflow.json'))), selection);
  const files = new Map();
  function collect(relative) {
    for (const entry of readdirSync(join(src, relative), { withFileTypes: true })) {
      const key = join(relative, entry.name);
      if (entry.isSymbolicLink()) throw new Error('工作流包中存在符号链接');
      if (entry.isDirectory()) collect(key);
      else if (entry.isFile() && key !== 'workflow.json') files.set(key, readFileSync(join(src, key)));
    }
  }
  collect('');
  const hash = createHash('sha256').update(json(manifest));
  for (const [key, body] of files) hash.update(key).update(body);
  manifest.version += '-local.m' + hash.digest('hex').slice(0, 16);
  const source = join(local, name, manifest.version);
  files.set('workflow.json', Buffer.from(json(manifest)));
  for (const [key, body] of files) {
    const dest = join(source, key);
    mkdirSync(dirname(dest), { recursive: true });
    try { writeFileSync(dest, body, { flag: 'wx' }); }
    catch (err) {
      if (err.code !== 'EEXIST' || !readFileSync(dest).equals(body)) throw err;
    }
  }
  return { source, id: manifest.id, version: manifest.version };
}

function connect() {
  const home = process.env.HIMIND_AGENT_HOME || join(process.env.LOCALAPPDATA, 'HiMindAgent');
  const version = read(join(home, 'active-version'));
  if (!/^[\w.+-]+$/.test(version) || version.includes('..')) throw new Error('Agent 版本无效');
  const child = spawn(join(home, 'versions', version, 'himind-agent.exe'),
    ['--profile', 'production', '--state', join(home, 'data', 'agent-state.json'), '--mcp'], {
      cwd: root, windowsHide: true, stdio: ['pipe', 'pipe', 'inherit'],
      env: { ...process.env, HIMIND_AGENT_HOME: home, HIMIND_AI_WORKSPACE: root,
        HIMIND_MCP_TRANSPORT: 'direct', HIMIND_AGENT_PROFILE: 'production' },
    });
  child.on('error', error => console.error('无法启动本机 Agent', error.message));
  const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
  let counter = 0;
  async function rpc(method, params) {
    const id = ++counter;
    child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
    while (true) {
      const line = await lines.next();
      if (line.done) throw new Error('Agent 连接已关闭');
      if (!line.value.trim()) continue;
      const reply = JSON.parse(line.value);
      if (reply.id !== id) continue;
      if (reply.error) throw new Error(reply.error.message);
      return reply.result;
    }
  }
  async function tool(name, args) {
    const result = await rpc('tools/call', { name, arguments: args });
    let value = result.structuredContent ?? result.content?.[0]?.text;
    if (typeof value === 'string') {
      try { value = JSON.parse(value); } catch { /* plain text diagnostic */ }
    }
    if (result.isError) throw new Error(value?.blockers?.[0]?.message || String(value?.message || value));
    return value;
  }
  return {
    async open() {
      const response = await rpc('initialize', { protocolVersion: '2025-11-25', capabilities: {},
        clientInfo: { name: 'himind-workflow-model', version: '1.0.0' } });
      if (response.serverInfo.name !== 'himind-agent' || response.serverInfo.version !== version) {
        throw new Error('本机 Agent 身份不匹配');
      }
      child.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n');
    },
    enable: (...ids) => tool('system.capability.activate', { ids }),
    run: (id, args = {}) => tool('system.capability.invoke', { id, arguments: args }),
    close: () => child.stdin.end(),
  };
}

async function apply(client, name, selection) {
  const { source, id, version } = prepare(name, selection);
  console.log(name, version, '正在校验');
  const ws = { workspace_root: root };
  const prefix = 'extension.workflow.';
  const { run } = client;
  await client.enable(...['validate','build','candidate.save','candidate.confirm','candidate.activate']
    .map(action => prefix + action), 'extension.test');
  for (const stage of ['validate', 'build']) {
    const check = await run(prefix + stage, { ...ws, path: source });
    if (!check.ok) throw new Error('未通过 ' + stage);
  }
  const draft = await run(prefix + 'candidate.save', { ...ws, source_root: source });
  if (draft.package_id !== id || draft.version !== version || !/^[0-9a-f]{64}$/.test(draft.candidate_sha256)) {
    throw new Error('候选身份不一致');
  }
  const identity = { ...ws, id, version, candidate_sha256: draft.candidate_sha256 };
  console.log(name, '正在检查依赖、步骤与候选摘要…');
  const test = await run('extension.test', { ...identity, kind: 'workflow' });
  if (test.state !== 'passed' || test.result?.test_report?.candidate_sha256 !== identity.candidate_sha256) {
    throw new Error('候选测试失败，保留原配置');
  }
  const confirm = await run(prefix + 'candidate.confirm', identity);
  if (confirm.state !== 'confirmed' || confirm.candidate_sha256 !== identity.candidate_sha256) {
    throw new Error('候选校验失败，保留原配置');
  }
  console.log(name, '正在启用本机版本…');
  const { activation } = await run(prefix + 'candidate.activate', identity);
  if (activation?.status !== 'active' || activation?.candidate_sha256 !== identity.candidate_sha256) {
    throw new Error('未取得本机激活回执');
  }
  writeFileSync(join(local, name, 'selection.json'), json({ selection, ...identity,
    checks: test.checks, activated_at: activation.activated_at }));
  console.log(name, version, '已在本机启用', selection ? selection.service + ' / ' + selection.model : '跟随 Agent 默认模型');
}

async function main() {
  const { values: args } = parseArgs({ options: {
    workflow: { type: 'string' }, service: { type: 'string' }, model: { type: 'string' },
    window: { type: 'boolean' }, 'follow-agent': { type: 'boolean' }, list: { type: 'boolean' }, help: { type: 'boolean' },
  } });
  if (args.help) {
    console.log('node tools/configure-workflow-model.mjs [--list | --window] [--workflow tech-radar|daily-work-log|both] [--service ID --model NAME | --follow-agent]');
    return;
  }
  if (args.window && Object.keys(args).length > 1) throw new Error('图形选择不需要其他参数');
  if (args.workflow && ![...choices, 'both'].includes(args.workflow)) throw new Error('请选择热榜、工作日志或两者');
  if (Boolean(args.service) !== Boolean(args.model) || (args.service && args['follow-agent'])) {
    throw new Error('同时选择服务和模型，或单独使用 --follow-agent');
  }
  const scope = args.workflow && args.workflow !== 'both' ? [args.workflow] : choices;
  const previous = new Map();
  for (const workflow of scope) {
    const file = join(local, workflow, 'selection.json');
    if (!existsSync(file)) continue;
    const { selection } = JSON.parse(read(file));
    previous.set(workflow, selection);
    console.log(workflow, '上次本机选择', selection ? selection.service + ' / ' + selection.model : '跟随 Agent 默认模型');
  }
  const client = connect();
  const ui = createInterface({ input: process.stdin, output: process.stdout });
  async function choose(question, options) {
    if (!process.stdin.isTTY) throw new Error('请通过命令参数选择工作流和模型');
    options.forEach((label, i) => console.log(i + 1, label));
    const index = Number(await ui.question(question + '（输入序号） ')) - 1;
    if (!Number.isInteger(index) || !options[index]) throw new Error('未选择，已取消');
    return index;
  }
  try {
    await client.open();
    let name = args.workflow;
    if (!name && !args.list && !args.window) name = [...choices, 'both'][await choose('配置范围', ['开源热榜日报', '每日工作日志', '两个工作流'])];
    let selection = null;
    if (!args['follow-agent'] || args.list) {
      console.log('正在读取本机 Agent 的对话模型…');
      await client.enable('ai.service.list');
      const { custom } = await client.run('ai.service.list');
      const models = custom.services.filter(s => !s.enabled_capabilities || s.enabled_capabilities.includes('chat'))
        .flatMap(s => [...new Set([s.model, ...s.models].filter(Boolean))]
          .map(model => ({ service: s.id, model, label: s.display_name + ' (' + s.id + ') / ' + model })));
      const labels = ['跟随 Agent 默认模型', ...models.map(m => m.label)];
      if (args.list) { console.log(labels.join('\n')); return; }
      let index;
      if (args.window) {
        const current = choices.map(workflow => {
          const saved = previous.get(workflow);
          if (!saved) return 0;
          const match = models.findIndex(m => m.service === saved.service && m.model === saved.model);
          return match < 0 ? -1 : match + 1;
        });
        current.push(current[0] === current[1] ? current[0] : -1);
        const answer = execFileSync('pwsh.exe', ['-NoProfile', '-STA', '-File', join(root, 'tools', 'workflow-model-dialog.ps1')],
          { input: JSON.stringify({ labels, current }), encoding: 'utf8', windowsHide: true }).trim();
        if (!answer) return;
        const picked = JSON.parse(answer);
        name = [...choices, 'both'][picked.scope];
        if (!name || !Number.isInteger(picked.model) || !labels[picked.model]) throw new Error('模型选择无效');
        index = picked.model - 1;
      } else {
        index = args.service
          ? models.findIndex(m => m.service === args.service && m.model === args.model)
          : await choose('选择模型，工作流素材将交给所选服务处理', labels) - 1;
      }
      if (args.service && index < 0) throw new Error('本机没有配置该对话模型');
      if (index >= 0) selection = { service: models[index].service, model: models[index].model };
    }
    for (const workflow of name === 'both' ? choices : [name]) await apply(client, workflow, selection);
  } finally {
    ui.close();
    client.close();
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch(error => { console.error(error.message); process.exitCode = 1; });
}
