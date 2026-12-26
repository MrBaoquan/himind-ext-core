(function () {
  'use strict';

  const scope = (invoke, data) => window.workLogHost.scopedSources(invoke, data);
  const list = (invoke, input) => invoke('work-log.feedback.list', input);

  // Keep page metadata separate from scoped message bodies. Never put a raw
  // history page into the visible list, even temporarily during a refresh.
  async function page(invoke, input, snapshot) {
    const raw = await list(invoke, snapshot ? {...input, stream_refs:snapshot.refs} : input);
    if (input.view === 'sources') return scope(invoke, {...raw,feedback:[]});
    const data = await scope(invoke, raw);
    if (raw.next_cursor && (typeof raw.next_cursor !== 'string' || raw.next_cursor === input.cursor)) {
      throw new Error('分页位置无效，请重新打开收件箱。');
    }
    if (!snapshot || !Array.isArray(raw.live_indexes) || !raw.live_indexes.every(i =>
      Number.isInteger(i) && i >= 0 && i < snapshot.messages.length)) {
      throw new Error('实时消息索引不可用。');
    }
    const live = raw.live_indexes.map(index => snapshot.messages[index]);
    if (live.length) {
      const account = await invoke('work-log.feedback.directory', {kind:'account'});
      if (!account?.account_id || !account.organization_id ||
          live.some(row => row.account_id !== account.account_id || row.organization_id !== account.organization_id)) {
        throw new Error('接收授权账号已变化，请刷新收件箱。');
      }
    }
    data.liveMessages = live;
    data.next_cursor = raw.next_cursor || '';
    data.storage_bytes = Number(raw.storage_bytes) || 0;
    if (!data.unavailable && raw.counts) data.counts = {...raw.counts, partial:snapshot.partial};
    return data;
  }

  async function references(invoke, wanted, current = () => true) {
    const ids = [...new Set(wanted.filter(id => typeof id === 'string' && id))];
    const feedback = [];
    for (let offset = 0; offset < ids.length; offset += 200) {
      const feedback_ids = ids.slice(offset, offset + 200);
      const remaining = new Set(feedback_ids);
      let cursor = '';
      do {
        const result = await list(invoke, {view:'references', feedback_ids, cursor, limit:50});
        if (!current()) throw new Error('已切换视图，请重新读取。');
        if (!Array.isArray(result?.feedback) || !result.feedback.every(row => remaining.delete(row.id)) ||
            (result.next_cursor && (!result.feedback.length || !remaining.size || result.next_cursor === cursor))) {
          throw new Error('历史来源不完整，请刷新核对。');
        }
        feedback.push(...result.feedback);
        cursor = result.next_cursor || '';
      } while (cursor);
    }
    // Resolve ownership once after all pages, preventing mixed-account results.
    return scope(invoke, {feedback});
  }

  const identity = row => row && JSON.stringify([
    row.organization_id, row.account_id, row.id, row.stream_origin?.subscription_id, row.stream_origin?.request_id,
  ]);

  async function checkOwnership(invoke, ids, originals) {
    const fresh = await references(invoke,ids);
    if (!ids.every(id => {
      const before = originals.find(row => row.id === id);
      return before && identity(before) === identity(fresh.feedback.find(row => row.id === id));
    })) throw new Error('账号或消息来源已变化，请刷新后重试。');
    return fresh.feedback;
  }

  window.workLogQueue = { page, references, identity, checkOwnership };
})();
