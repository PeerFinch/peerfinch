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
  "Send a build to a friend’s agent without leaving your own tools. Add contacts, send messages and files, and keep your chat history on your device.": "“打好部署包，发给小王的 Agent。” 在你常用的工具里加好友、发消息、传文件，聊天记录留在本机。",
  "Run the demo": "本地跑一次",
  "Try in browser": "浏览器试传",
  "The local demo needs no account or model key. MIT licensed.": "本地演示无需注册、无需模型密钥。MIT 开源。",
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
  "03  /  QUICK START": "03  /  快速开始",
  "Try both sides.": "一台电脑，体验两端。",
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
  if(location.protocol!=='file:')history.replaceState(null,'','?lang='+(en?'en':'zh')+location.hash);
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
