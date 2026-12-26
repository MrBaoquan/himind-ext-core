// Run with Playwright on NODE_PATH. This loads the actual packaged UI in a
// headless browser with a simulated host bridge and never contacts a live host.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {pathToFileURL} = require('node:url');
const path = require('node:path');

function fixture() {
  const account = {organization_id:'org',account_id:'local'};
  const projects = [{id:'p',name:'演示项目'}, {id:'archived', name:'归档',status:'archived'}];
  const row = {...account,id:'r',text:'消息一',title:'核对反馈',pending:true,mode:'project',
    message_id:'m',conversation_id:'room',sender:'用户',occurred_at:'2026-05-09T08:00:00Z'};
  const storage = {format:'json',items:1,messages:3,linked:1,decisions:0,replies:0,bytes:2048,revision:'initial'};
  const today = new Date().toLocaleDateString('sv-SE');
  const source = {id:'t',summary:'演示交付',updated_at:Math.floor(Date.now()/1000),mission_ids:['m-1'],
    deliveries:[{mission_id:'m-1',status:'completed',verified_deliveries:[{title:'演示证据',evidence_count:2}]}]};
  window.caseState = {calls:[],entries:[],offline:true,mode:'cancel',projects};
  const state = window.caseState;
  window.__TAURI_INTERNALS__ = {invoke:async(command, args) => {
    if (command === 'take_desktop_im_location') return null;
    if (command !== 'invoke_plugin_view_capability') throw Error('unexpected command');
    const {capabilityId:cap,input} = args;
    state.calls.push({cap,input});
    switch (cap) {
      case 'work-log.archive.calendar':
        return {...input,today,month_key:today.slice(0,7),days:[{date:today,entry_count:state.entries.length}]};
      case 'work-log.project.list': return {projects:state.projects};
      case 'work-log.entry.read':
      case 'work-log.entry.list': return {entries:state.entries};
      case 'work-log.entry.upsert':
        state.entries.push({...input.entry,date:input.date,entry_id:'log-1'});
        return {};
      case 'work-log.preferences.get':return {fiscal_year_start_month:1};
      case 'work-log.report.read':return {};
      case 'host.channel.stream.v1':
        if(state.offline) throw Error('钉钉未连接');
        return {subscriptions:[]};
      case 'work-log.feedback.directory': return account;
      case 'work-log.feedback.list': {
        if (state.offline) throw Error('无法读取钉钉');
        if (input.view === 'storage') return storage;
        if (input.view === 'sources') return {sources:{},articles:{}};
        if (input.view === 'references') return {feedback:input.feedback_ids.map(id =>
          id==='legacy'?{...row,id,work_item_id:'wi-one'}:row)};
        const next = input.view==='queue' && !input.cursor;
        const feedback = state.dismissed ? [] : [input.cursor?{...row,id:'two',text:'消息二'}:row];
        return {feedback,live_indexes:[],next_cursor:next?'next':'',sources:{}};
      }
      case 'work-log.feedback.triage':
        state.dismissed=input.operation!=='restore';
        return {count:1};
      case 'work-log.feedback.storage':return {...storage,format:'sqlite',revision:'after'};
      case 'work-log.item.list':return {items:[{id:'wi-one',title:'旧记录',status:'done',feedback_ids:['legacy']}]};
      case 'host.work-item.handoff.v1': return {mission_id:'legacy-mission',verified_deliveries:[]};
      case 'host.todo.ingest.v1': {
        if (state.mode==='cancel') throw Error('未授权本次个人待办操作');
        if (state.mode==='conflict') throw Error('同一来源已投递不同内容，请核对原待办');
        if (state.mode==='unknown') return {};
        if (state.mode==='delay') await new Promise(resolve=>{state.done=resolve;});
        return {todo_id:'t',status:'inbox',revision:1,replayed:state.mode==='replay'};
      }
      case 'host.todo.completed.v1':
        if (input.operation==='open_mission') return {opened:true};
        return {project_id:'p',items:[source],unavailable:['演示缺口'],next_cursor:input.before?null:'cursor'};
      default:throw Error('unexpected capability '+cap);
    }
  }};
}

async function run() {
  const browser = await chromium.launch({channel:process.env.WORKLOG_BROWSER || 'msedge'});
  const errors=[];
  const page=await browser.newPage({viewport:{width:1130,height:850}});
  page.setDefaultTimeout(4500);
  page.on('pageerror',error=>errors.push(error.message));
  await page.route(/^https?:/,route=>route.abort());
  await page.addInitScript(fixture);
  const actions = name => page.locator('[data-feedback-action="'+name+'"]');
  const calls = cap => page.evaluate(cap=>window.caseState.calls.filter(x=>x.cap===cap).map(x=>x.input),cap);
  const capture = async suffix => {
    if (process.env.WORKLOG_UI_EVIDENCE) await page.screenshot({
      path:path.join(process.env.WORKLOG_UI_EVIDENCE,'m2-ui-'+process.env.WORKLOG_UI_RUN+'-'+suffix+'.png')});
  };
  const submit = page.locator('#manual-feedback-form [type=submit]');
  const close = page.locator('#manual-feedback-cancel');
  const status = page.locator('#manual-feedback-status');
  const form = page.locator('#manual-feedback-form');
  async function open() {
    await page.click('#manual-feedback');
    await form.locator('[name=project_id]').selectOption('p');
    await form.locator('[name=summary]').fill('修复问题并线下回访');
    await form.locator('[name=message_ref]').fill('request:42');
    await form.locator('[name=due_at]').fill('2027-01-01T09:30');
    await form.locator('[name=follow_up_at]').fill('2027-01-02T10:30');
  }
  try {
    await page.goto(pathToFileURL(path.resolve(__dirname,'../ui/index.html')).href);
    await page.click('#view-plan');
    await open();
    assert.equal(await form.locator('option[value=archived]').count(),0);
    await close.click();
    assert.equal((await calls('host.todo.ingest.v1')).length,0);
    await page.setViewportSize({width:390,height:780});
    await open();
    await capture('manual-narrow');
    assert.equal(await form.evaluate(node=>node.scrollWidth<=node.clientWidth+1),true);
    await submit.click();
    await status.getByText(/已取消授权/).waitFor();
    assert.equal(await form.locator('[name=summary]').isDisabled(),true);
    await page.evaluate(()=>window.caseState.mode='unknown');
    await submit.click();
    await status.getByText(/回执不完整/).waitFor();
    await page.evaluate(()=>window.caseState.mode='delay');
    await submit.click();
    await page.waitForFunction(()=>!!window.caseState.done);
    await form.evaluate(f=>f.requestSubmit());
    await page.keyboard.press('Escape');
    assert.equal(await close.isDisabled(),true);
    assert.equal((await calls('host.todo.ingest.v1')).length,3);
    await page.evaluate(()=>{window.caseState.mode='replay';window.caseState.done();});
    await status.getByText(/未重复投递/).waitFor();
    await close.click();
    const sent = await calls('host.todo.ingest.v1');
    assert.deepEqual(sent[0],sent[1]);
    assert.deepEqual(sent[0],sent[2]);
    assert.equal(sent[0].source_channel,'work-log.manual');
    assert.equal(sent[0].kind,'mixed');
    assert.equal(sent[0].follow_up_at-sent[0].due_at,90000);
    console.log('PASS manual offline, cancel, ambiguous receipt, in-flight double submit, replay and narrow screen');
    await page.setViewportSize({width:1130,height:850});
    await open();
    await form.locator('[name=summary]').fill('另一事项');
    await page.evaluate(()=>window.caseState.mode='conflict');
    await submit.click();
    await status.getByText(/核对原待办/).waitFor();
    assert.equal((await calls('host.todo.ingest.v1')).at(-1).source_ref,sent[0].source_ref);
    assert.equal(await submit.isVisible(),false);
    await close.click();
    await open();
    await page.evaluate(()=>window.caseState.projects[0].status='archived');
    await submit.click();
    await status.getByText(/项目已变化/).waitFor();
    assert.equal((await calls('host.todo.ingest.v1')).length,4);
    await close.click();
    await page.evaluate(()=>{
      window.caseState.projects[0].status='active';
      window.caseState.offline=false;
    });
    console.log('PASS stable conflict key, project removal prevents write');

    await page.click('#refresh');
    await actions('inbox-next').click();
    await page.getByText('消息二',{exact:true}).first().waitFor();
    await actions('inbox-prev').click();
    await actions('review-pending').click();
    await page.fill('#feedback-confirm-form [name=summary]','未发出的草稿');
    await actions('inbox-next').click();
    await actions('inbox-prev').click();
    await actions('review-pending').click();
    assert.equal(await page.inputValue('#feedback-confirm-form [name=summary]'),'未发出的草稿');
    await actions('close-composer').click();
    await page.click('[data-feedback-action=subview][data-value=history]');
    await page.check('[data-history-id]');
    await actions('dismiss-history').click();
    await actions('undo-triage').click();
    await page.waitForSelector('[data-history-id]');
    assert.deepEqual((await calls('work-log.feedback.triage')).map(x=>x.operation),['dismiss_history','restore']);
    await page.click('[data-feedback-tab=items]');
    await page.locator('#todo-detail-title').waitFor();
    await page.selectOption('#plan-item-sort','priority');
    await actions('mission-open').click();
    assert.deepEqual((await calls('host.work-item.handoff.v1')).at(-1),{operation:'open_mission',work_item_id:'wi-one'});
    console.log('PASS paged queue, draft restoration, history triage, undo, verified legacy references and read-only Mission navigation');
    await page.click('#workbench-settings');
    await page.click('[data-feedback-action=subview][data-value=maintenance]');
    await actions('storage-preview').click();
    await actions('storage-cancel').click();
    assert.equal((await calls('work-log.feedback.storage')).length,0);
    await actions('storage-preview').click();
    await actions('storage-apply').click();
    await page.locator('.storage-status strong').getByText('SQLite').waitFor();
    assert.deepEqual((await calls('work-log.feedback.storage'))[0],{operation:'migrate',revision:'initial',confirmed:true});
    await page.click('#settings-back');
    console.log('PASS migration requires confirmation and binds to preview revision');
    await page.click('#view-calendar');
    await page.click('[data-log-view=report]');
    await page.click('#report-review');
    await page.selectOption('#review-project select','p');
    await page.click('#review-project button');
    await page.locator('#review-status').getByText(/演示缺口/).waitFor();
    await page.getByText(/已核验 · 2 条证据/).waitFor();
    await page.click('#review-next');
    await page.getByText('查看 Mission · m-1').click();
    await page.getByText('写入草稿').click();
    assert.equal(await page.inputValue('#m-project'),'p');
    await page.click('#m-save');
    await page.waitForFunction(()=>window.caseState.entries.length===1);
    const payload=(await calls('work-log.entry.upsert'))[0];
    assert.deepEqual(payload.entry.refs,[{type:'host_todo',value:'t'},{type:'host_mission',value:'["p","t","m-1"]'}]);
    await page.click('#view-calendar');
    await page.click('#refresh');
    await page.click('#panel .entry-toggle');
    await page.click('#panel [data-evidence]');
    await page.click('[data-log-view=report]');
    for (const period of ['weekly','monthly']) {
      await page.click('#report-periods [data-period='+period+']');
      await page.click('#report-body details.date-fold summary');
      await page.click('#report-body [data-evidence]');
    }
    const review=await calls('host.todo.completed.v1');
    assert.deepEqual(review.slice(0,2),[{project_id:'p'},{project_id:'p',before:'cursor'}]);
    assert.equal(review.length,6);
    for (const ref of review.slice(2)) assert.deepEqual(ref,{operation:'open_mission',project_id:'p',todo_id:'t',mission_id:'m-1'});
    assert.equal((await calls('work-log.link.open')).length,0);
    await capture('report');
    await page.click('#view-plan');
    await page.setViewportSize({width:390,height:780});
    await capture('queue-narrow');
    console.log('PASS completed paging, unavailable note, verified summary, log draft, links in review/calendar/weekly/monthly');
    assert.deepEqual(errors,[]);
    console.log('PASS simulated host UI, no uncaught page errors');
  } catch (error) {
    console.error('Uncaught page errors',errors);
    console.error('UI status',await page.locator('[role=status]:visible').allTextContents());
    await capture('failed');
    throw error;
  } finally {
    await browser.close();
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
