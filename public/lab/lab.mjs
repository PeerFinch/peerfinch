import { CHUNK, synthetic, digest, readHeader, receiver, verifyReceipt, resultSummary, failureSummary, selectedRoute } from '/lib/probe.mjs';

import {t} from './i18n.mjs';
const el = id => document.getElementById(id);
const show = (...ids) => ids.forEach(id => { el(id).hidden = false; });
const hide = (...ids) => ids.forEach(id => { el(id).hidden = true; });
const routeNames = {direct:t('直连'),relay:t('TURN 中继'),unknown:t('未识别')};
const invite = location.hash.slice(1);
if (invite) history.replaceState(null,'',location.pathname+location.search);
let stage, channelClaimed=false;
let done = false, pc, ws, timer, report;
let localPeer;
let config, started, connected, route, mode;
const host = !invite;
const sleep = t => new Promise(resolve=>setTimeout(resolve,t));
function status(text) {
  show('live','reset');
  el('status').textContent = t(text);
}
function progress(percent) {
  const n=Math.min(100,Math.floor(percent));
  el('progress').value = n;
  el('percent').textContent = n+'%';
}
function limit(ms, text) {
  clearTimeout(timer);
  timer=setTimeout(()=>abort(text),ms);
}
function abort(text) {
  if (done) return;
  done=true;
  clearTimeout(timer);
  hide('setup','join','invite','live');
  show('err','reset');
  el('err').textContent=localPreview()
    ? t('浏览器未能完成本机传输。请确认浏览器允许 WebRTC 后重试。') : t(text);
  if(host && stage){
    report=failureSummary({stage,route,mode:el('mode').value,region:testRegion(),size:Number(el('size').value)});
    show('save');
  }
  el('link').value=''; el('open').removeAttribute('href');
  ws?.close();
  pc?.close();
  localPeer?.close();
}
function wrap(fn) {
  return (...args)=>Promise.resolve().then(()=>{ if (!done) return fn(...args); })
    .catch(()=>abort(t('本次连接未完成。请两边保持在线，用新邀请重试。')));
}

async function init() {
  const r=await fetch('/api/config');
  if (!r.ok) throw Error('config');
  config=await r.json();
  if (!config.available) {
    if (!localPreview()) return abort(t('当前只开放网站预览。双端试传尚未开启。'));
    el('title').textContent=t('在此浏览器内试传');
    el('lede').textContent=t('网页会在本机建立两个 WebRTC 端点，传送随机生成的测试包，校验文件并返回回执。');
    for (const field of ['region','mode']) {
      el(field).disabled=true;
      el(field).closest('label').hidden=true;
    }
    el('mode').value='direct';
    el('region').value='local';
    el('setup').classList.add('self-check');
    el('setupHint').textContent=t('不读取你的文件，不用登录。传输和校验在当前标签页内完成。');
    el('create').textContent=t('开始本机试传 →');
    el('create').disabled=false;
    hide('privacy');
    show('localPrivacy');
    return;
  }
  if (!host) {
    if (!/^[a-f0-9]{64}\.[a-f0-9-]{36}$/.test(invite)) return abort(t('邀请链接不完整，请向发起人索取新链接。'));
    hide('setup');show('join');
    el('title').textContent=t('接收一个测试包');
    el('lede').textContent=t('本次只验证两端的连接质量，不需要上传或打开任何文件。');
    return;
  }
  if (config.guarded) show('codeLabel');
  if (!config.turn) {
    el('relay').disabled=true;
    el('relay').textContent=t('中继未配置');
  }
  if (config.local) {
    for (const option of el('region').options) option.disabled=option.value!=='local';
  }
  el('setupHint').textContent=(config.local?t('本地模式，链接仅可在本机使用。'):t('网络地区由你选择，递雀不自动定位。'))+
    (config.turn?t('自动选路会优先尝试直连。'):t('未配置 TURN，本次只尝试直连。'));
  el('create').disabled=false;
}

el('create').onclick=wrap(async()=>{
  el('create').disabled=true;
  if (localPreview())return selfCheck();
  stage='invite';
  const headers={'X-Route':el('mode').value};
  if (config.guarded) headers.Authorization='Bearer '+el('access').value.trim();
  const res=await fetch('/api/rooms',{method:'POST',headers});
  if (res.status===403) {
    el('setupHint').textContent=t('请检查内测口令和网址，再试一次。');
    el('create').disabled=false;
    return;
  }
  if (!res.ok) throw Error('room');
  const info=await res.json();
  el('access').value='';
  const preference=new URLSearchParams(location.search).get('lang');
  const query=['en','zh'].includes(preference)?'?lang='+preference:'';
  const url=location.origin+'/lab/'+query+'#'+info.id+'.'+info.receiver;
  el('link').value=url;el('open').href=url;
  el('localHint').textContent=config.local?t('保持本页打开。在另一个窗口或本机的另一款浏览器中打开链接。'):t('只把邀请发给可信的测试伙伴。若要在本机试传，请将测试网络设为本机。');
  if (el('region').value!=='local') hide('open');
  hide('setup');
  signal(info.id,info.sender,()=>show('invite'));
});
el('accept').onclick=wrap(()=>{
  const [id,ticket]=invite.split('.');
  hide('join');
  signal(id,ticket);
});
el('copy').onclick=async()=>{
  try { await navigator.clipboard.writeText(el('link').value); el('copy').textContent=t('已复制'); }
  catch { el('link').select(); el('copy').textContent=t('请手动复制'); }
};
el('save').onclick=()=>{
  if(!report) return;
  const href=URL.createObjectURL(new Blob([JSON.stringify(report,null,2)],{type:'application/json'}));
  const a=document.createElement('a');
  a.href=href;a.download='peerfinch-'+report.region+'-'+report.route+'.json';a.click();
  setTimeout(()=>URL.revokeObjectURL(href),5000);
};

function signal(id,ticket,onOpen) {
  status(host?t('等待接收端加入'):t('正在验证邀请…'));
  limit(600000,t('邀请已过期，请重新生成。'));
  ws=new WebSocket(location.origin.replace(/^http/,'ws')+'/api/rooms/'+id,ticket);
  ws.onopen=()=>onOpen?.();
  ws.onclose=({reason})=>{
    if (reason==='signaled' && pc) return;
    if (!connected) abort(reason==='relay_unavailable'?t('中继暂时不可用。'):t('邀请已失效、已使用或另一端已退出。'));
  };
  ws.onmessage=wrap(async({data})=>{
    const msg=JSON.parse(data);
    if(msg.type==='ready') {
      if(pc)throw Error('duplicate');
      hide('invite');
      el('link').value=''; el('open').removeAttribute('href');
      status(t('正在协商加密连接…'));
      limit(40000,t('未能连通。若已配置中继，可用强制中继重试。'));
      stage='connect';mode=msg.mode; started=performance.now();
      pc=new RTCPeerConnection({iceServers:msg.iceServers,iceTransportPolicy:mode==='relay'?'relay':'all'});
      pc.onconnectionstatechange=()=>{
        if (!done && pc.connectionState==='failed') abort(t('连接失败，未完成校验。请切换网络或中继模式后重试。'));
      };
      if (host) {
        transfer(pc.createDataChannel('peerfinch-probe'));
        await describe(await pc.createOffer());
      } else pc.ondatachannel=({channel})=>transfer(channel);
    } else if (pc && msg.type===(host?'answer':'offer')) {
      await pc.setRemoteDescription(msg);
      if(!host) await describe(await pc.createAnswer());
    } else throw Error('signal');
  });
}

function localPreview(){
  return host && config?.available===false;
}

function testRegion(){
  return localPreview()?'browser':el('region').value;
}

// The public preview never opens a signaling socket. Exchange descriptions in
// memory and verify a real data channel round trip within this tab.
async function selfCheck(){
  mode='direct';
  stage='connect';
  hide('setup');
  status(t('正在协商加密连接…'));
  limit(30000,t('本机连接超时。'));
  started=performance.now();
  pc=new RTCPeerConnection({iceServers:[]});
  localPeer=new RTCPeerConnection({iceServers:[]});
  localPeer.ondatachannel=({channel})=>transfer(channel,true);
  transfer(pc.createDataChannel('peerfinch-probe'));
  await gather(pc,await pc.createOffer());
  if(done)return;
  await localPeer.setRemoteDescription(pc.localDescription);
  await gather(localPeer,await localPeer.createAnswer());
  if(!done)await pc.setRemoteDescription(localPeer.localDescription);
}

async function gather(peer,description){
  await peer.setLocalDescription(description);
  const end=performance.now()+9000;
  while (peer.iceGatheringState!=='complete' && performance.now()<end && !done) await sleep(35);
}

async function describe(description){
  await gather(pc,description);
  if (!done) ws.send(JSON.stringify(pc.localDescription.toJSON()));
}

function transfer(dc,internalReceiver=false) {
  if ((!internalReceiver && channelClaimed) || dc.label!=='peerfinch-probe') return abort(t('收到无效的测试连接。'));
  if (!internalReceiver)channelClaimed=true;
  const sending=host && !internalReceiver;
  let token, sink, begin, senderDone=false;
  dc.binaryType='arraybuffer';
  dc.onclose=()=>{ if(!done) abort(t('传输中断，未收到完整的校验结果。')); };
  dc.onerror=()=>abort(t('传输失败，请使用新邀请重试。'));
  dc.onopen=wrap(async()=>{
    if(internalReceiver)return;
    stage='transfer'; connected=performance.now();
    limit(150000,t('传输超时，本次没有获得完整的校验结果。'));
    route=selectedRoute(await pc.getStats());
    if (mode==='relay' && route==='direct') throw Error('route');
    if (mode==='direct' && route==='relay') throw Error('route');
    status(sending?t('正在生成测试数据…'):t('等待测试数据…'));
    if (!sending) return;
    const size=Number(el('size').value), data=synthetic(size);
    token={type:'probe',size,digest:await digest(data)};
    begin=performance.now();
    dc.send(JSON.stringify(token));
    status(t('正在发送测试包…'));
    for(let p=0;p<size;p+=CHUNK){
      while(dc.bufferedAmount>262144 && !done) await sleep(8);
      if(done) return;
      dc.send(data.subarray(p,p+CHUNK));
      progress(95*(p+CHUNK)/size);
    }
    stage='receipt'; senderDone=true;
    status(t('等待对方校验…'));
  });
  dc.onmessage=wrap(async({data})=>{
    if (sending) {
      if (!senderDone || !verifyReceipt(token,data)) throw Error('bad_receipt');
      finish(token.size,performance.now()-begin);
      dc.close();
    } else if (!sink) {
      token=readHeader(data);sink=receiver(token);begin=performance.now();
      if(!internalReceiver)status(t('正在接收测试包…'));
    } else {
      const n=sink.append(data);
      if(!internalReceiver)progress(n/token.size*99);
      if(n===token.size){
        const receipt=await sink.finish();
        dc.send(JSON.stringify(receipt));
        if(!internalReceiver)finish(n,performance.now()-begin);
      }
    }
  });
}

function finish(size,duration) {
  if(done) return;
  done=true; clearTimeout(timer);
  report=resultSummary({size,mode,route,region:testRegion(),elapsedMs:Math.max(.1,duration),connectMs:connected-started,verified:true});
  status(host?t('已收到对端校验回执'):t('测试包校验通过，已发回执'));
  progress(100);
  show('facts');
  if(host) show('save');
  if(/^https:\/\/github\.com\/[a-z0-9-]+\/[a-z0-9_-][a-z0-9._-]*$/i.test(config.repository)){
    el('star').href=config.repository;
    show('star');
  }
  el('route').textContent=localPreview()?t('当前标签页'):t(routeNames[route]);
  el('speed').textContent=report.mbps+' Mbps';
  el('time').textContent=Math.round(report.connectMs)+' ms';
  el('verified').textContent=(size>=1048576?size/1048576+' MiB':size/1024+' KiB')+t(' · SHA-256 一致 · ')+(host?t('速率含校验和回执耗时。'):t('接收数据仅用于本次内存校验。'));
  setTimeout(()=>{pc?.close();localPeer?.close();},3000);
}
window.addEventListener('pagehide',()=>{ws?.close();pc?.close();localPeer?.close();});
init().catch(()=>abort(t('无法访问协调服务。请在递雀预览服务中打开本页。')));
