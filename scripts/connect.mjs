// Prepare only the rendezvous and live transport. No website, billing,
// TURN credential service, user profiles or data stores are packaged.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,mkdtempSync,readFileSync,writeFileSync,lstatSync} from 'node:fs';
import {resolve,join} from 'node:path';
const [origin,mode,...more]=process.argv.slice(2);
if(!/^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(origin)||new URL(origin).origin!==origin||
   !['direct','live-relay'].includes(mode)||more.length)
 throw Error('Supply one HTTPS origin and direct or live-relay');
const config=JSON.parse(readFileSync('wrangler.friends.jsonc','utf8'));
delete config.$schema;
config.routes=[{pattern:new URL(origin).hostname,custom_domain:true}];
config.vars={FRIENDS_ORIGIN:origin,FRIENDS_ENABLED:'true',LIVE_RELAY:String(mode==='live-relay')};
mkdirSync('.build',{recursive:true});
const stage=mkdtempSync('.build/connect-');
mkdirSync(join(stage,'worker'));
const sums=[];
function add(file,data){
 writeFileSync(join(stage,file),data);
 sums.push(createHash('sha256').update(data).digest('hex')+'  '+file);
}
for (const file of ['worker/friends.mjs','worker/friend-wire.mjs']){
 if(!lstatSync(file).isFile())throw Error('Expected a source file');
 add(file,readFileSync(file));
}
add('wrangler.json',JSON.stringify(config,null,2)+'\n');
writeFileSync(join(stage,'CHECKSUMS'),sums.join('\n')+'\n');
const env={...process.env,WRANGLER_SEND_METRICS:'false',CI:'1'};
for(const key of Object.keys(env))if(/^(?:CLOUDFLARE_|CF_|PADDLE_|PILOT_|BILLING_|SUPPORT_|TURN_|RELAY_)/.test(key))delete env[key];
execFileSync(process.execPath,[resolve('node_modules/wrangler/bin/wrangler.js'),'deploy','--dry-run','--config','wrangler.json','--outdir','compiled'],{
 cwd:stage,stdio:'inherit',env
});
console.log('Connection service candidate '+stage+' · '+mode+' · no upload');
