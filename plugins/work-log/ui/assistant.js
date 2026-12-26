(function () {
  'use strict';
  const completed = 'host.todo.completed.v1';
  const valid = value => typeof value === 'string' && value.trim().length > 0;
  const statuses = new Set(['inbox', 'triaged', 'running', 'needs_me', 'done', 'dismissed']);

  // The local wi-* file predates host account scoping. Pass only its reference
  // for reconciliation. Do not copy its title, original messages or paths.
  async function contact(invoke, id) {
    const history = await invoke('host.work.read.v1', { reference: 'work-item:' + id });
    if (!Array.isArray(history?.items) || history.items.length > 1 ||
        (history.items.length && !valid(history.items[0]?.id))) {
      throw new Error('无法核对原工作，请在助理查看历史记录。');
    }
    const target = history.items[0]?.id;
    const result = await invoke('host.work.contact.v1', target ? { id:target } :
      {draft:'请帮我核对需要跟进的事项。'});
    if (result?.opened !== true) throw new Error('未确认打开助理，请核对原工作。');
  }

  // Local archives can span connections. Match group ownership explicitly.
  // A private extract has no stored account: check only the host's metadata.
  // Read the original message only after a specific user action.
  async function scopedSources(invoke, data) {
    if (!Array.isArray(data?.feedback)) throw new Error('反馈来源不可用，请刷新重试。');
    const original = Object.entries(data.sources || {});
    const result = {articles:{}, feedback:[], sources:{}, unavailable:''};
    if (!original.length && !data.feedback.length) return result;
    let account;
    try {
      account = await invoke('work-log.feedback.directory',{kind:'account'});
      if (!valid(account?.account_id) || !valid(account?.organization_id)) throw new Error('当前账号不完整');
    } catch (err) {
      result.unavailable = '无法核对钉钉账号，本机消息已隐藏 · ' + String(err?.message || err);
      return result;
    }
    const same = row => row?.organization_id === account.organization_id && row.account_id === account.account_id;
    const linked = new Set();
    if (data.feedback.some(row => row.private_material)) {
      try {
        const list = await invoke('host.channel.stream.v1',{operation:'list'});
        for (const record of list.subscriptions) {
          if (record.connector_id === 'com.himind.dingtalk-inbox' && valid(record.id) &&
              record.scopes.some(scope => scope.kind === 'direct' && same(scope))) linked.add(record.id);
        }
      } catch {
        linked.clear();
      }
    }
    result.sources = Object.fromEntries(original.filter(([,row]) => same(row)));
    result.articles = Object.fromEntries(Object.entries(data.articles || {}).filter(([id]) => Object.hasOwn(result.sources, id)));
    result.feedback = data.feedback.filter(row => row.private_material ?
      valid(row.stream_origin?.request_id) && linked.has(row.stream_origin?.subscription_id) : same(row));
    if (result.feedback.length !== data.feedback.length || Object.keys(result.sources).length !== original.length) {
      result.unavailable = '部分本机来源无法与当前钉钉账号核对，已隐藏。请连接原账号后刷新。';
    }
    return result;
  }

  function visibleHistory(item, data) {
    if (!item.feedback_ids?.length) return item.source !== 'dingtalk' && !item.feedback_handoffs;
    return item.feedback_ids.every(id => data?.feedback.some(row => row.id === id && row.work_item_id === item.id));
  }

  async function sourceIdentity(invoke, row, current) {
    if (!valid(current?.organization_id) || !valid(current?.account_id) || !valid(row?.id)) {
      throw new Error('无法验证钉钉来源，请重新登录并刷新。');
    }
    let origin = row;
    if (row.private_material) {
      const stream = row.stream_origin;
      if (!valid(stream?.subscription_id) || !valid(stream?.request_id)) throw new Error('私聊来源不可核对。');
      origin = await invoke('host.channel.stream.v1', {
        operation:'read_message', id:stream.subscription_id, request_id:stream.request_id,
      });
      if (origin?.kind !== 'direct' || origin.message?.request_id !== stream.request_id) {
        throw new Error('私聊消息已变化，请在收件箱核对。');
      }
    } else if (!valid(row.conversation_id) || !valid(row.message_id)) {
      throw new Error('原始消息标识不完整，请核对钉钉来源。');
    }
    if (origin.organization_id !== current.organization_id || origin.account_id !== current.account_id) {
      throw new Error('钉钉账号或组织已变化，请重新打开来源。');
    }
    // The legacy message key does not include the connected account. Include
    // it here without persisting external account identifiers in the host.
    const bytes = new TextEncoder().encode(JSON.stringify([current.organization_id,current.account_id,row.id]));
    const key = await crypto.subtle.digest('SHA-256',bytes);
    return Array.from(new Uint8Array(key), n => n.toString(16).padStart(2,'0')).join('');
  }

  function todoFields(fields) {
    const summary = fields.summary?.trim().replace(/[\r\n\t]+/g, ' ');
    const project_id = fields.project_id;
    const kind = fields.kind ?? 'mixed';
    if (!valid(project_id) || project_id.trim() !== project_id || !valid(summary) ||
        Array.from(project_id).length > 200 || Array.from(summary).length > 1000 ||
        /\p{Cc}/u.test(project_id + summary) || !['human','ai','mixed'].includes(kind)) {
      throw new Error('请选择已登记的项目、办理方式并核对摘要。');
    }
    const request = { project_id, summary, kind };
    for (const key of ['due_at', 'follow_up_at']) {
      if (!fields[key]) continue;
      const seconds = Math.floor(Date.parse(fields[key])/1000);
      if (!Number.isSafeInteger(seconds) || seconds < 1 || seconds > 253402300799) throw new Error('请核对截止和回访时间。');
      request[key] = seconds;
    }
    return request;
  }

  async function ingest(invoke, row, fields, current) {
    if (row.work_item_id || row.archived || row.disposition || row.pending === false) throw new Error('来源已处理，请核对历史记录。');
    const key = await sourceIdentity(invoke, row, current);
    return submitTodo(invoke, {...todoFields(fields),source_channel:'dingtalk',source_ref:key, message_ref:'dingtalk:' + row.id});
  }

  async function submitTodo(invoke, request) {
    const result = await invoke('host.todo.ingest.v1', request);
    if (!valid(result?.todo_id) || !statuses.has(result.status) || !Number.isInteger(result.revision) ||
        result.revision < 1 || typeof result.replayed !== 'boolean') {
      throw new Error('投递回执不完整，请先到助理核对，勿重复交办。');
    }
    return result;
  }

  async function page(invoke, project, before) {
    const data = await invoke(completed, {project_id:project, ...(before ? {before} : {})});
    if (data?.project_id !== project || !Array.isArray(data.items) || !Array.isArray(data.unavailable) ||
        (data.next_cursor != null && !valid(data.next_cursor)) ||
        !data.items.every(row => valid(row.id) && valid(row.summary) && Number.isInteger(row.updated_at) &&
          Array.isArray(row.mission_ids) && row.mission_ids.every(valid) && Array.isArray(row.deliveries) &&
          row.deliveries.every(d => row.mission_ids.includes(d.mission_id) && d.status === 'completed' &&
            Array.isArray(d.verified_deliveries) && d.verified_deliveries.every(t => valid(t.title) &&
              Number.isInteger(t.evidence_count) && t.evidence_count >= 0)))) {
      throw new Error('交付记录不完整或项目已变化，请重新核对。');
    }
    return data;
  }

  async function openEvidence(invoke, ref) {
    const tuple = JSON.parse(ref);
    if (!Array.isArray(tuple) || tuple.length !== 3 || !tuple.every(valid)) throw new Error('证据引用不完整。');
    const [project_id,todo_id,mission_id] = tuple;
    const result = await invoke(completed, {operation:'open_mission',project_id,todo_id,mission_id});
    if (result?.opened !== true) throw new Error('未确认打开 Mission，请在助理核对。');
  }

  function mountReview(invoke, draft, loadProjects) {
    const form = document.getElementById('review-project');
    const select = form.elements.project_id;
    const rows = document.getElementById('review-results');
    const status = document.getElementById('review-status');
    const next = document.getElementById('review-next');
    const submit = form.querySelector('button');
    let cursor;
    let generation = 0;
    function clear() {
      generation++;
      cursor = null;
      rows.replaceChildren();
      next.hidden = true;
      submit.disabled = false;
      status.textContent = '按项目授权读取。使用「写入草稿」后，核对并保存才会记入本机日志。';
    }
    function error(e) { status.textContent = '无法核对来源 · ' + String(e?.message || e); }
    async function projects() {
      const previous = select.value;
      clear();
      select.replaceChildren(new Option('请选择项目',''));
      const request = generation;
      try {
        const data = await loadProjects();
        if (generation !== request) return;
        if (data?.error || !Array.isArray(data?.projects)) throw new Error(data?.error || '项目不可用');
        for (const p of data.projects) {
          if (p.status !== 'archived' && valid(p.id)) select.add(new Option(p.name + ' · ' + p.id, p.id));
        }
        if ([...select.options].some(o => o.value === previous)) select.value = previous;
      } catch (e) { error(e); }
    }
    function append(parent, tag, value, className='') {
      const el = document.createElement(tag);
      el.textContent = value;
      el.className = className;
      parent.append(el);
      return el;
    }
    function render(item,project) {
      const article = append(rows, 'article', '', 'review-entry');
      append(article, 'h2', item.summary);
      append(article,'p',new Date(item.updated_at * 1000).toLocaleString('zh-CN'),'meta');
      for (const delivery of item.deliveries) {
        const link = append(article, 'button', '查看 Mission · ' + delivery.mission_id, 'btn subtle');
        link.addEventListener('click', () =>
          openEvidence(invoke,JSON.stringify([project,item.id,delivery.mission_id])).catch(error));
        for (const t of delivery.verified_deliveries) {
          append(article,'p',t.title + ' · 已核验 · ' + t.evidence_count + ' 条证据');
        }
      }
      const button = append(article,'button','写入草稿','btn');
      button.addEventListener('click', () => draft(item, project));
    }
    async function read(before) {
      const project = select.value;
      clear();
      if (!project) return;
      const request = generation;
      submit.disabled = true;
      status.textContent = '正在核对已完成待办…';
      try {
        const result = await page(invoke,project,before);
        if (request !== generation || select.value !== project) return;
        for (const item of result.items) render(item,project);
        cursor = result.next_cursor;
        next.hidden = !cursor;
        status.textContent = result.unavailable.length ? '以下来源不可用 · ' + result.unavailable.join('、') :
          result.items.length ? '本页 ' + result.items.length + ' 项已完成待办' : '该项目暂无已完成待办。';
      } catch (e) { if (request === generation) error(e); }
      finally { if (request === generation) submit.disabled = false; }
    }
    form.addEventListener('submit', e => { e.preventDefault(); void read(); });
    select.addEventListener('change',clear);
    next.addEventListener('click', () => read(cursor));
    window.HiMindView?.onVisibilityChange?.(visible => { if (!visible) clear(); });
    document.addEventListener('visibilitychange',()=>{if (document.hidden) clear();});
    return {projects, clear};
  }

  function groupModel(state, esc) {
    function modelGrant(scopes, chosen) {
      return chosen && state.responseModelSupported && scopes.some(scope => scope.kind === 'group')
        ? {response_model:'media.text.generate'} : {};
    }

    function modelChoice() {
      if (!state.responseModelSupported) return '<p class="meta">当前宿主不支持单独申请群聊模型。</p>';
      return '<label><input type="checkbox" data-response-model> 申请群聊模型（选填）</label>' +
        '<p class="meta">允许群聊消息发送给受管模型用于应答和闲聊拟稿，可能计费。留空仅在本地整理。发送消息另需授权。</p>';
    }

    function modelSummary(record) {
      if (!record?.scopes.some(s => s.kind === 'group')) return '';
      if (record.response_model_issue) return '<p class="feedback-error">' + esc(record.response_model_issue) + '</p>';
      if (record.response_model) return '<p class="meta">已申请群聊模型 · ' + esc(record.response_model) + '</p>';
      return '<p class="meta">该订阅只在本地整理。需要群聊模型时请先停用，再重新配置并申请审批。</p>';
    }

    return {modelGrant, modelChoice, modelSummary};
  }

  window.workLogHost = {todoFields, submitTodo, scopedSources, visibleHistory, groupModel, contact, ingest, page, openEvidence, mountReview};
})();
