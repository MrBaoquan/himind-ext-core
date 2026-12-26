const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

global.window = {};
require('../ui/assistant.js');
const {contact, ingest, page, openEvidence, groupModel} = window.workLogHost;
const account = {account_id:'alice', organization_id:'org'};
const source = {...account,id:'msg-key',conversation_id:'room',message_id:'42',text:'do not copy this'};
const fields = {project_id:'gallery',summary:'核对反馈',follow_up_at:'2026-12-27T08:00:00Z'};
const receipt = {todo_id:'todo-123',status:'inbox',revision:1,replayed:false};

test('legacy item lookup opens a verified original or an empty-context draft without writing history',async()=>{
  for (const items of [[],[{id:'old'}]]) {
    const calls = [];
    await contact(async (cap,input)=>{
      calls.push([cap,input]);
      return calls.length === 1 ? {items} : {opened:true};
    },'wi-123');
    assert.deepEqual(calls,[['host.work.read.v1',{reference:'work-item:wi-123'}],
      ['host.work.contact.v1',items.length ? {id:'old'} : {draft:'请帮我核对需要跟进的事项。'}]]);
  }
});

test('ambiguous history, unavailable reads and missing navigation receipts fail explicitly',async()=>{
  for(const value of [{}, {items:[{id:'old'},{id:'other'}]}, {items:[]}]){
    await assert.rejects(contact(async()=>value,'wi-123'));
  }
  await assert.rejects(contact(async()=>{throw Error('unavailable');},'wi-123'),/unavailable/);
});

test('DingTalk ingest uses an account-scoped stable key and sends no plaintext history or account',async()=>{
  const calls=[];
  const invoke=async(cap,input)=>{assert.equal(cap,'host.todo.ingest.v1');calls.push(input);return {...receipt,replayed:calls.length>1};};
  await ingest(invoke,source,fields,account);
  const replay=await ingest(invoke,source,fields,account);
  assert.equal(replay.replayed,true);
  assert.deepEqual(calls[0],calls[1]);
  assert.deepEqual(Object.keys(calls[0]).sort(),['follow_up_at','kind','message_ref','project_id','source_channel','source_ref','summary']);
  assert.equal(calls[0].follow_up_at,Date.parse(fields.follow_up_at)/1000);
  const other={...account,account_id:'other'};
  await ingest(invoke,{...source,...other},fields,other);
  assert.notEqual(calls[0].source_ref,calls[2].source_ref);
});

test('account switch, missing project and origin, cancelled authorization and ambiguous receipts never report success',async()=>{
  let writes=0;
  const invoke=async()=>{writes++;return receipt;};
  for(const invalid of [{account_id:'other'},{message_id:''},{work_item_id:'wi-old'},{archived:true},{private_material:true}]){
    await assert.rejects(ingest(invoke,{...source,...invalid},fields,account));
  }
  await assert.rejects(ingest(invoke,source,{...fields,project_id:''},account));
  assert.equal(writes,0);
  await assert.rejects(ingest(async()=>{throw Error('cancelled');},source,fields,account),/cancelled/);
  await assert.rejects(ingest(async()=>({todo_id:'partial'}),source,fields,account),/回执/);
});

test('local views separate personal files from other accounts and never fetch private bodies on list',async()=>{
  const other = {...account, account_id:'other'};
  const origin = subscription_id=>({subscription_id,request_id:'req'});
  const data={sources:{room:account,other,unknown:{}},feedback:[
    {...source,work_item_id:'wi-a'}, {...source,...other,id:'other',work_item_id:'wi-b'}, {id:'unknown'},
    {id:'private',private_material:true,stream_origin:origin('mine')},
    {id:'denied',private_material:true,stream_origin:origin('other')},
  ]};
  const {scopedSources,visibleHistory}=window.workLogHost;
  const seen=[];
  const scoped = await scopedSources(async(cap,input)=>{
    seen.push([cap,input]);
    if(cap==='work-log.feedback.directory')return account;
    return {subscriptions:[['mine',account],['other',other]].map(([id,a])=>({
      id,connector_id:'com.himind.dingtalk-inbox',scopes:[{...a,kind:'direct'}],
    }))};
  },data);
  assert.deepEqual(seen,[['work-log.feedback.directory',{kind:'account'}],['host.channel.stream.v1',{operation:'list'}]]);
  assert.deepEqual(scoped.feedback.map(x=>x.id),['msg-key','private']);
  assert.deepEqual(Object.keys(scoped.sources),['room']);
  assert.match(scoped.unavailable,/已隐藏/);
  assert.equal(visibleHistory({id:'manual'},scoped),true);
  assert.equal(visibleHistory({id:'wi-a',feedback_ids:['msg-key']},scoped),true);
  assert.equal(visibleHistory({id:'wi-b',feedback_ids:['other']},scoped),false);
  assert.equal(visibleHistory({id:'wi-a',feedback_ids:['msg-key','other']},scoped),false);
  assert.equal(visibleHistory({id:'wi-c',source:'dingtalk'},scoped),false);
  const offline=await scopedSources(async()=>{throw Error('offline');},data);
  assert.match(offline.unavailable,/offline/);
  assert.deepEqual(offline.feedback,[]);
  assert.deepEqual(offline.sources,{});
});

test('private extracts require verification of the original subscription, account and direct message',async()=>{
  const privateRow={id:'private',private_material:true,stream_origin:{subscription_id:'sub',request_id:'request'}};
  const origin={...account,kind:'direct',message:{request_id:'request',text:'secret'}};
  let writes=0;
  const invoke=result=>async(cap,input)=>{
    if(cap==='host.channel.stream.v1'){
      assert.deepEqual(input,{operation:'read_message',id:'sub',request_id:'request'});
      return result;
    }
    assert.equal(cap,'host.todo.ingest.v1');
    assert.ok(!JSON.stringify(input).includes('secret'));
    writes++;
    return receipt;
  };
  for(const invalid of [{kind:'group'},{account_id:'other'},{message:{request_id:'another'}}]){
    await assert.rejects(ingest(invoke({...origin,...invalid}),privateRow,fields,account));
  }
  assert.equal(writes,0);
  assert.deepEqual(await ingest(invoke(origin),privateRow,fields,account),receipt);
  assert.equal(writes,1);
});

test('review page enforces the project, propagates gaps and opens evidence through the host',async()=>{
  const row={id:'todo-1',summary:'done',updated_at:123,mission_ids:['mission-1'],
    deliveries:[{mission_id:'mission-1',status:'completed',verified_deliveries:[{title:'done',evidence_count:1}]}]};
  const result={project_id:'p',items:[row],unavailable:['offline'],next_cursor:'next'};
  const data=await page(async(cap,input)=>{
    assert.equal(cap,'host.todo.completed.v1');
    assert.deepEqual(input,{project_id:'p',before:'opaque'});return result;
  },'p','opaque');
  assert.equal(data.unavailable[0],'offline');
  await assert.rejects(page(async()=>result,'another'));
  for (const invalid of [{status:'running'},{mission_id:'unknown'},{verified_deliveries:[{title:'x'}]}]) {
    await assert.rejects(page(async()=>({...result,items:[{...row, deliveries:[{...row.deliveries[0],...invalid}]}]}),'p'));
  }
  await assert.rejects(page(async()=>({project_id:'p'}),'p'));
  await openEvidence(async(cap,input)=>{
    assert.equal(cap,'host.todo.completed.v1');
    assert.deepEqual(input,{operation:'open_mission',project_id:'p',todo_id:'todo-1',mission_id:'mission-1'});
    return {opened:true};
  },JSON.stringify(['p','todo-1','mission-1']));
  await assert.rejects(openEvidence(async()=>({}),JSON.stringify(['p','todo-1','mission-1'])));
});

test('model requests require explicit opt-in and a group scope',()=>{
  const group=[{kind:'group'}],direct=[{kind:'direct'}];
  const state={responseModelSupported:false};
  const {modelGrant,modelChoice,modelSummary}=groupModel(state,String);
  assert.deepEqual(modelGrant(group,true),{});
  state.responseModelSupported=true;
  assert.deepEqual(modelGrant(direct,true),{});
  assert.deepEqual(modelGrant(group,false),{});
  assert.deepEqual(modelGrant(group,true),{response_model:'media.text.generate'});
  assert.match(modelChoice(),/可能计费/);
  assert.match(modelSummary({scopes:group}),/重新配置/);
  assert.match(modelSummary({scopes:group,response_model_issue:'revoked'}),/revoked/);
});

test('manifest and all loaded scripts retire legacy mutations',()=>{
  const manifest=require('../plugin.json');
  assert.equal(manifest.min_agent_version,'0.3.95');
  const ids=manifest.contributes.views[0].external_capabilities;
  for(const id of ['host.todo.ingest.v1','host.todo.completed.v1','host.work.read.v1','host.work.contact.v1'])assert.ok(ids.includes(id));
  assert.ok(!ids.includes('host.work.change.v1'));
  const load=name=>fs.readFileSync(path.join(__dirname,'../ui',name),'utf8');
  for(const [,filename,version] of load('index.html').matchAll(/<script src="([^?]+)\?v=([^"]+)"/g)){
    assert.equal(version,manifest.version);
    assert.doesNotMatch(load(filename),/host\.work\.change|work-log\.(item\.(update|upsert|delete|references)|plan\.(auto|save))|call\('(confirm|handoff|log)'/);
  }
});
