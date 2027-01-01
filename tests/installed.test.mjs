import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {existsSync,mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {spawnSync} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {zipSync} from 'fflate';
import {checkGuide,makeGuide,makeGuides,systems} from '../scripts/installed.mjs';
const sha=data=>createHash('sha256').update(data).digest('hex');
const version='0.99.5';
const name=t=>'peerfinch-v'+version+'-'+t+'.zip';
const filename=t=>t.startsWith('windows-')?'peerfinch.exe':'peerfinch';
const exe=t=>Buffer.from('synthetic program for '+t+'\n');
function archives(){
 return new Map(systems.map(t=>[name(t),zipSync({
  [filename(t)]:exe(t), 'LICENSE':Buffer.from('license'), 'nested/peerfinch':Buffer.from('not the program')})]));
}
function sums(data){return new Map([...data].map(([n,b])=>[n,sha(b)]));}
function render(data,pins=sums(data)){
 return makeGuide(version,name=>data.get(name),pins);
}
test('an existing program is verified by size and executable hash for its exact OS and CPU',()=>{
 const data=archives(),text=render(data);
 assert.equal(data.size,6);
 assert(Buffer.byteLength(text.replaceAll('\n','\r\n'))<=2048);
 for(const t of systems){
  assert.equal(text.split('\n').filter(l=>l===t+' '+exe(t).length+' '+sha(exe(t))).length,1);
  assert(!text.includes(sha(data.get(name(t)))));
 }
 assert(text.includes('%LOCALAPPDATA%\\PeerFinch\\v'+version+'\\peerfinch.exe'));
 assert(text.includes('~/.local/share/peerfinch/v'+version+'/peerfinch'));
 for(const word of ['before running','Stop','Do not run','outside projects','without downloading','No permission'])assert(text.includes(word));
});
test('generation fails for an incomplete, incorrect or malformed archive',()=>{
 const data=archives(),pins=sums(data);
 pins.delete(name('darwin-arm64'));
 assert.throws(()=>render(data,pins),/checksum/);
 const other=archives();
 const before=sums(other);
 other.set(name('windows-amd64'),data.get(name('linux-amd64')));
 assert.throws(()=>render(other,before),/checksum/);
 assert.throws(()=>render(other),/exactly one/);
 for(const invalid of [{peerfinch:new Uint8Array()},{'subdir/peerfinch':Buffer.of(0)}]){
  other.set(name('linux-amd64'),zipSync(invalid));
  assert.throws(()=>render(other),/Invalid program|exactly one/);
 }
});
test('the published reuse instructions are short, complete and pinned to this release',()=>{
 const version=JSON.parse(readFileSync('package.json','utf8')).version;
 const installed=readFileSync('public/installed.md','utf8').replaceAll('\r\n','\n');
 assert(installed.startsWith('# Already installed? PeerFinch v'+version+'\n'));
 assert(Buffer.byteLength(installed.replaceAll('\n','\r\n'))<=2048);
 const rows=installed.split('\n').filter(l=>/^\S+ [1-9]\d+ [a-f0-9]{64}$/.test(l));
 assert.deepEqual(rows.map(l=>l.split(' ')[0]),systems);
 assert.equal(new Set(rows.map(l=>l.split(' ')[2])).size,6);
});
test('one question uses the same six ZIPs and their exact top-level programs with no second lookup',()=>{
 const data=archives(), reads=[];
 const {installed,once}=makeGuides(version,file=>{
  reads.push(file);
  return data.get(file);
 },sums(data));
 assert.deepEqual(reads,systems.map(name));
 assert.equal(installed,render(data));
 assert(Buffer.byteLength(once.replaceAll('\n','\r\n'))<=2048);
 const rows=once.split('\n').filter(line=>systems.includes(line.split(' ')[0]));
 assert.deepEqual(rows,systems.map(t=>{
  const archive=data.get(name(t));
  return [t,archive.length,sha(archive),exe(t).length,sha(exe(t))].join(' ');
 }));
 assert(once.includes('peerfinch-v'+version+'-TARGET.zip'));
 assert(!once.includes('installed.md'));
 const duplicate=archives();
 duplicate.set(name('linux-arm64'),duplicate.get(name('linux-amd64')));
 assert.throws(()=>render(duplicate),/Duplicate/);
 const missing=archives();
 missing.delete(name('linux-arm64'));
 assert.throws(()=>render(missing),/Invalid package/);
});

test('the generator writes and checks both published guides, rejecting drift and malformed manifests',t=>{
 const root=mkdtempSync(join(tmpdir(),'peerfinch-guides-'));
 t.after(()=>rmSync(root,{recursive:true,force:true}));
 const dist=join(root,'artifacts','v'+version);
 mkdirSync(dist,{recursive:true});
 mkdirSync(join(root,'public'));
 writeFileSync(join(root,'package.json'),JSON.stringify({version}));
 const data=archives();
 for(const [file,bytes] of data)writeFileSync(join(dist,file),bytes);
 const manifest=join(dist,'SHA256SUMS');
 const lines=Array.from(sums(data),([name,digest])=>digest+'  '+name);
 const put=entries=>writeFileSync(manifest,entries.join('\r\n')+'\r\n');
 const run=(args=[],reject)=>{
  const command=spawnSync(process.execPath,[resolve('scripts/installed.mjs'),...args],{cwd:root,encoding:'utf8'});
  if(!reject)assert.equal(command.status,0,command.stderr);
  else {
   assert.notEqual(command.status,0);
   assert.match(command.stderr,reject);
  }
 };
 put(lines);
 run(['--write']);
 const {installed,once}=makeGuides(version,file=>data.get(file),sums(data));
 for(const [name,expected] of [['installed.md',installed],['once-install.md',once]]){
  const path=join(root,'public',name);
  assert.equal(readFileSync(path,'utf8'),expected);
  writeFileSync(path,expected.replace('linux-amd64 ','linux-amd64 0'));
  run([],/Rebuild public/);
  writeFileSync(path,expected.replaceAll('\n','\r\n'));
 }
 run();
 put([...lines,sha(Buffer.from('source'))+'  peerfinch-v'+version+'-source.zip']);
 run();
 for(const [entries,reason] of [
  [lines.slice(1),/checksum mismatch/],
  [[...lines,lines[0]],/Duplicate package entry/],
  [[...lines,lines[0].replace(version,version+'0')],/Unexpected package entry/],
  [[...lines,lines[0].replace('  ',' ')],/Unexpected package entry/]
 ]){
  put(entries);
  run(['--write'],reason);
 }
});

test('the published question table has one exact row per host even in a source-only checkout',()=>{
 const version=JSON.parse(readFileSync('package.json','utf8')).version;
 const once=readFileSync('public/once-install.md','utf8').replaceAll('\r\n','\n');
 const installed=readFileSync('public/installed.md','utf8').replaceAll('\r\n','\n');
 const header='TARGET ZIP-bytes ZIP-SHA256 EXE-bytes EXE-SHA256';
 const blocks=Array.from(once.matchAll(/```text\n([^\x60]+)\n```/g));
 assert.equal(blocks.length,1);
 const [label,...rows]=blocks[0][1].split('\n');
 assert.equal(label,header);
 assert.deepEqual(rows.map(r=>r.split(' ')[0]),systems);
 for(const row of rows){
  assert.match(row,/^\S+ [1-9]\d* [a-f0-9]{64} [1-9]\d* [a-f0-9]{64}$/);
  const [target,zipBytes,,size,hash]=row.split(' ');
  assert(Number(zipBytes)<=25*1024*1024 && Number(size)<=64*1024*1024);
  assert(installed.split('\n').includes([target,size,hash].join(' ')));
 }
 assert.equal(new Set(once.match(/[a-f0-9]{64}/g)).size,12);
 // A clean checkout only contains the guides. With packages, compare every byte.
 if(existsSync('artifacts/v'+version+'/SHA256SUMS'))checkGuide();
});

test('a second chat checks the final program even when another install won the race',()=>{
 const data=archives();
 const {installed,once}=makeGuides(version,file=>data.get(file),sums(data));
 assert.match(installed,/private owner-controlled location.*no symlink or redirection.*size first.*Stop on the first mismatch.*SHA-256/);
 assert.match(installed,/For an approved install.*verify the ZIP first.*fresh private subfolder of the install directory.*Close and check.*size and SHA-256/);
 assert.match(installed,/atomically without replacement.*Linux renameat2 RENAME_NOREPLACE.*macOS renamex_np RENAME_EXCL.*Windows System\.IO\.File\.Move\(src,dst\).*Remove only your temp files/);
 assert.match(installed,/success or “already exists”.*repeat all checks on the final path.*Otherwise stop.*Never run a temp file/);
 assert.match(once,/Verify ZIP size then SHA-256.*only P privately in a new subdir.*executable bit.*Verify EXE.*Publish atomically.*No elevation, credentials, overwrite or bypass/);
 assert.match(once,/Always require a regular file at P.*Verify EXE size then SHA-256 before running P version/);
 assert(!once.includes('installed.md'));
 for(const topic of ['start','connect','join','setup','review','patch-install','handoff-install','exchange-install']){
  const doc=readFileSync('public/'+topic+'.md','utf8').replace(/\r?\n/g,'\r\n');
  const budget=topic==='connect'?4000:['start','setup','review'].includes(topic)?4096:2048;
  if(!['start','review'].includes(topic))assert(Buffer.byteLength(doc)<=budget,topic);
  const first=Buffer.from(doc).subarray(0,budget).toString();
  assert.match(first,/atomic.*installed\.md/i,topic);
  assert.match(first,/no (?:elevation.*)?overwrite|never overwrite/i,topic);
  if(['start','connect','join','setup'].includes(topic)){
   assert.match(first,/Extract only.*new private subdir.*executable bit.*atomic.*[Rr]echeck final path.*Reuse only if byte-identical to verified ZIP entry/i,topic);
  }
 }
});
