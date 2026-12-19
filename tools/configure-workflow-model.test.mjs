import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { selectModel } from './configure-workflow-model.mjs';

for (const name of ['tech-radar', 'daily-work-log']) {
  test(name + ' uses a local alias without changing permissions or published defaults', () => {
    const file = new URL('../workflows/' + name + '/workflow.json', import.meta.url);
    const original = JSON.parse(readFileSync(file, 'utf8'));
    const draft = structuredClone(original);
    const runtime = draft.steps.find(step => step.runtime).runtime;
    assert.equal(runtime.model, undefined);
    selectModel(draft, { service: 'fixture', model: 'model:one' });
    assert.equal(runtime.model, 'himind:fixture:model:one');
    assert.equal(runtime.tool_policy, 'none');
    assert.equal(runtime.model_fallbacks, undefined);
    assert.deepEqual(selectModel(draft, null), original);
    assert.throws(() => selectModel(draft, { service: 'a:b', model: 'wrong' }));
    assert.throws(() => selectModel(draft, { service: 'fixture', model: '' }));
  });
}

test('an ambiguous workflow never silently redirects multiple prompts', () => {
  const step = { runtime: { provider: 'himind.ai-service' } };
  for (const steps of [[], [step, step]]) assert.throws(() => selectModel({ steps }, null));
});
