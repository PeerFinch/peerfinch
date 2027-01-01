// Verify a short, explicit set of locally archived official ZIP files.
// Print only platform, release, raw executable size and hash. Never run them.
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync,lstatSync} from 'node:fs';
import {join,resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {programs} from './installed.mjs';

export const platforms=['darwin','linux','windows'];
// Only ordinary once questions may use these older clients.
export const supported=['0.49.0','0.48.0','0.47.0','0.46.0','0.45.0','0.44.0'];

export function previousGuide(os,rows){
  assert(platforms.includes(os));
  const expected=supported.flatMap(v=>['amd64','arm64'].map(cpu=>[v,cpu].join(' ')));
  assert.deepEqual(rows.map(r=>r.slice(0,2).join(' ')),expected);
  for(const r of rows)assert.match(r.join(' '),/^0\.\d+\.\d+ (?:amd64|arm64) [1-9]\d{0,7} [0-9a-f]{64}$/);
  assert.equal(new Set(rows.map(r=>r[3])).size,rows.length);
  const target=os==='windows'?'%LOCALAPPDATA%\\PeerFinch\\vVERSION\\peerfinch.exe':'~/.local/share/peerfinch/vVERSION/peerfinch';
  const guide=[
    '# PeerFinch · '+os+' · earlier installs',
    'Only for once if the current private path is absent. Never downgrade.',
    'Minimum PFOQ- 0.44.0, PFO2- 0.45.0, --with-question 0.46.0. For once here both need 0.47.0+ even on PFOQ- or PFO2-. No PFOV-, PFOT-, --two or receivers.',
    'Check '+target+' using the newest compatible VERSION for this OS and CPU first. No scans, PATH, links, redirection, projects or invitation paths.',
    'Skip missing files. Only if the owner reports another copy, ask for one absolute private path and version. Apply the same checks. Stop on partial or empty files, OS refusal or doubt. Require a private owner-controlled regular file.',
    'Verify bytes then SHA-256 before running. Stop on any mismatch. Require exact version from P version. Match? Resume the role with absolute P. Never compare with a different version. Unknown version? Stop. None? Return to once-install.md. No settings changes.',
    'VERSION CPU EXE-bytes SHA256',
    '```text',...rows.map(row=>row.join(' ')),'```','',
  ].join('\n');
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048,'Keep each list in the first 2 KiB');
  return guide;
}

export function previousGuides(archiveRoot){
  const lists=new Map(platforms.map(os=>[os,[]]));
  for(const version of supported){
    const manifest=readFileSync('docs/releases/v'+version+'.SHA256SUMS','utf8').trimEnd().split(/\r?\n/);
    const sums=new Map();
    for(const line of manifest){
      const pair=/^([0-9a-f]{64})  ([\w.-]+)$/.exec(line);
      assert(pair && !sums.has(pair[2]),'Unexpected manifest for '+version);
      sums.set(pair[2],pair[1]);
    }
    const rows=programs(version,file=>{
      const path=join(archiveRoot,'v'+version,file);
      const st=lstatSync(path);
      assert(st.isFile() && st.size>0 && st.size<=25*1024*1024,'Invalid archive');
      return readFileSync(path);
    },sums);
    for(const row of rows){
      const [os,arch]=row.target.split('-');
      lists.get(os).push([version,arch,row.size,row.hash]);
    }
  }
  return platforms.map(os=>['public/reuse-'+os+'.md',previousGuide(os,lists.get(os))]);
}
if(process.argv[1] && import.meta.url===pathToFileURL(resolve(process.argv[1])).href){
  assert(process.argv.length===3 || process.argv.length===4 && process.argv[3]==='--write','Supply the local directory of prior ZIPs');
  for(const [path,guide] of previousGuides(process.argv[2])){
    if(process.argv[3]==='--write')writeFileSync(path,guide);
    assert.equal(readFileSync(path,'utf8').replaceAll('\r\n','\n'),guide,'Rebuild '+path+' from the verified archives');
  }
  console.log('Verified earlier program digests for '+supported.length+' releases on six targets.');
}
