// Hash the six packaged programs offline. Never execute a candidate.
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync,lstatSync} from 'node:fs';
import {join,resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {programs} from './installed.mjs';

export const platforms=['darwin','linux','windows'];
// Extend only after checking that all existing once formats still interoperate.
// No implicit opt-in based on files found in the archive directory.
export const supported=['0.61.0','0.60.0','0.59.0','0.58.0','0.57.0','0.56.0','0.55.0','0.54.0','0.53.0','0.52.0','0.51.0','0.50.0','0.49.0','0.48.0','0.47.0','0.46.0','0.45.0','0.44.0'];

const decade=v=>Math.floor(Number(v.split('.')[1])/10)+'x';
const page=(os,key='')=>'public/reuse-'+os+(key?'-'+key:'')+'.md';
function guide(lines,rows){
  const body=[...lines,'VERSION CPU EXE-bytes SHA256','```text',...rows.map(row=>row.join(' ')),'```',''].join('\n');
  assert(Buffer.byteLength(body.replaceAll('\n','\r\n'))<=2048,'Keep each page in the first 2 KiB');
  return body;
}

// Keep the latest compatible release on the original OS page. A direct
// lookup for an older minor needs at most one ten-release table. Paging
// depends on the version, never on which other copies happen to exist.
export function previousPages(os,rows,versions=supported){
  assert(platforms.includes(os));
  assert(versions.includes('0.50.0'));
  versions.toReversed().forEach((v,i)=>assert.equal(v,'0.'+(44+i)+'.0'));
  const expected=versions.flatMap(v=>['amd64','arm64'].map(cpu=>[v,cpu].join(' ')));
  assert.deepEqual(rows.map(r=>r.slice(0,2).join(' ')),expected);
  for(const r of rows)assert.match(r.join(' '),/^0\.\d+\.0 (?:amd64|arm64) [1-9]\d{0,7} [0-9a-f]{64}$/);
  assert(rows.every(r=>Number(r[2])<=64*1024*1024));
  assert.equal(new Set(rows.map(r=>r[3])).size,rows.length);
  const [newest,...older]=versions;
  const location=os==='windows'
    ? 'Check %LOCALAPPDATA%\\PeerFinch\\vVERSION\\peerfinch.exe. Reject reparse points.'
    : 'Check ~/.local/share/peerfinch/vVERSION/peerfinch then, if set and absolute, $XDG_DATA_HOME/peerfinch/vVERSION/peerfinch. Keep XDG_CONFIG_HOME unchanged.';
  const main=guide([
    '# PeerFinch · '+os+' · reuse for once',
    'Only for once if current absent. Same host, private login and config. Never downgrade or change settings, identities or receivers.',
    'Minimum PFOQ- 0.44.0, PFO2- 0.45.0 (--follow-up), --with-question 0.46.0, lookup/--keep-here 0.47.0 even for readers. PFOV-, PFOT-, PFOX- or --two always need 0.50.0+. --helpers, --helper and --opinion need 0.53.0+. --once needs 0.57.0+. Apply highest minimum.',
    'Match host OS/CPU (x64=amd64, aarch64=arm64). No scans, PATH, projects or invitation paths/commands.',
    'Check newest compatible VERSION first. Current from once-install.md, then '+newest+' down to 0.44.0 (0.N.0 only). Skip missing paths only. Use the first verified match. No older CLI.',
    location,
    'Only if the owner reports another copy, get one exact version and absolute private path. Check it first at that VERSION. Apply the same checks. Unknown version? Stop.',
    'Current EXE row in once-install.md. '+newest+' below. Only for an older file found, replace the last minor digit with x, e.g. 0.49.0 → https://peerfinch.com/reuse-'+os+'-4x.md Offline? Require trusted local guides.',
    'Require a private owner-controlled regular file P. No links or redirection in any component. Use trusted OS tools. Verify EXE size then SHA-256 for that VERSION and CPU before running absolute P version. Require exact version. Stop on partial or empty files, mismatch, missing pins, refusal or doubt. Never try another copy on error.',
    'Match? Resume with P. None compatible? B/C stop and check with A. Explain the minimum. Only A may ask to install the current unsigned CLI separately via once-install.md. Never overwrite or silently switch modes.',
  ],rows.slice(0,2));
  const pages=[[page(os),main]];
  for(const key of new Set(older.map(decade))){
    const part=rows.slice(2).filter(([v])=>decade(v)===key);
    pages.push([page(os,key),guide([
      '# PeerFinch · '+os+' · 0.'+key+' · once',
      'Use only with https://peerfinch.com/reuse-'+os+'.md. Match exact version and CPU. Verify EXE size then SHA-256 before running. Stop on missing data or mismatch. No PATH.',
    ],part)]);
  }
  return pages;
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
    assert.equal(sums.size,7,'Require six builds and source in the official release manifest');
    assert(sums.has('peerfinch-v'+version+'-source.zip'));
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
  return platforms.flatMap(os=>previousPages(os,lists.get(os)));
}
if(process.argv[1] && import.meta.url===pathToFileURL(resolve(process.argv[1])).href){
  assert(process.argv.length===3 || process.argv.length===4 && process.argv[3]==='--write','Supply the local directory of prior ZIPs');
  for(const [path,guide] of previousGuides(process.argv[2])){
    if(process.argv[3]==='--write')writeFileSync(path,guide);
    assert.equal(readFileSync(path,'utf8').replaceAll('\r\n','\n'),guide,'Rebuild '+path+' from the verified archives');
  }
  console.log('Verified earlier program digests for '+supported.length+' releases on six targets.');
}
