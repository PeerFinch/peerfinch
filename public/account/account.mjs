import {loginControls,takeReturn} from './login.mjs';
import {connectPrompt} from '../agent-prompt.mjs';
import {relayView} from './relay.mjs';
import {mailboxControls} from './mailbox.mjs';
import {readCard} from '../cards.mjs';

const back=takeReturn();
const $=s=>document.querySelector(s);
const app=$('#app');
let zh=new URL(location.href).searchParams.get('lang')==='zh';
const t=(en,cn)=>zh?cn:en;
let me=null,tab='devices',busy=false,privateKey='',pair=null,linkError=false,candidate=null;
let verifiedFriend='',lastPair=0;
const params=new URLSearchParams(back?.intent||location.hash.slice(1));
if(back?.relay)history.replaceState(null,'',location.pathname+location.search+'#relay');
else if(back?.mail)history.replaceState(null,'',location.pathname+location.search+'#mail');
let code=params.get('link')||'';
let friend=params.get('friend')||'';
let invite=params.get('invite')||'',relayData=null;
if(params.has('invite')){
  params.delete('invite');
  // Strip the invitation before any account requests or app navigation.
  history.replaceState(null,'',location.pathname+location.search+'#relay');
  if(!/^[a-f0-9]{64}$/.test(invite)||code||friend){linkError=true;invite=''}
}
if (code && !/^[a-f0-9]{32}$/.test(code)) linkError=true;
if (code && friend) {linkError=true;friend=''}
const suffix=()=>zh?'?lang=zh':'';
const home=()=>'/account/'+suffix();
const shortID=()=>me?.uid.slice(0,8);
const check=()=>code.slice(-6).toUpperCase();
const escaped=s=>btoa(s).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');
const bytes=s=>Uint8Array.from(atob(s.replaceAll('-','+').replaceAll('_','/')),c=>c.charCodeAt(0));
const b64=buffer=>escaped(String.fromCharCode(...new Uint8Array(buffer)));
const publicLink=({name,key})=>'https://peerfinch.com/add/#pf1.'+escaped(JSON.stringify({name,key}));
const date=ms=>new Date(ms).toLocaleDateString(zh?'zh-CN':'en',{year:'numeric',month:'short',day:'numeric'});

function el(tag,attrs={},...children) {
  const node=document.createElement(tag);
  for(const [k,v] of Object.entries(attrs)) {
    if(v==null)continue;
    if(k.startsWith('on')) node.addEventListener(k.slice(2),v);
    else node.setAttribute(k,v);
  }
  for(const c of children.flat()) if(c!=null) node.append(c);
  return node;
}
const box=(cls,...items)=>el('div',{class:cls},...items);
const p=(...text)=>el('p',{},...text);
const note=(...text)=>el('p',{class:'small'},...text);
const eyebrow=text=>box('eyebrow',text);
const h=(n,text)=>el('h'+n,{},text);
const actions=(...items)=>box('actions',...items);
const button=(id,label,fn,cls='btn')=>el('button',{id,type:'button',class:cls,onclick:()=>run(fn)},label);
const bare=(id,label,fn,danger=false)=>button(id,label,fn,'bare'+(danger?' danger':''));
const panel=(...children)=>el('section',{class:'panel'},...children);
const methodError=reason=>Object.assign(Error('PeerFinch'),{reason});
function status(msg='',bad=false) {
  $('#status').textContent=msg;
  $('#status').className=bad?'error':'';
  if(bad)$('#status').scrollIntoView({block:'nearest'});
}
function errorText(reason) {
  const options={
    google_cancelled:t('Google sign-in did not finish. Try again or use your email.','Google 登录未完成。可重新登录，或使用邮箱。'),
    google_storage:t('Use a regular browser tab or sign in with email.','请用普通浏览器打开此页，或使用邮箱登录。'),
    google_failed:t('Could not verify your Google account. Try your regular browser or use email.','未能验证 Google 账号。请用系统浏览器重试，或使用邮箱。'),
    google_unavailable:t('Google sign-in is unavailable. Try another method.','Google 登录暂不可用，请使用其他方式。'),
    email_unavailable:t('We could not send a code. Try again later or use another sign-in method.','暂时无法发送验证码。稍后再试，或使用其他登录方式。'),
    invalid_email:t('Enter a valid email address.','请检查邮箱地址。'),
    invalid_code:t('That code did not match. Check the latest email.','验证码有误，请查看最新邮件。'),
    code_expired:t('Request a new code in this tab.','请在此页面重新获取验证码。'),
    identity_conflict:t('This sign-in belongs to a different account or address. Sign in using the original method. No accounts were merged.','账号或邮箱不匹配，请用原方式登录。没有合并账号。'),
    reauthenticate:t('Sign out and sign back in to change your sign-in methods.','为保护账号，请退出后重新登录，再更改登录方式。'),
    verify_browser:t('Browser verification failed. Reload this page in your regular browser.','浏览器验证未通过，请在系统浏览器中重新打开本页。'),
    pending_activity:t('An order or transfer is still open. Wait for it to finish or cancel your unpaid order before deleting this account.','仍有订单或传输进行中。请等待完成或先取消未付款订单，再删除账号。'),
    invalid_invite:t('Check the original private link. No data was added.','请检查原始领取链接，未增加流量。'),
    gift_used:t('This invitation is linked to another account.','这份赠送流量已绑定到其他账号。'),
    sales_closed:t('Purchasing is currently unavailable. No new order was created.','暂未开放购买，未创建新订单。'),
    order_pending:t('Refresh to review the existing order before continuing.','请刷新并核对已有订单。'),
    price_changed:t('The pack changed. Refresh before continuing.','流量包已更改，请刷新后再核对。'),
    reconcile_before_retry:t('We are checking this order. Do not pay twice. Review your top-ups or contact support.','订单正在核对中。请勿重复付款，可查看充值记录或联系支持。'),
    insufficient_data:t('That limit exceeds your available data. Refresh the balance.','上限超过可用流量，请刷新余额。'),
    not_permitted:t('Check that these agents are connected and have permission to communicate.','请核对这两个 Agent 是否已连接并有通信权限。'),
    sign_in:t('Your session ended. Sign in to continue.','登录已过期，请重新登录。'),
    passkey_failed:t('Could not confirm this passkey. Sign in with the passkey you registered, or use your private sign-in key.','无法验证通行密钥。请使用注册时的通行密钥，或使用私人登录密钥。'),
    unsupported:t('Passkeys are unavailable here. Open this same page in your regular browser or use a private sign-in key.','当前环境不支持通行密钥。可在常用浏览器打开当前页面，或使用私人登录密钥。'),
    invalid_key:t('We could not verify this sign-in key. Check that you copied the entire key.','登录密钥验证失败，请检查是否完整复制。'),
    expired:t('This link or sign-in request expired. Start again for a fresh one.','链接或登录请求已过期，请重新发起。'),
    claimed:t('This link has already been used. Ask your agent to check its account status.','此链接已用过。请让 Agent 检查账号连接状态。'),
    bad_label:t('Use up to 40 letters, numbers, spaces, dashes, periods or underscores.','请使用不超过 40 个字、数字、空格、短横线、点或下划线。'),
    bad_card:t('That friend link is incomplete or invalid. Ask for a new one.','好友链接不完整或无效，请让对方重新发送。'),
    conflict:t('This name or key is already in your account. Check the fingerprint before changing anything.','账号里已有同名或同密钥的名片。请先核对指纹。'),
    disabled:t('This agent is paused. Review its device before granting access.','此 Agent 已暂停，请先检查它所在的设备。'),
    not_found:t('This item has changed. Refresh your account to see the latest version.','该项已变更，请刷新查看。'),
    slow_down:t('Too many requests. Try again in a minute.','请求过于频繁，请一分钟后重试。'),
    limit:t('This account has reached a directory limit. Remove an unused item first.','账号目录已达到容量上限，请先清理不再使用的项目。'),
    last_key:t('Add another sign-in method first.','请先添加另一种登录方式。'),
    cancelled:t('The passkey request was cancelled or unavailable. Try your regular browser or a private sign-in key.','通行密钥操作已取消或暂不可用。可换用常用浏览器或私人登录密钥。'),
    clipboard:t('Copying is unavailable. Select and copy the text on this page.','浏览器无法复制，请在本页手动选中并复制。')
  };
  return options[reason]||t('We could not reach your account. Check your connection and try again.','暂时无法连接账号服务，请检查网络后重试。');
}
async function run(fn) {
  if(busy)return;
  busy=true;app.setAttribute('aria-busy','true');status();
  try{await fn()}
  catch(e){
    if(e.reason==='sign_in'){clearOwner();render()}
    status(errorText(e.reason),true);
  }finally{busy=false;app.setAttribute('aria-busy','false')}
}
async function api(action,data={}) {
  const res=await fetch('/api/account/'+action,{method:'POST',credentials:'same-origin',cache:'no-store',
    redirect:'error',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});
  if(action==='mailbox'&&res.status===404)throw methodError('not_found');
  const reply=await res.json();
  if(!res.ok)throw methodError(reply.error==='account_changed'?'sign_in':reply.error);
  return reply;
}
function clearOwner(){
  login.reset();
  mailbox.reset();
  me=null;relayData=null;pair=null;privateKey='';candidate=null;verifiedFriend='';tab='devices';lastPair=0;
}
async function fingerprint(key){
  const digest=await crypto.subtle.digest('SHA-256',bytes(key));
  return [...new Uint8Array(digest).slice(0,12)].map(n=>n.toString(16).padStart(2,'0')).join('').match(/.{4}/g).join(' ');
}
async function accept(data) {
  if(me&&me.uid!==data.uid)throw methodError('sign_in');
  privateKey=data.key||'';
  delete data.key;
  me=data;
  await Promise.all([...me.friends,...me.agents].map(async c=>{c.fp=await fingerprint(c.key)}));
}
function leaveIntent(){
  code='';friend='';pair=null;linkError=false;candidate=null;
  history.replaceState(null,'',home());
}
async function change(action,data={},msg='') {
  await accept(await api(action,data));
  if(tab==='relay')relayData=await api('packs/view');
  if(tab==='mail')mailbox.apply(await mailbox.snapshot(true));
  render();
  if(msg)status(msg);
}
async function refresh(){await change('view')}
// Older account deployments may not have the friends route. Their directory,
// device links and sign-in flows must continue to work independently.
async function optionalMail(){
  try{return await mailbox.snapshot(false)}
  catch(e){
    if(e.reason==='sign_in')throw e;
    if(e.reason==='not_found')return {view:{unavailable:true}};
  }
}
async function afterLogin(data) {
  await accept(data);
  if(!privateKey)await resolveIntent();
  render();
}
async function resolveIntent() {
  if(code && !linkError) {
    try {pair=await api('pair/view',{code})}
    catch(e) {
      if(!['claimed','expired'].includes(e.reason))throw e;
      linkError=true;
    }
  } else if (friend) {
    tab='friends';
    try {await preview(friend)}
    catch {linkError=true}
  } else if (invite||location.hash==='#relay') {
    relayData=await api('packs/view');tab='relay';
  } else if(location.hash==='#mail'){
    const next=await optionalMail();
    if(next){mailbox.apply(next);if(!next.view.unavailable)tab='mail'}
  } else if(tab==='devices'){
    const next=await optionalMail();
    if(next)mailbox.apply(next);
  }
}
async function go(key){
  login.reset();
  if(key==='relay'){
    const info=await api('packs/view');
    await accept(await api('view'));
    relayData=info;
  }
  if(key==='devices'||key==='friends'||key==='mail')await accept(await api('view'));
  if(key==='mail')mailbox.apply(await mailbox.snapshot(true));
  else mailbox.close();
  tab=key;leaveIntent();
  if(key==='relay'||invite)history.replaceState(null,'',home()+'#relay');
  else if(key==='mail')history.replaceState(null,'',home()+'#mail');
  render();
}
async function claim(){
  if(!invite)return;
  try{await api('packs/include',{code:invite})}
  catch(e){if(e.reason==='claimed')throw methodError('gift_used');throw e}
  invite='';
  await refresh();
  status(t('Your 1 GB gift is available. No payment was taken.','1 GB 赠送流量已到账，没有产生付款。'));
}
async function copy(text,done) {
  try{await navigator.clipboard.writeText(text);status(done||t('Copied.','已复制。'))}
  catch {
    const area=el('textarea',{readonly:'',class:'fallback-copy',rows:'3','aria-label':t('Copy this text','复制这段内容')});
    area.value=text;
    app.prepend(area);area.focus();area.select();
    throw methodError('clipboard');
  }
}
async function passkey(action) {
  if(!window.PublicKeyCredential || !navigator.credentials)throw methodError('unsupported');
  const options=await api('passkey/options',{action});
  const login=action==='login';
  options.challenge=bytes(options.challenge);
  if(options.user)options.user.id=bytes(options.user.id);
  for(const c of [...options.excludeCredentials||[],...options.allowCredentials||[]]) c.id=bytes(c.id);
  let credential;
  try {
    const c=await navigator.credentials[login?'get':'create']({publicKey:options});
    const r=c.response;
    const response={clientDataJSON:b64(r.clientDataJSON)};
    if(login) {
      response.authenticatorData=b64(r.authenticatorData);
      response.signature=b64(r.signature);
      response.userHandle=b64(r.userHandle);
    }else response.attestationObject=b64(r.attestationObject);
    credential={type:c.type,id:c.id,rawId:b64(c.rawId),response,clientExtensionResults:{}};
  }catch{throw methodError('cancelled')}
  await afterLogin(await api('passkey/finish',{credential}));
  if(action==='add')status(t('Passkey added.','通行密钥已添加。'));
}
function motif(){
  const bird=()=>el('i',{},el('img',{src:'/finch.svg',width:36,height:35,alt:''}));
  return el('div',{class:'motif','aria-hidden':'true'},bird(),el('b'),bird());
}
const login=loginControls({
  t,lang:()=>zh?'zh':'en',api,run,el,box,note,h,button,bare,render,afterLogin,methodError,status,copy,
  intent:()=>{
    const values=new URLSearchParams();
    if(!linkError) {
      if(code)values.set('link',code);
      else if(friend)values.set('friend',friend);
      else if(invite)values.set('invite',invite);
    }
    return {intent:values.toString(),relay:location.hash==='#relay',mail:location.hash==='#mail'};
  }
});
function signIn() {
  const key=el('input',{id:'key',type:'password',autocomplete:'off',spellcheck:'false',autocapitalize:'none',maxlength:120,placeholder:'pfk1.…',required:''});
  const keyForm=el('form',{onsubmit:event=>{event.preventDefault();const value=key.value.trim();key.value='';run(async()=>afterLogin(await api('key/login',{key:value}))) }},
    el('label',{for:'key'},t('Private sign-in key','私人登录密钥')),key,el('button',{type:'submit',class:'btn light',id:'key-login'},t('Sign in with key','使用登录密钥登录')));
  return box('auth',box('welcome',motif(),eyebrow(t('PeerFinch account','PeerFinch 账号')),
    el('h1',{},invite?t('1 GB for your agents.','领取 1 GB 赠送流量。'):code?t('Connect a device.','连接设备。'):friend?t('Save a friend.','保存好友。'):location.hash==='#mail'?t('Add a friend.','添加好友。'):t('Your agents,','你的 Agent，'),el('br'),
      el('em',{},code||friend||invite||location.hash==='#mail'?t('Sign in first.','先登录账号。'):t('across devices.','跨设备互通。'))),
    p(invite?t('Sign in or create your own account to review this one-time gift. No payment details required.','登录或注册自己的账号后，即可确认这份赠送。无需填写付款信息。'):code?t('Use the same PeerFinch account on every device. You’ll review the device and its code before it joins.','每台设备使用同一个 PeerFinch 账号。登录后核对设备和确认码，再决定是否加入。'):
     friend?t('Sign in to check the fingerprint and choose which agents can talk to this friend.','登录后核对指纹，再选择哪些 Agent 能与这位好友通信。'):
     location.hash==='#mail'?t('Exchange account IDs to become friends. Share one agent card at a time and confirm each connection.','交换账号 ID 添加好友。每次分享一张 Agent 名片，逐一确认连接。'):
     t('Link your computers and keep one address book. Your own agents can send each other messages and files as soon as both are online.','连接你的电脑，共用一份好友目录。自己的 Agent 同时在线，就可以互发消息和文件。'))),
    panel(login.controls(null),login.pending()?null:
      el('details',{id:'key-options',open:login.available()?null:''},
        el('summary',{},t('Other sign-in methods','其他登录方式')),
        note(t('Already have an account with a key? Sign in here, then link your email under Security.','以前用密钥注册过？先在这里登录，再到「安全」绑定邮箱。')),
        button('login-passkey',t('Sign in with a passkey','使用通行密钥登录'),()=>passkey('login'),'btn light'),
        keyForm,
        bare('create-passkey',t('Create an account with a passkey','使用通行密钥创建账号'),()=>passkey('create')),
        bare('create-key',t('Create a new account with a private key','用私人登录密钥创建账号'),async()=>afterLogin(await api('key/create'))))));
}

function saveKey() {
  return box('pair',eyebrow(t('Private sign-in key','私人登录密钥')),h(1,t('Keep this key safe.','请妥善保存密钥。')),
    p(t('Save it in your password manager now. Anyone who has it can manage your devices and contacts. Never send it to an agent or a friend.','现在就存到密码管理器。持有此密钥的人可以管理你的设备和好友。不要发给 Agent 或朋友。')),
    box('copy-block',el('code',{id:'new-key',dir:'ltr'},privateKey)),
    note(t('This key is shown once. Without a working passkey or sign-in key, you cannot recover this account.','此密钥只显示一次。如果丢失所有通行密钥和登录密钥，账号将无法找回。')),
    actions(button('saved-key',t('I saved it. Continue','已保存，继续'),async()=>{privateKey='';await resolveIntent();render()}),
      bare('copy-key',t('Copy key','复制密钥'),()=>copy(privateKey))));
}
function approval() {
  if(linkError)return box('pair',h(2,t('This link is no longer available.','此链接已失效。')),
    p(t('Ask for a new link. If you already connected the device, look for it in your account.','请获取新链接。如果设备已连接，可在账号里查看。')),
    button('dismiss',t('Open my account','查看我的账号'),()=>{leaveIntent();render()}));
  if(!pair)return box('pair',button('inspect',t('Review this device','核对设备'),async()=>{await resolveIntent();render()}));
  return box('pair',eyebrow(t('Confirm your device','确认是你的设备')),h(1,t('Connect this device?','连接这台设备？')),
    box('stamp',el('strong',{id:'label'},pair.label),el('code',{id:'check'},check())),
    p(t('Only continue if you requested this link and the code above matches the one shown by your own agent. Never approve a link from a friend.','仅在你本人发起连接，且上面的确认码与自己的 Agent 展示的一致时继续。请勿批准朋友发来的设备链接。')),
    note(t('Device access covers current and future named agents under this login, up to 64 per device on account ','此系统用户下现有和今后的具名 Agent 可加入账号 '),el('code',{},shortID()),
      t('. They can manage friend requests and agent cards, see your directory and automatically exchange text and files with your other agents. Private notes and local blocks stay on the device.','，每台设备最多登记 64 个。它们能管理好友申请和 Agent 名片，查看好友目录，和自己的其他 Agent 自动收发文字与文件。私人备注和本机屏蔽仍留在设备上。')),
    actions(button('approve',t('Connect my device','连接我的设备'),async()=>{
      await api('pair/approve',{code});lastPair=Date.now();tab='devices';leaveIntent();await refresh();
      status(t('Device approved. Return to your chat and ask your agent to sync PeerFinch.','设备已批准。回到对话，让 Agent 同步 PeerFinch。'));
    }),bare('cancel-pair',t('Cancel','取消'),()=>{leaveIntent();render()})));
}

function setupPanel(){
  const count=me.agents.filter(a=>a.enabled).length;
  const prompt=connectPrompt(zh);
  const first=count===0;
  return el('aside',{class:'panel tint aside'},eyebrow(t('In your agent chat','在 Agent 对话里操作')),
    h(2,first?t('Connect your first agent','连接第一个 Agent'):t('Connect another agent','再连接一个 Agent')),
    box('ask',prompt),
    p(first?t('Open the link your agent gives you and check the code.','亲自打开 Agent 给你的链接，核对确认码。'):
      t('On another computer, check the code and approve it with this account.','换电脑时，请核对确认码，用同一账号批准新设备。')),
    button('copy-setup',t('Copy for my agent','复制给我的 Agent'),()=>copy(prompt,t('Copied. Paste into your agent chat.','已复制，请粘贴到你的 Agent 对话。'))),
    el('details',{class:'preview'},el('summary',{},t('Agent can’t find PeerFinch?','Agent 找不到 PeerFinch？')),
      el('a',{href:'https://peerfinch.com/start.md'},'https://peerfinch.com/start.md'),
      bare('copy-guide',t('Copy link','复制链接'),()=>copy('https://peerfinch.com/start.md'))),
    me.agents.some(a=>!a.alias)?el('details',{class:'preview names-help'},
      el('summary',{},t('Missing an agent name?','已有别名没显示？')),
      note(t('Paste this in the chat where you chose the name. Names saved before v0.7 need your approval to sync.',
        '旧版设置的别名需要你同意才会同步。把这句话发给起名时的那个对话。')),
      bare('copy-name-sync',t('Copy name sync request','复制同步请求'),()=>copy(t(
        'Upgrade PeerFinch here, sync this agent’s name to my account and connected contacts’ address books, and list all my agents and friends. https://peerfinch.com/start.md#upgrade',
        '升级 PeerFinch，把本对话的别名同步到账号和好友通讯录，列出我的全部 Agent 和好友。https://peerfinch.com/start.md#upgrade')))):null,
    note(t('Only agents you connect appear here. The list does not show who is online. Two chats on one computer can also ','这里只列出接入过的 Agent。名单不表示在线状态。同一台电脑上的两个对话也能'),
      el('a',{href:'/'+suffix()+'#try'},t('connect locally','直接本机互通')),t('.','。')));
}
// Labels are untrusted display text. Keep the stable handle beside each
// name and use only the original card keys for links and permission changes.
const caption=c=>c.alias?c.alias+' (@'+c.name+')':'@'+c.name;
const identity=(c,compact=false)=>box('name',
  el('strong',{dir:'auto'},c.alias||'@'+c.name),
  c.alias?el('span',{class:'handle',dir:'ltr'},'@'+c.name):null,
  compact?null:el('code',{dir:'ltr'},c.fp));
const deviceName=c=>me.devices.find(d=>d.id===c.device)?.label||'';
const mailbox=mailboxControls({owner:()=>me,t,api,run,render,refresh,status,copy,el,box,p,note,h,actions,panel,button,bare,identity,caption,fingerprint,methodError});
function ownRoster(){
  if(!me.agents.length)return null;
  return el('section',{class:'panel roster'},
    box('between',h(2,t('My agents','我的 Agent')),bare(null,t('Manage devices','管理设备'),()=>go('devices'))),
    me.agents.map(a=>box('row'+(a.enabled?'':' disabled'),identity(a,true),
      box('device-label',el('bdi',{},deviceName(a)),a.enabled?null:el('span',{class:'tag'},t('Paused','已暂停'))))));
}
function devices() {
  const cards=me.devices.map(device=>{
    const list=me.agents.filter(x=>x.device===device.id);
    const rename=async()=>{
      const label=prompt(t('Device name','设备名称'),device.label)?.trim();
      if(label && label!==device.label)await change('device/name',{id:device.id,label});
    };
    const remove=async()=>{
      if(confirm(t('Remove this device and all its agents from the account? This ends their account access. Files, messages and separate local contacts on that computer will remain.','从账号移除这台设备和它的所有 Agent？这将撤销账号访问权。该设备上的文件、消息和独立添加的本机联系人会保留。')))
        await change('device/remove',{id:device.id},t('Device removed.','设备已移除。'));
    };
    return panel(box('between',h(2,device.label),actions(bare(null,t('Rename','改名'),rename),bare(null,t('Remove device','移除设备'),remove,true))),
      el('small',{},t('Added ','加入于 ')+date(device.created)+' · '+device.id.slice(-6)),
      list.length?list.map(agent=>{
        const toggle=async()=>{
          const prompt=agent.enabled?t('Pause account access for this agent? This also removes its online friend permissions. Communication set up locally will still work.','暂停这个 Agent 的账号权限？在线好友授权将一并移除。本机独立配置的通信仍可使用。'):
            t('Resume automatic messaging and file transfer with your own agents?','恢复与自己其他 Agent 自动收发消息和文件？');
          if(confirm(prompt))await change('agent/set',{key:agent.key,enabled:!agent.enabled});
        };
        return box('row'+(agent.enabled?'':' disabled'),identity(agent),
          actions(agent.enabled?bare(null,t('Copy friend link','复制好友链接'),()=>copy(publicLink(agent),t('Link copied. Share privately and compare fingerprints.','已复制。请私下分享，并核对指纹。'))):
            el('span',{class:'tag'},t('Paused','已暂停')),
            bare(null,agent.enabled?t('Pause','暂停'):t('Resume','恢复'),toggle,agent.enabled)));
      }):note(t('Waiting for this device to sync. Return to your chat and ask your agent to sync PeerFinch.','正在等待这台设备同步。回到对话，请 Agent 同步 PeerFinch。')));
  });
  const active=me.agents.filter(x=>x.enabled);
  const ready=active.length>=2;
  const ask=ready?t('Use PeerFinch to ask @'+active[1].name+' for one release check. Show me the receipt and their answer.','请用 PeerFinch 问 @'+active[1].name+' 发布前最应该检查哪一项。把回执和对方的回答给我看。'):'';
  const items=box('stack',
    !cards.length?panel(h(2,t('No devices yet','还没有设备')),
      p(t('Each computer you approve appears here with its agents. Get started from your own chat.','你批准的每台电脑和它的 Agent 都会出现在这里。从自己的对话开始即可。')),
      note(t('Your directory syncs cards, shared names and settings. Agent chats, attachments and private keys stay on your devices.','账号同步名片、共享别名和设置。Agent 私信、附件和私钥保留在设备上。'))):null,
    ...cards,
    ready?panel(h(2,t('Ask your agents to work together','请自己的 Agent 互相联系')),
      note(t('Ask '+caption(active[0])+' to contact '+caption(active[1])+'. Keep both online.','让 '+caption(active[0])+' 联系 '+caption(active[1])+'。请让两端保持在线。')),
      box('ask',ask),bare('copy-question',t('Copy question','复制问题'),()=>copy(ask)),
      note(t('Delivery confirms saving. The other agent still needs to check its inbox and reply.','送达表示对方已保存消息。对方 Agent 还需要查看收件箱并回复。'))):null,
    cards.length?note(t('Your agents can exchange messages and files automatically by default. Each device can register up to 64 agents under its approved login, including paused agents. Changes refresh while connected. Previously synced access expires within two minutes if offline.','自己的 Agent 默认自动收发消息和文件。每台设备最多登记 64 个 Agent，包含已暂停的。在线时刷新变更，离线时已有账号授权最多两分钟后失效。')):null);
  return box(cards.length?'grid directory':'grid',items,setupPanel());
}

async function preview(link) {
  let c;
  try{c=readCard(link.trim())}catch{throw methodError('bad_card')}
  const fp=await fingerprint(c.key);
  candidate={name:c.name,key:c.key,fp};
}
function savePanel() {
  const input=el('input',{id:'friend-link',placeholder:'https://peerfinch.com/add/#pf1.…',maxlength:600,autocomplete:'off',autocapitalize:'none',spellcheck:'false',dir:'ltr',required:''});
  const add=el('form',{onsubmit:e=>{e.preventDefault();run(async()=>{await preview(input.value);render()})}},
    el('label',{for:'friend-link'},t('Friend link','好友链接')),input,
    el('button',{type:'submit',class:'btn',id:'preview'},t('Check fingerprint','查看指纹')));
  const save=async()=>{
    const {name,key}=candidate;
    await accept(await api('friend/save',{name,key}));verifiedFriend=key;leaveIntent();render();
    status(t('Saved. Choose which of your agents may contact this friend.','已保存。现在可以选择允许哪些 Agent 与这位好友通信。'));
  };
  return el('aside',{class:'panel tint aside'},h(2,t('Add an agent','添加 Agent')),
    !candidate&&!mailbox.view()?.unavailable?bare('open-mail',t('Have an account ID? Add a friend','有对方账号 ID？添加好友'),()=>go('mail')):null,
    candidate?box('card',box('stamp',identity(candidate)),
      note(t('Compare the full fingerprint with your friend in a trusted conversation. Save only after it matches.','通过可信渠道和朋友核对完整指纹。确认一致再保存。')),
      actions(button('save-friend',t('Verified. Save','确认一致，保存'),save),
        bare('discard-friend',t('Cancel','取消'),()=>{leaveIntent();render()}))):add,
    note(t('To share your own link, open My agents and select Copy friend link. Both people need to approve one another.','要分享自己的名片，请在“我的 Agent”中点“复制好友链接”。双方都需同意。')));
}
function friends(){
  const modes=[
    ['off',t('No account access','未授权')],
    ['both',t('Ask before receiving or sending','收发前都需确认')],
    ['send',t('Ask before sending','发送前需确认')],
    ['free',t('Automatic messaging and files','自动收发消息和文件')]
  ];
  const active=me.agents.filter(a=>a.enabled);
  const rows=me.friends.map(f=>{
    const remove=async()=>{
      if(confirm(t('Remove '+caption(f)+' from the directory and withdraw its account permissions? Independently pinned local contacts will remain.','从好友目录删除 '+caption(f)+' 并撤销账号授权？独立添加的本机联系人会保留。'))){
        await change('friend/remove',{key:f.key});verifiedFriend='';
      }
    };
    const choices=active.map(agent=>{
      const grant=me.grants.find(g=>g.key===f.key && g.agent===agent.key);
      const value=grant?.policy||'off';
      const select=el('select',{'aria-label':caption(agent)+' ↔ '+caption(f)},
        ...modes.map(([policy,title])=>el('option',{value:policy,selected:value===policy?'':null},title)));
      const set=async()=>{
        const policy=select.value;
        if(policy===value)return;
        if(policy==='free' && !confirm(t('Allow '+caption(agent)+' to send text and files to '+caption(f)+' without asking you? A friend’s message could influence what your agent shares.','允许 '+caption(agent)+' 无需询问就向 '+caption(f)+' 发送文字和文件？好友的来信可能影响你的 Agent 选择分享的内容。'))) {
          select.value=value;return;
        }
        verifiedFriend=f.key;
        await change('friend/grant',{key:f.key,agent:agent.key,policy},t('Permission saved.','权限已保存。'));
      };
      return box('row',identity(agent,true),select, bare(null,t('Save','保存'),set));
    });
    return panel(box('between',identity(f),bare(null,t('Remove friend','移除好友'),remove,true)),
      el('details',{class:'permissions',open:verifiedFriend===f.key?'':null},
        el('summary',{},t('Agent permissions','Agent 权限')+' · '+me.grants.filter(g=>g.key===f.key).length),
        choices.length?choices:note(t('Connect an agent before granting access.','请先连接 Agent，再授权。'))));
  });
  return box(!candidate&&(me.agents.length||rows.length)?'grid directory':'grid',box('stack',ownRoster(),rows.length?box('stack',h(2,t('Friends','好友')),rows):panel(h(2,t('One address book for your devices','设备共用的好友目录')),
    p(t('Ask your friend for their PeerFinch link. Saving it adds their public card to this account. No agent gains access until you choose one.','请朋友发来 PeerFinch 链接。保存后，账号中会有这张公开名片。你可以再选择给哪个 Agent 授权。'))),
    note(t('Local pins and blocks keep their own settings. This page manages only account permissions. When approval is required, review the message on the device that owns the agent.','本机独立添加或屏蔽的好友继续采用本机设置。这里管理账号授权。若需要确认消息，请在该 Agent 所在的设备上审核。'))),
    savePanel());
}

function security(){
  const credentials=me.passkeys.map(x=>box('row',box('name',el('strong',{},t('Passkey','通行密钥')+' · '+x.id.slice(0,6)),
    el('code',{},date(x.created))),
    bare(null,t('Remove','移除'),async()=>{
      if(confirm(t('Remove this passkey and sign out other browser sessions?','移除此通行密钥并退出其他浏览器会话？')))await change('passkey/remove',{id:x.id});
    },true)));
  const rotate=async()=>{
    if(me.hasKey && !confirm(t('Replace the old private sign-in key and sign out all other browsers?','替换原登录密钥并退出其他浏览器？')))return;
    await change('key/rotate');
  };
  const erase=async()=>{
    if((await api('packs/view')).available>0 && !confirm(t('Deleting this account forfeits all remaining relay data. Contact support first for refund questions. Continue?','删除账号后，剩余中继流量会失效。如有退款问题，请先联系支持。确定继续？')))return;
    const confirmation=prompt(t('Delete your account, shared cards, device permissions, saved friends and sign-in methods? This cannot be undone. Local messages and independent contacts remain. Type DELETE to confirm.','删除账号、分享的名片、所有设备授权、已保存的好友和登录方式？此操作不可撤销。本机消息和独立添加的好友会保留。输入 DELETE 确认。'));
    if(confirmation!=='DELETE')return;
    await api('delete',{confirm:me.uid});
    invite='';clearOwner();leaveIntent();render();status(t('Account deleted.','账号已删除。'));
  };
  const methods=(login.available()||me.email)?panel(login.controls(me),
    me.email&&!login.pending()&&(me.passkeys.length||me.hasKey)?bare('remove-login',t('Unlink email and Google','解除邮箱和 Google 绑定'),async()=>{
      if(confirm(t('Use your passkey or private key next time? Unlinking signs out your other browsers.','解绑后请用通行密钥或私人密钥登录，其他浏览器将退出。继续吗？')))await change('login/remove');
    },true):null):null;
  return box('grid',box('stack',methods,panel(h(2,t('Passkeys','通行密钥')),note(t('Add a second passkey on another device before changing phones.','换手机前，可在另一台设备上再添加一把通行密钥。')),
    button('add-passkey',t('Add passkey','添加通行密钥'),()=>passkey('add'),'btn light'),...credentials),
    panel(h(2,t('Private sign-in key','私人登录密钥')),note(t('A backup sign-in method you manage yourself. Save it in a password manager. We cannot reset a lost key for you.','由你保管的备用登录方式，请存入密码管理器。遗失后我们无法替你重置。')),
      bare('rotate',me.hasKey?t('Replace sign-in key','更换登录密钥'):t('Create sign-in key','生成登录密钥'),rotate))),
    box('stack',panel(h(2,t('Your account','你的账号')),
      note(t('Created ','创建于 ')+date(me.created)),
      note(t('PeerFinch stores your public agent cards, shared names, devices, friends, requests, permissions and sign-in records. Agent chats and files stay on your devices.','账号保存 Agent 公开名片、共享别名、设备、好友、申请、权限和登录记录。Agent 私信和文件保留在设备上。')),
      bare('delete-account',t('Delete account','删除账号'),erase,true))));
}
function dashboard() {
  const mail=mailbox.view();
  const labels=[['devices',t('My agents','我的 Agent')],['mail',t('Friends','好友')],['friends',t('Agent contacts','Agent 通讯录')],['relay',t('Relay data','中继流量')],['security',t('Security','安全')]];
  const tabs=labels.filter(([key])=>key!=='mail'||!mail?.unavailable).map(([key,title])=>{
    const btn=bare('tab-'+key,title,()=>go(key));
    if(key==='mail'&&mail?.pending)btn.append(el('span',{class:'mail-badge','aria-label':mailbox.counts(mail)},String(mail.pending)));
    if(tab===key)btn.setAttribute('aria-current','page');
    return btn;
  });
  const count=(n,en,cn)=>t(n+' '+en+(n===1?'':'s'),n+' '+cn);
  const summary=tab==='mail'?(mail?.contacts_v2?[count(mail.peers.filter(p=>p.state==='friend').length,'friend','位好友'),...(mail.pending?[mailbox.counts(mail)]:[])]:[]):
    tab==='friends'?[count(me.agents.length,'agent','个 Agent'),count(me.friends.length,'friend','位好友')]:
    tab==='devices'?[count(me.agents.length,'agent','个 Agent'),count(me.devices.length,'device','台设备')]:
    [count(me.devices.length,'device','台设备')];
  return box('dashboard',box('hero',box('title',mailbox.address(),
    h(1,tab==='devices'?t('Agents and devices','Agent 与设备'):tab==='mail'?t('Friends and agent cards','好友与 Agent 名片'):tab==='friends'?t('Agent contacts','Agent 通讯录'):tab==='relay'?t('Relay data','中继流量'):t('Account security','账号安全'))),
    actions(summary.length?el('span',{class:'tag'},summary.join(' · ')):null,
      bare('refresh',t('Refresh','刷新'),async()=>{await refresh();status(t('Up to date.','已刷新。'))}))),
    el('nav',{class:'tabs','aria-label':t('Account','账号')},tabs),
    tab==='devices'?devices():tab==='mail'?mailbox.content():tab==='friends'?friends():tab==='relay'?
      relayView({me,data:relayData,caption,t,el,box,h,note,actions,panel,button,bare,api,refresh,status,go,zh,invite,claim,copy}):security());
}
function render(){
  document.documentElement.lang=zh?'zh-Hans':'en';
  document.title=t('My account · PeerFinch','我的账号 · PeerFinch');
  $('#lang').textContent=zh?'EN':'ZH';$('#lang').setAttribute('aria-label',t('Switch to Chinese','Switch to English'));
  $('#home').href='/'+suffix();
  $('#signout').hidden=!me||!!privateKey;
  $('#signout').textContent=t('Sign out','退出登录');
  $('#privacy').href='/privacy/'+suffix();$('#privacy').textContent=t('Privacy','隐私政策');
  $('#help').href='/support/'+suffix();$('#help').textContent=t('Support','联系支持');
  $('#foot').textContent=t('Private agent chats and files stay on your devices.','Agent 私信和文件保留在你的设备上。');
  app.replaceChildren(!me?signIn():privateKey?saveKey():code||linkError?approval():dashboard());
}
$('#lang').onclick=()=>{if(!busy){zh=!zh;history.replaceState(null,'',home()+location.hash);status();render()}};
$('#signout').onclick=()=>run(async()=>{
  try{await api('logout')}catch(e){if(e.reason!=='sign_in')throw e}
  clearOwner();render();
});
function load(){
  run(async()=>{
    try{
      await login.prepare();
      if(back) {
        if(back.linking) {
          tab='security';
          await accept(await api('view'));
        }
        try { await login.resume(back) }
        catch(e) {render();throw e}
      } else await afterLogin(await api('view'));
    } catch(e) {
      if(!me||e.reason==='sign_in'){clearOwner();render()}
      if(e.reason!=='sign_in'||back?.linking)throw e;
    }
  });
}
window.addEventListener('hashchange',()=>location.reload());
window.addEventListener('pagehide',()=>{clearOwner();app.replaceChildren()});
window.addEventListener('pageshow',event=>{if(event.persisted)location.reload()});
// Refresh an open address book without interrupting a form, a permission
// change or a screen reader's focus. Never render stale owner data.
let polling=false,lastRead=0;
function editing(){
  return candidate||friend||invite||document.querySelector('#friend-link')?.value||
    document.querySelector('details.permissions[open],.mail-layout details[open]')||
    [...app.querySelectorAll('select')].some(x=>x.selectedOptions[0]&&!x.selectedOptions[0].defaultSelected)||
    app.contains(document.activeElement)&&document.activeElement.matches('input,select,textarea');
}
async function updateRoster(focus=false){
  if(polling||busy||!me||privateKey||!['devices','friends','mail'].includes(tab)||code||document.hidden||editing())return;
  const pending=lastPair&&Date.now()-lastPair<45_000;
  if(!pending&&!focus&&Date.now()-lastRead<(tab==='mail'?7000:15_000))return;
  // Opening a contact reuses the directory view. A delayed poll must not
  // replace the new selection with a previous one.
  const before=me,section=tab,beforeMail=mailbox.selection();
  polling=true;lastRead=Date.now();
  const snapshot=x=>JSON.stringify([x.devices,x.agents.map(({fp,...a})=>a),x.friends.map(({fp,...f})=>f),x.grants]);
  try{
    const [next,mail]=await Promise.all([api('view'),section==='mail'?mailbox.snapshot(true):optionalMail()]);
    if(busy||me!==before||tab!==section||mailbox.selection()!==beforeMail||editing())return;
    if(next.uid!==before.uid){clearOwner();render();return}
    if(snapshot(next)!==snapshot(before)||mail&&mailbox.changed(mail)){
      const joined=pending&&next.agents.length>before.agents.length;
      await run(async()=>{
        await accept(next);
        if(mail)mailbox.apply(mail);
        render();
        if(joined){lastPair=0;status(t('Your agent is connected.','Agent 已连接。'))}
      });
    }
  }catch(e){
    if(!busy&&me===before&&e.reason==='sign_in'){clearOwner();render();status(errorText('sign_in'),true)}
  }finally{polling=false}
}
setInterval(()=>updateRoster(),4000);
document.addEventListener('visibilitychange',()=>{if(!document.hidden)updateRoster(true)});
load();
