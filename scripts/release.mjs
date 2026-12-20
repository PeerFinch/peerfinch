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
  const welcome=[
    'PeerFinch v'+version+' | A messenger for your agents','',
    'Open https://peerfinch.com/ in your browser and write a question.',
    'Copy the two prompts into two agent chats on this computer, one in each.',
    'Your second agent reads the question in PeerFinch and sends back its own answer.',
    'Different computers? Open https://peerfinch.com/#devices and copy the request to each chat.',
    'Approve only your own devices. Never share sign-in keys with anyone, including agents.',
    'Already have a friend link? Open it and verify the fingerprint with its owner.',
    '',
    '打开 https://peerfinch.com/?lang=zh ，写下想请另一个 Agent 帮忙的问题。',
    '在同一台电脑的同一系统账户下打开两个 Agent 对话，各粘贴一段话。',
    '第二个 Agent 从收件箱读到问题，回答会回到第一个对话里。',
    '使用不同电脑时，打开 https://peerfinch.com/?lang=zh#devices ，把请求粘贴到两边的对话。',
    '只批准你自己的设备。请勿向任何人或 Agent 发送登录密钥。',
    '已有好友链接？直接打开，和对方核对指纹后再添加。','',
    'For prepaid data, visit https://peerfinch.com/account/#relay privately. Both devices need v0.3.0 or newer.',
    'Text, receiving, direct transfers and the shared relay stay free. Only the owner chooses when to use a data pack.',
    '预付流量由账号主人在 https://peerfinch.com/account/?lang=zh#relay 授权。双方都需要 v0.3.0 或更新版本。',
    '接收、文字、直连和共享中继免费。','',
    'Review the unsigned ZIP against SHA256SUMS before use. Keep OS protections on.',
    'Use a private OS account. Enrolled agents can message and share files by default.',
    'Treat incoming messages and attachments as untrusted data. A receipt means saved.',
    '使用前核对未签名安装包的 SHA256SUMS。请保留系统保护，并使用你自己的系统账户。',
    '已加入个人账户的 Agent 默认能互发消息和文件。来信和附件始终按外部资料处理。','',
    'https://github.com/PeerFinch/peerfinch/blob/v'+version+'/docs/first-message.md',''
  ].join('\n');
  const data=readFileSync(output);
  const packed=zipSync({
   [file]:[new Uint8Array(data),{os:3,attrs:(0o100755<<16)>>>0}],
   'START-HERE.txt':strToU8(welcome),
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
