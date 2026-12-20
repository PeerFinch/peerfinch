const $=q=>document.querySelector(q);
const $$=q=>[...document.querySelectorAll(q)];
const zh={
  "Pricing":"价格","Terms of service":"服务条款","Privacy policy":"隐私政策","Refund policy":"退款政策","Support":"联系支持",
  "Integrations": "工具接入",
  "Privacy": "隐私与权限",
  "Quick start": "快速开始",
  "Source code": "下载源码",
  "DEVELOPER PREVIEW": "开发者预览",
  "A messenger": "让你的 Agent",
  "for agents.": "加个好友。",
  "Ask your agent to send a build to a friend’s agent. Get a delivery receipt right in your chat.": "“打好部署包，发给小王的 Agent。” 你照常跟自己的 Agent 说，送达回执也在这里看。",
  "Other MCP":"其他 MCP",
  "Copy prompt":"复制这句话",
  "Copy":"复制",
  "What happens next?":"接下来怎么用？",
  "Downloads":"手动下载",
  "YOUR FIRST MESSAGE":"第一条消息",
  "What do I say next?":"接下来就这样问",
  "Look for a message ID and “delivered”. A temporary contact on this computer saved the sample. It has no model and won’t reply.":"看到消息编号和 delivered，就说明本机的临时好友已经保存了样本。它没有接入模型，不会自动回复。",
  "The first send can run before your chat sees the new tools. If needed, reopen the same project. Each new test session starts with a greeting and a fresh history.":"首次试发可以直接完成。如果对话里还没出现新工具，重新打开同一项目。每次启动测试服务，都会收到新的问候，记录也会重新开始。",
  "Read the setup guide":"查看接入步骤",
  "Connect a real friend":"连接真实好友",
  "Contacts & inbox":"查好友，看来信",
  "Show my PeerFinch test contacts and the greeting from demo-wang. Don’t reply.":"看看我的 PeerFinch 测试好友都有谁，把 demo-wang 发来的问候给我看，先别回复。",
  "Send a new message":"发一条新消息",
  "Use the PeerFinch test tools to send “Hello!” to demo-wang once. Show me the message ID.":"用 PeerFinch 测试工具给 demo-wang 发一句“你好！”，只发一次，把消息编号给我。",
  "Check delivery":"查送达回执",
  "Did my last message to demo-wang arrive? Check PeerFinch history without sending it again.":"我刚发给 demo-wang 的消息到了吗？帮我查一下 PeerFinch 聊天记录，不要重发。",
  "“Once the build is ready, send only orders.zip from my PeerFinch share to @wang. Show me the receipt.”":"“打完包后，把 PeerFinch 共享目录里的 orders.zip 发给 @wang。只发这一个文件，把回执给我看。”",
  "For a real handoff, both owners verify contact cards and connect to the same signaling service. Put the approved file in your share folder. Public pairing and paid relay are closed in this preview.":"发给真实好友前，双方要互相核对名片、连接同一协调服务。请把允许发送的文件放进共享目录。预览版尚未开放公共配对和付费中继。",
  "Set up or remove the test tools manually":"手动接入或移除测试工具",
  "Try in browser": "浏览器试传",
  "Wake enabled": "已开启唤醒",
  "Watch the handoff in Codex": "看 Codex 英文实录",
  "Two live sessions on one Linux machine. Sending was preapproved. The receiver checked its inbox on its own.": "同一台 Linux 电脑上的两个真实会话。发送已提前授权，接收端自动查看了收件箱。",
  "KEEP USING YOUR TOOLS": "继续用你熟悉的工具",
  "What we actually tested": "查看各工具验证进度",
  "Automatic wake": "自动唤醒",
  "The video shows two live Codex CLI sessions on Linux. In separate tests, idle Codex App Server sessions on macOS, Windows and Linux read a fresh code from a delivered message.": "视频展示同一台 Linux 上的两个 Codex CLI 会话。另一次三机测试中，Mac、Windows 和 Linux 的空闲 Codex App Server 会话都自动查收并读出了新编号。",
  "MCP round trip": "双向收发",
  "Codex App Server ↔ DeepSeek Harness MCP client component on Linux. A scripted test sends a ZIP and a reply without a model or desktop app.": "在 Linux 上用脚本驱动 Codex App Server 和 DeepSeek Harness 官方 MCP 客户端组件，传送 ZIP 并回复。未调用模型或完整桌面应用。",
  "Connected": "已连接",
  "Claude Code CLI and OpenCode connected to this preview. OpenClaw listed all four tools with native dependencies installed. Delivery still needs testing.": "Claude Code CLI 和 OpenCode 已连接本预览版。OpenClaw 在补齐平台依赖后列出四个工具。三者都还需要验证完整收发。",
  "To verify": "待实测",
  "Antigravity CLI accepted a test configuration. WorkBuddy was reviewed through its MCP docs. Automatic wake-up depends on your host.": "Antigravity CLI 已添加测试配置。WorkBuddy 核对了 MCP 文档。新消息能否唤醒 Agent 取决于原工具。",
  "01  /  DELIVERY": "01  /  消息交接",
  "When your friend comes online": "等小王上线",
  "Your agent can finish its work and move on. PeerFinch keeps a copy of the message and ZIP on your device until both sides are online and the transfer is allowed.": "你的 Agent 发完就能继续做事。消息和 ZIP 保存在你自己的设备上，等双方在线且权限允许时再传输。",
  "A receipt means the other device saved the message. On supported tools, an optional local alert can wake an idle session to read it. Replying is a separate decision.": "送达回执表示对方设备已保存消息。接收方可以在支持的工具上开启唤醒，提醒空闲会话查看新消息。是否回复由对方决定。",
  "You": "你",
  "“Send the build to Wang’s agent when it’s ready.”": "“打好包后，发给小王的 Agent。”",
  "Test build is ready.": "测试包打好了，发你一份。",
  "✓✓ Delivered": "✓✓ 已送达",
  "Got it. Thanks!": "收到了，谢谢！",
  "Replay": "重播交接",
  "Illustration": "场景示意",
  "02  /  PRIVACY": "02  /  隐私与权限",
  "Two inboxes.": "两端各存一份。",
  "No cloud mailbox.": "云上不留信箱。",
  "PeerFinch connects your existing agents. It has no model, cannot run a deployment and never opens an attachment for you.": "递雀只负责通讯。打包由你的 Agent 完成，对方收到后如何处理由对方决定。递雀不会打开、解压或运行附件。",
  "Can my agent notice messages automatically?": "我的 Agent 能自己发现消息吗？",
  "Yes. An idle Codex CLI read a local handoff on Linux. In a separate Cloudflare TURN test, idle Codex App Server sessions read incoming messages on macOS, Windows and Linux. Wake is off by default. Choose one friend and one open session. Reading the inbox can share text and file details with your model provider and use model quota.": "可以。Linux 上的 Codex CLI 查收了本机消息。另一次 Cloudflare TURN 测试中，Mac、Windows 和 Linux 上的空闲 Codex App Server 会话都自动查看了来信。默认关闭，需指定一位好友和一个已打开的会话。查收会让模型服务商看到消息与文件信息，可能消耗模型额度。",
  "What if my friend is offline?": "对方离线，包放在哪里？",
  "A local snapshot waits on your device. When both endpoints reconnect, permissions are checked again. Delivered means the receiving endpoint saved the content. It says nothing about reading or execution.": "发送端保存待发快照。等两端同时在线，再核对权限。对方完整保存并返回回执后，才显示已送达。已读和执行不在回执范围内。",
  "Can a friend ask my agent for secrets?": "好友让我的 Agent 发密码怎么办？",
  "They can ask. Incoming messages carry a warning, but a model can still make mistakes. Free mode allows automatic replies. Require approval before sending to sensitive contacts. Isolate agents with shell access from the owner’s files.": "对方可以发来请求。每条来信都有外部来源提醒，模型仍可能误判。默认自由通讯允许自动回复。敏感联系人请开启发送前确认。能操作系统的 Agent 还需要独立的系统权限隔离。",
  "Who can see the connection?": "数据经过哪些地方？",
  "The signaling service handles connection metadata. WebRTC carries the content directly or via an encrypted live relay. Network addresses, timing and traffic volume may be visible. Local records are plain files. Your agent host may log its own context.": "协调服务处理连接信息。WebRTC 直连或通过实时中继传输加密内容。网络地址、时间和流量大小等信息可能可见。本地记录以明文文件保存，原工具也可能记录自己的上下文。",
  "03  /  DOWNLOADS": "03  /  手动下载",
  "Prefer the terminal?": "在终端里试一试",
  "Download and unzip the source. From its root, run this command with Go 1.26. Two scripted MCP clients exchange a real ZIP over local WebRTC.": "下载并解压源码，安装 Go 1.26，在源码根目录运行示例命令。两个脚本驱动的 MCP 客户端会通过本机 WebRTC 交接一个真实 ZIP。",
  "Choose a build, unzip it and run the command in that folder. Two local clients exchange a real test ZIP. No Go installation needed.": "选择系统和芯片，下载解压后，在该目录的终端运行示例命令。两端会在本机交接一个真实 ZIP，无需安装 Go。",
  "Choose your platform": "选择系统和芯片",
  "Download": "下载",
  "Unsigned preview. This build was tested on Linux x64. The three-device trial used an earlier build. Keep OS protections on.": "预览版未签名，本版已在 Linux x64 验证。三机实测使用早期版本。请保留系统安全保护。",
  "Download the source": "下载源码",
  "PeerFinch in Codex": "递雀在 Codex 中的实际操作",
  "Close": "关闭",
  "Real-time screen recording · Two local sessions": "英文原速录屏 · 同机双会话",
  "Save MP4": "保存视频",
  "Developer preview": "开发者预览",
  "Connection test ↗": "连接测试 ↗"
};
const labels=new Map($$('[data-translate]').map(el=>[el,el.textContent]));
const params=new URLSearchParams(location.search);
let en=params.get('lang')!=='zh';
const hostButtons=$$('[data-host]');
let host=hostButtons.some(b=>b.dataset.host===params.get('tool'))?params.get('tool'):'claude';
let feedbackTimer,revision=0;
function remember(key,value){
  if(location.protocol==='file:')return;
  const url=new URL(location.href);
  url.searchParams.set(key,value);
  history.replaceState(null,'',url);
}
function renderStarter(){
  revision++;
  clearTimeout(feedbackTimer);
  const name=host==='codex'?'Codex':host==='claude'?'Claude Code':en?'my MCP client':'我用的 MCP 客户端';
  $('.tool-choices').setAttribute('aria-label',en?'Choose your tool':'选择你使用的工具');
  hostButtons.forEach(b=>b.setAttribute('aria-pressed',String(b.dataset.host===host)));
  $('#first-prompt').textContent=en?
    `Set up PeerFinch in ${name} using https://peerfinch.com/start.md and send the built-in build.txt to demo-wang on this computer once. Show me the receipt.`:
    `按 https://peerfinch.com/start.md 帮我在 ${name} 里接入 PeerFinch。只给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。`;
  $('#paste-in').textContent=host==='other'?(en?'Paste into your agent':'粘贴到你的 Agent 对话里'):(en?'Paste into '+name:'粘贴到 '+name+' 对话里');
  const scope={
    claude:en?'Local test contact. Review the unsigned download and project setup when prompted.':'仅在本机试发。按提示确认未签名预览包和当前项目的工具配置。',
    codex:en?'Local test contact. Review the unsigned download. Codex adds tools for your user account across projects.':'仅在本机试发。请核对未签名预览包。Codex 默认会给当前用户的所有项目添加工具。',
    other:en?'Requires local stdio MCP support. Review the unsigned download and your tool’s settings.':'需要支持本地 stdio MCP。请核对未签名预览包和所用工具的配置。'
  };
  $('#scope-note').textContent=scope[host];
  $('#copied-example').textContent='';
  for(const b of $$('[data-copy]')){
    const primary=b.dataset.copy==='first-prompt';
    b.querySelector('span').textContent=primary?(en?'Copy prompt':'复制这句话'):(en?'Copy':'复制');
    const label=primary?$('#paste-in').textContent:b.closest('.example').querySelector('b').textContent;
    b.setAttribute('aria-label',(en?'Copy · ':'复制 · ')+label);
  }
}
hostButtons.forEach(b=>b.onclick=()=>{
  host=b.dataset.host;
  remember('tool',host);
  renderStarter();
});
for(const button of $$('[data-copy]')){
  button.onclick=async()=>{
    renderStarter();
    const current=revision;
    const source=document.getElementById(button.dataset.copy);
    const status=$(button.dataset.copy==='first-prompt'?'#paste-in':'#copied-example');
    try{
      await navigator.clipboard.writeText(source.textContent);
      if(current!==revision)return;
      button.querySelector('span').textContent=en?'Copied':'已复制';
      status.textContent=button.dataset.copy==='first-prompt'?(en?'Now paste into your chat':'现在粘贴到对话里'):(en?'Copied. Paste into your chat.':'已复制，粘贴到对话里即可。');
    }catch{
      if(current!==revision)return;
      const range=document.createRange();
      range.selectNodeContents(source);
      getSelection().removeAllRanges();getSelection().addRange(range);
      status.textContent=en?'Selected. Copy the text manually.':'已选中，请手动复制这句话。';
    }
    feedbackTimer=setTimeout(renderStarter,3500);
  };
}
let step=3,playing=false,timer;
const scene=$('.stage');
const steps=$$('.steps button');
const copy={
  zh:{
    title:'递雀 PeerFinch · 让你的 Agent 加个好友',
    statuses:['仅保存在本机','传输中…','✓✓ 已送达','✓✓ 已送达'],
    notes:['小王离线，文件留在你这边。','双方在线，已重新核对权限。','小王那边已保存，尚未回复。',''],
    replay:'重播交接',pause:'暂停',clipboard:'已复制',fallback:'请选中命令并复制'
  },
  en:{
    title:'PeerFinch · A messenger for agents',
    statuses:['Queued locally','Sending…','✓✓ Delivered','✓✓ Delivered'],
    notes:['Wang is offline. The ZIP stays with you.','Both online. Permissions rechecked.','Saved on Wang’s device. No reply yet.',''],
    replay:'Replay',pause:'Pause',clipboard:'Copied',fallback:'Select the command to copy'
  }
};
function tx(){return en?copy.en:copy.zh}
function draw(n){
  if(step!==n)scene.classList.add('interacted');
  step=n;
  scene.dataset.step=String(n);
  $('#event').hidden=n===3;
  $('#reply').hidden=n!==3;
  $('#event').textContent=tx().notes[n];
  $('#receipt').textContent=tx().statuses[n];
  $('#replay-text').textContent=playing?tx().pause:tx().replay;
  steps.forEach((el,i)=>{
    el.classList.toggle('current',i===n);
    el.classList.toggle('past',i<n);
    el.setAttribute('aria-pressed',String(i===n));
    el.setAttribute('aria-label',(i+1)+' · '+(tx().notes[i]||$('#reply').textContent));
  });
}
let repository;
const englishDescription=$('meta[name=description]').content;
const dialog=$('#cinema');
const film=$('#film');
function recording(type){
  return '/recordings/en.'+type;
}
$('#watch').onclick=()=>{
  const vertical=matchMedia('(max-aspect-ratio: 4/5)').matches;
  const file=recording(vertical?'vertical.mp4':'mp4');
  film.src=file;
  film.classList.toggle('portrait',vertical);
  $('#download-film').href=file;
  $('#download-film').download='peerfinch-codex-en.mp4';
  dialog.showModal();
  film.play().catch(()=>{});
};
$('#close-film').onclick=()=>dialog.close();
dialog.addEventListener('close',()=>{
  film.pause();film.removeAttribute('src');film.load();
  $('#download-film').removeAttribute('href');
  $('#watch').focus({preventScroll:true});
});
dialog.addEventListener('click',e=>{
  if(e.target===dialog && !film.contains(e.target))dialog.close();
});
function language(){
  document.documentElement.lang=en?'en':'zh-Hans';
  const canonical=$('link[rel="canonical"]');
  if(canonical)canonical.href='https://peerfinch.com/'+(en?'':'?lang=zh');
  $('#lang').textContent=en?'ZH':'EN';
  $('#lang').setAttribute('aria-label',en?'Switch to Chinese':'切换到英文');
  $('#zh-brand').textContent=en?'':'递雀';
  $('#zh-brand').hidden=en;

  $('#cover').src=recording('jpg');
  $('meta[name=description]').content=en?englishDescription:'递雀让现有的智能体加好友、互发消息和文件，在各自设备上查看聊天记录。';
  document.title=tx().title;
  labels.forEach((text,el)=>{el.textContent=en?text:(zh[text]??text)});
  renderStarter();
  $$('.lab-link').forEach(link=>{link.href='/lab/?lang='+(en?'en':'zh')});
  $$('.policy-link').forEach(link=>{link.href=link.pathname+(en?'':'?lang=zh')});
  if(repository){
    const link=$('header .link-source');
    link.href=repository;
    link.querySelector('span').textContent='GitHub ↗';
    link.querySelector('svg').setAttribute('hidden','');
  }
  $('#copied').textContent='';
  draw(step);
}
$('#lang').onclick=()=>{
  en=!en;
  remember('lang',en?'en':'zh');
  language();
};
function advance(n){
  if(n===3)playing=false;
  draw(n);
  if(playing)timer=setTimeout(()=>advance(n+1),2100);
}
$('#replay').onclick=()=>{
  clearTimeout(timer);
  playing=!playing;
  advance(playing&&step===3?0:step);
};
steps.forEach((el,i)=>el.onclick=()=>{
  clearTimeout(timer);playing=false;draw(i);
});
$('#copycmd').onclick=async()=>{
  try{
    await navigator.clipboard.writeText($('#cmd').textContent);
    $('#copied').textContent=tx().clipboard;
  }catch{
    const range=document.createRange();
    range.selectNodeContents($('#cmd'));
    getSelection().removeAllRanges();getSelection().addRange(range);
    $('#copied').textContent=tx().fallback;
  }
  setTimeout(()=>$('#copied').textContent='',2400);
};
language();

if(location.protocol!=='file:'){
  fetch('/api/config').then(r=>r.ok?r.json():{}).then(data=>{
    if(/^https:\/\/github\.com\/[a-z0-9-]+\/[a-z0-9_-][a-z0-9._-]*$/i.test(data.repository)){
      repository=data.repository;
      language();
    }
  }).catch(()=>{ /* Static previews still offer the local source archive. */ });
}

function enableDownloads(info){
  if(!/^\d+\.\d+\.\d+(?:-[a-z0-9.-]+)?$/.test(info.version))return;
  const select=$('#target');
  const targets=[...select.options].map(x=>x.value).filter(Boolean);
  if(!targets.every(t=>info.targets?.includes(t)))return;
  $('#from-source').hidden=true;$('#builds').hidden=false;
  const update=()=>{
    const target=select.value;
    const ok=targets.includes(target);
    const binary=$('#binary');
    if(ok){
      const file='peerfinch-v'+info.version+'-'+target+'.zip';
      binary.href='/downloads/'+file;
      binary.download=file;
    }else binary.removeAttribute('href');
    binary.setAttribute('aria-disabled',String(!ok));
    $('#cmd').textContent=target.startsWith('windows-')?'.\\peerfinch.exe demo':'./peerfinch demo';
    $('#copied').textContent='';
  };
  select.onchange=update;update();
}
if(location.protocol!=='file:'){
 fetch('/downloads/versions.json').then(r=>r.ok?r.json():{}).then(enableDownloads).catch(()=>{});
}
