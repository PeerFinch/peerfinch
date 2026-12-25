import assert from 'node:assert/strict';
import test from 'node:test';
import {generateKeyPairSync, randomBytes, sign, timingSafeEqual} from 'node:crypto';

// Only in-memory state. Run the real account API and directory against
// synthetic sessions, approved devices and pre-upgrade relationship records.
crypto.subtle.timingSafeEqual ??= timingSafeEqual;
const {accountAPI} = await import('../worker/accounts.mjs');
const {CloudAccount} = await import('../worker/directory.mjs');
const origin = 'http://localhost';
const day = 86400000;
const nonce = () => randomBytes(16).toString('hex');
const clone = structuredClone;

class MemoryStorage {
  data = new Map();
  get(k) {
    if (Array.isArray(k)) return new Map(k.filter(x => this.data.has(x)).map(x => [x,this.get(x)]));
    return clone(this.data.get(k));
  }
  put(k,v) { this.data.set(k,clone(v)); }
  delete(k) { this.data.delete(k); }
  deleteAll() { this.data.clear(); this.deleteAlarm(); }
  setAlarm(ms) { this.wake = ms; }
  deleteAlarm() { this.wake = undefined; }
  async transaction(run) {
    const before = clone(this.data), alarm = this.wake;
    try { return await run(this); }
    catch (error) { this.data = before; this.wake = alarm; throw error; }
  }
}

function simulation() {
  // Tests are sequential. No concurrency, replica, eviction or real timer guarantees.
  const objects = new Map();
  const env = {ACCOUNT_ORIGIN:origin, ACCOUNTS:{idFromName:id => id, get(id) {
    if (!objects.has(id)) {
      const storage = new MemoryStorage();
      const instance = new CloudAccount({storage, blockConcurrencyWhile:run => run(), getWebSockets:() => []}, env);
      objects.set(id, {
        storage, alarm:() => instance.alarm(),
        fetch(url,init) {
          assert.equal(new URL(url).origin,'https://accounts.internal');
          return instance.fetch(new Request(url,init));
        }
      });
    }
    return objects.get(id);
  }}};
  async function call(path,body={},headers={},expected=200) {
    const url = new URL('/api/account/'+path,origin);
    const req = new Request(url,{method:'POST',headers:{'Content-Type':'application/json',...headers},body:JSON.stringify(body)});
    const res = await accountAPI(req,env,url);
    assert.match(res.headers.get('cache-control'),/no-store/);
    const data = await res.json();
    assert.equal(res.status,expected,path+' '+(body.op||'')+' '+(data.error||''));
    return {data,cookie:res.headers.get('set-cookie')?.split(';')[0]};
  }
  async function owner() {
    const {data:{uid},cookie} = await call('key/create',{},{Origin:origin});
    const account = 'pf_'+uid;
    const web = async (path,body={},expected) => (await call(path,body,{Origin:origin,Cookie:cookie},expected)).data;
    const mail = (op,args={},expected) => web('mailbox',{account,op,...args},expected);
    const obj = objects.get('owner:'+uid);
    const record = () => obj.storage.get('record');
    async function pair(...names) {
      const {data:{code,secret}} = await call('device/start',{label:names[0]});
      await web('pair/approve',{code});
      const {data:{device}} = await call('device/poll',{code,secret});
      const auth = {Authorization:'Bearer '+[uid,device,secret].join('.')};
      const send = async (path,body={},expected) => (await call('device/'+path,body,auth,expected)).data;
      const agents = names.map(name => {
        const {publicKey,privateKey} = generateKeyPairSync('ed25519');
        const key = publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64');
        const message = ['PeerFinch enrollment v1',uid,device,name,key].join('\n');
        return {name,key,signature:sign(null,Buffer.from(message),privateKey).toString('base64')};
      });
      const sync = (items=agents) => send('sync',{agents:items,roster:true,profiles:[]});
      const key = agents[0].key;
      const mail = (op,args={},expected) => send('mailbox',{op,agent:key,...args},expected);
      await sync();
      return {device,agents,key,mail,sync};
    }
    return {uid,account,web,mail,record,pair,obj,storage:obj.storage};
  }
  return {owner,objects,env};
}

test('a scoped rollout isolates accounts in both directions and cannot revive retired actions',async()=>{
  const {owner,env}=simulation();
  const a=await owner(), b=await owner(), c=await owner();
  const third=await c.pair('third');
  env.ACCOUNT_CARDS_PILOT=[a.uid,b.uid].join(',');
  await a.mail('request',{peer:c.account},404);
  await third.mail('request',{peer:a.account},404);
  await c.mail('view',{},404);
  assert.deepEqual(c.record().mail.peers,[]);
  const {id}=await a.mail('request',{peer:b.account});
  await b.mail('accept',{id,peer:a.account});
  env.ACCOUNT_CARDS_PILOT='paused';
  await a.mail('view',{},404);
  await b.mail('disable',{},410);
  await third.mail('send',{text:'retired'},410);
  delete env.ACCOUNT_CARDS_PILOT;
  assert.equal((await b.mail('view')).peers[0].id,id);
  assert.equal((await third.mail('view')).pending,0);
});

async function setup() {
  const {owner,objects} = simulation();
  const a = await owner(), b = await owner();
  const left = await a.pair('left','unchosenleft'), right = await b.pair('right','unchosenright');
  const A = {peer:b.account}, B = {peer:a.account};
  const thread = () => objects.get('thread:'+[a.uid,b.uid].sort().join(':'));
  const request = async () => (await a.mail('request',A)).id;
  async function connect() {
    const id = await request();
    await b.mail('accept',{...B,id});
    return id;
  }
  const share = async () => (await left.mail('share',{...A,key:left.key})).id;
  const apply = id => right.mail('apply',{...B,id,key:right.key});
  const confirm = id => left.mail('confirm',{...A,id});
  async function link() {
    const id = await share();
    await apply(id);
    await confirm(id);
    return id;
  }
  return {a,b,left,right,A,B,thread,request,connect,share,apply,confirm,link};
}


function legacy(a,b,thread,{body=true,at=Date.now()}={}) {
  const pair=thread().storage;
  const row=pair.get('record');
  delete row.contacts_v2;
  row.messages=body?[{id:nonce(),from:a.uid,nonce:nonce(),text:'legacy body',at,via:'web'}]:[];
  row.retired=body?[{from:a.uid,id:nonce(),nonce:nonce(),at}]:[];
  pair.put('record',row);
  for (const side of [a,b]) {
    const record=side.record();
    if(body) record.mail.sends=[at];
    for (const p of record.mail.peers) {
      delete p.contacts_v2;
      if (body && side===b) {
        p.unread=1;
        p.pending++;
        p.available=true;
      }
    }
    side.storage.put('record',record);
  }
  return {messages:row.messages,retired:row.retired};
}

function relations(a) {
  const {mail:{epoch,peers,created},friends,grants}=a.record();
  return {epoch,peers:peers.map(({id,peer,state,seals})=>({id,peer,state,seals})),created,friends,grants};
}

test('accounts without a previous mailbox can exchange IDs while the recipient is away',async()=>{
  const {a,b,request,B}=await setup();
  for (const side of [a,b]) {
    const record=side.record();
    delete record.mail;
    side.storage.put('record',record);
  }
  const id=await request();
  assert.equal((await b.mail('view')).peers[0].id,id);
  await b.mail('accept',{...B,id});
  assert.equal((await a.mail('view')).peers[0].state,'friend');
});

for (const first of ['view','thread','sync','claim','alarm']) {
  test('mixed legacy thread rebuilt on '+first+' without changing grants or repeating claims',async()=>{
    const {a,b,left,right,A,B,thread,connect,link,share}=await setup();
    await connect();
    const linked=await link();
    await a.web('friend/grant',{agent:left.key,key:right.key,policy:'send'});
    const offered=await share();
    const before=[a,b].map(relations);
    const hidden=legacy(a,b,thread);
    let claimed;
    if(first==='view') assert.equal((await b.mail('view')).pending,1);
    if(first==='thread') assert.deepEqual((await right.mail('thread',B)).messages,[]);
    if(first==='sync') assert.equal((await right.sync()).mailbox,true);
    if(first==='claim') claimed=await right.mail('claim');
    if(first==='alarm') await thread().alarm();
    const row=thread().storage.get('record');
    assert(row.contacts_v2 && !('messages' in row) && !('retired' in row));
    assert.deepEqual(thread().storage.get('legacyMail'),hidden);
    assert.equal(thread().storage.get('legacyDue'),hidden.messages[0].at+30*day);
    assert.deepEqual([a,b].map(relations),before);
    for(const side of [a,b]) {
      const box=side.record().mail;
      assert(!('sends' in box));
      assert.equal(box.peers[0].unread,0);
      assert.equal(box.peers[0].pending,side===a?0:1);
      await side.mail('disable',{},410);
    }
    assert.deepEqual((claimed||await right.mail('claim')).items,[{peer:a.account,kind:'card',id:offered}]);
    assert.deepEqual((await right.mail('claim')).items,[]);
    assert.equal((await right.sync()).mailbox,undefined);
    assert.equal((await b.mail('view')).pending,1);
    assert.deepEqual((await a.mail('thread',A)).cards.map(c=>c.id),[linked,offered]);
    const visible=JSON.stringify([row,a.record(),b.record(),await b.mail('thread',B),await right.sync()]);
    for(const m of [...hidden.messages,...hidden.retired]){
      for(const field of [m.text,m.id,m.nonce].filter(Boolean)) assert(!visible.includes(field));
    }
    await b.mail('revoke',{...B,id:linked});
    assert.deepEqual(thread().storage.get('legacyMail'),hidden);
    assert.equal(a.record().grants[0].policy,'send');
    assert.deepEqual(b.record().grants,[]);
  });
}

for(const action of ['remove','block','unblock','reconnect']){
  test('the original V1 deadline survives '+action+' and cold alarms',async t=>{
    t.mock.timers.enable({apis:['Date'],now:Date.UTC(2026,3,1)});
    const {a,b,A,B,right,thread,connect}=await setup();
    const id=await connect();
    const deadline=Date.now()+120000;
    const hidden=legacy(a,b,thread,{at:deadline-30*day});
    const pair=thread().storage;
    await b.mail(action==='block'||action==='unblock'?'block':'remove',{...B,id});
    if(action==='unblock')await b.mail('unblock',{...B,id});
    if(action==='reconnect'){
      assert.notEqual(await connect(),id);
      assert.deepEqual((await a.mail('thread',A)).messages,[]);
      assert.deepEqual((await right.mail('claim')).items,[]);
    }
    const expected=action==='block'?'blocked':action==='reconnect'?'friend':undefined;
    assert.equal(pair.get('record')?.state,expected);
    assert.deepEqual(pair.get('legacyMail'),hidden);
    assert.equal(pair.get('legacyDue'),deadline);
    assert.equal(pair.wake,deadline);
    t.mock.timers.tick(119999);
    pair.deleteAlarm();
    await thread().alarm();
    assert.equal(pair.wake,deadline);
    assert.deepEqual(pair.get('legacyMail'),hidden);
    t.mock.timers.tick(1);
    pair.deleteAlarm();
    await thread().alarm();
    assert.equal(pair.get('legacyMail'),undefined);
    assert.equal(pair.get('legacyDue'),undefined);
    assert.equal(pair.wake,undefined);
    assert.equal(pair.get('record')?.state,expected);
  });
}

test('a missing pre-upgrade container is not an owner deletion',async()=>{
  const {a,b,thread,connect}=await setup();
  await connect();
  const hidden=legacy(a,b,thread);
  const record=b.record();
  delete record.mail;
  b.storage.put('record',record);
  await thread().alarm();
  const pair=thread().storage;
  assert.equal(pair.get('record'),undefined);
  assert.deepEqual(pair.get('legacyMail'),hidden);
  assert.equal(pair.wake,hidden.messages[0].at+30*day);
});

test('a failed split leaves the V1 payload and original alarm intact for a safe retry',async()=>{
  const {a,b,thread,connect}=await setup();
  await connect();
  const hidden=legacy(a,b,thread,{at:Date.now()-day});
  const pair=thread().storage;
  const deadline=hidden.messages[0].at+30*day;
  pair.setAlarm(deadline);
  const before=pair.get('record');
  const put=pair.put.bind(pair);
  pair.put=(key,value)=>{
    if(key==='legacyDue')throw Error('interrupted write');
    put(key,value);
  };
  assert.deepEqual(await b.mail('view',{},503),{error:'unavailable'});
  assert.deepEqual(pair.get('record'),before);
  assert.equal(pair.get('repair'),undefined);
  assert.equal(pair.get('legacyMail'),undefined);
  assert.equal(pair.wake,deadline);
  delete pair.put;
  assert.equal((await b.mail('view')).pending,0);
  assert.deepEqual(pair.get('legacyMail'),hidden);
  assert.equal(pair.wake,deadline);
});

for(const when of ['before migration','after migration']){
  test('explicit owner deletion clears retained V1 data '+when,async()=>{
    const {a,b,thread,connect}=await setup();
    await connect();
    const hidden=legacy(a,b,thread);
    const pair=thread().storage;
    if(when==='after migration'){
      await a.mail('view');
      assert.deepEqual(pair.get('legacyMail'),hidden);
    }
    await a.web('delete',{confirm:a.uid});
    assert.equal(pair.get('legacyMail'),undefined);
    assert.equal(pair.get('legacyDue'),undefined);
    assert.equal(pair.get('record'),undefined);
    assert.equal(pair.wake,undefined);
    assert.deepEqual((await b.mail('view')).peers,[]);
  });
}

test('legacy unread text alone yields neither an account alert nor a pending item',async()=>{
  const {a,b,right,thread,connect}=await setup();
  await connect();
  legacy(a,b,thread);
  assert.equal((await right.sync()).mailbox,undefined);
  const view=await b.mail('view');
  assert.equal(view.unread+view.pending,0);
  assert.deepEqual((await right.mail('claim')).items,[]);
  assert.equal(view.peers[0].state,'friend');
});

test('a legacy block survives refresh, device restart and every obsolete switch',async()=>{
  const {a,b,A,B,right,thread,request}=await setup();
  const id=await request();
  await b.mail('block',{...B,id});
  legacy(a,b,thread,{body:false});
  const before=relations(b);
  await right.sync();
  for(const side of [a,b]) for(const op of ['disable','enable']) await side.mail(op,{},410);
  assert.deepEqual(relations(b),before);
  await a.mail('request',A,404);
  await b.mail('unblock',{...B,id});
  assert.notEqual(await request(),id);
});

test('a V1 pair with expired history does not leak its last send time',async()=>{
  const {a,b,thread,connect}=await setup();
  await connect();
  legacy(a,b,thread,{body:false});
  assert(thread().storage.get('record').updated>0);
  assert.equal((await b.mail('view')).peers[0].updated,0);
  assert.equal((await a.mail('view')).peers[0].updated,0);
});

// Interleave another authorized operation after the pair has committed, before
// the original caller refreshes its view. Never replay the original writes.
function afterRefresh(pair,fn) {
  const original=pair.fetch;
  pair.fetch=async (url,init)=>{
    const result=await original(url,init);
    if (url.endsWith('/thread/refresh')) {
      pair.fetch=original;
      await fn();
    }
    return result;
  };
}
test('a delayed migration cannot undo a later pause from a second tab',async()=>{
  const {a,b,thread,connect}=await setup();
  await connect();
  legacy(a,b,thread);
  afterRefresh(thread(),()=>b.mail('requests',{accepting:false}));
  assert.equal((await b.mail('requests',{accepting:true})).accepting,false);
  assert.equal(b.record().mail.accepting,false);
});

test('a second enrollment during refresh is not withdrawn by the original device sync',async()=>{
  const {a,b,right,thread,connect}=await setup();
  await connect();
  await right.sync(right.agents.slice(0,1));
  legacy(a,b,thread);
  afterRefresh(thread(),()=>right.sync());
  const result=await right.sync(right.agents.slice(0,1));
  assert.equal(result.mailbox,undefined);
  assert.equal(result.agents.length,2);
  assert.equal(b.record().agents.length,2);
});

test('a legacy owner or pair cannot stamp V1 message data as card-only',async()=>{
  const {a,b,left,A,thread,connect}=await setup();
  await connect();
  await b.mail('share',{peer:a.account,key:b.record().agents[0].key});
  const old=()=>Response.json({messages:[{text:'old text'}],items:[{kind:'message'}],unread:1});
  const expected={error:'sync_required'};
  const original=thread().fetch;
  thread().fetch=old;
  assert.deepEqual(await a.mail('thread',A,409),expected);
  assert.deepEqual(await left.mail('claim',{},409),expected);
  thread().fetch=original;
  b.obj.fetch=old;
  assert.deepEqual(await a.mail('thread',A,409),expected);
  assert.deepEqual(await b.mail('view',{},409),expected);
});

test('V1 claims stay consumed while unanswered requests and card choices remain actionable',async()=>{
  const {a,b,left,right,A,B,thread,request,share,apply,confirm}=await setup();
  const id=await request();
  assert.deepEqual((await right.mail('claim')).items,[{...B,kind:'request',id}]);
  legacy(a,b,thread,{body:false});
  assert.equal((await b.mail('view')).pending,1);
  assert.deepEqual((await right.mail('claim')).items,[]);
  await b.mail('accept',{...B,id});
  const card=await share();
  await apply(card);
  assert.deepEqual((await left.mail('claim')).items,[{...A,kind:'card',id:card}]);
  legacy(a,b,thread);
  assert.deepEqual((await left.mail('claim')).items,[]);
  assert.equal((await a.mail('view')).pending,1);
  assert.equal((await b.mail('view')).pending,0);
  assert.deepEqual(a.record().grants,[]);
  await confirm(card);
  assert.equal((await b.mail('thread',B)).cards[0].state,'linked');
  assert.equal(a.record().grants.length,1);
  assert.equal(b.record().grants.length,1);
});
