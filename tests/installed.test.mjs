import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {zipSync} from 'fflate';
import {makeGuide,systems} from '../scripts/installed.mjs';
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
