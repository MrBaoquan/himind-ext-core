// Both repositories ship complete packages. Only maintainers need the sibling checkout.
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import assert from 'node:assert/strict';

const common = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const projects = resolve(process.argv.find(x => x.startsWith('--projects='))?.slice(11) || resolve(common, '../himind-ext-projects'));
const write = process.argv.includes('--write');
const read = file => JSON.parse(readFileSync(file,'utf8'));
const workflow = (root, name) => resolve(root, 'workflows',name,'workflow.json');
const step = (manifest, id) => {
  const found = manifest.steps.find(s => s.id === id);
  assert.ok(found, manifest.id + ' missing ' + id);
  return found;
};
const updates = new Map();
function project(root, name, derive) {
  const file = workflow(root, name);
  const original = read(file), next = structuredClone(original);
  derive(next);
  if (!write) assert.deepEqual(next,original, '工作流定义漂移，请核对后运行 --write 更新 ' + name);
  if (JSON.stringify(next) !== JSON.stringify(original)) updates.set(file,next);
}

const wx = read(workflow(common,'wechat-miniprogram-ci-delivery'));
assert.deepEqual(wx.steps.map(s=>s.id), ['WX-BUILD','WX-CANDIDATE','WX-READINESS','WX-UPLOAD']);
const upload = step(wx,'WX-UPLOAD');
assert.ok(upload.approval_required && upload.candidate_action === 'require' && upload.risk_level === 'R3');
assert.deepEqual(upload.depends_on, ['WX-READINESS']);
project(projects,'wx-venue-upload',venue => {
  venue.steps = wx.steps.map(s => ({...s, title: step(venue,s.id).title}));
  venue.dependencies.plugins = wx.dependencies.plugins;
  assert.ok(venue.dependencies.connectors.includes('wechat-miniprogram'));
});

const unity = read(workflow(projects,'exhibit-development'));
project(projects,'exhibit-web-development',web => {
  for (const suffix of ['SCRIPT-PARSE','INTRO-DRAFT','INTRO-PUBLISH','SPEC-DRAFT','SPEC-PUBLISH','EVIDENCE-PACK','EVIDENCE-UPLOAD','REVIEW']) {
    const base = step(unity,'EX-' + suffix), target = step(web,'EXW-' + suffix);
    // Keep platform prompts, inputs, and branch edges. Copy execution and approval contracts.
    const shared = {...base, id: target.id, title: target.title};
    for (const key of ['runtime','depends_on','input']) {
      if (target[key] && !(key === 'input' && ['SCRIPT-PARSE','EVIDENCE-PACK'].includes(suffix))) shared[key] = target[key];
    }
    web.steps[web.steps.indexOf(target)] = shared;
  }
  assert.ok(step(web,'EXW-REVIEW').approval_required);
  assert.ok(step(web,'EXW-REVIEW').depends_on.includes('EXW-SMOKE'));
});
const andx = read(workflow(projects,'andx-custom-page-delivery'));
for (const s of andx.steps.filter(s => s.capability_id?.startsWith('exhibit.'))) {
  assert.deepEqual(s.when,{operator:'equals', path:'input.build_provider', value:'myriadbox'},s.id);
}
const experts = {
  product:'product-designer', engineering:'software-engineer', quality:'quality-engineer',
  design:'interaction-designer', architecture:'technical-architect',
};
const routes = {
  'software-delivery': {
    analyst:'product', implementer:'engineering', verifier:'quality', reviewer:'architecture', delivery:'engineering',
  },
  'ui-craft-team': {
    auditor:'design', craft:'design', a11y:'design', polisher:'design', planner:'design',
    'implementer.ia':'design', 'implementer.craft':'design', 'implementer.a11y':'design',
    'implementer.shared':'engineering', verifier:'quality', guard:'quality',
  },
};
for (const [name, mapping] of Object.entries(routes)) project(common,name,manifest=>{
  assert.equal(Object.keys(manifest.roles).length,Object.keys(mapping).length);
  for (const [id, role] of Object.entries(manifest.roles)) {
    const key = mapping[id.slice(id.indexOf('.') + 1)];
    assert.ok(key,id);
    const expert = read(resolve(common,'experts',experts[key],'expert.json'));
    const refs = expert.skill_refs.filter(ref => key !== 'design' || ref.endsWith(
      id.endsWith('.a11y') ? 'ui-accessibility' : /\.(craft|polisher)$/.test(id) ? 'ui-craft' : 'software-ui-spec'
    ));
    assert.ok(refs.length && expert.output_contract.required_sections.length,id);
    const scope = role.brief.split('\n【专家方法】')[0];
    role.brief = scope + '\n【专家方法】' + expert.id + ' · ' + refs.join('、') +
      '。按本阶段权限和输出格式，从以下验收项选取相关证据。' + expert.output_contract.required_sections.join('、') +
      '。若由 Mission 发起，沿用其分工、任务标识和恢复点，只回传本步骤结果，不另建协作任务。';
  }
});
// Check launch contracts before writing any derived definitions.
for (const root of [common,projects]) {
  const repo = read(resolve(root, 'extensions.json'));
  const retired = new Set([...(repo.retired_skill_ids || []), ...(repo.retired_plugin_ids || [])]);
  for(const entry of repo.extensions) {
    assert.ok(!retired.has(entry.id), '已退役的扩展仍在源清单中 ' + entry.id);
    if (entry.type !== 'workflow') continue;
    const file = resolve(root,entry.path,'workflow.json');
    const m = updates.get(file) || read(file);
    assert.ok(!JSON.stringify(m).includes('"himind.builtin"'), m.id + ' 引用了已退役的执行器');
    const ui = read(resolve(dirname(file),m.ui.entry));
    const fields = ui.sections.flatMap(section => section.fields || []);
    const stepIds = new Set(m.steps.map(s => s.id));
    for (const launch of m.entrypoints || []) assert.ok(stepIds.has(launch.at_step), launch.id);
    for (const dep of [...m.dependencies.plugins,...m.dependencies.skills]) {
      assert.ok(dep.id && typeof dep.required === 'boolean' && dep.min_version, m.id + ' 缺少依赖声明');
      if (dep.required) assert.ok(!retired.has(dep.id), m.id + ' 仍依赖退役项 ' + dep.id);
    }
    function verifyMaterials(items, approved = false) {
      for (const item of items || []) {
        const runtime = item.runtime;
        const gate = approved || item.approval_required;
        if (runtime?.output_artifact) {
          const contract = m.artifacts.find(a => a.id === runtime.output_artifact);
          assert.ok(gate && contract && contract.validation === 'strict' &&
            contract.schema === runtime.result_schema, item.id + ' 缺少审批或严格产物声明');
          for (const id of runtime.input_artifacts || []) {
            assert.ok(m.artifacts.some(a => a.id === id && a.validation === 'strict'), item.id + ' 缺少严格输入 ' + id);
          }
          if (runtime.provider === 'himind.ai-service') {
            assert.ok(runtime.allow_network === true && runtime.tool_policy === 'none' &&
              runtime.input_artifacts?.length && item.risk_level === 'read_only' &&
              runtime.timeout_seconds > 0 && runtime.timeout_seconds <= 600, item.id + ' 材料与执行器边界不符');
          }
        }
        verifyMaterials(item.loop?.steps, gate);
        verifyMaterials(item.delegate?.branches, gate);
      }
    }
    verifyMaterials(m.steps);
    if (m.id.endsWith('.video-to-motion')) {
      assert.equal(step(m,'V2M-BINDING').fail_when.value, 'unsupported');
      const loop = step(m,'V2M-QA-LOOP').loop;
      assert.equal(loop.steps[1].when.value, false);
      assert.equal(loop.exit_when.value, true);
      assert.equal(loop.continue_when, undefined);
    }
    if (m.id.endsWith('.software-delivery')) {
      assert.deepEqual(step(m,'QUALITY-GATE').depends_on, ['TEST']);
      assert.equal(step(m,'QUALITY-GATE').risk_level,'read_only');
      assert.equal(step(m,'PREPARE-PR').risk_level,'read_only');
    }
    if (m.id === 'com.himind.workflow.media-kit-production') {
      for (const id of ['workspace_root','prompt']) assert.ok(fields.some(field => field.id === id && field.required),id);
      assert.ok(step(m,'MK-PRODUCE').approval_required);
    }
    if (m.id.endsWith('.daily-work-log') || m.id.endsWith('.tech-radar')) {
      assert.deepEqual(m.supported_runtimes,['himind.ai-service']);
    }
  }
}
for(const [file,value] of updates) writeFileSync(file, JSON.stringify(value,null,2)+'\n');
console.log('已核对微信、展项、AndX 与交付角色。更新 ' + updates.size + ' 个工作流。');
