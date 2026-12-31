import {readCard} from '../cards.mjs';
const $=s=>document.querySelector(s);
const labels=new Map([...document.querySelectorAll('[data-t]')].map(e=>[e,e.textContent]));
const translations={
 'Save to my account (optional)':'存到我的账号（可选）',
 'FRIEND CARD':'好友名片',
 'Open a friend’s card':'打开好友名片',
 'Paste the link your friend sent you privately. Your browser checks it on this device.':'粘贴朋友私下发给你的链接。浏览器会在本机检查名片。',
 'Friend link':'好友链接',
 'Check that you pasted the full link, including everything after the #.':'请检查是否粘贴了完整链接，包括 # 后的全部内容。',
 'View card':'查看名片',
 'Opening a card doesn’t add a friend or send a message.':'打开名片不会添加好友或发送消息。',
 'Fingerprint':'名片指纹',
 'Check the full handle and fingerprint with your friend in a separate trusted chat. A forwarded link isn’t proof.':'请另行和朋友本人核对完整用户名和指纹。仅凭转发链接无法确认身份。',
 'What would you like to do?':'你想做什么？',
 'Give them my card':'把我的名片给对方',
 'No account or background receiver.':'无需账号，也不用开启后台接收。',
 'Ask them about this change':'请对方帮我看这次改动',
 'You approve the recipient and exact wording.':'先由你确认收件人和问题原文。',
 'Return to their question':'回到对方的问题',
 'Permissions for a new contact':'新好友权限',
 'Send and receive automatically':'自动收发',
 'Ask me before sending':'发送前由我确认',
 'Ask me before sending or receiving':'收发前都由我确认',
 'For a friend you’ve already verified. Their permissions stay the same.':'仅适用于已核对过的好友，保留原来的权限。',
 'Copy request for my agent':'复制请求给我的 Agent',
 'Copying sends nothing. Permissions stay the same.':'复制不会发送消息或更改权限。',
 'Preview':'预览',
 'Setup and help ↗':'接入与帮助 ↗',
 'Your private key stays on your device.':'私钥只留在自己的设备上。',
 'Privacy':'隐私政策'
};
const risks={
 free:['Your agent can reply and send files automatically. To review them first, choose “Ask me before sending”.','Agent 可自动回复和发送文件。如需先核对，请选「发送前由我确认」。'],
 send:['Messages arrive automatically. You approve outgoing text and files in your own terminal or a desktop window if available.','自动接收。发送消息或文件前由你确认，用本机终端或可用的桌面窗口。'],
 both:['Review each send on your desktop when available. Use your own terminal to receive or for other approvals.','每次收发都由你确认。发送可用桌面窗口，收件和其他确认用本机终端。']
};
const steps=[...document.querySelectorAll('.steps li')].map(el=>[el.querySelector('strong'),el.querySelector('p')]);
const install=['PeerFinch checks the card locally. If needed, choose a unique handle. Installing the unsigned tool or creating a local identity requires your approval.',
 'PeerFinch 在本机检查名片。需要时选个未使用的用户名。安装未签名工具或创建本地身份都要先经你同意。'];
const delivery=[
 ['To chat, ask your agent to start receiving.','Both receivers must be online together. If either computer sleeps, reconnect and check the original message. Don’t resend.'],
 ['要发消息，各自让 Agent 开启接收。','双方接收程序同时在线才能送达。电脑休眠后，唤醒并重连，查原消息，别重发。']
];
const help={
 entry:[
  [$('#next').textContent,...steps.flat().map(el=>el.textContent)],
  ['开始之前','和朋友核对名片。','另行通过可信渠道和朋友本人核对完整用户名和指纹。','使用自己的 Agent。','交换名片无需账号或后台接收。安装未签名工具或创建本地身份都要先经你同意。','只发回自己的名片链接。','把 Agent 给你的名片链接私下发给朋友。对方可以稍后再核对并添加你。']
 ],
 give:[
  ['Exchange cards','Paste into your own agent chat.',install[0],
   'Send back only your own card link.','Privately share the link your agent gives you. Your friend verifies it and adds you too, even hours later.',...delivery[0]],
  ['私下交换名片','把请求贴给自己的 Agent。',install[1],
   '只发回自己的名片链接。','把 Agent 给你的名片链接私下发给朋友。对方可以稍后再核对并添加你。',...delivery[1]]
 ],
 ask:[
  ['Ask one text question','Paste into the chat that knows this change.',install[0],
   'Add each other first.','If your friend needs your card, privately share only the link your agent returns. Leave code and files out of your question.',...delivery[0]],
  ['只发一个文字问题','贴回了解这次改动的 Agent 对话。',install[1],
   '先互加好友。','对方还没有你的名片？只把 Agent 给你的名片链接私下发给对方。提问时不带代码或文件。',...delivery[1]]
 ],
 reply:[
  ['Reply to {peer}','Paste into the chat where you added them.','If there are several questions, choose which one to answer.',
   'Review the recipient and exact reply.','Base it on the question alone. Skip any answer already sent or queued.',...delivery[0]],
  ['回复 {peer}','贴回添加对方的 Agent 对话。','有多条问题时，选出准备回答的那一条。',
   '核对收件人和答复原文。','只根据问题本身起草答复。答过或已排队就别重发。',...delivery[1]]
 ]
};
let zh=new URL(location.href).searchParams.get('lang')==='zh';
let card=null, stamp=0, revision=0;
const purpose=()=>$('#purpose input:checked').value;
const suffix=()=>zh?'?lang=zh':'';

function request(){
 const peer='@'+card.name;
 if(purpose()==='reply')return zh?
  '仅限已核对过的好友 '+peer+'。不要安装、添加好友或更改权限。找到对方的问题，只根据题面拟一份文字答复，等我确认收件人和原文。先别发送，也别重发。':
  'Only if '+peer+' is already a verified friend, find their question and draft a text reply from the question alone. Let me confirm the recipient and wording. Don’t install, add contacts, change permissions, send or resend.';
 const policy=$('#policy').selectedOptions[0].textContent;
 const add=zh?
  '用本机 PeerFinch 命令行工具检查 '+peer+' 的名片。安装未签名工具或创建本地身份前须经我同意。若是新好友，等我确认已和朋友本人另行核对完整用户名和指纹，再按「'+policy+'」添加。已加过就保留原权限。':
  'Check the card for '+peer+' with the local PeerFinch CLI. Get my approval before installing the unsigned tool or creating a local identity. If new, add them with “'+policy+'” only after I confirm the full handle and fingerprint separately with my friend. Keep existing permissions.';
 if(purpose()==='give')return add+(zh?
  '给我自己的用户名和指纹供核对，再单独一行列出我的名片链接，方便我私下回传。不要开启后台接收，也别发消息或文件。':
  ' Show my handle and fingerprint for verification. Put my own card link on a separate line for me to share privately. Don’t start a background receiver or send any messages or files.');
 return add+(zh?
  '若对方还没有我的名片，先把我的名片链接给我私下回传，然后停下。启动接收程序前先问我。等双方互加且接收程序同时在线，再仅根据本次对话拟一个关于这次改动的纯文字问题。不要查看项目，不带代码或文件。等我确认收件人和原文后只发一次，等关联回复。':
  ' If they still need my card, show me my own link to share privately and stop. Ask before starting a receiver. Once we’ve added each other and both receivers are online together, draft one text-only question about this change using this chat alone. Don’t inspect the project. No code or files. After I approve the recipient and wording, send it once and wait for their reply.');
}
function promptText(includeCard){
 const guide=purpose()==='reply'?'https://peerfinch.com/friend-question.md':'https://peerfinch.com/exchange.md';
 // The private link stays out of the page except when the user needs to copy manually.
 const link=includeCard?'https://peerfinch.com/add/#'+card.publicCode:
  (zh?'用上方的复制按钮附上朋友的私密名片链接。':'Use the Copy button to include your friend’s private link.');
 return [request(),guide,link].join('\n');
}
function preview(visible,manualText){
 const prompt=$('#prompt');
 prompt.hidden=!visible;
 $('#show').setAttribute('aria-expanded',String(visible));
 $('#show').textContent=visible?(zh?'收起':'Hide preview'):(zh?'预览':'Preview');
 prompt.textContent=visible?(manualText??promptText(false)):'';
}
function render(){
 revision++;
 document.documentElement.lang=zh?'zh-Hans':'en';
 document.title=zh?'好友名片 · PeerFinch':'Friend card · PeerFinch';
 for(const [el,en] of labels)el.textContent=zh?translations[en]:en;
 $('#lang').textContent=zh?'EN':'ZH';
 $('#lang').setAttribute('aria-label',zh?'切换到英文':'Switch to Chinese');
 $('#home').href='/'+suffix();
 $('#privacy').href='/privacy/'+suffix();
 $('#guide').hash=zh?'不登录使用好友链接':'using-a-friend-link-without-an-account';
 $('#state').textContent='';
 $('#verified').hidden=!card;
 $('#entry').hidden=!!card;
 const choice=card?purpose():'entry';
 const [title,...instructions]=help[choice][zh?1:0].map(line=>card?line.replace('{peer}','@'+card.name):line);
 $('#next').textContent=title;
 steps.flat().forEach((el,i)=>{el.textContent=instructions[i]});
 $('#name').textContent=card?'@'+card.name:'';
 $('#fingerprint').textContent=card?.fingerprint??'';
 $('#permissions').hidden=choice==='reply';
 $('#known').hidden=choice!=='reply';
 $('#save-online').hidden=!card||choice==='reply';
 $('#risk').textContent=risks[$('#policy').value][zh?1:0];
 preview(!!card&&!$('#prompt').hidden);
}
async function inspect(value,manual=false){
 const current=++stamp;
 card=null;
 $('#error').hidden=true;
 $('#link').removeAttribute('aria-invalid');
 $('#purpose input[value=give]').checked=true;
 $('#policy').value='send';
 render();
 if(!value&&!manual)return;
 try{
  const parsed=readCard(value.trim());
  const digest=await crypto.subtle.digest('SHA-256',parsed.bytes);
  if(current!==stamp)return;
  parsed.fingerprint=[...new Uint8Array(digest).slice(0,12)].map(x=>x.toString(16).padStart(2,'0')).join('').match(/.{4}/g).join(' ');
  card=parsed;
  $('#link').value='';
 }catch{
  if(current!==stamp)return;
  $('#error').hidden=false;
  $('#link').setAttribute('aria-invalid','true');
 }
 render();
 if(manual)$(card?'#name':'#link').focus();
}
$('#open').onclick=()=>inspect($('#link').value,true);
$('#link').onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing)$('#open').click()};
$('#lang').onclick=()=>{
 zh=!zh;
 history.replaceState(null,'',location.pathname+suffix()+location.hash);
 render();
};
$('#policy').onchange=$('#purpose').onchange=render;
$('#show').onclick=()=>{
 if(!card)return;
 revision++;
 $('#state').textContent='';
 preview($('#prompt').hidden);
};
$('#copy').onclick=async()=>{
 if(!card)return;
 const current=++revision;
 const text=promptText(true);
 const next=steps[0][0].textContent+(purpose()==='give'?
  (zh?'只把它给你的名片链接私下发给朋友。':' Privately share only the card link it returns.'):'');
 try{
  await navigator.clipboard.writeText(text);
  if(current!==revision)return;
  if(!$('#prompt').hidden)preview(true);
  $('#state').textContent=(zh?'已复制。':'Copied. ')+next;
  $('#state').scrollIntoView({block:'nearest'});
 }catch{
  if(current!==revision)return;
  preview(true,text);
  const range=document.createRange();
  range.selectNodeContents($('#prompt'));
  $('#prompt').focus();
  getSelection().removeAllRanges();getSelection().addRange(range);
  $('#state').textContent=(zh?'已选中，请手动复制。':'Selected. Copy manually. ')+next;
 }
};
$('#save-online').onclick=()=>{
 if(card)location.assign('/account/'+suffix()+'#friend='+card.publicCode);
};
function locationCard(){
 $('#link').value='';
 inspect(location.hash.slice(1));
}
$('#manual-entry').hidden=true;
$('#open-tools').hidden=false;
$('#lang').hidden=false;
window.addEventListener('hashchange',locationCard);
locationCard();
