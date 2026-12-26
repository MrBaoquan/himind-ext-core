const test = require('node:test');
const assert = require('node:assert/strict');
global.window = {};
require('../ui/assistant.js');
require('../ui/manual-feedback.js');
require('../ui/feedback-queue.js');
require('../ui/feedback.js');

const {manualRequest} = window.workLogManual;
const {submitTodo, visibleHistory} = window.workLogHost;
const {references, checkOwnership, page} = window.workLogQueue;
const fields = {project_id:'demo',summary:'  核对反馈\n并回访 ',kind:'mixed'};
const account = {organization_id:'org',account_id:'local'};
const draft = crypto.randomUUID();
const receipt = {todo_id:'todo-1', status:'inbox', revision:1, replayed:false};

test('manual feedback never impersonates a connector or takes draft keys from the form',async()=>{
  const draftFields = {...fields,source_ref:'override',source_channel:'dingtalk',message_id:'ignore',...account};
  const request = await manualRequest(draftFields,draft);
  assert.deepEqual(request,{...fields,summary:'核对反馈 并回访',source_channel:'work-log.manual',source_ref:'manual:'+draft});
  assert.ok(Object.isFrozen(request));
  assert.deepEqual(await manualRequest(fields,draft),request);
  assert.notEqual((await manualRequest(fields,crypto.randomUUID())).source_ref,request.source_ref);
  let calls=0;
  await submitTodo(async(cap,input)=>{
    calls++;
    assert.equal(cap,'host.todo.ingest.v1');
    assert.deepEqual(input,request);
    return receipt;
  },request);
  assert.equal(calls,1);
});

test('reference keys replay across drafts and conflict on project or payload changes',async()=>{
  const message_ref = 'issue-92';
  const original = await manualRequest({...fields,message_ref}, draft);
  assert.match(original.source_ref,/^manual:ref:[a-f0-9]{64}$/);
  const again = await manualRequest({...fields,message_ref:' '+message_ref+' '},crypto.randomUUID());
  assert.deepEqual(original,again);
  for (const patch of [{summary:'修改'}, {project_id:'different'}, {kind:'human'}, {due_at:'2026-12-31T12:00:00Z'}]){
    const changed = await manualRequest({...fields,message_ref,...patch},crypto.randomUUID());
    assert.equal(changed.source_ref,original.source_ref);
    assert.notDeepEqual(changed,original);
  }
  const replay = await submitTodo(async()=>({...receipt,replayed:true}),original);
  assert.equal(replay.replayed,true);
  await assert.rejects(submitTodo(async()=>({}),original),/回执/);
});

test('both time fields use Unix seconds and invalid inputs fail before sending',async()=>{
  const dates={due_at:'2026-12-31T12:00:00+08:00',follow_up_at:'2027-01-01T10:00:00+08:00'};
  for(const kind of ['human','ai','mixed']){
    const input=await manualRequest({...fields,...dates,kind},draft);
    assert.equal(input.kind,kind);
    for(const key of Object.keys(dates)) assert.equal(input[key],Date.parse(dates[key])/1000);
  }
  for(const invalid of [{summary:' '},{project_id:' '},{kind:'auto'},{message_ref:'a'.repeat(2049)},
      {message_ref:'a\nb'},{summary:'ab\u0001c'},{due_at:'bad'},{follow_up_at:'1960-04-01'}]){
    await assert.rejects(manualRequest({...fields,...invalid},draft));
  }
  await assert.rejects(manualRequest(fields,''),/草稿/);
});

test('history references cross 200-id batches and 50-row pages, then verify the account once',async()=>{
  const ids=Array.from({length:204},(_,i)=>String(i));
  const requests=[];
  const invoke=async(cap,input)=>{
    requests.push(cap);
    if(cap==='work-log.feedback.directory') return account;
    assert.equal(cap,'work-log.feedback.list');
    assert.equal(input.view,'references');
    assert.ok(input.feedback_ids.length<=200);
    const start=Number(input.cursor)||0;
    const feedback=input.feedback_ids.slice(start,start+input.limit).map(id=>({...account,id,work_item_id:'wi-1'}));
    const more=start+feedback.length<input.feedback_ids.length;
    return {feedback,next_cursor:more?String(start+feedback.length):''};
  };
  const data=await references(invoke,ids);
  assert.equal(data.feedback.length,ids.length);
  assert.equal(requests.length,6);
  assert.equal(requests.at(-1),'work-log.feedback.directory');
  assert.equal(visibleHistory({id:'wi-1',feedback_ids:ids},data),true);
  assert.equal(visibleHistory({id:'wi-2',feedback_ids:ids},data),false);
  await assert.rejects(references(invoke,ids,()=>false),/切换/);
  await assert.rejects(references(async()=>({feedback:[],next_cursor:'again'}),ids),/历史来源/);
});

test('queue restricts live and local messages to the current account and refuses stale undo targets',async()=>{
  const local={...account,id:'one'};
  const other={...local,account_id:'changed'};
  const list={feedback:[local],live_indexes:[0],next_cursor:'next',counts:{pending:1}};
  const invoke=async(cap,input)=>cap==='work-log.feedback.list'?
    (input.view==='references'?{feedback:[local]}:list):account;
  const input={view:'pending',limit:50};
  const snap={messages:[local],refs:[]};
  assert.equal((await page(invoke,input,snap)).next_cursor,'next');
  await assert.rejects(page(invoke,input,{...snap,messages:[other]}),/账号/);
  await assert.rejects(page(invoke,{...input,cursor:'next'},snap),/分页位置/);
  await assert.rejects(checkOwnership(invoke,['one'],[other]),/账号/);
  assert.deepEqual(await checkOwnership(invoke,['one'],[local]),[local]);
  const hidden=await page(async cap=>cap==='work-log.feedback.list'?{...list,feedback:[other]}:account,input,snap);
  assert.deepEqual(hidden.feedback,[]);
  assert.match(hidden.unavailable,/已隐藏/);
});

test('legacy archive, snooze and reply status remain distinct',()=>{
  for(const item of [{archived:true},{pending:false},{disposition:'later'},{work_item_id:'wi-1'}]){
    assert.equal(window.workLogInboxNeedsReview(item),false);
  }
  assert.equal(window.workLogInboxNeedsReview({pending:true}),true);
  assert.equal(window.workLogInboxNeedsReply({archived:true,needs_reply:true}),true);
});
