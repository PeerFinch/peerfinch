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
    await a.mail('enable');await b.mail('enable');
    const {id}=await a.mail('request',A);
    await b.mail('accept',{...B,id});
    return id;
  }
  return {call,origin,a,b,A,B,connect};
}

test('opt-in account mail: authenticated, account-wide, private and deduplicated',async t=>{
  const {call,origin,a,b,A,B}=await fixture(t);
  const first=await a.pair('studio','notshared'), second=await b.pair('reviewer');
  await call('mailbox',{op:'view'},{Cookie:a.cookie},403);
  await call('device/mailbox',{op:'view'},{Origin:origin,...first.headers},403);
  await call('device/mailbox',{op:'view',agent:first.key},{},401);
  await call('device/mailbox',{op:'view',agent:first.key},{Cookie:a.cookie,...first.headers},403);
  await a.mail('claim',{},403);
  await first.mail('disable',{},403);
  await first.mail('view',{agent:second.key},403);
  await first.mail('view',{account:b.account},409);
  await first.mail('view',{agent:'not-a-public-key'},400);
  await first.mail('view',{private:'existing text'},400);
  await a.mail('request',{peer:'other@example.invalid'},400);
  await a.mail('request',{peer:a.account},400);
  assert.deepEqual(await a.mail('view'),{account:a.account,enabled:false,unread:0,pending:0,peers:[]});
  await first.mail('request',A,409);
  assert.equal((await first.mail('enable')).enabled,true);
  await first.mail('request',A,404);
  await b.mail('enable');
  const {id}=await first.mail('request',A);
  assert.equal((await first.mail('request',A)).id,id);
  const pending=await b.mail('view');
  assert.equal(pending.pending,1);
  assert.equal(pending.peers[0].state,'incoming');
  assert.equal((await a.mail('view')).peers[0].state,'outgoing');
  assert.equal(JSON.stringify(pending).includes('studio'),false);
  await a.mail('send',{...A,text:'not friends',nonce:nonce()},403);
  await first.mail('accept',{...A,id},403);
  assert.deepEqual((await second.mail('claim')).items,[{...B,kind:'request',id}]);
  await second.mail('accept',{...B,id});
  await second.mail('accept',{...B,id},403);
  for (const owner of [a,b]) {
    const me=await owner.web('view');
    assert.deepEqual(me.grants,[]);
    assert.deepEqual(me.friends,[]);
  }
  const msg={...A,text:'测试 <script>this is data only</script>',nonce:nonce()};
  for (const text of ['', '  ', '💡'.repeat(501), '\x00', '\ud800']) await first.mail('send',{...msg,text},400);
  await first.mail('send',{...msg,files:[]},400);
  const [m,m2]=await Promise.all([first.mail('send',msg),first.mail('send',msg)]);
  assert.deepEqual(m,m2);
  await first.mail('send',{...msg,text:'changed'},409);
  assert.equal((await first.mail('thread',A)).messages[0].sender,'studio');
  const page=await second.mail('thread',B);
  assert.deepEqual(page.messages,[{id:m.id,from:a.account,via:'agent',at:page.messages[0].at,text:msg.text,read:false,done:false}]);
  for (const s of ['studio','notshared',first.key,first.device,msg.nonce]) assert(!JSON.stringify(page).includes(s));
  const fresh=await b.pair('newdevice');
  const sync=await fresh.sync();
  assert.equal(sync.mailbox,true);
  assert(!JSON.stringify(sync).includes(msg.text));
  const claims=await Promise.all([fresh.mail('claim'),second.mail('claim')]);
  assert.deepEqual(claims.flatMap(c=>c.items),[{...B,kind:'message',id:m.id}]);
  assert.equal(claims[0].account,b.account);
  assert.equal((await fresh.sync()).mailbox,undefined);
  assert.equal((await fresh.mail('view')).unread,1);
  await first.mail('read',{...A,id:m.id},403);
  await second.mail('delete',{...B,id:m.id},403);
  await fresh.mail('read',{...B,id:m.id});
  assert.equal((await second.mail('view')).unread,0);
  assert.equal((await second.mail('view')).pending,1);
  await second.mail('done',{...B,id:m.id});
  assert.equal((await fresh.mail('view')).pending,0);
  assert.equal((await fresh.mail('thread',B)).messages[0].done,true);
  assert.equal((await first.mail('thread',A)).messages[0].done,false);
  await fresh.mail('send',{...B,nonce:nonce(),reply_to:m.id,text:'reply'});
  assert.equal((await first.mail('thread',A)).messages[1].reply_to,m.id);
  await a.mail('delete',{...A,id:m.id});
  assert.deepEqual(await first.mail('send',msg),m);
  assert.equal((await fresh.mail('thread',B)).messages.length,1);
  await b.web('agent/set',{key:fresh.key,enabled:false});
  await fresh.mail('thread',B,403);
  await fresh.mail('claim',{},403);
  await b.web('device/remove',{id:second.device});
  await second.mail('thread',B,401);
  await b.mail('block',{...B,id});
  assert.equal((await b.mail('view')).peers[0].state,'blocked');
  assert.deepEqual((await a.mail('view')).peers,[]);
  await a.mail('request',A,404);
  await first.mail('send',msg,404);
  await a.mail('disable');
  await a.mail('enable');
  await a.mail('request',A,404);
  assert.equal((await b.mail('view')).peers[0].state,'blocked');
  await b.mail('unblock',{...B,id});
  const next=await first.mail('request',A);
  await b.mail('accept',{...B,id},409);
  await a.mail('cancel',{...A,id:next.id});
  const again=await first.mail('request',A);
  await b.mail('reject',{...B,id:again.id});
  assert.deepEqual((await a.mail('view')).peers,[]);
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

test('unplug and deletion clear both copies, no replays or unilateral grants on conflict',async t=>{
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
  await a.mail('send',{...A,nonce:nonce(),text:'temporary'});
  assert.equal((await b.mail('thread',B)).messages.length,1);
  await a.mail('disable');
  assert.deepEqual((await b.mail('view')).peers,[]);
  for(const side of [a,b]) assert.deepEqual((await side.web('view')).grants,[]);
  await connect();
  const thread=await b.mail('thread',B);
  assert.equal(thread.messages.length+thread.cards.length,0);
  await a.mail('confirm',{...A,id},404);
  const later=await share();
  await a.mail('confirm',{...A,id:later});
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
  await a.mail('enable');
  await b.mail('enable');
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
  const sends=await Promise.all([
    a.mail('send',{...A,text:'left',nonce:nonce()}),
    b.mail('send',{...B,text:'right',nonce:nonce()})
  ]);
  for (const [side,target] of [[a,A],[b,B]]) {
    const page=await side.mail('thread',target);
    assert.deepEqual(page.messages.map(m=>m.id).sort(),sends.map(s=>s.id).sort());
  }
  for (let i=1;i<20;i++) await a.mail('request',{peer:'pf_'+nonce()},404);
  await a.mail('request',{peer:'pf_'+nonce()},429);
  await b.mail('request',{peer:'pf_'+nonce()},404);
  for (let i=1;i<60;i++) await a.mail('send',{...A,text:'new',nonce:nonce()});
  await a.mail('send',{...A,text:'limited',nonce:nonce()},429);
  assert.equal((await b.mail('view')).unread,60);
  await b.mail('send',{...B,text:'other account still active',nonce:nonce()});
  const recent=await b.mail('thread',B);
  assert.equal(recent.messages.length,20);
  assert(recent.more);
  const earlier=await b.mail('thread',{...B,before:recent.messages[0].id});
  assert.equal(earlier.messages.length,20);
  assert(!recent.messages.some(m=>earlier.messages.some(e=>m.id===e.id)));
  await a.mail('remove',{...A,id});
  assert.equal((await b.mail('view')).peers.length,0);
});
