import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import service,{FriendPair} from '../worker/friends.mjs';
import {requestPair,records,wireLimit} from '../worker/friend-wire.mjs';

const root='https://connect.peerfinch.com';
const pair='a'.repeat(64);
function link(overrides={},path='/v1/link'){
 return new Request(root+path,{headers:{Origin:root,Upgrade:'websocket','X-PeerFinch':'1',
   'X-PeerFinch-Pair':pair,'X-PeerFinch-Role':'a','CF-Connecting-IP':'192.0.2.1',...overrides}});
}
test('coordination accepts only a two-party WebSocket and no URL metadata',()=>{
 assert.deepEqual(requestPair(link()),{pair,role:'a'});
 for(const extra of [{Origin:root+'.invalid'},{Upgrade:'none'},{'X-Peerfinch-Role':'third'},{'X-PeerFinch':'0'},{'X-PeerFinch-Pair':'b'.repeat(63)},{'Content-Length':'1'}]){
  assert.equal(requestPair(link(extra)),null);
 }
 for(const path of ['/v1/link?contact=lin','/v1/link/','/api/rooms','/api/match/'+pair])assert.equal(requestPair(link({},path)),null);
});
test('health, independent switches and admission fail closed',async()=>{
 const env={FRIENDS_ORIGIN:root,FRIENDS_ENABLED:'true',LIVE_RELAY:'true',
  PAIRS:{idFromName(){throw Error('unreachable')}},ADMISSION:{limit:async()=>({success:false})}};
 let health=await service.fetch(new Request(root+'/health'),env);
 assert.deepEqual(await health.json(),{service:'peerfinch',protocol:1,available:true,liveRelay:true,offlineStorage:false});
 assert.equal((await service.fetch(link(),env)).status,429);
 assert.equal((await service.fetch(link(),{...env,FRIENDS_ENABLED:'false'})).status,503);
 assert.equal((await service.fetch(link(),{...env,ADMISSION:null})).status,503);
 assert.equal((await service.fetch(link(),{...env,FRIENDS_ORIGIN:'https://other.invalid'})).status,403);
 health=await service.fetch(new Request(root+'/health'),{...env,LIVE_RELAY:'false'});
 assert.equal((await health.json()).liveRelay,false);
 const cfg=JSON.parse(readFileSync('wrangler.friends.jsonc','utf8'));
 assert.equal(cfg.vars.FRIENDS_ENABLED,'false');
 assert.equal(cfg.vars.LIVE_RELAY,'false');
 assert.equal(cfg.observability.enabled,false);
});
test('only opaque pairing key and side reach the coordinator',async()=>{
 const env={FRIENDS_ORIGIN:root,FRIENDS_ENABLED:'true',ADMISSION:{limit:async()=>({success:true})},
  PAIRS:{idFromName(s){assert.equal(s,'pf-1/'+pair);return s}, get(){return {
    fetch(url,init){
     assert.equal(url,'https://friends.internal/a');
     assert.deepEqual(init.headers,{Upgrade:'websocket'});
     return new Response('paired');
    }
  }}}};
 assert.equal(await (await service.fetch(link({'X-Anything':'ignored'}),env)).text(),'paired');
});
const record=(type=22,...bytes)=>new Uint8Array([type,3,3,bytes.length>>8,bytes.length&255,...bytes]).buffer;
test('no message envelope, plain text or oversized record accepted by the Worker',()=>{
 const hello=record(22,1,0,1);
 const msg=record(23,10,11);
 assert(records(hello,true)&&records(msg,false));
 assert(records(Uint8Array.from([...new Uint8Array(hello),...new Uint8Array(msg)]).buffer,true));
 for(const invalid of ['hello',JSON.stringify({text:'data'}),new Uint8Array([1,2,3]).buffer,new ArrayBuffer(wireLimit+1),
  record(22),record(30,0),hello.slice(0,-1),new TextEncoder().encode('text message').buffer])
  assert(!records(invalid,false));
 assert(!records(msg,true));
});
test('live forwarding never crosses sessions or buffers for an absent peer',()=>{
 const socket=(role,session)=>({metadata:{role,session,at:Date.now()},readyState:1,
   serializeAttachment(a){this.metadata=a},deserializeAttachment(){return this.metadata},
   send(data){this.last=data},close(){this.readyState=3}});
 const a=socket('a','one'),b=socket('b','one'),later=socket('a','next'),unpaired=socket('b');
 const state={getWebSockets(){return [a,b,later,unpaired]}};
 const pair=new FriendPair(state,{FRIENDS_ENABLED:'true',LIVE_RELAY:'true'});
 pair.webSocketMessage(unpaired,record(22,1));
 assert.equal(unpaired.readyState,3);
 const first=record(22,1),second=record(23,0);
 pair.webSocketMessage(a,first);assert.equal(b.last,first);
 // Re-instantiation recovers live socket attachments without a database.
 new FriendPair(state,{FRIENDS_ENABLED:'true',LIVE_RELAY:'true'}).webSocketMessage(a,second);
 assert.equal(b.last,second);assert.equal(later.last,undefined);
 pair.webSocketMessage(b,'text');
 assert.equal(b.readyState,3);assert.equal(a.readyState,3);
 pair.webSocketClose(a);assert.equal(later.readyState,1);
});
