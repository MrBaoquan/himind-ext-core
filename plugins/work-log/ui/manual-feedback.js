(function () {
  'use strict';

  // A draft owns its idempotency key. Referenced feedback can also be retried
  // after reopening. Deliberately exclude mutable fields (including project)
  // from the key so the host detects conflicting submissions.
  async function manualRequest(fields, draftID) {
    const request = window.workLogHost.todoFields(fields);
    const ref = fields.message_ref?.trim();
    request.source_channel = 'work-log.manual';
    if (ref) {
      if (Array.from(ref).length > 2048 || /\p{Cc}/u.test(ref)) throw new Error('请核对原文引用。');
      const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(ref));
      request.source_ref = 'manual:ref:' + Array.from(new Uint8Array(bytes),
        value => value.toString(16).padStart(2,'0')).join('');
      request.message_ref = ref;
    } else {
      if (!/^[0-9a-f-]{36}$/i.test(draftID)) throw new Error('草稿标识不可用，请重新打开手动反馈。');
      request.source_ref = 'manual:' + draftID;
    }
    return Object.freeze(request);
  }

  function mount(invoke, loadProjects, changed) {
    const dialog = document.getElementById('manual-feedback-dialog');
    const form = document.getElementById('manual-feedback-form');
    const content = form.querySelector('fieldset');
    const project = form.elements.project_id;
    const status = document.getElementById('manual-feedback-status');
    const submit = form.querySelector('[type=submit]');
    const cancel = document.getElementById('manual-feedback-cancel');
    const reload = document.getElementById('manual-feedback-reload');
    let generation = 0, draftID, request, dirty, ready, busy, finished;
    const active = p => p?.status !== 'archived' && typeof p?.id === 'string' && p.id.trim() !== '';
    function hint(message, error = false) {
      status.textContent = message;
      status.classList.toggle('feedback-error', error);
    }
    function lock() {
      content.disabled = busy || finished || !!request;
      submit.disabled = busy || finished || !ready;
      cancel.disabled = busy;
      reload.hidden = busy || finished || ready;
      submit.hidden = finished;
      cancel.textContent = finished ? '关闭' : request ? '放弃重试' : '取消';
      submit.textContent = request ? '按原内容重试' : '投递到助理';
    }
    async function projects() {
      const captured = ++generation;
      ready = false;
      project.replaceChildren(new Option('请选择所属项目',''));
      lock();
      reload.hidden = true;
      hint('正在读取项目…');
      try {
        const result = await loadProjects();
        if (captured !== generation) return;
        if (result?.error || !Array.isArray(result?.projects)) throw new Error(result?.error || '项目列表不可用');
        for (const p of result.projects.filter(active)) project.add(new Option((p.name || '未命名') + ' · ' + p.id, p.id));
        if (project.options.length === 1) throw new Error('没有可选项目，请先登记项目。');
        ready = true;
        hint('');
      } catch (error) {
        if (captured === generation) hint('无法选择项目 · ' + String(error?.message || error), true);
      } finally {
        if (captured === generation) lock();
      }
    }
    document.getElementById('manual-feedback').addEventListener('click', () => {
      if (dialog.open) return;
      form.reset();
      draftID = crypto.randomUUID();
      request = null;
      dirty = busy = finished = false;
      void projects();
      dialog.showModal();
    });
    reload.addEventListener('click', () => void projects());
    form.addEventListener('input', () => { dirty = true; changed(); });
    function close() {
      if (busy) return;
      generation++;
      dirty = false;
      request = null;
      dialog.close();
      form.reset();
      changed();
    }
    cancel.addEventListener('click', close);
    dialog.addEventListener('cancel', event => {
      event.preventDefault();
      if (!request) close(); // An ambiguous submission needs an explicit discard.
    });
    form.addEventListener('submit', async event => {
      event.preventDefault();
      if (busy || finished || !ready) return;
      const fields = request ? null : Object.fromEntries(new FormData(form));
      busy = true;
      lock();
      hint('正在核对项目及投递授权…');
      try {
        const data = await loadProjects();
        if (data?.error || !Array.isArray(data?.projects)) throw new Error(data?.error || '项目列表不可用');
        const id = request?.project_id || fields.project_id;
        if (!data.projects.some(p => active(p) && p.id === id)) {
          if (!request) ready = false;
          throw new Error('项目已变化，请核对原项目。');
        }
        request ??= await manualRequest(fields, draftID);
        const receipt = await window.workLogHost.submitTodo(invoke, request);
        finished = true;
        dirty = false;
        hint((receipt.replayed ? '已找到原待办，未重复投递' : '已投递到助理待办') + ' · ' + receipt.todo_id);
      } catch (error) {
        const message = String(error?.message || error);
        if (/同一来源已投递不同内容/.test(message)) {
          finished = true;
          hint('原文引用已用于另一份内容，请在助理核对原待办。未覆盖或重复投递。', true);
        } else if (/未授权本次个人待办操作/.test(message)) {
          hint('已取消授权，本次未投递。可以按原内容重试。', true);
        } else {
          hint((request ? '投递结果未确认，请先在助理核对。' : '') + message, true);
        }
      } finally {
        busy = false;
        lock();
        changed();
        if (finished) cancel.focus();
      }
    });
    return () => dialog.open && (busy || dirty);
  }

  window.workLogManual = { manualRequest, mount };
})();
