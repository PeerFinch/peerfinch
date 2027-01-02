import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {previousPages,supported,platforms} from '../scripts/reuse.mjs';
const text=path=>readFileSync(path,'utf8').replaceAll('\r\n','\n');
const entries=body=>body.split('\n').filter(line=>line.startsWith('0.')).map(line=>line.split(' '));
const table=(os,v)=>'public/reuse-'+os+(v===supported[0]?'':'-'+v.split('.')[1].slice(0,-1)+'x')+'.md';
const rowsFor=os=>[...new Set(supported.map(v=>table(os,v)))].flatMap(path=>entries(text(path)));
const short=body=>assert(Buffer.byteLength(body.replaceAll('\n','\r\n'))<=2048);

test('one OS entry and at most one older table pin each executable exactly once',()=>{
 const unique=new Set();
 const release=JSON.parse(text('package.json')).version;
 assert(supported.includes('0.50.0'));
 assert(supported.includes('0.51.0'));
 assert(supported.includes('0.52.0'));
 assert(supported.includes('0.53.0'));
 assert(supported.includes('0.54.0'));
 assert(supported.includes('0.55.0'));
 assert(supported.includes('0.56.0'));
 assert(supported.includes('0.57.0'));
 assert(supported.includes('0.58.0'));
 assert(supported.includes('0.59.0'));
 assert(supported.includes('0.60.0'));
 assert(supported.includes('0.61.0'));
 assert.equal(supported.at(-1),'0.44.0');
 for(const os of platforms){
  const rows=rowsFor(os);
  assert.equal(rows.length,2*supported.length);
  for(const [path,body] of previousPages(os,rows)){
   short(body);
   assert.equal(text(path),body);
   assert.match(path,/^public\/reuse-[a-z0-9-]+\.md$/);
   assert(text('public/_headers').includes('/reuse-*.md'+'\n  Content-Type: text/markdown; charset=utf-8\n  Cache-Control: public, max-age=0, must-revalidate, no-transform\n'));
   assert(text('scripts/source.mjs').includes("'"+path+"'"));
   for(const [v,arch,size,hash] of entries(body)){
    assert.equal(path,table(os,v));
    assert.equal(unique.has(hash),false);unique.add(hash);
    assert(Number(size)>0 && Number(size)<=64*1024*1024);
    if(v===release){
     // The current release manifest cannot be in its own source ZIP.
     assert(text('public/installed.md').split('\n').includes([os+'-'+arch,size,hash].join(' ')));
    }else{
     const sums=text('docs/releases/v'+v+'.SHA256SUMS');
     assert(sums.includes('  peerfinch-v'+v+'-'+os+'-'+arch+'.zip\n'));
     assert(!sums.includes(hash),'Do not substitute ZIP checksums for executable checksums');
    }
   }
  }
  assert.throws(()=>previousPages(os,rows.slice(0,-1)));
  assert.throws(()=>previousPages(os,rows.toReversed()));
  const duplicate=structuredClone(rows);duplicate[1][3]=duplicate[0][3];
  assert.throws(()=>previousPages(os,duplicate));
  assert.throws(()=>previousPages(os,rows.map(([v,cpu,n,hash])=>[v,cpu,n,hash.slice(1)])));
  for(const size of [0,67108865])assert.throws(()=>previousPages(os,rows.map(([v,cpu,,hash])=>[v,cpu,size,hash])));
 }
 assert.equal(unique.size,6*supported.length);
 assert.throws(()=>previousPages('../linux',[]));
});

test('full ten-release tables stay within 2 KiB and direct version URLs survive rollover',()=>{
 for(const newest of [51,60,61,110]){
  const versions=Array.from({length:newest-43},(_,i)=>'0.'+(newest-i)+'.0');
  const rows=versions.flatMap((v,i)=>['amd64','arm64'].map((cpu,j)=>[v,cpu,67108864,(2*i+j).toString(16).padStart(64,'0')]));
  for(const os of platforms){
   const pages=new Map(previousPages(os,rows,versions));
   for(const [path,body] of pages){
    short(body);
    assert(entries(body).length<=20);
    for(const [v] of entries(body)){
     const key=v===versions[0]?'':'-'+v.split('.')[1].slice(0,-1)+'x';
     assert.equal(path,'public/reuse-'+os+key+'.md');
    }
   }
   assert.equal([...pages.values()].flatMap(entries).length,rows.length);
   assert.equal(entries(pages.get('public/reuse-'+os+'-4x.md')).length,12);
   if(newest>=60)assert.equal(entries(pages.get('public/reuse-'+os+'-5x.md')).length,20);
  }
 }
});

test('equal file sizes never replace exact version and CPU verification',()=>{
 const rows=rowsFor('linux').filter(row=>row[1]==='arm64');
 for(const [v,w] of [['0.44.0','0.45.0'],['0.48.0','0.49.0'],['0.49.0','0.50.0']]){
  const [, , size,hash]=rows.find(row=>row[0]===v),other=rows.find(row=>row[0]===w);
  assert.equal(size,other[2]);assert.notEqual(hash,other[3]);
 }
});

test('lookup checks compatible private copies before asking about an install',()=>{
 const setup=text('public/once-install.md');
 assert(setup.indexOf('~/.local/share/peerfinch/')<setup.indexOf('/reuse-OS.md'));
 for(const name of ['once','ask-twice','once-two']){
  const guide=text('public/'+name+'.md');
  assert.match(guide,/once-install\.md[\s\S]*unsigned/i,name);
 }
 for(const name of ['once-two','once-opinion']){
  const guide=text('public/'+name+'.md');
  short(guide);
  assert.match(guide,/v0\.50\+.*once-install\.md.*v0\.50\.0 works too.*Never use v0\.49 or earlier/);
  assert(!guide.includes('Skip older releases'));
  assert.equal(guide,text('client/plugins/peerfinch/skills/peerfinch/references/'+name+'.md'));
 }
 for(const os of platforms){
  const guide=text('public/reuse-'+os+'.md');
  for(const term of ['Only for once','Never downgrade','PFOQ- 0.44.0','PFO2- 0.45.0','--with-question 0.46.0','--keep-here 0.47.0','--helpers, --helper and --opinion need 0.53.0+','--once needs 0.57.0+',
    'PFOV-, PFOT-, PFOX- or --two always need 0.50.0+', 'No scans, PATH','newest compatible','Skip missing','first verified match',
    'Only if the owner reports another copy','absolute private path','Unknown version? Stop','Apply the same checks','private owner-controlled regular file',
    'No links or redirection','Verify EXE size then SHA-256','before running absolute P version','Require exact version','empty files',
    'Never try another copy on error','trusted local guides','B/C stop','Only A may ask','Never overwrite','/reuse-'+os+'-4x.md'])assert(guide.includes(term),term);
  if(os==='windows')assert.match(guide,/%LOCALAPPDATA%.*peerfinch\.exe.*Reject reparse points/);
  else assert.match(guide,/~\/.local\/share\/peerfinch\/vVERSION\/peerfinch.*\$XDG_DATA_HOME.*Keep XDG_CONFIG_HOME unchanged/);
 }
});
