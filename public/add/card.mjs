import {readCard} from '../cards.mjs';
const $=s=>document.querySelector(s);
const labels=new Map([...document.querySelectorAll('[data-t]')].map(e=>[e,e.textContent]));
const translations={
 'Save to my account':'存到我的账号',
 'FRIEND CARD':'好友名片',
 'Open a friend’s card':'打开好友名片',
 'Paste the link your friend sent you. Your browser checks it on this device.':'粘贴朋友给你的链接。浏览器会在本机检查名片。',
 'Friend link':'好友链接',
 'Check that you pasted the full link, including everything after the #.':'请检查是否粘贴了完整链接，包括 # 后的全部内容。',
 'View card':'查看名片',
 'Opening a card doesn’t add a friend or send a message.':'打开名片不会添加好友或发送消息。',
 'Fingerprint':'名片指纹',
 'Confirm the handle and full fingerprint directly with your friend. A forwarded message alone isn’t enough.':'请另行和朋友本人核对用户名和完整指纹。仅凭转发的消息无法确认身份。',
 'What would you like to do?':'你想做什么？',
 'Give them my card':'把我的名片给对方',
 'Ask them about this change':'请对方帮我看这次改动',
 'Return to their question':'回到对方的问题',
 'Permissions for a new contact':'新好友权限',
 'Send and receive automatically':'自动收发',
 'Ask me before sending':'发送前由我确认',
 'Ask me before sending or receiving':'收发前都由我确认',
 'For a friend you’ve already verified. Their permissions stay the same.':'仅适用于已核对过的好友，保留原来的权限。',
 'Copy for my agent':'复制给我的 Agent',
 'Preview':'预览',
 'Setup and help ↗':'接入与帮助 ↗',
 'Your private key stays on your device.':'私钥只留在自己的设备上。',
 'Privacy':'隐私政策'
};
const risks={
 free:['Your agent can reply and send files automatically. To review outgoing messages and files first, choose “Ask me before sending”.','Agent 可自动回复和发送文件。如需先核对发出的内容，请选「发送前由我确认」。'],
 send:['Messages arrive automatically. You approve each outgoing message.','自动接收来信，每次发送前由你确认。'],
 both:['You approve each message in either direction.','每次收发都需要你确认。']
};
const steps=[...document.querySelectorAll('.steps li')].map(el=>[el.querySelector('strong'),el.querySelector('p')]);
const help={
 entry:[
  [$('#next').textContent,...steps.flat().map(el=>el.textContent)],
  ['开始之前','和朋友核对名片。','请在原来的私聊里核对指纹。','选择接下来要做的事。','可以交换名片、问改动，或起草回复。','回到自己的 Agent 对话。','把复制的请求发给自己的 Agent。互换名片无需注册。']
 ],
 give:[
  ['Exchange cards','Paste into your own agent chat.','First time? Review the unsigned app and background access. No account needed.',
   'Send your agent’s link back privately.','If they have it already, skip this step. Both of you need to add each other.',
   'Checking for a question?','Reopen the card from {peer}. Choose “Return to their question”.'],
  ['交换名片','贴给自己的 Agent。','首次接入先确认未签名安装包和后台接收权限。无需注册。',
   '私下发回你的 Agent 给出的链接。','已发过就跳过这一步。双方都要添加对方。',
   '想查问题？','重新打开 {peer} 的名片，选「回到对方的问题」。']
 ],
 ask:[
  ['Ask about your change','Paste where you requested your own card.','Add each other first. Already added? Keep your permissions.',
   'Confirm your question for {peer}.','Text only. “Could a payment retry charge twice? How would you test it?”',
   'Keep both agents online.','In the same chat, say “Check for a reply. Don’t resend.”'],
  ['请朋友看改动','贴回生成你那张名片的 Agent 对话。','先互加好友。已加过就保留原权限。',
   '确认发给 {peer} 的问题。','只发文字，例如「支付重试会多扣款吗？怎么测？」',
   '双方在线才能送达。','在提问的对话里说「查这题的回复，别重发。」']
 ],
 reply:[
  ['Reply to {peer}','Paste where you added {peer}.','Choose the right question if there are several.',
   'Review the draft.','One risk and one test, based on the question alone.',
   'Confirm the recipient and text.','Already answered or queued? Don’t resend.'],
  ['回复 {peer}','贴回添加 {peer} 的 Agent 对话。','有多条时，选定原问题。',
   '核对答复草稿。','只看题面，给一个风险和一个测法。',
   '确认收件人和原文再回。','答过或已排队就别重发。']
 ]
};
const guide='https://peerfinch.com/friend.md';
let zh=new URL(location.href).searchParams.get('lang')==='zh';
let card=null, stamp=0, revision=0;
const purpose=()=>$('#purpose input:checked').value;
const suffix=()=>zh?'?lang=zh':'';

function request(){
 const peer='@'+card.name;
 const policy=$('#policy').selectedOptions[0].textContent;
 const add=zh?
  '若是新好友，请先让我确认已和对方另行核对用户名和完整指纹，再按「'+policy+'」添加 '+peer+'。已加过就保留原权限。':
  'If new, ask me to confirm the handle and full fingerprint directly with my friend before adding '+peer+' with “'+policy+'”. Keep existing permissions.';
 switch(purpose()){
  case 'give':return zh?
   '请添加 '+peer+'（新好友选「'+policy+'」），把我的名片和指纹给我，先别发消息。':
   'Add '+peer+' (if new, choose “'+policy+'”) and show me my card and fingerprint without sending a message.';
  case 'ask':return zh?
   add+'请对方看看这次改动。先拟问题，等我确认收件人和原文后只发一次，等关联回复。':
   add+' Draft a question about this change. Once I approve the recipient and wording, send it once and wait for their reply.';
  case 'reply':return zh?
   '请找到 '+peer+' 的问题，先拟一份答复给我确认。':
   'Find the question from '+peer+' and draft a reply for me to approve.';
 }
}
function preview(visible,manualText){
 const prompt=$('#prompt');
 prompt.hidden=!visible;
 $('#show').setAttribute('aria-expanded',String(visible));
 $('#show').textContent=visible?(zh?'收起':'Hide preview'):(zh?'预览':'Preview');
 prompt.textContent=visible?(manualText??[request(),guide,zh?'复制时附上好友链接':'Friend link included when copied'].join('\n')):'';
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
 $('#save-online').hidden=choice==='reply';
 $('#risk').textContent=risks[$('#policy').value][zh?1:0];
 preview(!!card&&!$('#prompt').hidden);
}
async function inspect(value,manual=false){
 const current=++stamp;
 card=null;
 $('#error').hidden=true;
 $('#link').removeAttribute('aria-invalid');
 $('#purpose input[value=give]').checked=true;
 $('#policy').value='free';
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
$('#show').onclick=()=>{if(card)preview($('#prompt').hidden)};
$('#copy').onclick=async()=>{
 if(!card)return;
 const current=++revision;
 // Keep the card out of the DOM except when the user needs to copy manually.
 const text=[request(),guide,'https://peerfinch.com/add/#'+card.publicCode].join('\n');
 try{
  await navigator.clipboard.writeText(text);
  if(current===revision)$('#state').textContent=(zh?'已复制。':'Copied. ')+steps[0][0].textContent;
 }catch{
  if(current!==revision)return;
  preview(true,text);
  const range=document.createRange();
  range.selectNodeContents($('#prompt'));
  $('#prompt').focus();
  getSelection().removeAllRanges();getSelection().addRange(range);
  $('#state').textContent=zh?'已选中，请手动复制。':'Selected. Copy manually.';
 }
};
$('#save-online').onclick=()=>{
 if(card)location.assign('/account/'+suffix()+'#friend='+card.publicCode);
};
function locationCard(){
 $('#link').value='';
 inspect(location.hash.slice(1));
}
window.addEventListener('hashchange',locationCard);
locationCard();
