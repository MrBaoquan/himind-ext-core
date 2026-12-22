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
  let generation = 0;
  async function refresh() {
    const current = ++generation;
    try {
      const data = await call(read, {});
      if (current !== generation) return;
      const selected = owner.value;
      owner.replaceChildren(...data.members.map(m => new Option(m.id === 'assistant' && m.name !== '我的助理' ? '我的助理 · ' + m.name : m.name, m.id)));
      owner.value = data.members.some(m => m.id === selected) ? selected : 'assistant';
      signals.replaceChildren();
      // One responsibility contributes to one user action. Older hosts have no
      // attention field, so use only their explicit decision and approval facts.
      const items = data.items.filter(w => w.state !== 'accepted').sort((a,b) => a.priority - b.priority);
      const action = w => w.attention ?? (w.state === 'delivered' ? '待验收' : w.decision ? '待决策'
        : w.run_state === 'awaiting_confirmation' ? '待确认计划' : w.needs_action ? '待处理' : '');
      const open = (label, title, input) => {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'btn subtle';
        button.textContent = label;
        button.title = title;
        button.addEventListener('click', () => call(contact, input).catch(fail));
        signals.append(button);
      };
      const pending = items.filter(action);
      if (pending.length) {
        const w = pending[0];
        const label = action(w);
        const count = pending.filter(row => action(row) === label).length;
        open(label + ' ' + count + ' · ' + (label === '待决策' ? w.decision : w.goal),
          [w.owner_name,w.goal].filter(Boolean).join(' · '), { id: w.id });
        if (pending.length > 1) open('全部待办 ' + pending.length, '在助理会话中查看', { draft: '需要我做什么？' });
      } else {
        const recent = items.filter(w => w.decision_result).sort((a,b) => b.decision_at - a.decision_at)[0];
        if (recent) open('已选择 · ' + recent.decision_result, recent.owner_name + ' · ' + recent.goal, { id: recent.id });
        else signals.textContent = '暂无待处理事项';
      }
    } catch (error) { if (current === generation) fail(error); }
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
