// Compatibility checks need the actual previous clients. Never fetch a tag,
// walk up to an enclosing repository, or use the new client as a substitute.
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync,lstatSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,join} from 'node:path';
import {unzipSync} from 'fflate';

const releases=new Map([
  ['0.11.0','619eb40192afb4f1118410da0f793382e528e5c1'],
  ['0.13.0','0c97a8b521f71d1151c5eb743bffe2c07ea35439'],
  ['0.14.0','8e1f09b3904cb286d1543474f0587992def26ede'],
]);

const manifests=new Map([
  ['0.11.0','0bb72918ed3397d88f4ab1ebce2c58a5e1d0feb766d2a53eb8e8f2c533ca0317'],
  ['0.13.0','77ee17bcb21f82d6fac2c1c54704dac4ffdfa8d94758ae0eee9132db14e9b849'],
  ['0.14.0','dcac5d3f1f274d65d58e3d22ede7f979bad972a71740f679376560798c506c70'],
]);

function pinned(file,version,filename){
  const info=lstatSync(file);
  assert(info.isFile() && info.size>0 && info.size<(10<<20),'Invalid compatibility archive '+filename);
  const manifest=readFileSync('docs/releases/v'+version+'.SHA256SUMS','utf8').replaceAll('\r\n','\n');
  assert.equal(createHash('sha256').update(manifest).digest('hex'),manifests.get(version),'Unexpected compatibility manifest');
  const rows=manifest.split('\n').filter(r=>r.endsWith('  '+filename));
  const bytes=readFileSync(file);
  assert.deepEqual(rows,[createHash('sha256').update(bytes).digest('hex')+'  '+filename],
    'Unexpected checksum for '+filename+'. Replace it with the matching official archive.');
  return bytes;
}

function input(version){
  const commit=releases.get(version);
  assert(commit,'Unknown previous client');
  const prefix='peerfinch-v'+version+'-';
  const source=prefix+'source.zip';
  const path=join('.build','previous',source);
  if(existsSync(path))return {zip:pinned(path,version,source),prefix:'peerfinch/'};
  const binary=prefix+'linux-amd64.zip';
  const linux=join('public','downloads',binary);
  if(process.platform==='linux'&&process.arch==='x64'&&existsSync(linux)){
    return {executable:pinned(linux,version,binary)};
  }
  if(existsSync('.git')){
    const tag=spawnSync('git',['rev-parse','--verify','--quiet','refs/tags/v'+version+'^{commit}'],{encoding:'utf8'});
    if(tag.status===0){
      assert.equal(tag.stdout.trim(),commit,'Wrong v'+version+' tag');
      return {commit};
    }
  }
  throw Error('Missing v'+version+'. Put https://github.com/PeerFinch/peerfinch/releases/download/v'+version+'/'+source+' in .build/previous/ or use a full clone with tags.');
}

export function checkPrevious(){
  const missing=[];
  for(const v of releases.keys()){
    try{ input(v); }catch(e){missing.push(e.message);}
  }
  if(missing.length)throw Error('Compatibility checks need local files. No download was attempted.\n'+missing.join('\n'));
}

export function preparePrevious(version,base,exe,build){
  const {executable,zip,commit,prefix=''}=input(version);
  if(executable){
    writeFileSync(exe,unzipSync(executable).peerfinch,{mode:0o700,flag:'wx'});
    return;
  }
  const data=zip||execFileSync('git',['--no-replace-objects','archive','--format=zip',commit,'client'],{maxBuffer:8<<20});
  const files=unzipSync(data,{filter:f=>f.name.startsWith(prefix+'client/')&&!f.name.endsWith('/')});
  assert(files[prefix+'client/go.mod']&&files[prefix+'client/main.go'],'Missing previous client source');
  for(const [name,bytes] of Object.entries(files)){
    const rel=name.slice(prefix.length);
    assert(rel.startsWith('client/')&&!/[\\:]/.test(rel)&&rel.split('/').every(s=>s&&s!=='.'&&s!=='..'));
    const path=join(base,rel);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,bytes,{flag:'wx'});
  }
  build(join(base,'client'),exe);
}
