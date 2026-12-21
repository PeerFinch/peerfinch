import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash,generateKeyPairSync,randomBytes,sign} from 'node:crypto';
import {pilot} from './fixture.mjs';

test('real workerd directory separates owner, link, device, and friend permissions',async()=>{
  const gift=randomBytes(32).toString('hex');
  const includedHash=createHash('sha256').update(gift).digest('hex');
  const w=await pilot({accounts:true,relay:false,includedHash});
  const origin=w.url.replace('127.0.0.1','localhost');
  const endpoint=origin+'/api/account/';
  const type={'Content-Type':'application/json'};
  const send=async(op,body,headers={},status=200)=>{
    const response=await fetch(endpoint+op,{method:'POST',body:JSON.stringify(body),headers:{...type,...headers}});
    assert.equal(response.status,status,op+' returned '+response.status);
    assert.match(response.headers.get('cache-control'),/no-store/);
    return {body:await response.json(),cookie:response.headers.get('set-cookie')};
  };
  function browser(){
    let cookie='';
    return async(op,body={},status=200)=>{
      const reply=await send(op,body,{Origin:origin,Cookie:cookie},status);
      if(reply.cookie) {
        assert.match(reply.cookie,/SameSite=Strict; HttpOnly/);
        cookie=reply.cookie.split(';')[0];
      }
      return reply.body;
    };
  }
  const first=browser(),second=browser(),other=browser();
  try {
    await send('key/create',{}, {},403);
    await send('key/create',{}, {Origin:'https://other.invalid'},403);
    await send('device/start',{label:'Browser'}, {Origin:origin},403);
    await send('device/start',{label:'Device',message:'private'}, {},400);
    await send('device/start',{label:'Device',file:'private'}, {},400);
    await send('device/start',{label:'bad\nlabel'}, {},400);
    await send('device/start',{label:'x'.repeat(2050)}, {},413);
    await first('view',{},401);
    const one=await first('key/create');
    assert.match(one.uid,/^[a-f0-9]{32}$/);
    assert.match(one.key,/^pfk1\.[a-f0-9]{32}\.[a-f0-9]{64}$/);
    await second('key/login',{key:one.key});
    const two=await other('key/create');
    assert.notEqual(one.uid,two.uid);
    const {body:pending}=await send('device/start',{label:'Main laptop'});
    assert.equal((await first('pair/view',{code:pending.code})).label,'Main laptop');
    const {code,secret}=pending;
    await send('device/poll',{code,secret:'0'.repeat(64)},{},410);
    assert((await send('device/poll',{code,secret})).body.pending);
    assert.deepEqual((await first('view')).devices,[]);
    await first('pair/approve',{code});
    await other('pair/approve',{code},409);
    const {uid,device}=(await send('device/poll',{code,secret})).body;
    assert.equal(uid,one.uid);
    const native={Authorization:'Bearer '+uid+'.'+device+'.'+secret};
    await send('view',{}, {...native,Origin:origin},403);
    await send('friend/save',{},native,403);
    // A paired agent cannot see orders, claim data or expand spending authority,
    // even with a valid private invitation. A browser cannot spend as a device.
    for(const operation of ['view','include','allow','revoke','buy','link','cancel','check','checkout']){
      await send('packs/'+operation,operation==='include'?{code:gift}:{},native,403);
    }
    await first('device/reserve',{},403);
    await first('device/release',{},403);
    await first('packs/buy',{sku:'relay-3',version:'packs-1',amount:114,request:'1'.repeat(32)},503);
    const inspection=await first('packs/view');
    assert.equal(inspection.available,0);
    assert.equal(inspection.availableForSale,false);
    assert.equal(inspection.purchases.length,0);
    await send('device/sync',{agents:[]},{Authorization:native.Authorization.replace(uid,two.uid)},401);
    const pair=generateKeyPairSync('ed25519');
    const agent={name:'studio',key:pair.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64')};
    const proof=(device,card)=>sign(null,Buffer.from(['PeerFinch enrollment v1',uid,device,card.name,card.key].join('\n')),pair.privateKey).toString('base64');
    const enroll=(signature,status)=>send('device/sync',{agents:[{...agent,signature}]},native,status);
    await enroll(proof('otherdevice',agent),403);
    assert.deepEqual((await first('view')).agents,[]);
    await enroll(proof(device,agent));
    // Names travel separately from permissions. A v1 poll must preserve
    // a newer, device-scoped update and return the original card shape.
    const named=(alias,revision,forDevice=device)=>({...agent,alias,revision,signature:sign(null,Buffer.from([
      'PeerFinch enrollment v2',uid,forDevice,agent.name,agent.key,revision,alias
    ].join('\n')),pair.privateKey).toString('base64')});
    const query=(item,profiles=[],status=200)=>send('device/sync',{agents:[item],profiles,roster:true},native,status);
    const studio=named('素材整理',101);
    await query({...studio,alias:'Wrong name'},[],403);
    await query(named('Device',100,'otherdevice'),[],403);
    await query({...studio,friend_alias:'Private'},[],400);
    for(const bad of ['<img>','Untrusted\ntext','x'.repeat(33),'X\u202eY','x\ufe0f','a  b',' Test']){
      await query(named(bad,100),[],400);
    }
    const initial=(await query(studio)).body;
    assert.deepEqual(initial.roster.devices,[{id:device,label:'Main laptop'}]);
    assert.deepEqual(initial.roster.aliases,[{key:agent.key,alias:studio.alias,revision:101}]);
    await query(named('Old',100));
    const legacy=(await enroll(proof(device,agent))).body;
    assert.equal(legacy.roster,undefined);
    assert.deepEqual(legacy.agents,[{...agent,device,enabled:true}]);
    const stored=(await first('view')).agents[0];
    assert.equal(stored.alias,studio.alias);
    assert.equal(stored.revision,undefined);
    assert.equal(stored.signature,undefined);
    assert.deepEqual((await other('view')).agents,[]);
    await first('friend/save',agent,409);
    await first('agent/set',{key:agent.key,enabled:false});
    assert.deepEqual((await enroll(proof(device,agent))).body.agents,[]);
    assert.deepEqual((await query(studio)).body.roster.paused,[{...agent,device}]);
    await first('agent/set',{key:agent.key,enabled:true});
    const external=generateKeyPairSync('ed25519');
    const friend={name:'editor',key:external.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64')};
    await first('friend/save',{...friend,message:'private'},400);
    const saved=await first('friend/save',friend);
    assert(!JSON.stringify(saved).includes(secret));
    assert.deepEqual(saved.grants,[]);
    assert.deepEqual((await other('view')).friends,[]);
    const grant={agent:agent.key,key:friend.key,policy:'both'};
    const shared=(alias,revision,to=agent)=>({agent:agent.key,key:friend.key,alias,revision,signature:sign(null,Buffer.from([
      'PeerFinch contact name v1',friend.name,friend.key,to.name,to.key,revision,alias
    ].join('\n')),external.privateKey).toString('base64')});
    const display=shared('Book review',8);
    await query(studio,[display]);
    assert.equal((await first('view')).friends[0].alias,undefined);
    await first('friend/grant',grant);
    await query(studio,[{...display,alias:'Fake'}, shared('Wrong',9,friend)]);
    assert.equal((await first('view')).friends[0].alias,undefined);
    await query(studio,[display]);
    await query(studio,[shared('Stale',7)]);
    assert.equal((await first('view')).friends[0].alias,display.alias);
    const oldClient=(await enroll(proof(device,agent))).body;
    assert.deepEqual(oldClient.grants,[grant]);
    assert.deepEqual(oldClient.friends,[friend]);
    await query(named('',102),[shared('',10)]);
    await query(studio,[display]);
    const erased=await first('view');
    assert.equal(erased.agents[0].alias,'');
    assert.equal(erased.friends[0].alias,'');
    assert.deepEqual((await first('friend/remove',{key:friend.key})).grants,[]);
    const rotate=await first('key/rotate');
    assert.notEqual(rotate.key,one.key);
    await second('view',{},401);
    await second('key/login',{key:one.key},401);
    await second('key/login',{key:rotate.key});
    await first('device/remove',{id:device});
    await enroll(proof(device,agent),401);
    assert.deepEqual((await second('view')).agents,[]);
    await first('delete',{confirm:two.uid},400);
    await first('delete',{confirm:one.uid});
    await second('view',{},401);
    await second('key/login',{key:rotate.key},401);
    // An isolated read burst (including a possible minute boundary)
    // cannot consume the owner's control budget. No public endpoints.
    let throttled=false;
    for(let i=0;i<245&&!throttled;i++){
      const r=await fetch(endpoint+'packs/view',{method:'POST',body:'{}',headers:{...type,Origin:origin}});
      await r.arrayBuffer();
      assert([401,429].includes(r.status));
      throttled=r.status===429;
    }
    assert.equal(throttled,true);
    await other('delete',{confirm:two.uid});
  } finally {await w.close()}
});
