import {mkdirSync,mkdtempSync,readFileSync,readdirSync,realpathSync,rmSync,symlinkSync,writeFileSync} from 'node:fs';
import {createHash,randomBytes} from 'node:crypto';
import {spawnSync} from 'node:child_process';
import {tmpdir} from 'node:os';
import {dirname,join,resolve} from 'node:path';
import {zipSync,unzipSync} from 'fflate';
import {skillAssets} from '../scripts/skill-assets.mjs';
import {buildSync} from 'esbuild';
import test from 'node:test';
import assert from 'node:assert/strict';
import {Miniflare,convertV4MiniflareOptions} from 'miniflare';
import worker,{PilotLedger} from '../worker/index.mjs';
import {digest} from '../worker/paddle.mjs';
import {PACKS} from '../worker/pricing.mjs';
import {makeGuides} from '../scripts/installed.mjs';
import {parseCommand} from '../scripts/operator.mjs';

const origin='https://review.invalid';
const random=()=>randomBytes(32).toString('hex');

// The script runs in a disposable project. Its Wrangler stand-in checks
// the dry-run arguments without connecting to any external service.
function reviewFixture(t){
  const root=realpathSync(mkdtempSync(join(tmpdir(),'peerfinch-review-')));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const put=(file,data)=>{
    mkdirSync(dirname(join(root,file)),{recursive:true});
    writeFileSync(join(root,file),data);
  };
  const sha=data=>createHash('sha256').update(data).digest('hex');
  const version='0.30.2';
  const targets=['linux','darwin','windows'].flatMap(os=>['amd64','arm64'].map(arch=>os+'-'+arch));
  put('package.json',JSON.stringify({version}));
  const config=JSON.parse(readFileSync('wrangler.jsonc'));
  put('wrangler.jsonc',JSON.stringify(config));
  put('.build/existing','preserve');
  put('node_modules/wrangler/bin/wrangler.js',`
    if(process.argv.slice(2).join(' ')!=='deploy --dry-run --config wrangler.json --outdir compiled' ||
       process.env.PACK_INVITATION_HASH || process.env.CLOUDFLARE_API_TOKEN)process.exit(1);
    console.log('fixture dry run');
  `);
  const source={};
  for(const file of ['worker/index.mjs','public/index.html']){
    put(file,file);
    source['peerfinch/'+file]=Buffer.from(file);
  }
  const packages=new Map(), pins=new Map();
  for(const target of targets){
    const name='peerfinch-v'+version+'-'+target+'.zip';
    const executable=target.startsWith('windows-')?'peerfinch.exe':'peerfinch';
    const data=zipSync({[executable]:Buffer.from('client '+target)});
    packages.set(name,data);
    pins.set(name,sha(data));
    put('public/downloads/'+name,data);
  }
  const {installed:guide,once}=makeGuides(version,name=>packages.get(name),pins);
  put('public/installed.md',guide);
  source['peerfinch/public/installed.md']=Buffer.from(guide);
  put('public/once-install.md',once);
  source['peerfinch/public/once-install.md']=Buffer.from(once);
  // Minimal portable skill in the verified archive. Its guide differs
  // from the one in the developer's checkout.
  const skill='client/plugins/peerfinch/skills/peerfinch/';
  const fixture={
    [skill+'SKILL.md']:'---\nname: peerfinch\ndescription: Test release\n---\n`references/restore.md`\n',
    [skill+'references/restore.md']:'Restore the original listener.\n'
  };
  function addFiles(files){
    for(const [path,data] of Object.entries(files)){
      put(path,data);
      source['peerfinch/'+path]=Buffer.from(data);
    }
  }
  addFiles(fixture);
  addFiles(skillAssets(path=>source['peerfinch/'+path]).manifests);
  const archive=zipSync(source);
  put('public/downloads/peerfinch-source.zip',archive);
  const sums=[...pins].map(([name,digest])=>digest+'  '+name);
  sums.push(sha(archive)+'  peerfinch-source.zip');
  put('public/downloads/SHA256SUMS',sums.join('\n')+'\n');
  put('public/downloads/versions.json',JSON.stringify({version,targets}));
  const name='peerfinch-v0.9.0-linux-amd64.zip';
  const old=zipSync({peerfinch:Buffer.from('previous')});
  const pin=sha(old)+'  '+name+'\n';
  put('history/'+name,old);
  put('pins',pin);
  const official=['https://peerfinch.com','PeerFinch/peerfinch','--official','history','pins'];
  const run=(args,expected)=>{
    const res=spawnSync(process.execPath,[resolve('scripts/review.mjs'),...args],{cwd:root,encoding:'utf8',
      env:{HOME:root,PACK_INVITATION_HASH:random(),CLOUDFLARE_API_TOKEN:random()}});
    if(expected){
      assert.notEqual(res.status,0);
      assert.match(res.stderr,expected);
      assert.doesNotMatch(res.stdout,/fixture dry run/);
      assert.deepEqual(readdirSync(join(root,'.build')),['existing']);
      return;
    }
    assert.equal(res.status,0,res.stderr);
    assert.match(res.stdout,/fixture dry run/);
    const dir=join(root,res.stdout.match(/Local review directory (\S+)/)[1]);
    return {dir,config:JSON.parse(readFileSync(join(dir,'wrangler.json'))),output:res.stdout};
  };
  return {run,official,put,root,config,name,pin,old,source,sums,guide};
}

test('official site dry run preserves the repository, issued relay data and verified historical downloads',async t=>{
  const {run,official,root,name,pin,old}=reviewFixture(t);
  const preview=run([]);
  assert.match(preview.output,/Preview only/);
  assert.equal(preview.config.vars.PUBLIC_REPOSITORY,undefined);
  assert.equal(preview.config.vars.PACK_SERVICE,undefined);
  assert(!readdirSync(join(preview.dir,'public/downloads')).includes(name));
  const linkedPreview=run(official.slice(0,2));
  assert.equal(linkedPreview.config.vars.PUBLIC_REPOSITORY,official[1]);
  assert.equal(linkedPreview.config.vars.PACK_SERVICE,undefined);
  assert.match(linkedPreview.output,/Preview only/);
  const {dir,config,output}=run(official);
  assert.match(output,/Verify production bindings and secrets separately/);
  const bundle=unzipSync(readFileSync(join(dir,'public/.well-known/agent-skills/peerfinch.zip')));
  assert.deepEqual(Object.keys(bundle).sort(),['SKILL.md','references/restore.md']);
  for(const [path,data] of Object.entries(bundle)){
    const served=readFileSync(join(dir,'public/.well-known/skills/peerfinch',path));
    assert.deepEqual(served,Buffer.from(data));
    assert.deepEqual(served,readFileSync(join(root,'client/plugins/peerfinch/skills/peerfinch',path)));
  }
  assert.equal(config.vars.RELAY_BILLING,'review');
  assert.equal(config.vars.PACK_INVITATION_HASH,undefined);
  const env={...config.vars,...Object.fromEntries(config.durable_objects.bindings.map(b=>[b.name,{}]))};
  const info=async path=>(await worker.fetch(new Request(official[0]+path),env)).json();
  assert.equal((await info('/api/config')).repository,'https://github.com/PeerFinch/peerfinch');
  const store=await info('/api/store');
  assert.equal(store.prepaidRelay,true);
  assert.equal(store.billing,false);
  await assert.rejects(PilotLedger.prototype.handle.call({env},'include',random().slice(0,32),{code:random()}),
    {status:404,code:'unavailable'});
  const file='public/downloads/'+name;
  assert(readFileSync(join(dir,file)).equals(old));
  assert(readFileSync(join(dir,'CHECKSUMS'),'utf8').includes(pin.replace(name,file)));
  for(const metadata of ['SHA256SUMS','versions.json']){
    const path='public/downloads/'+metadata;
    assert.deepEqual(readFileSync(join(dir,path)),readFileSync(join(root,path)));
  }
});

test('the official archive must carry the matching installed guide for all six programs',t=>{
  const {run,official,put,source,sums,guide}=reviewFixture(t);
  const variant=guide.replace('windows-arm64 ','windows-arm64 0');
  assert.notEqual(guide,variant);
  put('public/installed.md',variant);
  run(official,/Installed executable pin mismatch/);
  put('public/installed.md',guide);
  delete source['peerfinch/public/installed.md'];
  const missing=zipSync(source);
  put('public/downloads/peerfinch-source.zip',missing);
  const digest=createHash('sha256').update(missing).digest('hex');
  put('public/downloads/SHA256SUMS',[...sums.slice(0,-1),digest+'  peerfinch-source.zip'].join('\n')+'\n');
  run(official,/Missing installed guide/);
});

test('site preparation never borrows a missing skill or guide from the checkout',t=>{
  const {run,official,put,source,sums}=reviewFixture(t);
  const prefix='peerfinch/client/plugins/peerfinch/skills/peerfinch/';
  for(const [path,error] of [['SKILL.md',/Missing PeerFinch SKILL\.md/],['references/restore.md',/Missing references\/restore\.md/]]){
    const incomplete={...source};
    delete incomplete[prefix+path];
    const zip=zipSync(incomplete);
    put('public/downloads/peerfinch-source.zip',zip);
    const digest=createHash('sha256').update(zip).digest('hex');
    put('public/downloads/SHA256SUMS',[...sums.slice(0,-1),digest+'  peerfinch-source.zip'].join('\n')+'\n');
    run(official,error);
  }
});

test('official review independently verifies the one-question guide in a matching source ZIP',t=>{
  const {run,official,put,source,sums}=reviewFixture(t);
  const path='public/once-install.md';
  const key='peerfinch/'+path;
  const original=source[key].toString();
  function pack(){
    const zip=zipSync(source);
    put('public/downloads/peerfinch-source.zip',zip);
    const digest=createHash('sha256').update(zip).digest('hex');
    put('public/downloads/SHA256SUMS',[...sums.slice(0,-1),digest+'  peerfinch-source.zip'].join('\n')+'\n');
  }
  for(const index of [2,4]){
    const variant=original.split('\n').map(line=>{
      if(!line.startsWith('windows-arm64 '))return line;
      const values=line.split(' ');
      values[index]='0'.repeat(64);
      return values.join(' ');
    }).join('\n');
    assert.notEqual(variant,original);
    put(path,variant);
    source[key]=Buffer.from(variant);
    pack();
    run(official,/One-question guide pin mismatch/);
  }
  put(path,original);
  delete source[key];
  pack();
  run(official,/Missing one-question guide/);
});

test('the three historical alpha releases are validated like stable archives',t=>{
  const {run,official,put,name,pin,old}=reviewFixture(t);
  const alpha=['4','5','6'].map(n=>name.replace('0.9.0','0.1.0-alpha.'+n));
  for(const file of alpha)put('history/'+file,old);
  put('pins',pin+alpha.map(file=>pin.replace(name,file)).join(''));
  const {dir}=run(official);
  for(const file of alpha)assert.deepEqual(readFileSync(join(dir,'public/downloads',file)),Buffer.from(old));
});

test('official site preparation rejects incomplete configuration and ambiguous or changed ZIP inputs',t=>{
  const {run,official,put,root,config,name,pin,old}=reviewFixture(t);
  for(const args of [official.slice(0,4),[origin,...official.slice(1)],[official[0],'other/project',...official.slice(2)],
    [official[0],'',...official.slice(2)],[...official,'extra']])run(args,/--official/);
  for(const bad of ['',pin+pin,pin.replace('0.9.0','0.30.2'),pin.replace('0.9.0','0.30.10'),
    pin.replace('0.9.0','0.1.0-alpha.7'),pin.replace('0.9.0','0.2.0-alpha.4'),
    pin.replace(name,'../'+name),pin.replace(name,'peerfinch-source.zip')]){
    put('pins',bad);
    run(official,/historical/);
  }
  put('pins',pin);
  put('history/'+name,'changed');
  run(official,/checksum mismatch/);
  put('history/'+name,old);
  put('history/extra',old);
  run(official,/exactly the pinned/);
  rmSync(join(root,'history/extra'));
  rmSync(join(root,'history',name));
  run(official,/exactly the pinned/);
  if(process.platform!=='win32'){
    put('original',old);
    symlinkSync('../original',join(root,'history',name));
    run(official,/no links/);
    rmSync(join(root,'history',name));
    symlinkSync('pins',join(root,'linked-pins'));
    run([...official.slice(0,4),'linked-pins'],/without symlinks/);
    symlinkSync('history',join(root,'linked-history'));
    run([...official.slice(0,3),'linked-history','pins'],/without symlinks/);
  }
  put('history/'+name,old);
  put('node_modules/wrangler/bin/wrangler.js','throw Error("fixture build rejected")');
  run(official,/fixture build rejected/);
  config.durable_objects.bindings=config.durable_objects.bindings.filter(b=>b.name!=='LEDGER');
  put('wrangler.jsonc',JSON.stringify(config));
  run(official,/Missing site binding LEDGER/);
});

test('public review has English and Chinese pages, no live gateway, and no public contact collection by default',async()=>{
  for(const slug of ['pricing','terms','privacy','refunds','checkout','support']){
    const url=origin+'/'+slug+'/';
    const en=await worker.fetch(new Request(url),{});
    assert.equal(en.status,200);
    assert.equal(en.headers.get('referrer-policy'),'no-referrer');
    assert.equal(en.headers.get('cache-control'),'no-store, no-transform');
    assert.match(en.headers.get('content-security-policy'),/frame-ancestors 'none'/);
    assert.doesNotMatch(en.headers.get('content-security-policy'),/paddle/);
    const body=await en.text();
    assert.doesNotMatch(body,/\p{Script=Han}/u);
    assert.doesNotMatch(body,/statement|month.end|paid later|billing command/i);
    assert.doesNotMatch(body,/paddle\.js|<form|<script|<iframe|type="email"/i);
    assert.match(body,/<a [^>]*href="\/privacy\/"/);
    if(slug==='pricing')assert.match(body,/\$114\.00/);
    const cn=await (await worker.fetch(new Request(url+'?lang=zh'),{})).text();
    assert.doesNotMatch(cn,/账单|月末|月结|后付费/);
    if(slug!=='checkout')assert.match(cn,/\p{Script=Han}/u);
    const redirect=await worker.fetch(new Request(url.slice(0,-1)),{});
    assert.equal(redirect.status,308);assert.equal(redirect.headers.get('location'),url);
  }
  const view=await worker.fetch(new Request(origin+'/api/store'),{});
  assert.deepEqual(await view.json(),{billing:false,model:'prepaid',packs:PACKS,prepaidRelay:false,rate:null,support:false});
  assert.equal((await worker.fetch(new Request(origin+'/api/support/request',{method:'POST'}),{})).status,503);
  const env={RELAY_BILLING:'review',PILOT_ACCESS:random(),TURN_API_TOKEN:random(),TURN_KEY_ID:'key'};
  const conf=await (await worker.fetch(new Request(origin+'/api/config'),env)).json();
  assert.equal(conf.available,false);
  assert.equal(conf.turn,false);
});

test('support handles contact requests without accepting chat, files or agent credentials',async()=>{
  const token=random(),pilot=random(),config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
  const mf=new Miniflare(convertV4MiniflareOptions({
    host:'127.0.0.1',cf:false,compatibilityDate:config.compatibility_date,
    bindings:{SUPPORT_ORIGIN:origin,SUPPORT_ADMIN:token,PILOT_ACCESS:pilot,RELAY_BILLING:'review'},
    durableObjects:{SUPPORT:{className:'ContactDesk',useSQLite:true}},
    modules:[{type:'ESModule',path:'index.mjs',contents:buildSync({entryPoints:['worker/index.mjs'],
      platform:'browser',format:'esm',bundle:true,write:false}).outputFiles[0].text}],
    outboundService:async()=>{throw Error('No providers in a review test')}
  }));
  const call=async(op,body,key,from=origin)=>{
    const res=await mf.dispatchFetch(origin+'/api/support/'+op,{method:'POST',body:JSON.stringify(body),
      headers:{Origin:from,'Content-Type':'application/json',...(key?{Authorization:'Bearer '+key}:{})}});
    return [res.status,await res.json()];
  };
  try{
    const info=await mf.dispatchFetch(origin+'/api/store');
    assert.deepEqual(await info.json(),{billing:false,model:'prepaid',packs:PACKS,prepaidRelay:false,rate:null,support:true});
    const doc=await (await mf.dispatchFetch(origin+'/support/')).text();
    assert.match(doc,/<form id="contact" method="post" action="\/api\/support\/request">/);
    assert(!doc.includes(token));
    const form={topic:'receipt',email:'test@example.invalid',invoice:'',consent:true};
    for(const extra of [{message:'test'},{file:'data'},{consent:false},{invoice:'confidential'},{email:'\nemail@example.invalid'},{topic:'bad'}])
      assert.equal((await call('request',{...form,...extra}))[0],400);
    assert.equal((await call('request',form,undefined,'https://other.invalid'))[0],403);
    const [code,result]=await call('request',form);
    assert.equal(code,201);assert.match(result.ticket,/^[a-f0-9]{32}$/);
    assert.equal((await call('list',{},pilot))[0],403);
    const records=(await call('list',{},token))[1].requests;
    assert.equal(records.length,1);
    assert.deepEqual(Object.keys(records[0]).sort(),['created','email','id','invoice','topic']);
    assert.equal((await call('resolve',{id:result.ticket},token))[0],200);
    assert.equal((await call('list',{},token))[1].requests.length,0);
    for(let i=0;i<4;i++)assert.equal((await call('request',form))[0],201);
    assert.equal((await call('request',form))[0],429);
  } finally {await mf.dispose()}
});

test('the public mail link belongs only to the approved host and never reveals a forwarding destination',async()=>{
  const site='https://peerfinch.com';
  const env={SUPPORT_ORIGIN:site,SUPPORT_ADMIN:random(),SUPPORT_EMAIL:'support@peerfinch.com'};
  for(const lang of ['en','zh']){
    const req=new Request(site+'/support/?lang='+lang);
    const html=await (await worker.fetch(req,env)).text();
    assert.equal((html.match(/mailto:support@peerfinch\.com/g)||[]).length,1);
    assert(!html.includes(env.SUPPORT_ADMIN));
    const other=await (await worker.fetch(new Request(origin+'/support/'),{...env,SUPPORT_ORIGIN:origin})).text();
    assert(!other.includes('mailto:'));
    const disabled=await (await worker.fetch(req,{...env,SUPPORT_EMAIL:'private@example.invalid'})).text();
    assert(!disabled.includes('mailto:')&&!disabled.includes('private@example.invalid'));
    const privacy=await (await worker.fetch(new Request(site+'/privacy/?lang='+lang),env)).text();
    assert.match(privacy,lang==='en'?/website form only/:/仅适用于网站表单/);
  }
});

test('the operator can inspect transactions but cannot mint credits or close a month',()=>{
  for(const cmd of [['close','2026-02','10','500','50','CLOSE 2026-02'],['verify','paid'],['settle'],
    ['mark-paid'],['enroll',random()],['include'],['summary','2026-13'],['reconcile',random(),'test']])
    assert.throws(()=>parseCommand(cmd));
  assert.equal(parseCommand(['summary','2026-12']).body.period,'2026-12');
  const id=random().slice(0,32),tx='txn_'+random().slice(0,26);
  assert.deepEqual(parseCommand(['reconcile',id,tx]).body,{id,tx});
  assert.deepEqual(parseCommand(['support']).body,{});
  assert.deepEqual(parseCommand(['resolve',id]).body,{id});
});
