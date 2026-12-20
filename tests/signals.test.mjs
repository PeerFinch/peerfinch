import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {Miniflare,Response as WorkerResponse,convertV4MiniflareOptions} from 'miniflare';
import worker from '../worker/index.mjs';
import {readSignal,iceServers,isLoopback,SIGNAL_LIMIT} from '../worker/signals.mjs';
const sdp=[
 'v=0','o=- 1 2 IN IP4 127.0.0.1','s=-','t=0 0',
 'm=application 9 UDP/DTLS/SCTP webrtc-datachannel',
 'a=ice-ufrag:local','a=ice-pwd:temporary','a=fingerprint:sha-256 AA:BB',
 'a=mid:0','a=sctp-port:5000','a=end-of-candidates',''
].join('\r\n');
const encode=x=>JSON.stringify(x);
const msg={sdp,type:'offer'};
test('signaling permits only the expected data-channel description',()=>{
 assert.deepEqual(readSignal(encode(msg),'offer'),msg);
 for(const bad of [
   {...msg,attachment:'file'}, {...msg,type:'answer'}, {...msg,type:'message'},
   {...msg,sdp:sdp.replace('application','video')}, {...msg,sdp:sdp+'a=message:payload'},
   {...msg,sdp:sdp.replace('a=ice-ufrag:','a=other:')}, {...msg,sdp:sdp+sdp},
   {...msg,sdp:sdp+'a=candidate:'+'x'.repeat(SIGNAL_LIMIT)}
 ])assert.equal(readSignal(encode(bad),'offer'),null);
 for(const bad of [null,false,'[]','{}','{','""',new Uint8Array()])assert.equal(readSignal(bad,'offer'),null);
});
test('native description requires an additional fixed-size signature',()=>{
 const proof='a'.repeat(86),native={...msg,proof};
 assert.deepEqual(readSignal(encode(native),'offer',true),native);
 for(const bad of [msg,{...native,proof:'bad'},{...native,proof:'='.repeat(86)},{...native,extra:1}])
   assert.equal(readSignal(encode(bad),'offer',true),null);
 assert.equal(readSignal(encode(native),'offer'),null);
});
test('loopback is exact and the public pilot is disabled by default',async()=>{
 for(const u of ['http://127.0.0.1:8787','http://localhost','http://[::1]'])assert(isLoopback(u));
 for(const u of ['https://localhost.example.org','https://127.0.0.1.example.org','https://example.org:8787'])assert(!isLoopback(u));
 const base='https://preview.example.org';
 for(const env of [{},{PILOT_ACCESS:'weak'},{PUBLIC_REPOSITORY:'bad/../foo'}]){
   const config=await worker.fetch(new Request(base+'/api/config'),env);
   const result=await config.json();
   assert.equal(result.available,false);
   assert.equal(result.repository,null);
   assert.equal(config.headers.get('Cache-Control'),'no-store');
   assert.equal((await worker.fetch(new Request(base+'/api/rooms',{method:'POST'}),env)).status,503);
 }
});
test('public configuration exposes no TURN credentials or access token',async()=>{
 const env={PILOT_ACCESS:'a'.repeat(32),TURN_API_TOKEN:'secret',TURN_KEY_ID:'key',PUBLIC_REPOSITORY:'finch/example'};
 const result=await (await worker.fetch(new Request('https://test.example/api/config'),env)).json();
 assert.deepEqual(result,{guarded:true,available:true,turn:true,local:false,repository:'https://github.com/finch/example'});
});
test('direct mode never requests TURN and local ICE fixtures are not used on public hosts',async()=>{
 const deny=()=>assert.fail('external request');
 assert.deepEqual(await iceServers({},true,'direct',deny),[]);
 const local={LOCAL_TEST_ICE:'[{"urls":["turn:127.0.0.1:1234"]}]'};
 assert.equal((await iceServers(local,true,'relay',deny))[0].urls[0],'turn:127.0.0.1:1234');
 assert.deepEqual(await iceServers(local,false,'auto',deny),[{urls:['stun:stun.cloudflare.com:3478']}]);
 await assert.rejects(iceServers(local,false,'relay',deny),/relay_unavailable/);
});
test('TURN credentials are short-lived and provider responses are filtered',async()=>{
 const mock=async(url,opts)=>{
  assert.equal(url,'https://rtc.live.cloudflare.com/v1/turn/keys/test/credentials/generate-ice-servers');
  assert.equal(JSON.parse(opts.body).ttl,900);
  assert.equal(opts.headers.Authorization,'Bearer test-secret');
  assert.equal(opts.redirect,'manual');
  return Response.json({iceServers:[
    {urls:['turn:evil.example:3478','turn:turn.cloudflare.com:53?transport=udp','turns:turn.cloudflare.com:443?transport=tcp'],username:'ephemeral',credential:'temp',extra:'drop'},
    {urls:'stun:stun.cloudflare.com:3478'},
    {urls:'turn:turn.cloudflare.com:3478'}
  ]});
 };
 const env={TURN_KEY_ID:'test',TURN_API_TOKEN:'test-secret'};
 assert.deepEqual(await iceServers(env,false,'relay',mock),[
  {urls:['turns:turn.cloudflare.com:443?transport=tcp'],username:'ephemeral',credential:'temp'},
  {urls:['stun:stun.cloudflare.com:3478']}
 ]);
 await assert.rejects(iceServers(env,false,'relay',async()=>Response.json({iceServers:[]})),/relay_unavailable/);
 await assert.rejects(iceServers(env,false,'relay',async()=>new Response(null,{status:503})),/relay_unavailable/);
});
test('TURN key stays on the original origin and redirect responses never become ICE servers',async()=>{
 const env={TURN_KEY_ID:'test',TURN_API_TOKEN:'test-secret'};
 for(const status of [301,302,303,307,308]){
  let calls=0;
  const redirect=async(url,init)=>{
   calls++;
   assert.equal(new URL(url).origin,'https://rtc.live.cloudflare.com');
   assert.equal(init.redirect,'manual');
   return Response.json({iceServers:[{
    urls:['turn:turn.cloudflare.com:3478?transport=udp'],username:'ignored',credential:'ignored'
   }]},{status,headers:{Location:'https://other.invalid/credentials'}});
  };
  await assert.rejects(iceServers(env,false,'relay',redirect),/relay_unavailable/);
  assert.equal(calls,1);
 }
});

test('a relay outage permits direct candidates only when automatic routing was selected',async()=>{
 const env={TURN_KEY_ID:'test',TURN_API_TOKEN:'server-only'};
 for(const fail of [
  async()=>{throw Error('test network outage')},
  async()=>new Response(null,{status:503}),
  async()=>Response.json({iceServers:[]})
 ]){
  assert.deepEqual(await iceServers(env,false,'auto',fail),[{urls:['stun:stun.cloudflare.com:3478']}]);
  await assert.rejects(iceServers(env,false,'relay',fail),/relay_unavailable/);
 }
});

test('an optional TLS-only pilot keeps STUN and restricts TURN to TLS on port 443',async()=>{
 const env={TURN_KEY_ID:'test',TURN_API_TOKEN:'server-only',TURN_TLS_ONLY:'true'};
 const tls='turns:turn.cloudflare.com:443?transport=tcp';
 const udp='turn:turn.cloudflare.com:3478?transport=udp';
 const mock=urls=>async()=>Response.json({iceServers:[
  {urls:'stun:stun.cloudflare.com:3478'}, {urls,username:'ephemeral',credential:'short'}
 ]});
 assert.deepEqual(await iceServers(env,false,'relay',mock([udp,tls,'turns:turn.cloudflare.com:5349?transport=tcp'])),[
  {urls:['stun:stun.cloudflare.com:3478']},{urls:[tls],username:'ephemeral',credential:'short'}
 ]);
 await assert.rejects(iceServers(env,false,'relay',mock([udp])),/relay_unavailable/);
});

test('workerd can request temporary credentials and blocks provider redirects',async()=>{
 const config=JSON.parse(readFileSync(new URL('../wrangler.jsonc',import.meta.url),'utf8'));
 const requests=[];
 const mf=new Miniflare(convertV4MiniflareOptions({
  host:'127.0.0.1',cf:false,
  compatibilityDate:config.compatibility_date,
  modules:[
   {type:'ESModule',path:'test-ice.mjs',contents:`
    import {iceServers} from './signals.mjs';
    export default {async fetch(){
     try {
      const result=await iceServers({TURN_KEY_ID:'test',TURN_API_TOKEN:'server-only'},false,'relay');
      return Response.json(result);
     } catch { return new Response('blocked',{status:503}); }
    }};`},
   {type:'ESModule',path:'signals.mjs',contents:readFileSync(new URL('../worker/signals.mjs',import.meta.url),'utf8')}
  ],
  outboundService:async request=>{
   requests.push([request.url,request.method,request.headers.get('Authorization'),await request.text()]);
   if(requests.length===1)return WorkerResponse.json({iceServers:[
    {urls:'turn:turn.cloudflare.com:3478?transport=udp',username:'ephemeral',credential:'short'}
   ]});
   return new WorkerResponse(null,{status:307,headers:{Location:'https://other.invalid/'}});
  }
 }));
 try {
  const res=await mf.dispatchFetch('https://test.invalid');
  assert.equal(res.status,200);
  assert.deepEqual(await res.json(),[{urls:['turn:turn.cloudflare.com:3478?transport=udp'],username:'ephemeral',credential:'short'}]);
  assert.equal((await mf.dispatchFetch('https://test.invalid')).status,503);
  const expected=['https://rtc.live.cloudflare.com/v1/turn/keys/test/credentials/generate-ice-servers','POST','Bearer server-only','{"ttl":900}'];
  assert.deepEqual(requests,[expected,expected]);
 } finally {await mf.dispose()}
});
