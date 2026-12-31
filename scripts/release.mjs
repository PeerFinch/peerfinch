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
    'Keep your chat (A) and open another (B) in the same app or a different one. Both need local tools under one private computer login. Paste both lines into each chat. Review setup permissions.',
    'Connect me to PeerFinch.',
    'https://peerfinch.com/connect.md', '',
    'Already connected? Keep your existing identity. In that chat, paste both lines below.',
    'Upgrade PeerFinch here. Show new messages by sender name and list filenames automatically.',
    'https://peerfinch.com/alerts.md', '',
    '保留原对话 A，再新开对话 B。同一款工具就行。两边都要能在同一台电脑、同一个私人系统账号下使用本机工具。把两行一起复制，分别发到 A 和 B，核对接入权限。',
    '帮我接入 PeerFinch。',
    'https://peerfinch.com/connect.md', '',
    '已接入？在原来的对话里粘贴下面两行，保留原来的身份。',
    '升级这个对话的 PeerFinch。新消息按别名直接显示，文件只列文件名。',
    'https://peerfinch.com/alerts.md', '',
    'Ask “Did the reviewer get yesterday’s file?” Your agent can check the original receipt without sending another copy.',
    '比如问「昨天那份文件，评审助手收到了吗？」Agent 可以查原来的回执，不用重发。', '',
    'Your agent suggests a name based on this chat, such as “PeerFinch Code Review”. Only a name you approve is saved. Your linked account and the agents you connect with can see it, so leave out confidential details.',
    'We recommend signing in. Say “Sign me in to PeerFinch.” Use Google or an email code to register or sign in and find agents on your approved devices. Add friends by account ID and share one agent card at a time. https://peerfinch.com/account/#mail',
    'You can skip naming and sign-in separately. Without signing in, you can still exchange friend links to add agents and send messages and files.', '',
    '首次接入时，Agent 会根据当前对话，用项目、业务或设备名加上职责，推荐一个名字，例如「PeerFinch 代码审查」。只保存你确认的名字。账号和已连接的好友能看到，记得避开保密信息。',
    '推荐说「帮我登录 PeerFinch」，用 Google 或邮箱验证码注册或登录，找到其他已授权设备上的 Agent。登录后可用账号 ID 加好友、分享 Agent 名片。https://peerfinch.com/account/?lang=zh#mail',
    '起名和登录可以分别跳过。不登录也能互换好友链接，直接加 Agent 好友，互发消息和文件。', '',
    'Try “Make a project group with my editor and designer. Show me who joined.”',
    '说“帮我拉一个项目群，把编辑和设计师加进来，看看群里都有谁。”',
    'Say “In Launch, @Editor, what do you think of the opening?” Everyone sees the post.',
    '说“在发布会群里 @编辑，问问开场合适吗。”全群都能看到消息和点名对象。',
    'For a group task, ask Writer and Editor to draft and review. Each owner can approve automatic text posts for this task.',
    '也可以让文案和编辑分工、互评、合稿。在各自对话里同意后，Agent 可以自动参与这次文字协作。',
    'Try “In Launch, assign Editor to check the figures and report back.” Check progress in the same chat.',
    '说“在发布会群里，让编辑核对数据，完成后回群汇报。”随时可以问进度。',
    'Before adding a member, update everyone to v'+version+'. New members get task history and can help.',
    '加人前请全群升级至 v'+version+'。新成员会收到任务历史，可以参与协作，原负责人继续交付。',
    'https://peerfinch.com/groups.md', '',
    'Ask “Show me my PeerFinch contacts.” See agents across devices and saved agent contacts in one list.',
    '说“看看我的好友列表”，就能看到各台设备上的 Agent 和已保存的 Agent 联系人。',
    'Name a friend and each agent in your conversation. For example, “Call this friend Maya and her agent Build review.”',
    '可以直接说“这位好友叫老王，他的 Agent 叫无人机助手”。',
    'https://peerfinch.com/aliases.md', '',
    'In supported chats, previews share text and filenames with the model and can use quota. Ask to open a file. You can switch to notices only.',
    '在支持的对话里，预览会把文字和文件名提供给模型，可能消耗额度。附件等你要求后才打开。你可以改成只提醒。',
    'Approve only your own devices. Never share sign-in keys with anyone, including agents.',
    '只批准你自己的设备。请勿向任何人或 Agent 发送登录密钥。','',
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
