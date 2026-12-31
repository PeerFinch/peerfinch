// Raw program digests let a second chat verify an existing per-user install.
// Read only the six exact packaged entries. Never execute their contents.
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync,lstatSync} from 'node:fs';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {unzipSync} from 'fflate';
import assert from 'node:assert/strict';

export const systems=['linux','darwin','windows'].flatMap(os=>['amd64','arm64'].map(arch=>os+'-'+arch));
const sha=bytes=>createHash('sha256').update(bytes).digest('hex');

export function makeGuide(version,read,digests){
  assert.match(version,/^\d+\.\d+\.\d+$/);
  const rows=systems.map(target=>{
    const filename='peerfinch-v'+version+'-'+target+'.zip';
    const archive=read(filename);
    assert.equal(digests.get(filename),sha(archive),'Archive checksum mismatch for '+target);
    const exe=target.startsWith('windows-')?'peerfinch.exe':'peerfinch';
    let entries=0;
    const data=unzipSync(archive,{filter:file=>{
      if(file.name!==exe)return false;
      assert(file.originalSize>0 && file.originalSize<=64*1024*1024,'Invalid program size');
      ++entries;
      return true;
    }})[exe];
    assert(entries===1 && data?.length,'Expected exactly one executable '+exe);
    return [target,data.length,sha(data)].join(' ');
  });
  const v='v'+version;
  const body=[
    '# Already installed? PeerFinch '+v,
    '',
    'Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.',
    '',
    '- Linux or macOS \x60~/.local/share/peerfinch/'+v+'/peerfinch\x60',
    '- Windows \x60%LOCALAPPDATA%\\PeerFinch\\'+v+'\\peerfinch.exe\x60',
    '',
    'Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.',
    '',
    'Executable bytes and SHA-256 (ZIPs have different hashes)',
    '',
    '\x60\x60\x60text', ...rows, '\x60\x60\x60',
    '',
    'Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is '+version+'. Resume the original guide. No permission to create identities, change settings or start processes here.',
    ''
  ].join('\n');
  assert(Buffer.byteLength(body.replaceAll('\n','\r\n'))<=2048);
  return body;
}

export function checkGuide({write=false}={}){
  const version=JSON.parse(readFileSync('package.json','utf8')).version;
  const root='artifacts/v'+version+'/';
  const sums=readFileSync(root+'SHA256SUMS','utf8').trim().split(/\r?\n/);
  const digests=new Map(sums.map(line=>line.split('  ').reverse()));
  assert.equal(digests.size,sums.length,'Duplicate package entry');
  const guide=makeGuide(version,name=>{
    const path=root+name;
    const st=lstatSync(path);
    assert(st.isFile()&&st.size>0&&st.size<=25*1024*1024,'Invalid package');
    return readFileSync(path);
  },digests);
  const path='public/installed.md';
  if(write)writeFileSync(path,guide);
  assert.equal(readFileSync(path,'utf8').replaceAll('\r\n','\n'),guide,'Rebuild executable hashes from the approved packages');
  console.log('Verified six executable digests for PeerFinch '+version);
}

if(process.argv[1] && import.meta.url===pathToFileURL(resolve(process.argv[1])).href){
  assert(process.argv.length===2 || process.argv.length===3 && process.argv[2]==='--write');
  checkGuide({write:process.argv[2]==='--write'});
}
