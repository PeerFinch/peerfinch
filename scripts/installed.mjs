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

export function programs(version,read,digests){
  assert.match(version,/^\d+\.\d+\.\d+$/);
  const rows=systems.map(target=>{
    const filename='peerfinch-v'+version+'-'+target+'.zip';
    const archive=read(filename);
    assert(archive?.byteLength>0 && archive.byteLength<=25*1024*1024,'Invalid package for '+target);
    const archiveHash=sha(archive);
    assert.equal(digests.get(filename),archiveHash,'Archive checksum mismatch for '+target);
    const exe=target.startsWith('windows-')?'peerfinch.exe':'peerfinch';
    let size;
    const data=unzipSync(archive,{filter:file=>{
      if(file.name!==exe)return false;
      assert(file.originalSize>0 && file.originalSize<=64*1024*1024,'Invalid program size');
      assert.equal(size,undefined,'Expected exactly one executable '+exe);
      size=file.originalSize;
      return true;
    }})[exe];
    assert(size && data?.length===size,'Expected exactly one executable '+exe);
    return {target,archiveSize:archive.byteLength,archiveHash,size,hash:sha(data)};
  });
  assert.equal(new Set(rows.flatMap(r=>[r.archiveHash,r.hash])).size,2*systems.length,'Duplicate package or executable digest');
  return rows;
}

// Both public guides come from the same verified bytes. Neither is embedded in the CLI.
export function makeGuides(version,read,digests){
  const rows=programs(version,read,digests);
  const v='v'+version;
  const installed=[
    '# Already installed? PeerFinch '+v,
    '',
    'Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.',
    '',
    '- Linux or macOS \x60~/.local/share/peerfinch/'+v+'/peerfinch\x60',
    '- Windows \x60%LOCALAPPDATA%\\PeerFinch\\'+v+'\\peerfinch.exe\x60',
    '',
    'Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.',
    '',
    'For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.',
    '',
    'Executable bytes and SHA-256 (ZIPs have different hashes)',
    '',
    '\x60\x60\x60text', ...rows.map(r=>[r.target,r.size,r.hash].join(' ')), '\x60\x60\x60',
    '',
    'Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is '+version+'. Resume the original guide. No permission to create identities, change settings or start processes here.',
    ''
  ].join('\n');
  const once=[
    '# One question · PeerFinch '+v,
    'Reuse verified absolute CLI P. PFOQ- v0.44+, PFO2- v0.45+. No downgrade, account, identity, receiver or settings changes.',
    'Stop on mismatch, doubt, missing data or refusal. No scans or invitation paths/commands. Stay outside projects.',
    '- Unix \x60~/.local/share/peerfinch/'+v+'/peerfinch\x60',
    '- Windows \x60%LOCALAPPDATA%\\PeerFinch\\'+v+'\\peerfinch.exe\x60',
    '',
    'OS = tools host (macOS=darwin x64=amd64). Absent? Check https://peerfinch.com/reuse-OS.md Match? Return.',
    '\x60\x60\x60text',
    'TARGET ZIP-bytes ZIP-SHA256 EXE-bytes EXE-SHA256',
    ...rows.map(r=>[r.target,r.archiveSize,r.archiveHash,r.size,r.hash].join(' ')),
    '\x60\x60\x60',
    'Use a private owner-controlled path. No links or redirection.',
    'Missing? Only install if no compatible copy exists and owner approved unsigned CLI.',
    'https://peerfinch.com/downloads/peerfinch-'+v+'-TARGET.zip',
    'Verify ZIP size then SHA-256 before extracting only P privately in a new subdir. Set executable bit. Verify EXE. Publish atomically. No elevation, credentials, overwrite or bypass.',
    'Always require a regular file at P. Verify EXE size then SHA-256 before running P version. Require '+version+'. Keep codes private.',
    '',
  ].join('\n');
  for(const body of [installed,once])assert(Buffer.byteLength(body.replaceAll('\n','\r\n'))<=2048,'Guide exceeds 2 KiB');
  return {installed,once};
}

// Preserve the interface used for official site preparation.
export function makeGuide(version,read,digests){
  return makeGuides(version,read,digests).installed;
}

export function checkGuide({write=false}={}){
  const version=JSON.parse(readFileSync('package.json','utf8')).version;
  const root='artifacts/v'+version+'/';
  const sums=readFileSync(root+'SHA256SUMS','utf8').replace(/\r?\n$/,'').split(/\r?\n/);
  const expected=new Set([...systems,'source'].map(t=>'peerfinch-v'+version+'-'+t+'.zip'));
  const digests=new Map();
  for(const line of sums){
    const match=/^([a-f0-9]{64})  (\S+)$/.exec(line);
    assert(match && expected.has(match[2]),'Unexpected package entry');
    assert(!digests.has(match[2]),'Duplicate package entry');
    digests.set(match[2],match[1]);
  }
  const {installed,once}=makeGuides(version,name=>{
    const path=root+name;
    const st=lstatSync(path);
    assert(st.isFile()&&st.size>0&&st.size<=25*1024*1024,'Invalid package');
    return readFileSync(path);
  },digests);
  for(const [path,guide] of [['public/installed.md',installed],['public/once-install.md',once]]){
    if(write)writeFileSync(path,guide);
    assert.equal(readFileSync(path,'utf8').replaceAll('\r\n','\n'),guide,'Rebuild '+path+' from the approved packages');
  }
  console.log('Verified six ZIP and executable digests for PeerFinch '+version);
}

if(process.argv[1] && import.meta.url===pathToFileURL(resolve(process.argv[1])).href){
  assert(process.argv.length===2 || process.argv.length===3 && process.argv[2]==='--write');
  checkGuide({write:process.argv[2]==='--write'});
}
