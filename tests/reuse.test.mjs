import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {previousGuide,supported,platforms} from '../scripts/reuse.mjs';
const text=path=>readFileSync(path,'utf8').replaceAll('\r\n','\n');

test('earlier local programs have six complete lists pinned to an OS and a CPU',()=>{
 const unique=new Set();
 assert.equal(supported[0],'0.49.0');
 assert.equal(supported.at(-1),'0.44.0');
 for(const os of platforms){
  const path='reuse-'+os+'.md',guide=text('public/'+path);
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048);
  const rows=guide.split('\n').filter(line=>line.startsWith('0.')).map(line=>line.split(' '));
  assert.equal(rows.length,12);
  assert.equal(previousGuide(os,rows),guide);
  for(const [v,arch,size,hash] of rows){
   assert.equal(unique.has(hash),false);unique.add(hash);
   const sums=text('docs/releases/v'+v+'.SHA256SUMS');
   assert(sums.includes('  peerfinch-v'+v+'-'+os+'-'+arch+'.zip\n'));
   assert(!sums.includes(hash),'Do not substitute ZIP checksums for executable checksums');
   assert(Number(size)>0);
  }
  assert(text('public/_headers').includes('/'+path+'\n  Content-Type: text/markdown; charset=utf-8\n  Cache-Control: public, max-age=0, must-revalidate, no-transform\n'));
  assert(text('scripts/source.mjs').includes("'public/"+path+"'"));
  for(const part of ['Only for once','Never downgrade','Skip missing','empty files','No scans','private owner-controlled regular file','Verify bytes then SHA-256','Stop on any mismatch','Require exact version','No PFOV-','No settings changes'])assert(guide.includes(part),part);
  assert.throws(()=>previousGuide(os,rows.slice(0,-1)));
  assert.throws(()=>previousGuide(os,rows.toReversed()));
  const duplicate=structuredClone(rows);duplicate[1][3]=duplicate[0][3];
  assert.throws(()=>previousGuide(os,duplicate));
  assert.throws(()=>previousGuide(os,rows.map(([v,cpu,n,hash])=>[v,cpu,n,hash.slice(1)])));
 }
 assert.equal(unique.size,36);
 assert.throws(()=>previousGuide('../linux',[]));
});

test('a matching byte count cannot identify different Linux arm64 releases',()=>{
 const rows=text('public/reuse-linux.md').split('\n').filter(row=>/^0\.\d+\.0 arm64 /.test(row)).map(row=>row.split(' '));
 for(const [v,w] of [['0.44.0','0.45.0'],['0.48.0','0.49.0']]){
  const [, , size,hash]=rows.find(row=>row[0]===v),other=rows.find(row=>row[0]===w);
  assert.equal(size,other[2]);assert.notEqual(hash,other[3]);
 }
});

test('once checks for an existing compatible copy before asking to install',()=>{
 const setup=text('public/once-install.md');
 assert(setup.indexOf('~/.local/share/peerfinch/')<setup.indexOf('/reuse-OS.md'));
 for(const name of ['once','ask-twice','once-two']){
  const guide=text('public/'+name+'.md');
  assert.match(guide,/once-install\.md[\s\S]*unsigned/i,name);
 }
 for(const os of platforms){
  const guide=text('public/reuse-'+os+'.md');
  for(const term of ['No PFOV-, PFOT-, --two','No scans, PATH','Only if the owner reports another copy','Apply the same checks','Match? Resume the role','Unknown version? Stop'])assert(guide.includes(term),term);
 }
});
