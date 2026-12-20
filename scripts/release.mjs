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
  const command=os==='windows'?'.\\peerfinch.exe try':'./peerfinch try';
  const welcome=[
    'PeerFinch   v'+version+'   '+target,
    'Developer preview • unsigned build • synthetic data only',
    '开发者预览，构建未签名，请只使用测试数据。','',
    'In Claude Code or Codex, tell your agent where you extracted this download and ask',
    '在 Claude Code 或 Codex 里告诉助手解压位置，再说下面这句话。','',
    'Use this copy of PeerFinch with https://peerfinch.com/start.md. Send the built-in build.txt to the local test contact demo-wang once and show me the receipt.',
    '按 https://peerfinch.com/start.md 接入这份 PeerFinch。给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。','',
    'Or verify the ZIP against SHA256SUMS, extract it and run this in the extracted folder.',
    '也可以先对照 SHA256SUMS 核对下载包，解压后在所在目录的终端运行。','',command,'',
    'Look for delivered, a unique message ID and bytes_verified set to true.',
    '看到 delivered、消息编号和 bytes_verified 为 true，即已送达并核对文件内容。',
    'This sends one local sample, with no account, model key, relay or extra server.',
    '本机试发无需注册、模型密钥、中继或额外服务器。','',
    'For repeated tests connect a stdio MCP server named peerfinch-try. Use the full',
    'executable path with the two arguments try and mcp. Each process has fresh history.',
    '要在对话里反复试用，请接入名为 peerfinch-try 的 stdio MCP 服务，使用程序绝对路径，',
    '分开传入 try 和 mcp 两个参数。每次启动都有独立的临时记录。','',
    'For two real profiles see https://github.com/PeerFinch/peerfinch/blob/main/docs/quickstart.md',
    '与真实好友通信需要双方核对名片并使用共同的协调服务。可参阅上方链接。',
    'The pair command tests two devices on one LAN. Keep the invitation private.',
    '同一局域网的两台电脑可以各自运行 pair 试传。不要公开一次性邀请。',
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
