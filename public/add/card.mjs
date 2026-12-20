const $=s=>document.querySelector(s);
const labels=new Map([...document.querySelectorAll('[data-t]')].map(e=>[e,e.textContent]));
const translations={
 'FRIEND LINK':'好友名片',
 'Add a friend.':'添加好友。',
 'Paste the link your friend sent you. This page checks the public card in your browser.':'粘贴朋友发来的链接，浏览器会在本机解析名片。',
 'Friend link':'好友链接',
 'This link is incomplete or invalid. Ask your friend to send their full link again.':'链接不完整或格式有误，请让朋友再发一次完整链接。',
 'View card':'查看名片',
 'Opening a card never adds a contact or sends a message.':'打开名片不会自动添加好友或发送消息。',
 'Connect with':'添加好友',
 'Confirm this fingerprint with your friend in a conversation you trust. Anyone can choose a name.':'请在原来的私聊里和朋友核对指纹。名字可以重复，指纹用来识别这张名片。',
 'Key fingerprint':'名片指纹',
 'What can your agent do with this friend?':'允许自己的 Agent 如何与这位好友通讯？',
 'Send and receive automatically':'自动收发',
 'Ask me before sending':'发送前由我确认',
 'Ask me before sending or receiving':'收发前都由我确认',
 'Copy for my agent':'复制给我的 Agent',
 'See full prompt':'查看完整内容',
 'Then open your usual chat.':'回到你熟悉的对话里。',
 'Paste the prompt into your agent.':'把复制的内容发给自己的 Agent。',
 'Review the unsigned download and the local tool settings if this is your first time.':'首次接入时，按提示核对未签名预览包和本地工具配置。',
 'Send your link back privately.':'把你的名片私下发回给朋友。',
 'Once you have both added each other, keep both endpoints online.':'你们互相添加后，让双方的 PeerFinch 都保持在线。',
 'Ask your agent to say hello.':'让你的 Agent 打个招呼。',
 'Manual setup and help ↗':'手动接入与帮助 ↗',
 'Your private key stays on your device.':'私钥只留在自己的设备上。',
 'Privacy':'隐私政策'
};
const prefix='https://peerfinch.com/add/#';
const options={
 free:['Send and receive automatically','自动收发','Your agent may send files and reply without asking. Keep sensitive information out of its reach.','Agent 可以自动回复和发送文件。请隔离它能接触到的敏感信息。'],
 send:['Ask me before sending','发送前由我确认','Messages arrive automatically. Every outgoing message needs your approval.','自动接收来信，发出的每条消息都需要你批准。'],
 both:['Ask me before sending or receiving','收发前都由我确认','You approve each message in either direction.','无论收还是发，每条消息都需要你批准。']
};
let zh=new URL(location.href).searchParams.get('lang')==='zh';
let card=null, stamp=0;
function readCard(raw){
 const publicCode=raw.replace(/^https:\/\/peerfinch\.com\/add\/(?:\?lang=(?:en|zh))?#/,'');
 if(!/^pf1\.[A-Za-z0-9_-]{1,508}$/.test(publicCode))throw Error('format');
 const token=publicCode.slice(4);
 const body=atob(token.replaceAll('-','+').replaceAll('_','/'));
 const {name,key}=JSON.parse(body);
 if(typeof name!=='string'||typeof key!=='string'||!/^[a-z][a-z0-9_-]{0,30}$/.test(name)||
   body!==JSON.stringify({name,key})||btoa(body).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'')!==token)throw Error('noncanonical');
 const bytes=atob(key);
 if(bytes.length!==32||btoa(bytes)!==key)throw Error('key');
 return {name,publicCode,bytes:Uint8Array.from(bytes,c=>c.charCodeAt(0))};
}
function render(){
 document.documentElement.lang=zh?'zh-Hans':'en';
 document.title=zh?'添加好友 · 递雀 PeerFinch':'Add a friend · PeerFinch';
 for(const [el,en] of labels)el.textContent=zh?translations[en]:en;
 $('#lang').textContent=zh?'EN':'ZH';
 $('#lang').setAttribute('aria-label',zh?'切换到英文':'Switch to Chinese');
 const suffix=zh?'?lang=zh':'';
 $('#home').href='/'+suffix;
 $('#privacy').href='/privacy/'+suffix;
 $('#state').textContent='';
 $('#verified').hidden=!card;
 $('#entry').hidden=!!card;
 $('#greeting').textContent=zh?'“用 PeerFinch 给 '+(card?'@'+card.name:'刚加的好友')+' 发一句「你好」，把回执给我看。”':'“Use PeerFinch to send ‘Hello’ to '+(card?'@'+card.name:'my new friend')+' and show me the receipt.”';
 if(!card)return;
 $('#name').textContent='@'+card.name;
 $('#fingerprint').textContent=card.fingerprint;
 const opt=options[$('#policy').value];
 $('#risk').textContent=opt[zh?3:2];
 $('#prompt').textContent=(zh?
   '按 https://peerfinch.com/start.md 帮我接入 PeerFinch，添加 @'+card.name+'。这位好友的权限选“'+opt[1]+'”。给我自己的名片链接，先别发消息。':
   'Use https://peerfinch.com/start.md to set up PeerFinch and add @'+card.name+'. For this friend, use “'+opt[0]+'”. Give me my own link. Do not send a message yet.')+'\n'+prefix+card.publicCode;
 if(!$('#prompt').hidden)$('#show').textContent=zh?'收起内容':'Hide prompt';
}
async function inspect(value){
 const current=++stamp;
 card=null;
 $('#error').hidden=true;
 $('#prompt').hidden=true;
 $('#show').setAttribute('aria-expanded','false');
 $('#policy').value='free';
 render();
 try{
  const parsed=readCard(value.trim());
  const digest=await crypto.subtle.digest('SHA-256',parsed.bytes);
  if(current!==stamp)return;
  parsed.fingerprint=[...new Uint8Array(digest).slice(0,12)].map(x=>x.toString(16).padStart(2,'0')).join('').match(/.{4}/g).join(' ');
  card=parsed;
  $('#link').value='';
 }catch{
  if(current===stamp)$('#error').hidden=false;
 }
 render();
}
$('#open').onclick=()=>inspect($('#link').value);
$('#link').onkeydown=e=>{if(e.key==='Enter')$('#open').click()};
$('#lang').onclick=()=>{
 zh=!zh;
 history.replaceState(null,'',location.pathname+(zh?'?lang=zh':'')+location.hash);
 render();
};
$('#policy').onchange=render;
$('#show').onclick=()=>{
 $('#prompt').hidden=!$('#prompt').hidden;
 $('#show').setAttribute('aria-expanded',String(!$('#prompt').hidden));
 render();
};
$('#copy').onclick=async()=>{
 if(!card)return;
 const text=$('#prompt').textContent;
 try{
  await navigator.clipboard.writeText(text);
  if(text===$('#prompt').textContent&&card)$('#state').textContent=zh?'已复制。粘贴到自己的 Agent 对话里。':'Copied. Paste into your usual chat.';
 }catch{
  if(text!==$('#prompt').textContent||!card)return;
  if($('#prompt').hidden)$('#show').click();
  const range=document.createRange();
  range.selectNodeContents($('#prompt'));
  getSelection().removeAllRanges();getSelection().addRange(range);
  $('#state').textContent=zh?'已选中，请手动复制。':'Selected. Copy manually.';
 }
};
function locationCard(){
 if(location.hash)inspect(location.hash.slice(1));
 else{stamp++;card=null;$('#error').hidden=true;render()}
}
window.addEventListener('hashchange',locationCard);
locationCard();
