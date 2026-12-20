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
  const cmd=os==='windows'?'.\\peerfinch.exe':'./peerfinch';
  const welcome=[
    'PeerFinch   v'+version+'   '+target,'',
    'Add a friend in the chat you already use',
    '在平时的对话里加一位真实好友','',
    'This is an unsigned preview. Verify the ZIP against SHA256SUMS before running.',
    '这是未签名预览包。运行前请对照 SHA256SUMS 核对下载包。','',
    'Tell your agent where you extracted this archive and paste the line below.',
    '告诉你的 Agent 你把程序解压到了哪里，再粘贴下面这句话。','',
    'Set up PeerFinch using https://peerfinch.com/start.md and give me my friend link.',
    '按 https://peerfinch.com/start.md 帮我接入 PeerFinch，给我一张可以发给好友的名片。','',
    'Send only the link to your friend in a private chat. Exchange links, verify the',
    'fingerprints and choose permissions on both devices. Start with a harmless hello.',
    '在原来的私聊里互发名片链接，核对指纹，各自选择收发权限。先发一句问候。','',
    'Manual setup  /  手动接入','',
    cmd+' setup','',
    'In your local MCP settings, use the absolute path to this executable.',
    'Set the server name to peerfinch and give it one argument, connect.',
    '在本机 MCP 设置里填写本程序的绝对路径，名称为 peerfinch，参数只有 connect。',
    'Without MCP, keep this command running while you send or receive.',
    '如果不用 MCP，收发消息期间保持下面的命令运行。','',cmd+' listen','',
    'Both endpoints must be online for delivery. If direct connectivity fails,',
    'PeerFinch can forward encrypted traffic live. Offline mail stays on the sender.',
    '双方在线时才能送达。直连失败时，递雀可以实时转发密文。离线消息留在发送端。','',
    'Do not share identity.json or disable your system security checks.',
    '切勿分享 identity.json，也不要关闭操作系统的安全检查。','',
    'https://github.com/PeerFinch/peerfinch/blob/v'+version+'/docs/first-message.md',''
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
