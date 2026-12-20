import {notices} from './notices.mjs';
// Build unsigned archives locally. This command never publishes or uploads.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync,mkdirSync,copyFileSync,rmSync,mkdtempSync,existsSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {zipSync,unzipSync,strToU8} from 'fflate';
const {version}=JSON.parse(readFileSync('package.json','utf8'));
const targets=['linux-amd64','darwin-arm64','windows-amd64','darwin-amd64','linux-arm64','windows-arm64'];
const dist=resolve('artifacts','v'+version);
const temporary=mkdtempSync(join(tmpdir(),'peerfinch-release-'));
const digests=[];
const mtime=new Date(2026,0,1,0,0,0);
mkdirSync(dist,{recursive:true});
function archive(name,bytes){
 writeFileSync(join(dist,name),bytes);
 digests.push(createHash('sha256').update(bytes).digest('hex')+'  '+name);
 console.log('✓ '+name+' · '+bytes.length+' bytes');
}

try{
 for(const target of targets){
  const [os,arch]=target.split('-');
  const env={...process.env,GOOS:os,GOARCH:arch,CGO_ENABLED:'0'};
  const file=os==='windows'?'peerfinch.exe':'peerfinch';
  const output=join(temporary,file);
  const stem='peerfinch-v'+version+'-'+target;
  execFileSync('go',['build','-trimpath','-buildvcs=false','-ldflags=-s -w -buildid=','-o',output,'.'],{cwd:'client',env,stdio:'inherit'});
  const command=os==='windows'?'.\\peerfinch.exe demo':'./peerfinch demo';
  const welcome=[
    'PeerFinch / 递雀   v'+version+'   '+target,
    'Developer preview • unsigned build • synthetic data only',
    '开发者预览，构建未签名，请只使用测试数据。','',
    'Extract the archive. In this directory open a terminal and run',
    '解压后在当前文件夹打开终端，运行以下命令。','',command,'',
    'The demo is local and requires no model key. It removes its temporary profiles.',
    '演示只使用本机，不需要模型密钥，结束后会清除临时资料。','',
    'For two computers on the same home network, run the pair command on each.',
    '同一家庭网络的两台电脑可以各自运行 pair 命令试传。不要公开一次性邀请。',
    'The mcp command requires a separate signaling service. See the source docs.',
    '实际双端接入需要单独的协调服务。请参阅源码中的 docs/quickstart.md。',
    'Never disable your system security checks to run an untrusted binary.',
    '如系统提示风险，请保留系统保护措施，检查来源或自行编译。',''
  ].join('\n');
  const data=readFileSync(output);
  const packed=zipSync({
   [file]:[new Uint8Array(data),{os:3,attrs:(0o100755<<16)>>>0}],
   'TRY-ME.txt':strToU8(welcome),
   LICENSE:new Uint8Array(readFileSync('LICENSE')),
   'THIRD-PARTY.txt':notices(env)
  },{level:6,mtime});
  const unpacked=unzipSync(packed);
  if(!Buffer.from(unpacked[file]).equals(data))throw Error('binary verification failed');
  archive(stem+'.zip',packed);
 }
 if(!process.argv.includes('--binaries-only')){
   execFileSync(process.execPath,['scripts/source.mjs'],{stdio:'inherit'});
   archive('peerfinch-v'+version+'-source.zip',readFileSync('public/downloads/peerfinch-source.zip'));
 }
 writeFileSync(join(dist,'SHA256SUMS'),digests.sort().join('\n')+'\n');
 const web=resolve('public/downloads');
 mkdirSync(web,{recursive:true});
 for(const t of targets){
   const name='peerfinch-v'+version+'-'+t+'.zip';
   copyFileSync(join(dist,name),join(web,name));
 }
 const binarySums=digests.filter(s=>!s.endsWith('-source.zip'));
 if(existsSync(join(web,'peerfinch-source.zip')))binarySums.push(createHash('sha256').update(readFileSync(join(web,'peerfinch-source.zip'))).digest('hex')+'  peerfinch-source.zip');
 writeFileSync(join(web,'SHA256SUMS'),binarySums.join('\n')+'\n');
 writeFileSync(join(web,'versions.json'),JSON.stringify({version,targets})+'\n');
}finally{rmSync(temporary,{force:true,recursive:true})}
