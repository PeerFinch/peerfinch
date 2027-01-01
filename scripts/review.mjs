// Local dry runs only. Sales, paid TURN and private pilot rooms stay closed.
// For the official site, supply a directory containing only the old client
// ZIPs and a separately trusted SHA256SUMS file with their bare filenames.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,readFileSync,lstatSync,writeFileSync,mkdtempSync,readdirSync,realpathSync,rmSync} from 'node:fs';
import {dirname,join,resolve} from 'node:path';
import {unzipSync} from 'fflate';
import {makeGuides} from './installed.mjs';
import { skillAssets } from './skill-assets.mjs';
const site='https://peerfinch.com';
const [origin,repository,mode,history,pins,...extra]=process.argv.slice(2);
const official=mode==='--official';
if(mode!==undefined && (!official||origin!==site||repository!=='PeerFinch/peerfinch'||!history||!pins||extra.length))
  throw Error('Use [origin] [owner/name] for a preview or https://peerfinch.com PeerFinch/peerfinch --official ZIP_DIRECTORY PINNED_SHA256SUMS');
const input=origin||site;
if(repository&&!/^[a-zA-Z0-9-]{1,39}\/[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,99}$/.test(repository))
  throw Error('Repository must be an owner/name pair');
const address=new URL(input);
if(input!==address.origin || !/^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(input))throw Error('Use an exact HTTPS origin');
const workers=address.hostname.endsWith('.workers.dev');
const name='peerfinch-review';
if(workers&&!/^peerfinch-review\.[a-z0-9-]+\.workers\.dev$/.test(address.hostname))
  throw Error('Expected the review Worker name followed by the account subdomain');
const bytes=(file,limit=25*1024*1024)=>{
  const st=lstatSync(file);
  if(!st.isFile()||st.size>limit||realpathSync(file)!==resolve(file))
    throw Error('Expected a regular, size-limited file without symlinks');
  return readFileSync(file);
};
const read=f=>bytes(f).toString('utf8');
const version=JSON.parse(read('package.json')).version;
const config=JSON.parse(read('wrangler.jsonc'));
const sha=data=>createHash('sha256').update(data).digest('hex');
const release='public/downloads/';
const index=JSON.parse(read(release+'versions.json'));
if(index.version!==version||!Array.isArray(index.targets)||index.targets.length!==6)throw Error('Run npm run release:local first');
const targets=new Set(index.targets);
if(targets.size!==6 || ![...targets].every(t=>/^(windows|linux|darwin)-(arm64|amd64)$/.test(t)))throw Error('Unexpected build list');
const sums=new Set(read(release+'SHA256SUMS').trim().split('\n'));
const packages=[...targets].map(t=>release+'peerfinch-v'+version+'-'+t+'.zip');
if(sums.size!==7)throw Error('Expected six builds and one source archive');
if(official){
  const pins=new Map([...sums].map(line=>line.split('  ').reverse()));
  const {installed,once}=makeGuides(version,name=>bytes(release+name),pins);
  if(installed!==read('public/installed.md'))throw Error('Installed executable pin mismatch');
  if(once!==read('public/once-install.md'))throw Error('One-question guide pin mismatch');
}
const sourceZip=bytes(release+'peerfinch-source.zip');
if(!sums.has(sha(sourceZip)+'  peerfinch-source.zip'))throw Error('Bad download manifest');
const source=unzipSync(sourceZip);
const assets=[];
for(const [key,value] of Object.entries(source)){
  if(!key.startsWith('peerfinch/')||key.includes('..')||key.includes('\\'))throw Error('Unsafe source archive path');
  const path=key.slice(10);
  if(path.startsWith(release)||path.split('/').some(s=>!s||s==='.'))throw Error('Unexpected source archive path');
  if(sha(value)!==sha(bytes(path,value.byteLength)))throw Error('Rebuild stale source archive for '+path);
  if(path.startsWith('public/')||path.startsWith('worker/'))assets.push(path);
}
// Ship only guides pinned in this verified source ZIP, even when the
// checkout has old generated downloads or stray files in public/.
const skill=skillAssets(path=>source['peerfinch/'+path]);
for(const [path,expected] of Object.entries(skill.manifests)){
  if(!assets.includes(path)||Buffer.from(source['peerfinch/'+path]).toString('utf8')!==expected)
    throw Error('Rebuild stale skill manifest '+path);
}
for(const path of Object.keys(skill.assets)){
  if(assets.includes(path))throw Error('Generated skill asset in source '+path);
  assets.push(path);
}
if(!assets.includes('worker/index.mjs') || !assets.includes('public/index.html'))throw Error('Missing site');
if(official&&!assets.includes('public/installed.md'))throw Error('Missing installed guide in source archive');
if(official&&!assets.includes('public/once-install.md'))throw Error('Missing one-question guide in source archive');
assets.push(...packages,release+'peerfinch-source.zip',release+'SHA256SUMS',release+'versions.json');
const previous=new Map();
if(official){
  for(const [name,klass] of [['LEDGER','PilotLedger'],['ROOMS','SignalRoom'],['ACCOUNTS','CloudAccount']]){
    if(!config.durable_objects?.bindings?.some(b=>b.name===name && b.class_name===klass))
      throw Error('Missing site binding '+name);
  }
  if(!lstatSync(history).isDirectory()||realpathSync(history)!==resolve(history))
    throw Error('Expected a history directory without symlinks');
  for(const line of bytes(pins,1024*1024).toString('utf8').replace(/\r?\n$/,'').split(/\r?\n/)){
    // Three early alpha releases predate stable-only ZIP naming.
    const match=/^([a-f0-9]{64})  (peerfinch-v(\d+\.\d+\.\d+|0\.1\.0-alpha\.[456])-(?:windows|linux|darwin)-(?:amd64|arm64)\.zip)$/.exec(line);
    if(!match)throw Error('Expected a pinned historical client ZIP');
    const [,digest,filename,old]=match;
    const [base]=old.split('-');
    if(base.split('.').map(Number).join('.')!==base || base.localeCompare(version,'en',{numeric:true})>=0 || previous.has(filename))
      throw Error('Expected each historical ZIP once, before the current version');
    previous.set(filename,digest);
  }
  const files=readdirSync(history,{withFileTypes:true});
  if(files.length!==previous.size||files.some(f=>!f.isFile()||!previous.has(f.name)))
    throw Error('History must contain exactly the pinned ZIPs and no links');
  for(const filename of previous.keys())assets.push(release+filename);
}
mkdirSync('.build',{recursive:true});
const destination=mkdtempSync(official?'.build/official-review-':'.build/review-');
try{
  const hashes=[];
  for(const path of assets){
    if(/(?:\.env|\.dev\.vars|\.pem$|\.key$|\.sqlite|access-)/i.test(path))throw Error('Unsafe review input');
    const filename=path.startsWith(release)?path.slice(release.length):'';
    const old=previous.has(filename);
    const data=skill.assets[path]??bytes(old?join(history,filename):path);
    const digest=sha(data);
    if(old && digest!==previous.get(filename))throw Error('Historical ZIP checksum mismatch');
    if(!old && filename.endsWith('.zip') && !sums.has(digest+'  '+filename))throw Error('Bad download manifest');
    const to=join(destination,path);
    mkdirSync(dirname(to),{recursive:true});
    writeFileSync(to,data,{flag:'wx'});
    hashes.push(digest+'  '+path);
  }
  delete config.$schema;
  config.name=name;
  config.workers_dev=workers;
  config.preview_urls=false;
  config.vars={RELAY_BILLING:'review',SUPPORT_ORIGIN:input,ACCOUNT_ORIGIN:input};
  if(official)config.vars.PACK_SERVICE='enabled';
  if(input===site){
    config.vars.SUPPORT_EMAIL='support@peerfinch.com';
    config.send_email=[{name:'LOGIN_EMAIL',allowed_sender_addresses:['code@login.peerfinch.com']}];
  }
  if(repository)config.vars.PUBLIC_REPOSITORY=repository;
  if(!workers)config.routes=[{pattern:address.hostname,custom_domain:true}];
  const file=join(destination,'wrangler.json');
  writeFileSync(file,JSON.stringify(config,null,2)+'\n');
  hashes.push(sha(readFileSync(file))+'  wrangler.json');
  writeFileSync(join(destination,'CHECKSUMS'),hashes.sort().join('\n')+'\n');
  const env={WRANGLER_SEND_METRICS:'false',CI:'1'};
  for(const key of ['PATH','HOME','USERPROFILE','APPDATA','LOCALAPPDATA','SystemRoot','TEMP','TMP','TMPDIR']){
    if(process.env[key])env[key]=process.env[key];
  }
  execFileSync(process.execPath,[resolve('node_modules/wrangler/bin/wrangler.js'),'deploy','--dry-run','--config','wrangler.json','--outdir','compiled'],{
   cwd:destination,stdio:'inherit',env
  });
}catch(error){
  // A failed copy or dry run must never leave a deployable-looking candidate.
  rmSync(destination,{recursive:true,force:true});
  throw error;
}
console.log('Local review directory '+destination+' · '+assets.length+' allowed files · no upload');
console.log(official?'Official site dry run with '+previous.size+' verified historical ZIPs. Verify production bindings and secrets separately before deployment.':'Preview only. Production configuration and historical downloads are omitted.');
