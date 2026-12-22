(function () {
  'use strict';
  const read = 'host.work.read.v1';
  const contact = 'host.work.contact.v1';
  const entry = document.getElementById('assistant-entry');
  const owner = document.getElementById('assistant-owner');
  const input = document.getElementById('assistant-input');
  const signals = document.getElementById('assistant-signal');
  const call = (capabilityId, args) => window.__TAURI_INTERNALS__.invoke('invoke_plugin_view_capability', { capabilityId, input: args });

  // A contact never creates an execution or a work item. An explicit handoff adds
  // responsibility to an existing source id, without rewriting its status or results.
  window.contactWorkOwner = async (invoke, item, assign) => {
    const reference = 'work-item:' + item.id;
    const data = await invoke(read, { reference });
    let id = data.items[0]?.id;
    if (!id && assign) {
      const result = await invoke('host.work.change.v1', {
        op: 'create', request_id: crypto.randomUUID(), goal: item.title, project: item.project_id || '',
        reference, priority: ({P1:1, P2:2, P3:3, high:1, low:3})[item.priority] || 2,
        progress: item.status_history?.at(-1)?.reason || '',
        blocked: ['blocked','waiting'].includes(item.status) ? item.waiting_for || '原工作项受阻' : '',
        evidence: (item.result_paths || []).slice(0, 4).join('、')
      });
      id = result.id;
    }
    const draft = [item.title, item.waiting_for, ...(item.result_paths || []).slice(0, 4)].filter(Boolean).join(' · ');
    await invoke(contact, id ? { id } : { project: item.project_id || '', draft });
    void refresh();
  };

  function fail(error) { signals.textContent = '工作服务不可用 · ' + String(error.message || error); }
  async function refresh() {
    try {
      const data = await call(read, {});
      const selected = owner.value;
      owner.replaceChildren(...data.members.map(m => new Option(m.id === 'assistant' && m.name !== '我的助理' ? '我的助理 · ' + m.name : m.name, m.id)));
      owner.value = data.members.some(m => m.id === selected) ? selected : 'assistant';
      signals.replaceChildren();
      const items = data.items.filter(w => w.state !== 'accepted');
      for (const [label, matches] of [
        ['待决策', items.filter(w => w.decision)],
        ['待验收', items.filter(w => w.state === 'delivered')],
        ['风险', items.filter(w => w.blocked || ['failed','canceled'].includes(w.run_state))],
        ['待确认计划', items.filter(w => w.run_state === 'awaiting_confirmation')],
        ['待处理', items.filter(w => w.needs_action && w.run_state !== 'awaiting_confirmation')]
      ]) {
        if (!matches.length) continue;
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'btn subtle';
        button.textContent = label + ' ' + matches.length;
        button.title = matches.map(w => [w.owner_name, w.goal].filter(Boolean).join(' · ')).join('\n');
        button.addEventListener('click', () => call(contact, matches.length === 1
          ? { id: matches[0].id } : { draft: '有哪些' + label + '？' }).catch(fail));
        signals.append(button);
      }
      if (!signals.childElementCount) signals.textContent = '暂无待处理事项';
    } catch (error) { fail(error); }
  }
  entry.addEventListener('submit', async event => {
    event.preventDefault();
    try { await call(contact, { owner: owner.value, draft: input.value }); }
    catch (error) { fail(error); }
  });
  document.getElementById('refresh').addEventListener('click', refresh);
  document.getElementById('view-workbench').addEventListener('click', refresh);
  window.addEventListener('focus', refresh);
  window.setInterval(() => {
    if (document.visibilityState === 'visible' && !document.getElementById('workbench-view').hidden) void refresh();
  }, 60000);
  void refresh();
})();
