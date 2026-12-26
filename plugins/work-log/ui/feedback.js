(function () {
  'use strict';
  const needsReview = row => !row.archived && (row.pending ?? (!row.work_item_id && !row.disposition && (row.mode !== 'support' || row.kind === 'bug' || row.reply?.promoted)));
  const needsReply = row => row.needs_reply ?? (row.mode === 'support' && row.reply_state !== 'quoted_reply' &&
    !['sent', 'no_reply'].includes(row.reply?.state));
  window.workLogInboxNeedsReview = needsReview;
  window.workLogInboxNeedsReply = needsReply;

  window.mountWorkLogFeedback = ({
    invoke, escapeHTML: esc, openLog,
    itemSearch, revealWorkItem, visibleWorkItems, renderPlanItems, readItems, cachedItems, onFeedbackRead, projectPicker,
    openSettings, openMaintenance, onDraftChanged,
  }) => {
    const panel = document.getElementById('feedback-panel');
    const nav = [...document.querySelectorAll('[data-feedback-tab]')];
    const plan = document.getElementById('todo-plan');
    const list = document.getElementById('todo-list');
    const call = (action, input = {}) => invoke('work-log.feedback.' + action, input);
    const state = { tab: 'queue', data: null, projects: null, busy: false, pendingNavigation: null, item: '', detailOpen: false, group: '', editSource: false, question: '', composer: '', mission: null, logs: null, inboxQuery: '' };
    let navigation = 0;
    let detailTimer;
    let draftForm;
    let feedbackRead;
    const queue = window.workLogQueue;
    let searchTimer;
    let pageKey = '';
    let cursors = [''];
    let undo = null;
    let storeInfo;
    let storageArmed = false;
    const drafts = new Map();
    const visible = item => window.workLogHost.visibleHistory(item, state.data);
    const items = () => (cachedItems() || []).filter(visible);
    const editing = () => draftForm?.isConnected && !draftForm.closest('[hidden]');
    const inboxTabs = ['queue', 'pending', 'replies', 'later', 'history', 'live'];
    const settingsTabs = [['sources', '反馈群与项目'], ['settings-live', '接收与规则'], ['settings-ai', 'AI 设置'], ['maintenance', '数据与维护']];
    const isSettings = tab => settingsTabs.some(([key]) => key === tab);
    let previousWorkTab = 'queue';
    let lastSettingsTab = 'sources';
    let settingsDraft = '';

    function markSettingsDraft(form) {
      settingsDraft = form;
      onDraftChanged();
    }

    function confirmSettingsNavigation() {
      if (!settingsDraft) return true;
      const notice = panel.querySelector('.settings-draft-notice');
      if (notice) {
        notice.hidden = false;
        notice.querySelector('button').focus();
      }
      return false;
    }
    const picker = window.buildWorkLogDingTalkPicker({ invoke, esc });
    const live = window.buildWorkLogLiveInbox({ invoke, esc, picker, action: (...args) => action(...args),
      projects: () => state.projects || [], sourceName: id => state.data?.sources?.[id]?.label,
      sourceFor: id => state.data?.sources?.[id],
      sourceList: () => Object.values(state.data?.sources || {}),
      onGroupSaved: source => {
        state.data ||= { feedback: [], items: [], articles: {} };
        state.data.sources ||= {};
        state.data.sources[source.conversation_id] = source;
      },
      feedbackFor: (requestId, subscription) => state.data?.feedback?.find(row =>
        row.stream_origin?.request_id === requestId && row.stream_origin.subscription_id === subscription),
      visibleMessages: () => state.data?.liveMessages || [],
      storedMessages: () => state.data?.feedback || [], renderComposer,
      messageTime: value => messageTime(value) });
    const kinds = { follow_up: '项目跟进', bug: 'Bug', requirement: '需求' };
    const statuses = { todo: '待开始', in_progress: '进行中', waiting: '受阻', blocked: '受阻', done: '已完成', cancelled: '无需处理' };
    const missionStatuses = {
      draft: '草稿', awaiting_assignment: '待指派', planned: '已规划', awaiting_confirmation: '待确认计划',
      active: '执行中', waiting: '等待处理', completed: '已通过验收', failed: '执行失败', canceled: '已取消',
    };
    const workItem = id => items().find(item => item.id === id);
    const action = (name, label, value = '', css = '') =>
      '<button class="btn ' + css + '" type="button" data-feedback-action="' + name + '" data-value="' + esc(value) + '">' + label + '</button>';
    const option = (value, label, current) =>
      '<option value="' + esc(value) + '"' + (value === current ? ' selected' : '') + '>' + esc(label) + '</option>';
    function projectOptions(current, blank) {
      const projects = state.projects || [];
      return option('', blank, current) +
        (current && !projects.some(project => project.id === current) ? option(current, '已绑定项目', current) : '') +
        projects.map(project => option(project.id, project.name, current)).join('');
    }
    function workspaceOptions(project, current = '') {
      const paths = (state.projects?.find(entry => entry.id === project)?.paths || []).filter(path => path.workspace_id);
      return option('', '交接时选择目录', current) +
        (current && !paths.some(path => path.workspace_id === current) ? option(current, '已绑定目录', current) : '') +
        paths.map(path => option(path.workspace_id, path.path, current)).join('');
    }
    const groupName = source => source?.label || source?.conversation || (source?.private_material ? '私聊' : '钉钉群聊');
    const streamActionLabels = {
      product_answer: '产品答疑拟稿', small_talk: '闲聊拟稿', follow_up: '项目跟进', feedback: '反馈收集',
    };
    const groupActions = source => source.actions || {
      product_answer: source.mode === 'support', small_talk: false, follow_up: source.mode !== 'support', feedback: true,
    };
    const productScope = source => [source?.product, source?.product_version].filter(Boolean).join(' · ');
    const matchesInbox = (...values) => {
      const query = state.inboxQuery.trim().toLowerCase();
      return !query || values.some(value => String(value || '').toLowerCase().includes(query));
    };
    const messageTime = value => {
      const date = new Date(value);
      if (!value || !Number.isFinite(date.getTime())) return '';
      return new Intl.DateTimeFormat('zh-CN', {month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false}).format(date);
    };
    const workTime = value => {
      if (!value || !Number.isFinite(Date.parse(value))) return '';
      if (/^\d{4}-\d{2}-\d{2}$/.test(value)) return value;
      const date = new Date(value);
      return date.toLocaleDateString('sv-SE') + ' ' + date.toLocaleTimeString('zh-CN', {hour: '2-digit', minute: '2-digit', hour12: false});
    };
    const conversation = row => row.private_material ? '私聊' :
      row.conversation || state.data?.sources?.[row.conversation_id]?.label || '钉钉群聊';
    const messageRow = (title, source, time, preview, states = []) =>
      '<span class="message-row-top"><strong>' + esc(title) + '</strong>' + (time ? '<small>' + esc(time) + '</small>' : '') +
      '</span><span class="message-row-meta">' + esc(source) + '</span>' +
      (preview && preview !== title ? '<span class="message-row-preview">' + esc(preview) + '</span>' : '') +
      (states.length ? '<span class="message-row-states">' + states.map(label => '<span>' + esc(label) + '</span>').join('') + '</span>' : '');
    function message(data, open = false, inRecords = false) {
      const title = data.private_material ? (data.stream_origin?.organized ? '私聊来源' : '私聊摘录') : '原始消息';
      const meta = [conversation(data), data.sender, messageTime(data.occurred_at)].filter(Boolean).join(' · ');
      const identifiers = data.private_material ? [] : [['会话 ID', data.conversation_id], ['消息 ID', data.message_id]];
      return '<details class="message-card"' + (open ? ' open' : '') + '><summary><strong>' + title +
        '</strong><span>' + esc(meta) + '</span></summary><div class="message-card-body"><p class="feedback-text">' +
        esc(data.text || (data.private_material ? '原文可在个人收件箱查看。' : '这条消息没有文本。')) + '</p>' +
        (data.reply_excerpt ? '<div class="message-quote"><strong>' + (data.reply_state === 'quoted_reply' ? '钉钉回复' : '附近的回复') +
          '</strong><p class="feedback-text">' + esc(data.reply_excerpt) + '</p></div>' : '') +
        '<div class="message-card-actions">' + (data.original_url ? action('original', '打开钉钉原文', data.original_url) : '') +
        (!inRecords && data.id ? action(data.stream_origin ? 'stream-source' : 'stored-source', '在消息记录中查看', data.id) : '') + '</div>' +
        (identifiers.some(([, value]) => value) ? '<details class="message-identifiers"><summary>来源标识</summary><dl>' +
          identifiers.filter(([, value]) => value).map(([label, value]) => '<dt>' + label + '</dt><dd>' + esc(value) + '</dd>').join('') +
          '</dl></details>' : '') + '</div></details>';
    }

    const pageInput = () => inboxTabs.includes(state.tab)
      ? { view: state.tab === 'live' ? 'records' : state.tab, query: state.inboxQuery.trim(), cursor: cursors.at(-1), limit: 50 }
      : { view: 'sources' };

    async function ensureRow(id) {
      const present = state.data?.feedback?.find(row => row.id === id);
      if (present) return present;
      const request = navigation;
      const scoped = await queue.references(invoke, [id]);
      const [row] = scoped.feedback;
      if (!row || request !== navigation || !state.data) throw new Error('消息已不存在或无法核对账号。');
      state.data.feedback.unshift(row);
      pageKey = '';
      return row;
    }

    function readFeedback(refresh = false, afterWrite = false) {
      const input = pageInput();
      const key = JSON.stringify(input);
      if (!afterWrite && feedbackRead?.key === key) return feedbackRead;
      if (!refresh && state.data && pageKey === key) return Promise.resolve(state.data);
      const snapshot = inboxTabs.includes(state.tab) ? live.snapshot(matchesInbox) : null;
      const request = queue.page(invoke,input,snapshot).then(data => {
        if (feedbackRead !== request || key !== JSON.stringify(pageInput())) return;
        pageKey = key;
        state.data = data;
        onFeedbackRead?.();
        if (afterWrite && cursors.length > 1 && !data.feedback?.length && !data.liveMessages?.length) {
          cursors.pop();
          return readFeedback(true, true);
        }
        return data;
      }).catch(error => {
        if (feedbackRead === request) {
          state.data = null;
          pageKey = '';
          onFeedbackRead?.();
        }
        throw error;
      }).finally(() => {
        if (feedbackRead === request) feedbackRead = null;
      });
      request.key = key;
      feedbackRead = request;
      return request;
    }

    function readProjects(refresh = false) {
      if (!refresh && state.projects) return Promise.resolve(state.projects);
      return projectPicker.refresh().then(projects => {
        state.projects = projects;
        return state.projects;
      });
    }

    async function read(updateItems = false) {
      await Promise.all([
        readFeedback(true, true),
        updateItems && readItems(true, true),
      ]);
    }

    function renderSources() {
      const sources = Object.values(state.data.sources || {});
      const source = state.data.sources?.[state.group] || (!state.editSource && sources[0]) || {};
      const articles = (state.data.articles?.[source.conversation_id] || []).filter(a => (a.product || '') === (source.product || ''));
      const actions = groupActions(source);
      const isSupport = source.mode === 'support' || actions.product_answer;
      const boundProject = item => state.projects?.find(project => project.id === item.project_id);
      const modeLabel = item => item.mode === 'support' ? '产品答疑与需求' : '项目待办';
      const sourceList = '<div class="feedback-split"><div class="feedback-pane feedback-inbox"><header class="feedback-pane-head"><h2>待办来源</h2>' +
        action('source-add', '添加反馈群') + '</header><div class="todo-scroll message-list-pane">' +
        (sources.length ? '<ul class="support-questions">' + sources.map(group =>
          '<li><button type="button" class="support-question message-row" data-feedback-action="source" data-value="' + esc(group.conversation_id) +
          '" aria-pressed="' + String(group.conversation_id === source.conversation_id) + '">' +
          messageRow(groupName(group), [boundProject(group)?.name, productScope(group)].filter(Boolean).join(' · ') || '钉钉群聊',
            '', '', [modeLabel(group)]) + '</button></li>').join('') + '</ul>' : '<p class="todo-empty">添加一个钉钉群，设置其项目和处理规则。</p>') +
        '</div></div>';
      const articleList = articles.length ? '<ul class="feedback-list">' + articles.map(article =>
        '<li><span>' + esc(article.title + (article.version ? ' · ' + article.version : '')) + '</span>' +
        action('original', '打开资料', article.url) + '</li>').join('') + '</ul>' : '<p class="meta">尚未登记资料。</p>';
      if (!state.editSource) {
        if (!source.conversation_id) return '<section class="settings-section settings-first-use"><h2>首次配置钉钉反馈</h2>' +
          '<p>先核对账号接收状态，再添加反馈群并选择归属项目。收到消息后，可核对并投递到助理。</p>' +
          action('check-account', '检查账号接收', '', 'primary') +
          '<p>' + action('source-add', '添加反馈群', '', 'subtle') + '</p></section>';
        const project = boundProject(source);
        const directory = project?.paths?.find(path => path.workspace_id === source.workspace_id);
        const enabledActions = Object.entries(streamActionLabels).filter(([key]) => actions[key]).map(([, label]) => label);
        return sourceList + '<section class="feedback-pane"><header class="feedback-pane-head"><h2>' + esc(groupName(source)) + '</h2>' +
          action('source-edit', '编辑', source.conversation_id) + '</header><div class="todo-scroll feedback-pane-body source-overview">' +
          '<dl class="source-fields"><div><dt>处理方式</dt><dd>' + modeLabel(source) + '</dd></div>' +
          '<div><dt>项目</dt><dd>' + esc(project?.name || (source.project_id ? (state.projects ? '项目暂不可用' : '正在读取项目…') : '未绑定')) + '</dd></div>' +
          '<div><dt>登记目录</dt><dd>' + esc(directory?.path || (source.workspace_id ? (state.projects ? '目录暂不可用' : '正在读取目录…') : '交接时选择')) + '</dd></div>' +
          (isSupport ? '<div><dt>产品范围</dt><dd>' + esc(productScope(source) || '未设置') + '</dd></div>' : '') +
          '</dl><section><h3>实时消息处理</h3><p class="message-row-states">' +
          (enabledActions.length ? enabledActions.map(label => '<span>' + esc(label) + '</span>').join('') : '未配置') + '</p></section>' +
          (isSupport ? '<section><h3>对外引用资料</h3>' + articleList + '</section>' : '') + '</div></section></div>';
      }
      return sourceList + '<section class="feedback-pane"><header class="feedback-pane-head"><h2>' + esc(source.conversation_id ? '编辑 ' + groupName(source) : '新增反馈群') +
        '</h2>' + action('source-cancel', '取消') + '<button class="btn primary" type="submit" form="feedback-source-form">保存反馈群</button></header>' +
        '<div class="todo-scroll feedback-pane-body"><form id="feedback-source-form" data-feedback-form="source" class="feedback-form">' +
        (source.conversation_id ? '<input type="hidden" name="conversation_id" value="' + esc(source.conversation_id) + '">' :
          picker.render('group') + '<p class="meta feedback-wide" data-picker-account></p>') +
        '<label class="field"><span>名称</span><input name="label" maxlength="160" value="' + esc(source.label || '') + '"></label>' +
        '<label class="field"><span>处理方式</span><select name="mode">' + option('project', '项目待办', source.mode || 'project') +
        option('support', '产品答疑与需求', source.mode) + '</select></label>' +
        '<fieldset class="feedback-wide"><legend>实时消息处理</legend>' + Object.entries(streamActionLabels).map(([key, label]) =>
          '<label><input type="checkbox" name="action_' + key + '"' + (actions[key] ? ' checked' : '') + '> ' + label + '</label>').join(' ') + '</fieldset>' +
        '<div class="feedback-form feedback-wide" data-product-scope' + (isSupport ? '' : ' hidden') + '>' +
        '<label class="field"><span>产品</span><input name="product" maxlength="120" value="' + esc(source.product || '') + '"></label>' +
        '<label class="field"><span>产品版本</span><input name="product_version" maxlength="48" value="' + esc(source.product_version || '') + '"></label></div>' +
        '<label class="field"><span>绑定项目</span><select name="project_id">' + projectOptions(source.project_id || '', '交接时选择项目') + '</select></label>' +
        '<label class="field"><span>绑定目录</span><select name="workspace_id">' +
        workspaceOptions(source.project_id || '', source.workspace_id || '') + '</select></label></form>' +
        (isSupport && source.conversation_id ? '<details class="support-knowledge"><summary>管理对外引用资料</summary>' +
          '<form class="feedback-form" data-feedback-form="knowledge"><input type="hidden" name="conversation_id" value="' + esc(state.group) + '">' +
          '<label class="field"><span>资料标题</span><input name="title" maxlength="120" required></label>' +
          '<label class="field"><span>适用版本</span><input name="version" maxlength="48" placeholder="通用资料可留空"></label>' +
          '<label class="field"><span>公开链接</span><input name="url" type="url" maxlength="400" required></label>' +
          '<label class="field feedback-wide"><span>公开资料摘录</span><textarea name="text" rows="3" maxlength="3000" required></textarea></label>' +
          '<button class="btn" type="submit">登记为可对外引用</button></form>' +
          articleList + '</details>' : '') +
        '</div></section></div>';
    }

    function renderCollect(sources) {
      return sources.length ? '<form data-feedback-form="collect" class="feedback-form"><label class="field"><span>反馈群</span><select name="conversation_id">' +
        sources.map(group => option(group.conversation_id, groupName(group), state.group)).join('') +
        '</select></label><label class="field"><span>回溯天数</span><input name="days" type="number" min="1" max="30" value="7" required></label>' +
        '<button class="btn" type="submit">采集 @我的反馈</button></form>' : action('configure', '设置待办来源');
    }

    function renderComposer(row) {
      if (!row || state.question !== row.id) return '';
      if (state.composer === 'work' && needsReview(row)) return renderWorkComposer(row);
      if (state.composer === 'reply' && needsReply(row)) return renderReplyComposer(row);
      return '';
    }

    function renderWorkComposer(row) {
      const source = state.data.sources?.[row.conversation_id];
      const project = source && source.organization_id === row.organization_id &&
        source.account_id === row.account_id ? source.project_id : '';
      return '<section class="message-composer"><header class="feedback-pane-head"><h3>投递到助理待办</h3>' +
        '<button class="btn primary" type="submit" form="feedback-confirm-form">核对并投递</button>' +
        action('close-composer', '关闭') + '</header><div class="feedback-pane-body">' +
        '<form id="feedback-confirm-form" data-feedback-form="confirm" class="feedback-form">' +
        '<input type="hidden" name="feedback_id" value="' + esc(row.id) + '">' +
        projectPicker.markup(project || '', '请选择所属项目') +
        '<label class="field"><span>办理方式</span><select name="kind">' +
        '<option value="human">本人办理</option><option value="ai">AI 办理</option>' +
        '<option value="mixed" selected>混合办理</option></select></label>' +
        '<label class="field"><span>截止时间（选填）</span><input type="datetime-local" name="due_at"></label>' +
        '<label class="field"><span>回访时间（选填）</span><input type="datetime-local" name="follow_up_at"></label>' +
        '<label class="field feedback-wide"><span>摘要</span><input name="summary" maxlength="1000" required value="' +
        esc(row.reply?.follow_up || row.title || '') + '"></label>' +
        '<p class="meta feedback-wide">仅提交摘要和消息引用。助理按已授权的规则处理，不会在此发送回复。</p>' +
        '</form></div></section>';
    }

    function renderReplyComposer(current) {
      const replyStatus = row => ({ sent: '已发送', unknown: '待核对发送结果', draft: '草稿', manual_review: '待人工处理', no_reply: '已收集建议' })[row.reply?.state] ||
        (row.reply_state === 'quoted_reply' ? '钉钉已回复' : '待回复');
      const editable = current && !['sent', 'unknown'].includes(current.reply?.state) && current.reply_state !== 'quoted_reply';
      const canAnalyze = editable && !['draft', 'no_reply'].includes(current.reply?.state);
      const canPromote = current && !current.archived && !current.work_item_id && !current.reply?.promoted;
      return '<section class="message-composer support-editor" aria-label="引用回复">' +
        '<header class="feedback-pane-head"><h3>审阅回复</h3><span class="meta">' + replyStatus(current) + '</span>' +
        (canAnalyze ? action('generate', current.reply?.state === 'manual_review' ? '重新分析' : '分析并拟稿', current.id, 'primary') : '') +
        (editable ? '<button class="btn" type="submit" form="feedback-reply-form">保存草稿</button>' : '') +
        (canPromote ? action('promote', '转为待办', current.id) :
          (current.reply?.promoted && !current.archived && !current.work_item_id ? action('review-pending', '继续转待办', current.id) : '')) +
        action('close-composer', '关闭') +
        '</header><div class="feedback-pane-body">' +
        '<p class="meta">' + esc(productScope(state.data.sources[current.conversation_id])) + '</p>' +
        (current.reply?.chat_draft ? '<h3>闲聊草稿</h3><p class="feedback-text">' + esc(current.reply.chat_draft) + '</p>' : '') +
        (current.reply?.follow_up ? '<h3>项目跟进</h3><p class="feedback-text">' + esc(current.reply.follow_up) + '</p>' : '') +
        (current.reply?.review_reason ? '<p class="feedback-review-reason">' + esc(current.reply.review_reason) + '</p>' : '') +
        (editable ?
          '<form id="feedback-reply-form" data-feedback-form="reply"><input type="hidden" name="feedback_id" value="' + esc(current.id) + '">' +
          '<label class="field"><span>回复草稿</span><textarea name="text" rows="6" maxlength="1500">' + esc(current.reply?.text || '') + '</textarea></label>' +
          '</form>' :
          '<p class="feedback-text">' + esc(current.reply?.text || current.reply_excerpt || '') + '</p>') +
        (current.reply?.references?.length ? '<section class="support-knowledge"><h3>答复依据</h3><ul class="feedback-list">' + current.reply.references.map(a =>
          '<li><div><strong>' + esc(a.title + (a.version ? ' · ' + a.version : '')) + '</strong><p class="feedback-text">' +
          esc(a.text) + '</p></div>' + action('original', '打开资料', a.url) + '</li>').join('') + '</ul></section>' : '') +
        (editable && current.reply?.state === 'draft' && current.sender_id ? '<details class="support-send"><summary>手动发送</summary>' +
          '<form data-feedback-form="send"><input type="hidden" name="feedback_id" value="' + esc(current.id) +
          '"><label><input type="checkbox" name="confirmed" required> 确认以当前钉钉账号回复原群</label>' +
          '<button class="btn" type="submit">发送已保存的引用回复</button></form></details>' : '') +
        '</div></section>';
    }

    function sourceTimes(refs) {
      return refs.filter(row => Number.isFinite(Date.parse(row.occurred_at)))
        .sort((a, b) => Date.parse(a.occurred_at) - Date.parse(b.occurred_at));
    }

    function renderItemTimeline(item, refs, logs) {
      const events = [];
      const entries = new Map((logs?.entries || []).map(entry => [entry.entry_id, entry]));
      const changes = item.status_history || [];
      const add = (at, title, detail = '', entry = null) => {
        events.push({at, title, detail, entry, order: events.length});
      };
      const firstSource = sourceTimes(refs)[0];
      if (firstSource) add(firstSource.occurred_at, '需求提出', conversation(firstSource));
      if (item.created_at) add(item.created_at, '创建工作项');
      for (const change of changes) {
        const label = {todo: '重新打开', in_progress: ['waiting', 'blocked'].includes(change.previous_status) ? '继续处理' : '开始处理',
          blocked: '记录受阻', waiting: '记录受阻',
          done: '完成工作', cancelled: '标为无需处理'}[change.status];
        if (!label) continue;
        const entry = entries.get(change.entry_id);
        if (entry) entries.delete(change.entry_id);
        const details = [entry?.summary || change.reason, change.related_person && '关联人 ' + change.related_person,
          change.resume_condition && '恢复条件 ' + change.resume_condition, change.follow_up_date && '跟进 ' + change.follow_up_date];
        add(change.at, label, details.filter(Boolean).join('\n'), entry);
      }
      if (item.completed_at && !changes.some(change => change.status === 'done')) add(item.completed_at, '完成工作');
      for (const entry of entries.values()) add(entry.created_at || entry.date, '记录进展', entry.summary, entry);
      const time = event => Date.parse(event.at) || 0;
      events.sort((a, b) => time(b) - time(a) || b.order - a.order);
      const eventList = rows => '<ol>' + rows.map(event => '<li><time class="meta" datetime="' + esc(event.at) + '">' + esc(workTime(event.at)) +
          '</time><div><strong>' + esc(event.title) + '</strong>' +
          (event.detail ? '<p class="feedback-text">' + esc(event.detail) + '</p>' : '') +
          (event.entry ? action('open-item-log', '查看日志', JSON.stringify([event.entry.date, event.entry.entry_id]), 'subtle') : '') +
          '</div></li>').join('') + '</ol>';
      const older = events.slice(3);
      return '<section class="item-timeline" data-item-background="logs"><h3>动作时间线</h3>' +
        (events.length ? eventList(events.slice(0, 3)) : logs && !logs.error ? '<p class="meta">暂无动作记录</p>' : '') +
        (older.length ? '<details><summary>更早的记录（' + older.length + '）</summary>' + eventList(older) + '</details>' : '') +
        (logs?.error ? '<p class="meta">关联日志读取失败，请刷新重试。</p>' : !logs ? '<p class="meta">正在读取关联日志…</p>' : '') + '</section>';
    }

    function renderItem(item) {
      const refs = (state.data?.feedback || []).filter(row => row.work_item_id === item.id);
      const firstSource = sourceTimes(refs)[0];
      const meta = [projectPicker.label(item.project_id) || item.project, kinds[item.feedback_kind], item.priority,
        item.scheduled_for && '计划处理 ' + item.scheduled_for, item.due_date && '截止 ' + item.due_date,
      ].filter(Boolean);
      const mission = state.mission?.itemId === item.id ? state.mission : null;
      const linked = Boolean(mission?.mission_id);
      const closed = ['done', 'cancelled'].includes(item.status);
      const blocked = ['waiting', 'blocked'].includes(item.status);
      const recentStatus = (item.status_history || []).at(-1);
      const result = linked
        ? '<div class="todo-mission-status"><strong>Mission</strong> · ' +
          esc(missionStatuses[mission.status] || mission.status) + '</div>'
        : (mission?.unavailable ? '<p class="meta">暂时读不到 Mission 状态 · ' + esc(mission.unavailable) + '</p>' : '');
      const deliveries = mission?.verified_deliveries ?? [];
      const logs = state.logs?.itemId === item.id ? state.logs : null;
      const missing = !closed && item.feedback_missing?.length
        ? '<section class="todo-attention"><h3>待确认</h3><ul>' +
          item.feedback_missing.map(row => '<li>' + esc(row) + '</li>').join('') + '</ul></section>' : '';
      const blocker = blocked
        ? '<section class="todo-attention"><h3>受阻原因</h3><p class="feedback-text">' + esc(item.waiting_for || '尚未记录') + '</p>' +
          (item.waiting_on ? '<p class="meta">关联人 ' + esc(item.waiting_on) + '</p>' : '') +
          (item.resume_condition ? '<p class="meta">恢复条件 ' + esc(item.resume_condition) + '</p>' : '') +
          (item.follow_up_date ? '<p class="meta">跟进日期 ' + esc(item.follow_up_date) + '</p>' : '') + '</section>' : '';
      return '<article id="feedback-work-item" class="todo-detail" aria-labelledby="todo-detail-title">' +
        '<header class="todo-detail-head">' + action('back', '返回工作项', '', 'todo-back') +
        '<h2 id="todo-detail-title" tabindex="-1" title="' + esc(item.title) + '">' + esc(item.title) +
        '</h2><div class="todo-detail-meta"><span class="todo-state" data-status="' + esc(item.status) + '">' +
        esc(statuses[item.status] || item.status) + '</span>' +
        (meta.length ? '<span class="meta">' + esc(meta.join(' · ')) + '</span>' : '') +
        '<span class="item-source-time" data-item-background="source-time"' + (firstSource ? '' : ' hidden') + '>' +
        (firstSource ? action(firstSource.stream_origin ? 'stream-source' : 'stored-source',
          '需求来源 <time datetime="' + esc(firstSource.occurred_at) + '">' + esc(workTime(firstSource.occurred_at)) + '</time>',
          firstSource.id, 'item-source-link') : '') + '</span></div>' +
        '<div class="todo-detail-actions"><div class="todo-work-actions">' +
        action('owner-contact', '在助理中核对', item.id) +
        '<div data-item-background="agent-actions">' +
        (linked ? action('mission-open', '打开原 Mission', item.id) : '') +
        action('mission-refresh', '核对关联任务', item.id) +
        '</div></div></div></header><div class="todo-scroll todo-detail-body">' +
        '<p class="meta">本机历史文件只读保留，不代表当前账号的待办。助理仅按原始引用核对，不会复制内容或重新派工。</p>' +
        blocker + missing +
        (item.status === 'cancelled' && recentStatus?.reason ? '<section><h3>无需处理原因</h3><p class="feedback-text">' + esc(recentStatus.reason) + '</p></section>' : '') +
        (item.notes ? '<section><h3>任务说明</h3><p class="feedback-text">' + esc(item.notes) + '</p></section>' : '') +
        (item.result_paths?.length ? '<section class="todo-deliverables"><h3>成果文件</h3><ul>' +
          item.result_paths.map(path => '<li>' +
            action('open-work-result', esc(path.split(/[\\/]/).at(-1)), path) + '</li>').join('') + '</ul></section>' : '') +
        '<div data-item-background="mission-status">' + result + '</div>' +
        '<section class="todo-result" data-item-background="deliveries"' + (deliveries.length ? '' : ' hidden') +
        '><h3>验收结果</h3><ul>' + deliveries.map(delivery =>
          '<li><span>' + esc(delivery.title) + '</span><span class="meta">' + esc(delivery.evidence_count) +
          ' 条证据</span></li>').join('') + '</ul></section>' +
        (item.feedback_priority_reason ? '<section><h3>优先级依据</h3><p class="feedback-text">' + esc(item.feedback_priority_reason) + '</p></section>' : '') +
        '<section class="feedback-originals" data-item-background="sources"' + (refs.length ? '' : ' hidden') +
        '><h3>消息来源</h3>' + refs.map(row => message(row)).join('') + '</section>' +
        renderItemTimeline(item, refs, logs) +
        '</div></article>';
    }

    function render() {
      const oldTimeline = panel.querySelector('.im-timeline');
      const scroll = oldTimeline?.scrollTop;
      const oldTarget = oldTimeline?.querySelector('[data-inbox-target]')?.dataset.threadMessage;
      const previousConversation = panel.querySelector('[data-feedback-action="inbox-conversation"][aria-current="true"]')?.dataset.value;
      nav.forEach(button => {
        const active = button.dataset.feedbackTab === state.tab ||
          (button.dataset.feedbackTab === 'queue' && inboxTabs.includes(state.tab));
        button.classList.toggle('active', active);
        button.setAttribute('aria-pressed', String(active));
      });
      const workItems = state.tab === 'items';
      const inInbox = inboxTabs.includes(state.tab);
      if (!document.getElementById('plan-view').hidden) {
        const search = document.getElementById('search');
        const label = inInbox ? '筛选消息' : '筛选工作项';
        search.placeholder = label + '…';
        search.setAttribute('aria-label', label);
        search.value = inInbox ? state.inboxQuery : itemSearch();
        document.getElementById('search-box').title = label;
        document.getElementById('search-box').hidden = !(workItems || inInbox);
      }
      plan.dataset.section = state.tab;
      plan.classList.toggle('todo-detail-open', workItems && state.detailOpen);
      list.hidden = !workItems;
      panel.setAttribute('aria-label', workItems ? '工作项详情' : nav.find(button => button.dataset.feedbackTab === state.tab)?.textContent || '钉钉反馈');
      list.querySelectorAll('[data-plan-item-details]').forEach(row => {
        row.setAttribute('aria-current', String(row.dataset.planItemDetails === state.item));
      });
      const hiddenSources = workItems && cachedItems()?.some(item => !visible(item));
      const unavailable = state.data?.unavailable || (hiddenSources ? '部分历史记录的来源未能核对，已隐藏。' : '');
      const statusLine = '<p class="feedback-status" role="status"></p>' +
        (unavailable ? '<p role="status" class="meta">' + esc(unavailable) + '</p>' : '');
      const selectedItem = workItem(state.item);
      if (workItems) {
        panel.innerHTML = statusLine + (selectedItem ? renderItem(selectedItem) :
          '<p class="todo-empty">' + (!cachedItems() ? '正在读取工作项…' :
            items().length ? '选择一条历史记录查看详情' : hiddenSources ? '请先核对历史来源。' : '暂无本机历史记录') + '</p>');
      } else {
        const subnav = isSettings(state.tab) ? '<nav class="settings-navigation" aria-label="设置分区">' +
          settingsTabs.map(([key, label]) => '<button type="button" data-feedback-action="subview" data-value="' + key + '"' +
            (key === state.tab ? ' aria-current="page"' : '') + '>' + label + '</button>').join('') +
          '</nav><label class="settings-section-picker"><span>设置分区</span><select aria-label="设置分区" data-settings-route="true">' +
          settingsTabs.map(([key, label]) => option(key, label, state.tab)).join('') + '</select></label>' : '';
        const body = state.tab === 'settings-live' ? live.render({ settings: true, matches: matchesInbox }) :
          state.tab === 'settings-ai' ? live.response.renderDecision() :
          state.tab === 'history' ? renderHistory() :
          inInbox ? live.render({ matches: matchesInbox, queue: state.tab !== 'live', filter: state.tab }) :
          state.tab === 'maintenance' ? '<section class="settings-section"><h2>数据与维护</h2><p>工作台备份包含本机日志、报表、配置、计划、工作项和项目登记。Agent 账号、接收授权与发送回执由 Agent 管理，不包含在工作台备份中。</p>' +
            action('maintenance', '打开备份与维护') + renderStorage() + '</section>' :
          !state.data ? '<p class="todo-empty">正在读取…</p>' :
          state.tab === 'sources' ? renderSources() : '';
        const draftNotice = isSettings(state.tab) ? '<div class="settings-draft-notice" hidden><span role="status">当前设置有未保存的更改。保存后可继续切换。</span>' +
          action('discard-settings-draft', '放弃更改') + '</div>' : '';
        panel.innerHTML = isSettings(state.tab)
          ? '<div class="settings-layout">' + subnav + '<div class="settings-content">' + statusLine + draftNotice + body + '</div></div>'
          : statusLine + (inInbox ? renderInboxNavigation() : '') + body;
        const liveConfig = panel.querySelector('#feedback-live-config');
        if (liveConfig) live.updateConfig(liveConfig, true);
        if (inInbox) {
          const timeline = panel.querySelector('.im-timeline');
          const target = timeline?.querySelector('[data-inbox-target]');
          const activeConversation = panel.querySelector('[data-feedback-action="inbox-conversation"][aria-current="true"]')?.dataset.value;
          if (target && (activeConversation !== previousConversation || oldTarget !== target.dataset.threadMessage)) {
            target.scrollIntoView({ block: 'nearest' });
          } else if (timeline && scroll !== undefined) timeline.scrollTop = scroll;
        }
      }
      restoreDrafts();
      syncBusy();
    }

    function renderStorage() {
      if (!storeInfo) return '<p class="meta">正在核对工作项与反馈…</p>';
      const { format, items, messages, linked, decisions, replies, bytes, backup } = storeInfo;
      const sql = format === 'sqlite';
      if ((!sql && format !== 'json') || ![items, messages, linked, decisions, replies, bytes].every(Number.isSafeInteger)) return '<p class="feedback-error">存储信息不可用。</p>';
      const heading = sql ? '退回 JSON' : '迁移到 SQLite';
      const size = bytes && bytes < 104858 ? '不足 0.1' : (bytes / 1048576).toFixed(1);
      return '<section class="storage-status"><h3>工作项与消息存储</h3><p><strong>' +
        (sql ? 'SQLite' : 'JSON') + '</strong> · ' + size + ' MiB · ' + items + ' 项任务 · ' + messages + ' 条消息</p>' +
        '<p class="meta">' + linked + ' 条已关联 · ' + decisions + ' 条处置记录 · ' + replies + ' 条回复记录</p>' +
        '<p>' + (sql ? '退回时保留迁移后新增的任务、消息和处置。' :
          '消息较多时，使用 SQLite 可以按页读取，单条更新也无需重写全部历史。') + '转换前自动备份整库，完成后核对数据。不会删除消息。</p>' +
        '<p class="meta">如需使用旧版插件，请先退回 JSON。备份包可跨格式恢复。</p>' +
        (backup ? '<p class="meta">本次安全备份保存在 ' + esc(backup) + '</p>' : '') +
        (bytes ? '<div class="storage-actions">' + (storageArmed
          ? action('storage-apply', '确认' + heading, '', 'primary') + action('storage-cancel', '取消')
          : action('storage-preview', heading)) + '</div>' : '<p>保存第一项工作后可转换。</p>') +
        '</section>';
    }

    async function loadStorage() {
      const request = navigation;
      storageArmed = false;
      storeInfo = null;
      render();
      try {
        const data = await call('list', { view: 'storage' });
        if (request !== navigation || state.tab !== 'maintenance') return;
        storeInfo = data;
        render();
      } catch (error) {
        if (request === navigation) {
          panel.querySelector('.settings-section .meta')?.remove();
          status(String(error?.message || error), true);
        }
      }
    }

    function renderHistory() {
      if (!state.data) return '<p class="todo-empty">正在查找历史候选…</p>';
      const rows = state.data.feedback || [];
      const options = rows.map(row => {
        const editing = drafts.has('confirm:' + queue.identity(row));
        return '<li>' + (editing ? '<span class="meta">有草稿</span>' :
          '<input type="checkbox" id="history-' + esc(row.id) + '" data-history-id="' + esc(row.id) + '">') +
          '<label for="history-' + esc(row.id) + '"><strong>' +
          esc(row.private_material ? '私聊待确认 · 未保存摘录' : row.text) + '</strong><small>' +
          esc([workTime(row.occurred_at), row.private_material ? '' : conversation(row)].filter(Boolean).join(' · ')) +
          '</small></label>' +
          (row.stream_origin ? action('stream-source', '查看原文', row.id, 'subtle') : '') + '</li>';
      }).join('');
      return '<section class="history-review"><header><h2>历史候选</h2>' +
        '<p>仅显示未关联任务的空白私聊占位和明确回执。勾选后可移出待整理，原记录仍保留。</p>' +
        (rows.length ? '<div class="storage-actions"><label><input type="checkbox" data-history-all> 全选本页可整理项</label>' +
          action('dismiss-history', '标为无需行动（0）', '', 'primary') + '</div>' : '') +
        '</header><div class="todo-scroll"><ul>' + options + '</ul>' +
        (rows.length ? '' : '<p class="todo-empty">当前范围没有需要整理的历史候选。</p>') + '</div></section>';
    }

    function renderInboxNavigation() {
      const counts = state.data?.counts;
      const filtered = state.tab !== 'live';
      const tab = (value, label, active) => '<button class="btn subtle" type="button" data-feedback-action="subview" data-value="' +
        value + '" aria-pressed="' + String(active) + '">' + label + '</button>';
      const count = key => Number.isInteger(counts?.[key]) ? ' ' + counts[key] + (counts.partial && ['queue','replies'].includes(key) ? '+' : '') : '';
      const mib = (state.data?.storage_bytes || 0) / 1048576;
      const storage = state.data && (!filtered || mib >= 50)
        ? '<span class="meta" title="本地工作项与消息文件大小，包含已处理记录">本地数据 ' +
          (mib > 0 && mib < 0.1 ? '不足 0.1' : mib.toFixed(1)) + ' MiB' +
          (mib >= 50 ? ' · 已达到 50 MiB，建议备份后检查接收范围' : '') + '</span>' : '';
      const paging = cursors.length > 1 || state.data?.next_cursor || storage ? '<div class="inbox-paging">' +
        (cursors.length > 1 ? action('inbox-prev', '上一页') : '') + '<span>第 ' + cursors.length + ' 页</span>' + storage +
        (state.data?.next_cursor ? action('inbox-next', '下一页') : '') + '</div>' : '';
      const notice = undo ? '<div class="inbox-undo" role="status">' + undo.text + action('undo-triage', '撤销') + '</div>' : '';
      const collect = state.tab === 'live' && state.data ? '<details class="history-collect"><summary class="btn subtle">补采历史</summary>' +
        '<div>' + renderCollect(Object.values(state.data.sources || {})) + '</div></details>' : '';
      return '<div class="inbox-toolbar"><nav class="inbox-filters" aria-label="钉钉反馈视图">' +
        tab('queue', '待处理' + count('queue'), state.tab === 'queue') +
        tab('live', '消息记录', !filtered) + '</nav>' +
        (filtered ? '<nav class="inbox-filters queue-filters" aria-label="处理方式">' +
          tab('pending', '待整理' + count('pending'), state.tab === 'pending') +
          tab('replies', '审阅回复' + count('replies'), state.tab === 'replies') +
          tab('later', '稍后' + count('later'), state.tab === 'later') +
          tab('history', '历史整理' + count('history'), state.tab === 'history') + '</nav>' : collect) + '</div>' + notice + paging;
    }

    function syncBusy() {
      panel.setAttribute('aria-busy', String(state.busy));
      panel.querySelectorAll('button, input, select, textarea').forEach(control => {
        control.disabled = state.busy;
      });
    }

    function status(text, error = false) {
      const node = panel.querySelector('.feedback-status');
      if (node) {
        node.textContent = text;
        node.classList.toggle('feedback-error', error);
      }
    }

    async function run(operation, progress = '') {
      if (state.busy) return;
      state.busy = true;
      syncBusy();
      status(progress);
      try { await operation(); }
      catch (error) { status(String(error?.message || error), true); }
      finally {
        state.busy = false;
        syncBusy();
        const next = state.pendingNavigation;
        state.pendingNavigation = null;
        if (next) void load(next.tab, next.id, next.refresh);
      }
    }

    function refreshItemRegions(id, ...regions) {
      const item = workItem(id);
      if (!item) return;
      const template = document.createElement('template');
      template.innerHTML = renderItem(item);
      for (const region of regions) {
        const selector = '[data-item-background="' + region + '"]';
        const current = panel.querySelector(selector);
        const next = template.content.querySelector(selector);
        if (!current || !next || current.outerHTML === next.outerHTML) continue;
        const focused = current.contains(document.activeElement) && document.activeElement;
        if (region === 'logs' && current.querySelector('details')?.open && next.querySelector('details')) {
          next.querySelector('details').open = true;
        }
        current.replaceWith(next);
        if (focused) {
          const replacement = focused.tagName === 'SUMMARY' ? next.querySelector('summary') :
            [...next.querySelectorAll('[data-feedback-action]')].find(button =>
              button.dataset.feedbackAction === focused.dataset.feedbackAction && button.dataset.value === focused.dataset.value);
          (replacement || next.closest('details')?.querySelector('summary') ||
            panel.querySelector('#todo-detail-title'))?.focus({ preventScroll: true });
        }
      }
    }

    function syncItems() {
      if (state.tab !== 'items') return;
      const visible = visibleWorkItems();
      const previous = state.item;
      if (!visible.some(item => item.id === previous)) {
        state.item = visible[0]?.id || '';
        state.detailOpen = false;
      }
      renderPlanItems(visible);
      if (previous !== state.item) void load('items');
    }

    async function load(tab = state.tab, id, refresh = false) {
      if (state.busy) {
        state.pendingNavigation = { tab, id, refresh };
        return;
      }
      clearTimeout(detailTimer);
      if (refresh) undo = null;
      const request = ++navigation;
      const previousTab = state.tab;
      const sameTab = tab === previousTab;
      clearTimeout(searchTimer);
      if (!sameTab || refresh) {
        cursors = [''];
        state.composer = '';
        live.selectConversation('');
      }
      if (refresh && !isSettings(tab)) {
        feedbackRead = null;
        state.data = null;
        state.logs = null;
        state.mission = null;
        onFeedbackRead?.();
      }
      if (isSettings(tab)) {
        if (!isSettings(state.tab)) previousWorkTab = state.tab;
        lastSettingsTab = tab;
      }
      state.tab = tab;
      if (!sameTab || (inboxTabs.includes(tab) && JSON.stringify(pageInput()) !== pageKey)) {
        state.data = null;
        pageKey = '';
      }
      if (id) {
        state.item = id;
        state.detailOpen = true;
      }
      if (!refresh || !sameTab || !isSettings(tab)) render();
      const current = () => request === navigation && state.tab === tab && !state.busy;
      const errors = [];
      const reportErrors = () => {
        if (current() && errors.length) status('来源不可用 · ' + errors.join('、'), true);
      };
      const loadingError = error => {
        errors.push(String(error?.message || error));
        reportErrors();
      };
      if (tab === 'maintenance') return loadStorage();
      if (tab === 'settings-ai') {
        await live.response.loadDecision();
        if (current() && !settingsDraft) {
          render();
          focusSettingsSection();
        }
        return;
      }
      if (tab === 'items') {
        const alreadyVisible = workItem(state.item);
        if (id && alreadyVisible) {
          revealWorkItem(alreadyVisible);
          document.getElementById('todo-detail-title')?.focus({ preventScroll: true });
        }
        try {
          if (!cachedItems() || refresh) await readItems(refresh);
          if (!current()) return;
          if (!sameTab || refresh || !state.data) {
            const ids = (cachedItems() || []).flatMap(item => item.feedback_ids || []);
            const data = await queue.references(invoke, ids, current);
            if (!current()) return;
            state.data = data;
          }
          const selected = workItem(id);
          if (selected && !alreadyVisible) revealWorkItem(selected);
          const filtered = visibleWorkItems();
          if (!filtered.some(item => item.id === state.item)) state.item = filtered[0]?.id || '';
          renderPlanItems(filtered);
          const active = workItem(state.item);
          if (!editing()) render();
          if (id && !alreadyVisible && selected) {
            document.getElementById('todo-detail-title')?.focus({ preventScroll: true });
          }
          if (id && !selected) status('历史来源不可用或记录不存在，请核对原账号。', true);
          reportErrors();
          if (!active) return;
          detailTimer = setTimeout(() => {
            if (!current()) return;
            const isSelected = () => current() && state.item === active.id;
            if (refresh || state.logs?.itemId !== active.id) {
              void readItemLog(active.id, isSelected).then(() => {
                if (isSelected()) refreshItemRegions(active.id, 'logs');
              });
            }
            if (refresh || state.mission?.itemId !== active.id) {
              void readMission(active.id, isSelected).then(() => {
                if (isSelected()) refreshItemRegions(active.id, 'mission-status', 'agent-actions', 'deliveries');
              });
            }
          }, 120);
        } catch (error) {
          loadingError(error);
        }
        return;
      }
      const showLoaded = () => {
        if (current() && !editing() && !settingsDraft) {
          const key = document.activeElement?.dataset.feedbackAction === 'subview' ? document.activeElement.dataset.value : '';
          render();
          if (key) [...panel.querySelectorAll('[data-feedback-action="subview"]')]
            .find(button => button.dataset.value === key)?.focus({ preventScroll: true });
        }
      };
      if (inboxTabs.includes(tab)) {
        if (refresh || !live.loaded() || !inboxTabs.includes(previousTab)) await live.refresh().catch(loadingError);
        if (!current()) return;
        await readFeedback(true).then(showLoaded).catch(loadingError);
        reportErrors();
        return;
      }
      const reads = [readFeedback(refresh || !sameTab).then(showLoaded).catch(loadingError)];
      if (tab === 'settings-live') reads.push(live.refresh({ settings: true }).then(showLoaded).catch(loadingError));
      if (isSettings(tab)) {
        reads.push(readProjects(refresh).then(showLoaded).catch(loadingError));
      }
      await Promise.all(reads);
      reportErrors();
    }

    function focusSettingsSection() {
      const current = panel.querySelector('.settings-navigation [aria-current="page"]');
      const compact = panel.querySelector('[data-settings-route]');
      (current?.getClientRects().length ? current : compact)?.focus({ preventScroll: true });
    }

    function refreshReceipt(id, request, current) {
      void request.then(() => {
        if (!current() || state.busy) return;
        const receipt = panel.querySelector('[data-live-receipt]');
        if (receipt) receipt.innerHTML = live.selectedReceipt(id);
      });
    }

    function openComposer(id, mode) {
      state.question = id;
      state.composer = mode;
      live.focusFeedback(id);
      render();
      const composer = panel.querySelector('.message-composer');
      composer?.scrollIntoView({ block: 'nearest' });
      composer?.querySelector('textarea, input:not([type="hidden"]), button')?.focus({ preventScroll: true });
      if (mode === 'work') void readProjects(true).catch(e => status(String(e.message || e),true));
    }

    async function readItemLog(id, current = () => true) {
      let logs;
      try {
        const result = await invoke('work-log.entry.list', { work_item_id: id, limit: 100 });
        logs = { itemId: id, entries: result.entries || [] };
      } catch {
        logs = { itemId: id, error: true };
      }
      if (current()) state.logs = logs;
    }

    async function readMission(id, current = () => true) {
      let mission;
      try {
        const result = await invoke('host.work-item.handoff.v1', {operation:'read_mission',work_item_id:id});
        if (!result?.mission_id || !Array.isArray(result.verified_deliveries)) throw new Error('任务回执不完整');
        mission = {itemId:id, ...result};
      } catch (error) {
        mission = {itemId:id, unavailable:String(error?.message || error)};
      }
      if (current()) state.mission = mission;
    }

    nav.forEach(button => button.addEventListener('click', () => {
      if (!confirmSettingsNavigation()) return;
      state.composer = '';
      live.selectConversation('');
      void load(button.dataset.feedbackTab, undefined, true);
    }));

    // A draft can follow a message across pages, but cannot cross accounts.
    // Only editable fields are restored. Never replay a send confirmation.
    function draftKey(form) {
      const kind = form?.dataset.feedbackForm;
      if (!['confirm','reply'].includes(kind)) return '';
      const row = state.data?.feedback?.find(r => r.id === form.elements.feedback_id.value);
      return row ? kind + ':' + queue.identity(row) : '';
    }

    function discardDraft(form) {
      if (drafts.delete(draftKey(form))) onDraftChanged?.();
      if (form === draftForm) draftForm = null;
    }

    function restoreDrafts() {
      panel.querySelectorAll('form[data-feedback-form]').forEach(form => {
        const draft = drafts.get(draftKey(form));
        if (!draft) return;
        for (const [name, value] of Object.entries(draft.fields)) {
          const field = form.elements.namedItem(name);
          if (field && field.type !== 'hidden') field.value = value;
        }
        const close = form.closest('.message-composer')?.querySelector('[data-feedback-action="close-composer"]');
        if (close) close.textContent = '放弃草稿';
      });
    }

    function trackEdit(input) {
      if (!input.form || input.name === 'response_route') return;
      draftForm = input.form;
      const key = draftKey(draftForm);
      if (key && input.name && input.type !== 'hidden') {
        const draft = drafts.get(key) || { fields: {} };
        draft.fields[input.name] = input.value;
        drafts.set(key, draft);
        const close = draftForm.closest('.message-composer')?.querySelector('[data-feedback-action="close-composer"]');
        if (close) close.textContent = '放弃草稿';
        onDraftChanged?.();
      }
      if (isSettings(state.tab) && input.name && input.name !== 'message') {
        markSettingsDraft(input.form.dataset.feedbackForm || '');
      }
    }
    panel.addEventListener('input', event => trackEdit(event.target));
    panel.addEventListener('change', event => {
      const input = event.target;
      trackEdit(input);
      if (input.matches('[data-history-all], [data-history-id]')) {
        const all = panel.querySelector('[data-history-all]');
        const choices = [...panel.querySelectorAll('[data-history-id]')];
        if (input === all) choices.forEach(box => { box.checked = all.checked; });
        const count = choices.filter(box => box.checked).length;
        all.indeterminate = count > 0 && count < choices.length;
        all.checked = count > 0 && count === choices.length;
        panel.querySelector('[data-feedback-action="dismiss-history"]').textContent = '标为无需行动（' + count + '）';
        return;
      }
      if (input.dataset.settingsRoute) {
        if (!confirmSettingsNavigation()) {
          input.value = state.tab;
          return;
        }
        state.composer = '';
        live.selectConversation('');
        const tab = input.value;
        void load(tab).then(() => { if (state.tab === tab) focusSettingsSection(); });
      } else if (input.dataset.liveSettingsRoute) {
        if (!confirmSettingsNavigation()) {
          input.value = live.settingsRoute();
          return;
        }
        const [name, value] = JSON.parse(input.value);
        void run(async () => {
          const message = await live.act(name, value, name === 'live-account-mentions-on' && panel.querySelector('[data-response-model]')?.checked);
          render();
          if (message) status(message);
        }).then(() => panel.querySelector('[data-live-settings-route]')?.focus());
      } else if (input.name === 'mode' && input.form?.dataset.feedbackForm === 'source') {
        input.form.querySelector('[data-product-scope]').hidden = input.value !== 'support' && !input.form.elements.action_product_answer.checked;
      } else if (input.name === 'action_product_answer') {
        input.form.querySelector('[data-product-scope]').hidden = !input.checked && input.form.elements.mode.value !== 'support';
      } else if (input.form?.dataset.feedbackForm === 'live-config' &&
          ['kind', 'conversation_id', 'group_audience'].includes(input.name)) {
        live.updateConfig(input.form, input.name !== 'group_audience');
      } else if (input.name === 'conversation_id' && input.form?.dataset.feedbackForm === 'stream-workflow') {
        input.form.querySelector('[data-workflow-senders]').innerHTML = live.senderOptions(input.value);
      } else if (input.name === 'project_id' && input.form?.dataset.feedbackForm === 'stream-workflow') {
        input.form.elements.workspace_id.innerHTML = live.workspaceOptions(input.value);
      } else if (input.name === 'response_route' && input.form?.dataset.feedbackForm === 'live-response') {
        if (!confirmSettingsNavigation()) {
          input.value = live.response.state.route;
          return;
        }
        void run(async () => {
          await live.response.choose(input.value);
          render();
          panel.querySelector('[name="response_route"]')?.focus();
        });
      } else if (input.name === 'project_id' && input.form?.dataset.feedbackForm === 'source') {
        input.form.querySelector('[name="workspace_id"]').innerHTML = workspaceOptions(input.value);
      }
    });
    panel.addEventListener('click', event => {
      const pick = event.target.closest('[data-picker-action]');
      if (pick) {
        return void run(() => picker.act(pick.closest('[data-dingtalk-picker]'), pick.dataset.pickerAction));
      }
      const button = event.target.closest('[data-feedback-action]');
      if (!button) return;
      const { feedbackAction: name, value } = button.dataset;
      const menu = button.closest('.todo-work-more');
      if (menu) {
        menu.open = false;
        menu.querySelector('summary').focus({ preventScroll: true });
      }
      if (name === 'storage-preview' || name === 'storage-cancel') {
        storageArmed = name === 'storage-preview';
        render();
        panel.querySelector('.storage-actions button')?.focus();
        return;
      }
      if (name === 'storage-apply' && storageArmed && storeInfo) return void run(async () => {
        storageArmed = false;
        const operation = storeInfo.format === 'sqlite' ? 'rollback' : 'migrate';
        try {
          storeInfo = await call('storage', { operation, revision: storeInfo.revision, confirmed: true });
          render();
          status('备份和转换完成，任务、消息、关联与处置记录已核对。');
        } catch (error) {
          await loadStorage();
          throw error;
        }
      }, '正在备份并核对数据，请稍候…');
      if (name === 'inbox-next' || name === 'inbox-prev') {
        if (name === 'inbox-next' && state.data?.next_cursor) cursors.push(state.data.next_cursor);
        else if (name === 'inbox-prev' && cursors.length > 1) cursors.pop();
        else return;
        state.composer = '';
        live.selectConversation('');
        return void load(state.tab);
      }
      if (['dismiss-feedback','later-feedback','restore-feedback','dismiss-history','undo-triage'].includes(name)) {
        if (name === 'undo-triage' && !undo) return;
        const ids = name === 'undo-triage' ? undo.ids : name === 'dismiss-history'
          ? [...panel.querySelectorAll('[data-history-id]:checked')].map(box => box.dataset.historyId) : [value];
        if (!ids.length) return status('请先勾选需要整理的消息。');
        const operation = name === 'dismiss-history' ? 'dismiss_history' : name === 'later-feedback' ? 'snooze' : ['restore-feedback', 'undo-triage'].includes(name) ? 'restore' : 'dismiss';
        return void run(async () => {
          const originals = name === 'undo-triage' ? undo.originals : state.data.feedback
            .filter(r => ids.includes(r.id)).map(({id, account_id, organization_id, stream_origin}) => ({id, account_id, organization_id, stream_origin}));
          await queue.checkOwnership(invoke, ids, originals);
          const tomorrow = new Date();
          tomorrow.setDate(tomorrow.getDate() + 1);
          await call('triage', { operation, feedback_ids: ids,
            ...(operation === 'snooze' ? { date: tomorrow.toLocaleDateString('sv-SE') } : {}) });
          undo = operation === 'restore' ? null : { ids, originals, text: operation === 'snooze' ? '已移至稍后，明天回到待整理。' : ids.length + ' 条消息已标为无需行动。' };
          state.composer = '';
          await read();
          render();
          if (!undo) status('已恢复到待整理。');
        });
      }
      if (name === 'subview') {
        if (value === state.tab || !confirmSettingsNavigation()) return;
        state.composer = '';
        live.selectConversation('');
        return void load(value).then(() => { if (state.tab === value && isSettings(value)) focusSettingsSection(); });
      }
      if (name === 'discard-settings-draft') {
        return void run(async () => {
          if (settingsDraft === 'live-response') await live.response.choose(live.response.state.route);
          else if (settingsDraft === 'decision-settings') await live.response.loadDecision();
          state.editSource = false;
          draftForm = null;
          markSettingsDraft('');
          render();
            focusSettingsSection();
        });
      }
      if (name === 'review-reply') {
        return openComposer(value, 'reply');
      }
      if (name === 'open-item-log') return void run(async () => {
        const [date, entryId] = JSON.parse(value);
        await openLog(date, entryId);
      });
      if (name === 'live-response-add' || name === 'live-response-remove') {
        const data = new FormData(button.closest('form'));
        return void run(() => {
          live.response.changeRules(data, value);
          markSettingsDraft('live-response');
          render();
          const index = live.response.state.policy.rules.length - 1;
          if (name === 'live-response-add') panel.querySelector('[name="title_' + index + '"]')?.focus();
        });
      }
      if (name === 'stream-source') return void run(async () => {
        const origin = state.data.feedback.find(row => row.id === value)?.stream_origin;
        if (!origin) throw new Error('找不到实时收件箱来源。');
        await live.openSource(origin);
        state.inboxQuery = '';
        state.composer = '';
        state.tab = 'live';
        cursors = [''];
        await readFeedback(true);
        await ensureRow(value);
        render();
      });
      if (name === 'stored-source') return void run(async () => {
        state.inboxQuery = '';
        state.composer = '';
        state.tab = 'live';
        cursors = [''];
        await readFeedback(true);
        await ensureRow(value);
        live.focusFeedback(value);
        render();
      });
      if (name === 'stream-stage') return void run(async () => {
        const row = await call('stream.stage', { material: await live.material(value) });
        if (row.can_analyze) await call('reply.generate', { feedback_id: row.feedback_id });
        await read();
        const staged = await ensureRow(row.feedback_id);
        if (staged && needsReply(staged)) openComposer(row.feedback_id, 'reply');
        else if (staged && needsReview(staged)) openComposer(row.feedback_id, 'work');
        else render();
      }, '正在整理消息…');
      if (name === 'inbox-conversation') {
        state.composer = '';
        live.selectConversation(value);
        render();
        panel.querySelector('[data-feedback-action="inbox-conversation"][aria-current="true"]')?.focus({ preventScroll: true });
        return;
      }
      if (name === 'inbox-message') {
        state.composer = '';
        live.focusMessage(value);
        render();
        [...panel.querySelectorAll('[data-feedback-action="inbox-message"]')]
          .find(row => row.dataset.value === value)?.focus({ preventScroll: true });
        return;
      }
      if (name === 'close-composer') {
        discardDraft(button.closest('.message-composer').querySelector('form'));
        const article = button.closest('[data-thread-message]')?.dataset.threadMessage;
        const mode = state.composer;
        state.composer = '';
        render();
        [...panel.querySelectorAll('[data-thread-message]')].find(row => row.dataset.threadMessage === article)
          ?.querySelector('[data-feedback-action="' + (mode === 'work' ? 'review-pending' : 'review-reply') + '"]')?.focus({ preventScroll: true });
        return;
      }
      if (name === 'live-message') {
        const revision = ++navigation;
        const request = live.selectMessage(value);
        render();
        [...panel.querySelectorAll('[data-feedback-action="live-message"]')]
          .find(row => row.dataset.value === value)?.focus({ preventScroll: true });
        refreshReceipt(value, request, () => revision === navigation && inboxTabs.includes(state.tab));
        return;
      }
      if (['live-account-settings', 'live-account-close', 'live-response', 'live-response-close',
        'live-account', 'live-add', 'live-edit', 'live-edit-group', 'live-private-config', 'live-config-close',
        'live-rule', 'live-refresh'].includes(name) && !confirmSettingsNavigation()) return;
      if (name.startsWith('live-')) return void run(async () => {
        const message = await live.act(name, value, name === 'live-account-mentions-on' && panel.querySelector('[data-response-model]')?.checked);
        render();
        if (message) status(message);
      });
      if (name === 'back') {
        state.detailOpen = false;
        render();
        list.querySelector('[aria-current="true"]')?.focus();
        return;
      }
      if (name === 'configure') return openSettings('sources');
      if (name === 'check-account') return void run(async () => {
        await live.act('live-account-settings', '');
        state.pendingNavigation = { tab: 'settings-live', refresh: true };
      });
      if (name === 'maintenance') return openMaintenance();
      if (['source', 'source-add', 'source-edit', 'source-cancel'].includes(name)) {
        if (name !== 'source-cancel' && !confirmSettingsNavigation()) return;
        if (name === 'source-cancel') markSettingsDraft('');
        if (name !== 'source-cancel') state.group = value;
        state.editSource = name === 'source-add' || name === 'source-edit';
        render();
        panel.querySelector(state.editSource ? '#feedback-source-form [name="label"]' :
          '[data-feedback-action="source"][aria-pressed="true"]')?.focus({ preventScroll: true });
        return;
      }
      if (name === 'linked-item') return void load('items', value);
      if (name === 'review-pending') return openComposer(value, 'work');
      if (name === 'promote') return void run(async () => {
        await call('reply.promote', { feedback_id: value });
        await read();
        await ensureRow(value);
        openComposer(value, 'work');
      });
      if (name === 'generate') return void run(async () => {
        const result = await call('reply.generate', { feedback_id: value });
        state.question = value;
        await read();
        if (result.state === 'no_reply') {
          await ensureRow(value);
          openComposer(value, 'work');
        }
        else render();
        status(result.state === 'draft' ? '引用回复草稿已生成。' :
          result.state === 'no_reply' ? '建议已加入待确认。' : '消息已标为待人工处理。');
      }, '正在分析消息并查找公开资料…');
      if (name === 'mission-refresh') return void run(async () => { await readMission(value); render(); });
      if (name === 'mission-open') return void run(async () => {
        const result = await invoke('host.work-item.handoff.v1', { operation: 'open_mission', work_item_id: value });
        if (!result.mission_id) throw new Error('关联的 Mission 已不可用。');
        state.mission = { itemId: value, ...result };
        render();
      });
      const item = workItem(value);
      if (name === 'open-work-result') return void run(() => invoke('work-log.item.result.open', {work_item_id: state.item, result_path: value}));
      if (name === 'original' && /^https:\/\//i.test(value)) {
        return void run(() => invoke('work-log.link.open', { url: value }));
      }
      if (item && name === 'owner-contact') return void run(() => window.workLogHost.contact(invoke, item.id));
    });
    document.addEventListener('click', event => {
      const menu = panel.querySelector('.todo-work-more[open]');
      if (menu && !menu.contains(event.target)) menu.open = false;
    });
    panel.addEventListener('keydown', event => {
      const menu = event.target.closest('.todo-work-more[open]');
      if (event.key === 'Escape' && menu) {
        event.preventDefault();
        menu.open = false;
        menu.querySelector('summary').focus();
        return;
      }
      if (event.key === 'Enter' && !event.isComposing && event.target.matches('[data-picker-query]')) {
        event.preventDefault();
        void run(() => picker.act(event.target.closest('[data-dingtalk-picker]'), 'search'));
      }
    });
    panel.addEventListener('submit', event => {
      event.preventDefault();
      const form = event.target;
      const data = new FormData(form);
      const fields = Object.fromEntries(data);
      switch (form.dataset.feedbackForm) {
        case 'decision-settings':
          void run(async () => {
            const message = await live.response.saveDecision(data);
            markSettingsDraft('');
            render();
            status(message);
          }, '正在保存模型设置…');
          break;
        case 'live-response':
          void run(async () => {
            const mode = event.submitter?.dataset.responseAction;
            const message = await live.response.submit(data, mode);
            if (mode === 'save') markSettingsDraft('');
            render();
            status(message);
          });
          break;
        case 'stream-workflow':
          void run(async () => {
            await live.configureWorkflow(data);
            markSettingsDraft('');
            render();
            status('已提交规则审批。审批通过后可在此启用。');
          });
          break;
        case 'private-material':
          void run(async () => {
            const material = await live.material(fields.request_id, fields.excerpt);
            const row = await call('stream.stage', { material });
            await read();
            await ensureRow(row.feedback_id);
            openComposer(row.feedback_id, 'work');
            status('摘录已加入待确认。');
          });
          break;
        case 'live-config':
          void run(async () => {
            const message = await live.configure(form);
            markSettingsDraft('');
            render();
            status(message);
          });
          break;
        case 'knowledge':
          void run(async () => {
            const { conversation_id, ...article } = fields;
            await call('knowledge.save', { conversation_id, article });
            if (settingsDraft === 'knowledge') markSettingsDraft('');
            await read(); render();
            status('答疑资料已保存。');
          });
          break;
        case 'reply':
          void run(async () => {
            await call('reply.save', fields);
            discardDraft(form);
            await read(); render();
            status('回复草稿已保存。');
          });
          break;
        case 'send': {
          const current = state.data.feedback.find(row => row.id === fields.feedback_id);
          const editor = panel.querySelector('[data-feedback-form="reply"] textarea');
          if (!fields.confirmed || editor?.value.trim() !== current?.reply?.text) {
            status('请先保存当前回复，再确认发送。', true);
            break;
          }
          void run(async () => {
            const text = current.reply.text;
            const reply = {
              organization_id: current.organization_id, account_id: current.account_id,
              conversation_id: current.conversation_id, message_id: current.message_id,
              sender_id: current.sender_id, text,
            };
            try { await call('reply.send', { feedback_id: fields.feedback_id, text, confirmed: true, reply }); }
            finally { await read(); render(); }
            status('钉钉引用回复已发送。');
          }, '正在发送引用回复…');
          break;
        }
        case 'source':
          void run(async () => {
            const actions = Object.fromEntries(Object.keys(streamActionLabels).map(key => [key, Boolean(fields['action_' + key])]));
            const source = Object.fromEntries(Object.entries(fields).filter(([key]) => !key.startsWith('action_')));
            if (form.dingtalkAccount) {
              const { account_id, organization_id } = form.dingtalkAccount;
              const group = form.elements.conversation_id.selectedOptions[0];
              Object.assign(source, { account_id, organization_id, label: source.label.trim() || group.textContent });
            }
            const result = await call('source.save', { source: { ...source, actions } });
            if (settingsDraft === 'source') markSettingsDraft('');
            state.group = result.conversation_id;
            state.editSource = false;
            await read(); render();
            status('反馈群已保存。');
          });
          break;
        case 'collect':
          void run(async () => {
            const result = await call('collect', { conversation_id: fields.conversation_id, days: Number(fields.days) });
            state.group = fields.conversation_id;
            await read(); render();
            status('读取 ' + result.seen + ' 条 @我的消息，新增 ' + result.added + ' 条待确认。' + (result.warnings || []).join(' '));
          }, '正在按群分页采集…');
          break;
        case 'confirm':
          void run(async () => {
            const row = state.data?.feedback?.find(r => r.id === fields.feedback_id);
            if (!row || !needsReview(row)) throw new Error('来源已变化，请刷新核对。');
            const [fresh] = await queue.checkOwnership(invoke,[row.id],[row]);
            if (!(await readProjects(true)).some(p => p.id === fields.project_id)) throw new Error('项目不可用，请重新选择。');
            const account = await picker.lookup({kind:'account'});
            const receipt = await window.workLogHost.ingest(invoke, fresh, fields, account);
            discardDraft(form);
            const confirmed = receipt.replayed ? '助理已找到原待办。' : '已投递到助理待办。';
            state.composer = '';
            try {
              await call('archive', {feedback_id:row.id});
              await read();
              render();
              status(confirmed);
            } catch (error) {
              render();
              status(confirmed + '本机来源归档失败，请刷新核对。' + String(error?.message || error), true);
            }
          }, '正在核对来源及投递授权…');
          break;
      }
    });
    async function openLocation(location) {
      if (state.busy || editing()) throw new Error('请先完成当前操作，再从收件箱重新打开。');
      const revision = ++navigation;
      cursors = [''];
      state.inboxQuery = '';
      if (location.destination === 'message' || (location.destination === 'reply' && !location.reference)) {
        await live.openSource(location);
        if (revision !== navigation) return;
        state.composer = '';
        state.tab = 'live';
        render();
        void readFeedback(true).then(() => {
          if (revision === navigation && state.tab === 'live' && !editing()) render();
        }).catch(error => status('来源无法核对 · ' + String(error?.message || error),true));
        return;
      }
      if (location.destination === 'work_item') {
        await load('items', location.reference, true);
        return;
      }
      state.tab = location.destination === 'pending' ? 'pending' : 'replies';
      await readFeedback(true);
      if (revision !== navigation) return;
      await ensureRow(location.reference);
      if (revision !== navigation) return;
      const row = state.data?.feedback?.find(item => item.id === location.reference &&
        item.stream_origin?.request_id === location.request_id &&
        item.stream_origin?.subscription_id === location.subscription_id);
      if (!row) throw new Error('关联的消息处理记录已不存在。');
      if (location.destination === 'pending' && needsReview(row)) {
        state.tab = 'pending';
        openComposer(row.id, 'work');
      } else if (location.destination === 'reply' && needsReply(row)) {
        state.tab = 'replies';
        openComposer(row.id, 'reply');
      } else {
        throw new Error('消息的处理状态已更新。');
      }
    }

    return { visible, load, readFeedback, syncItems, openLocation, selectedItem: () => state.item,
      loadSettings: (tab = lastSettingsTab, refresh = false) => {
        if (confirmSettingsNavigation()) return load(tab, undefined, refresh);
      },
      hasSettingsDraft: () => Boolean(settingsDraft) || drafts.size > 0,
      leaveSettings: () => {
        if (state.busy || !confirmSettingsNavigation()) return false;
        if (isSettings(state.tab)) {
          navigation++;
          state.tab = previousWorkTab;
          render();
        }
        return true;
      },
      sourceTime: id => sourceTimes((state.data?.feedback || []).filter(row => row.work_item_id === id))[0]?.occurred_at,
      filterInbox: query => {
        if (!inboxTabs.includes(state.tab)) return;
        state.inboxQuery = query;
        cursors = [''];
        state.composer = '';
        live.selectConversation('');
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => void load(state.tab), 180);
      } };
  };
})();
