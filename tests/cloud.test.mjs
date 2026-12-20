import test from 'node:test';
import assert from 'node:assert/strict';
import {generateKeyPairSync,sign} from 'node:crypto';
import {pilot} from './fixture.mjs';

test('real workerd directory separates owner, link, device, and friend permissions',async()=>{
  const w=await pilot({accounts:true,relay:false});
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
    await send('device/sync',{agents:[]},{Authorization:native.Authorization.replace(uid,two.uid)},401);
    const pair=generateKeyPairSync('ed25519');
    const agent={name:'studio',key:pair.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64')};
    const proof=(device,card)=>sign(null,Buffer.from(['PeerFinch enrollment v1',uid,device,card.name,card.key].join('\n')),pair.privateKey).toString('base64');
    const enroll=(signature,status)=>send('device/sync',{agents:[{...agent,signature}]},native,status);
    await enroll(proof('otherdevice',agent),403);
    assert.deepEqual((await first('view')).agents,[]);
    await enroll(proof(device,agent));
    await first('friend/save',agent,409);
    await first('agent/set',{key:agent.key,enabled:false});
    assert.deepEqual((await enroll(proof(device,agent))).body.agents,[]);
    await first('agent/set',{key:agent.key,enabled:true});
    const friend={name:'editor',key:generateKeyPairSync('ed25519').publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64')};
    await first('friend/save',{...friend,message:'private'},400);
    const saved=await first('friend/save',friend);
    assert(!JSON.stringify(saved).includes(secret));
    assert.deepEqual(saved.grants,[]);
    assert.deepEqual((await other('view')).friends,[]);
    const grant={agent:agent.key,key:friend.key,policy:'both'};
    await first('friend/grant',grant);
    assert.deepEqual((await enroll(proof(device,agent))).body.grants,[grant]);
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
    await other('delete',{confirm:two.uid});
  } finally {await w.close()}
});
