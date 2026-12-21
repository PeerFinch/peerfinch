// Create a self-contained deployment candidate with no enabled checkout,
// paid TURN, private pilot rooms or payment profiles. No command in this file publishes.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,readFileSync,lstatSync,writeFileSync,copyFileSync,mkdtempSync} from 'node:fs';
import {dirname,join,resolve} from 'node:path';
import {unzipSync} from 'fflate';
const input=process.argv[2]||'https://peerfinch.com';
const repository=process.argv[3];
if(repository&&!/^[a-zA-Z0-9-]{1,39}\/[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,99}$/.test(repository))
  throw Error('Repository must be an owner/name pair');
const address=new URL(input);
if(input!==address.origin || !/^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(input))throw Error('Use an exact HTTPS origin');
const workers=address.hostname.endsWith('.workers.dev');
const name='peerfinch-review';
if(workers&&!/^peerfinch-review\.[a-z0-9-]+\.workers\.dev$/.test(address.hostname))
  throw Error('Expected the review Worker name followed by the account subdomain');
const version=JSON.parse(readFileSync('package.json','utf8')).version;
const config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
const read=f=>readFileSync(f,'utf8');
const sha=data=>createHash('sha256').update(data).digest('hex');
const release='public/downloads/';
const index=JSON.parse(read(release+'versions.json'));
if(index.version!==version||!Array.isArray(index.targets)||index.targets.length!==6)throw Error('Run npm run release:local first');
const targets=new Set(index.targets);
if(targets.size!==6 || ![...targets].every(t=>/^(windows|linux|darwin)-(arm64|amd64)$/.test(t)))throw Error('Unexpected build list');
const sums=new Set(read(release+'SHA256SUMS').trim().split('\n'));
const packages=[...targets].map(t=>release+'peerfinch-v'+version+'-'+t+'.zip');
if(sums.size!==7)throw Error('Expected six builds and one source archive');
for(const filename of [...packages,release+'peerfinch-source.zip']){
  if(!sums.has(sha(readFileSync(filename))+'  '+filename.slice(release.length)))throw Error('Bad download manifest');
}
const source=unzipSync(readFileSync(release+'peerfinch-source.zip'));
const assets=[];
for(const [key,value] of Object.entries(source)){
  if(!key.startsWith('peerfinch/')||key.includes('..')||key.includes('\\'))throw Error('Unsafe source archive path');
  const path=key.slice(10);
  if(!lstatSync(path).isFile()||sha(value)!==sha(readFileSync(path)))throw Error('Rebuild stale source archive for '+path);
  if(path.startsWith('public/')||path.startsWith('worker/'))assets.push(path);
}
if(!assets.includes('worker/index.mjs') || !assets.includes('public/index.html'))throw Error('Missing site');
assets.push(...packages,release+'peerfinch-source.zip',release+'SHA256SUMS',release+'versions.json');
mkdirSync('.build',{recursive:true});
const destination=mkdtempSync('.build/review-');
const hashes=[];
for(const path of assets){
  const st=lstatSync(path);
  if(!st.isFile()||st.size>25*1024*1024||/(?:\.env|\.dev\.vars|\.pem$|\.key$|\.sqlite|access-)/i.test(path))
    throw Error('Unsafe or oversized review input');
  const to=join(destination,path);
  mkdirSync(dirname(to),{recursive:true});
  copyFileSync(path,to);
  hashes.push(sha(readFileSync(to))+'  '+path);
}
delete config.$schema;
config.name=name;
config.workers_dev=workers;
config.preview_urls=false;
config.vars={RELAY_BILLING:'review',SUPPORT_ORIGIN:input,ACCOUNT_ORIGIN:input};
if(input==='https://peerfinch.com'){
  config.vars.SUPPORT_EMAIL='support@peerfinch.com';
  config.send_email=[{name:'LOGIN_EMAIL',allowed_sender_addresses:['code@login.peerfinch.com']}];
}
if(repository)config.vars.PUBLIC_REPOSITORY=repository;
if(!workers)config.routes=[{pattern:address.hostname,custom_domain:true}];
const file=join(destination,'wrangler.json');
writeFileSync(file,JSON.stringify(config,null,2)+'\n');
hashes.push(sha(readFileSync(file))+'  wrangler.json');
writeFileSync(join(destination,'CHECKSUMS'),hashes.sort().join('\n')+'\n');
const env={...process.env,WRANGLER_SEND_METRICS:'false',CI:'1'};
for(const key of Object.keys(env))if(/^(?:CLOUDFLARE_|CF_|PADDLE_|PILOT_|BILLING_|SUPPORT_|TURN_|RELAY_)/.test(key))delete env[key];
execFileSync(process.execPath,[resolve('node_modules/wrangler/bin/wrangler.js'),'deploy','--dry-run','--config','wrangler.json','--outdir','compiled'],{
 cwd:destination,stdio:'inherit',env
});
console.log('Local review directory '+destination+' · '+assets.length+' allowed files · no upload');
