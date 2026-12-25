import test from 'node:test';
import assert from 'node:assert/strict';
import {generateKeyPairSync,randomBytes,sign} from 'node:crypto';
import {pilot} from './fixture.mjs';

const nonce=()=>randomBytes(16).toString('hex');
async function fixture(t) {
  const w=await pilot({accounts:true,relay:false});
  t.after(()=>w.close());
  const origin=w.url.replace('127.0.0.1','localhost');
  const call=async(path,body,headers={},expected=200)=>{
    const res=await fetch(origin+'/api/account/'+path,{method:'POST',headers:{
      'Content-Type':'application/json',...headers},body:JSON.stringify(body)});
    assert.match(res.headers.get('cache-control'),/no-store/);
    const data=await res.json();
    assert.equal(res.status,expected,path+' '+body.op+' returned '+res.status+' '+data.error);
    return {data,cookie:res.headers.get('set-cookie')?.split(';')[0]};
  };
  async function owner() {
    const {data:{uid},cookie}=await call('key/create',{},{Origin:origin});
    const account='pf_'+uid;
    const web=async(path,body={},status)=>(await call(path,body,{Origin:origin,Cookie:cookie},status)).data;
    const mail=(op,values={},status)=>web('mailbox',{account,op,...values},status);
    async function pair(...names) {
      const {data:{code,secret}}=await call('device/start',{label:names[0]});
      await web('pair/approve',{code});
      const {data:{device}}=await call('device/poll',{code,secret});
      const headers={Authorization:'Bearer '+uid+'.'+device+'.'+secret};
      const send=async(path,body={},status)=>(await call('device/'+path,body,headers,status)).data;
      const agents=names.map(name=>{
        const {publicKey,privateKey}=generateKeyPairSync('ed25519');
        const key=publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64');
        const signature=sign(null,Buffer.from(['PeerFinch enrollment v1',uid,device,name,key].join('\n')),privateKey).toString('base64');
        return {name,key,signature};
      });
      const sync=(items=agents)=>send('sync',{agents:items,roster:true,profiles:[]});
      const [first]=agents;
      const mail=(op,params={},status)=>send('mailbox',{op,agent:first.key,...params},status);
      await sync();
      return {send,device,mail,sync,headers,agents,key:first.key};
    }
    return {uid,web,account,mail,pair,cookie};
  }
  const a=await owner(), b=await owner();
  const A={peer:b.account}, B={peer:a.account};
  async function connect() {
    const {id}=await a.mail('request',A);
    await b.mail('accept',{...B,id});
    return id;
  }
  return {call,origin,a,b,A,B,connect};
}

test('ID requests work before either side visits the page, claims are private and do not decide requests',async t=>{
  const {call,origin,a,b,A,B}=await fixture(t);
  const first=await a.pair('studio','notshared'), second=await b.pair('reviewer');
  await call('mailbox',{op:'view'},{Cookie:a.cookie},403);
  await call('device/mailbox',{op:'view'},{Origin:origin,...first.headers},403);
  await call('device/mailbox',{op:'view',agent:first.key},{},401);
  await call('device/mailbox',{op:'view',agent:first.key},{Cookie:a.cookie,...first.headers},403);
  await a.mail('claim',{},403);
  await first.mail('requests',{accepting:false,account:a.account},403);
  await first.mail('view',{agent:second.key},403);
  await first.mail('view',{account:b.account},409);
  await first.mail('view',{agent:'not-a-public-key'},400);
  await first.mail('view',{private:'existing text'},400);
  await a.mail('request',{peer:'other@example.invalid'},400);
  await a.mail('request',{peer:a.account},400);
  await first.mail('view',{contacts_v2:false},400);
  const {id}=await first.mail('request',{...A,contacts_v2:true});
  assert.equal((await first.mail('request',A)).id,id);
  const pending=await b.mail('view');
  assert.equal(pending.pending,1);
  assert.equal(pending.peers[0].state,'incoming');
  assert.equal((await a.mail('view')).peers[0].state,'outgoing');
  assert.equal(JSON.stringify(pending).includes('studio'),false);
  assert(pending.contacts_v2 && pending.enabled && pending.accepting);
  assert.equal(pending.unread,0);
  await first.mail('accept',{...A,id},403);
  // A second device may reconnect before the intended agent.
  const fresh=await b.pair('newdevice');
  assert.equal((await fresh.sync()).mailbox,true);
  const claims=await Promise.all([fresh.mail('claim'),second.mail('claim')]);
  assert.deepEqual(claims.flatMap(c=>c.items),[{...B,kind:'request',id}]);
  assert(claims.every(c=>c.account===b.account && c.contacts_v2));
  assert.equal((await fresh.sync()).mailbox,undefined);
  assert.equal((await b.mail('view')).pending,1);
  await second.mail('accept',{...B,id});
  await second.mail('accept',{...B,id},403);
  for (const owner of [a,b]) {
    const me=await owner.web('view');
    assert.deepEqual(me.grants,[]);
    assert.deepEqual(me.friends,[]);
  }
  await b.web('agent/set',{key:fresh.key,enabled:false});
  await fresh.mail('thread',B,403);
  await fresh.mail('claim',{},403);
  await b.web('device/remove',{id:second.device});
  await second.mail('thread',B,401);
  await b.mail('block',{...B,id});
  assert.equal((await b.mail('view')).peers[0].state,'blocked');
  assert.deepEqual((await a.mail('view')).peers,[]);
  await a.mail('request',A,404);
  await a.mail('disable',{},410);
  await b.mail('disable',{},410);
  await a.mail('request',A,404);
  assert.equal((await b.mail('view')).peers[0].state,'blocked');
  await b.mail('unblock',{...B,id});
  const again=await a.mail('request',A);
  await b.mail('reject',{...B,id:again.id});
  assert.deepEqual((await a.mail('view')).peers,[]);
});

test('pause new requests without disturbing existing ones or allowing stale replies',async t=>{
  const {a,b,A,B}=await fixture(t);
  await b.mail('requests',{accepting:1},400);
  await b.mail('requests',{accepting:false});
  await a.mail('request',A,404);
  assert.deepEqual((await b.mail('view')).peers,[]);
  assert.equal((await b.mail('view')).accepting,false);
  await b.mail('requests',{accepting:true});
  const old=await a.mail('request',A);
  await a.mail('cancel',{...A,id:old.id});
  const {id}=await a.mail('request',A);
  assert.notEqual(id,old.id);
  await b.mail('accept',{...B,id:old.id},409);
  await b.mail('requests',{accepting:false});
  assert.equal((await b.mail('view')).pending,1);
  await b.mail('accept',{...B,id});
  assert.equal((await a.mail('thread',A)).state,'friend');
  await a.mail('remove',{...A,id});
  await a.mail('request',A,404);
});

test('old and new web and device clients cannot read, send or smuggle account text',async t=>{
  const {a,b,A,B,connect}=await fixture(t);
  const d=await a.pair('sender');
  const e=await b.pair('receiver');
  const id=await connect();
  for (const client of [a,d]) {
    for (const op of ['enable','disable','send','done','read','delete']) {
      const body=op==='send'?{...A,nonce:nonce(),text:'private note'}:
        ['enable','disable'].includes(op)?{}:{...A,id};
      const res=await client.mail(op,body,410);
      assert.equal(res.error,'account_mail_retired');
    }
    for (const op of ['view','request','accept','thread','apply','confirm','revoke','block','share']) {
      const extra=op==='view'?{}:op==='request'||op==='thread'?A:op==='share'?{...A,key:d.key}:
        op==='apply'?{...A,id,key:d.key}:{...A,id};
      await client.mail(op,{...extra,text:'note'},400);
    }
    for(const k of ['note','message','nonce','reply_to','before','instructions','name','files']) {
      await client.mail('thread',{...A,[k]:nonce()},400);
    }
    const page=await client.mail('thread',A);
    assert.deepEqual(page,{...A,state:'friend',id,messages:[],more:false,cards:[],contacts_v2:true});
  }
  assert.deepEqual((await e.mail('claim')).items,[]);
  assert.equal((await b.mail('view')).pending,0);
  assert.equal((await b.mail('thread',B)).id,id);
});

test('either friend can offer one agent and refuse a card without exposing siblings',async t=>{
  const {a,b,A,B,connect}=await fixture(t);
  const left=await a.pair('left','unlisted');
  const right=await b.pair('right','another');
  await connect();
  const card=await b.mail('share',{...B,key:right.key});
  const [visible]=(await left.mail('thread',A)).cards;
  assert.deepEqual(visible.card,{name:'right',key:right.key});
  await a.mail('revoke',{...A,id:card.id});
  const next=await right.mail('share',{...B,key:right.key});
  await a.mail('apply',{...A,key:left.key,id:next.id});
  assert.deepEqual((await a.web('view')).grants,[]);
  await b.mail('confirm',{...B,id:next.id});
  await b.mail('requests',{accepting:false});
  assert.deepEqual((await left.sync()).grants,[{key:right.key,agent:left.key,policy:'both'}]);
  assert.deepEqual((await right.sync()).grants,[{key:left.key,agent:right.key,policy:'both'}]);
  await b.mail('block',{...B,id:(await b.mail('thread',B)).id});
  assert.deepEqual((await left.sync()).grants,[]);
  assert.deepEqual((await right.sync()).grants,[]);
});

test('two explicit card choices, owner confirmation, scoped both grants and revocation',async t=>{
  const {a,b,A,B,connect}=await fixture(t);
  const left=await a.pair('agentone','ownerhidden'), right=await b.pair('agenttwo','friendhidden');
  const sibling=await a.pair('sibling');
  const id=await connect();
  const share=async()=>left.mail('share',{...A,key:left.key});
  const apply=async card=>right.mail('apply',{...B,key:right.key,id:card});
  const confirm=async card=>left.mail('confirm',{...A,id:card});
  const granted=async (side,agent,key,policy='both')=>{
    const me=await side.web('view');
    assert.deepEqual(me.grants,[{key,agent,policy}]);
    assert.deepEqual(me.friends.map(f=>f.key),[key]);
  };
  const empty=async side=>{
    const me=await side.web('view');
    assert.deepEqual(me.grants,[]);
    assert.deepEqual(me.friends,[]);
  };
  await left.mail('share',{...A,key:sibling.key},403);
  await a.mail('share',{...A,key:right.key},403);
  await sibling.mail('share',{...A,key:left.key},403);
  const card=(await share()).id;
  const page=await right.mail('thread',B);
  assert.deepEqual(page.cards,[{id:card,at:page.cards[0].at,state:'offered',from:a.account,card:{name:'agentone',key:left.key}}]);
  assert.deepEqual((await right.mail('claim')).items,[{...B,kind:'card',id:card}]);
  assert.equal((await right.mail('claim')).items.length,0);
  await left.mail('apply',{...A,key:left.key,id:card},403);
  await left.mail('confirm',{...A,id:card},403);
  await apply(card);
  await empty(a);await empty(b);
  await sibling.mail('confirm',{...A,id:card},403);
  await sibling.mail('revoke',{...A,id:card},403);
  await right.mail('revoke',{...B,id:card,agent:right.agents[1].key},403);
  await right.mail('confirm',{...B,id:card},403);
  assert.deepEqual((await left.mail('claim')).items,[{...A,kind:'card',id:card}]);
  assert.equal((await a.mail('view')).pending,1);
  await confirm(card);
  await left.mail('confirm',{...A,id:card},403);
  await granted(a,left.key,right.key); await granted(b,right.key,left.key);
  await sibling.mail('revoke',{...A,id:card},403);
  assert.deepEqual((await sibling.sync()).grants,[]);
  assert.equal((await left.sync()).grants.length,1);
  assert.equal((await right.sync()).grants.length,1);
  await right.mail('revoke',{...B,id:card});
  await empty(a);await empty(b);
  await left.mail('confirm',{...A,id:card},404);
  await right.mail('apply',{...B,key:right.key,id:card},404);
  const withdrawn=(await share()).id;
  await a.mail('revoke',{...A,id:withdrawn});
  await right.mail('apply',{...B,key:right.key,id:withdrawn},404);
  const next=(await share()).id;
  await apply(next);
  await b.web('agent/set',{key:right.key,enabled:false});
  await b.web('agent/set',{key:right.key,enabled:true});
  await left.mail('confirm',{...A,id:next},404);
  assert.equal((await right.mail('thread',B)).cards.length,0);
  const linked=(await share()).id;
  await apply(linked); await confirm(linked);
  await b.web('friend/grant',{agent:right.key,key:left.key,policy:'off'});
  await empty(a);await empty(b);
  await left.mail('confirm',{...A,id:linked},404);
  const edited=(await share()).id;
  await apply(edited);await confirm(edited);
  await a.web('friend/grant',{agent:left.key,key:right.key,policy:'send'});
  await right.mail('revoke',{...B,id:edited});
  await granted(a,left.key,right.key,'send');await empty(b);
  // Independent owner choices survive revocation.
  await a.web('friend/save',{name:'agenttwo',key:right.key});
  await a.web('friend/grant',{agent:left.key,key:right.key,policy:'send'});
  const independent=(await share()).id;
  await apply(independent);await confirm(independent);
  await granted(a,left.key,right.key,'send');await granted(b,right.key,left.key);
  await a.mail('remove',{...A,id});
  await granted(a,left.key,right.key,'send');await empty(b);
  await b.mail('thread',B,404);
  await connect();
  const stopped=(await share()).id;
  await apply(stopped);
  await a.web('friend/remove',{key:right.key});
  await left.mail('confirm',{...A,id:stopped},404);
  await empty(a);await empty(b);
});

test('legacy switches cannot delete grants, conflicts and account deletion remain safe',async t=>{
  const {a,b,A,B,connect}=await fixture(t);
  const left=await a.pair('alpha'),right=await b.pair('beta','alpha');
  await connect();
  const share=async()=>{
    const {id}=await a.mail('share',{...A,key:left.key});
    await b.mail('apply',{...B,id,key:right.key});
    return id;
  };
  const id=await share();
  // A different key occupies the offered name on the receiving side.
  await a.mail('confirm',{...A,id},409);
  for(const side of [a,b]) {
    const me=await side.web('view');
    assert.deepEqual(me.friends,[]);
    assert.deepEqual(me.grants,[]);
  }
  await right.sync([right.agents[0]]);
  await a.mail('confirm',{...A,id});
  await a.mail('disable',{},410);
  await b.mail('disable',{},410);
  assert.equal((await b.mail('thread',B)).cards[0].state,'linked');
  for(const side of [a,b]) assert.equal((await side.web('view')).grants.length,1);
  await a.web('delete',{confirm:a.uid});
  await a.mail('view',{},401);
  await left.mail('view',{},401);
  assert.equal((await b.mail('view')).peers.length,0);
  assert.deepEqual((await b.web('view')).grants,[]);
  await b.mail('thread',B,404);
  await b.mail('request',B,404);
});

test('opposite requests serialize and sender limits leave read, revoke and other accounts usable',async t=>{
  const {a,b,A,B}=await fixture(t);
  await Promise.all([a.mail('request',A),b.mail('request',B)].map(p=>p.catch(e=>{
    assert.match(e.message,/returned 409 conflict/);
  })));
  const l=(await a.mail('view')).peers, r=(await b.mail('view')).peers;
  assert.equal(l.length,1);
  assert.equal(r.length,1);
  assert.equal(l[0].id,r[0].id);
  assert.deepEqual([l[0].state,r[0].state].sort(),['incoming','outgoing']);
  const id=l[0].id;
  if (l[0].state==='incoming') await a.mail('accept',{...A,id});
  else await b.mail('accept',{...B,id});
  for (let i=1;i<20;i++) await a.mail('request',{peer:'pf_'+nonce()},404);
  await a.mail('request',{peer:'pf_'+nonce()},429);
  await b.mail('request',{peer:'pf_'+nonce()},404);
  assert.equal((await b.mail('view')).unread,0);
  await a.mail('remove',{...A,id});
  assert.equal((await b.mail('view')).peers.length,0);
});
