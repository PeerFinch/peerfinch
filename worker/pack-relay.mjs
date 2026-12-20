import {records,wireLimit} from './friend-wire.mjs';
import {digest,invoiceRef,opaque} from './paddle.mjs';
import {ledger,relayOn} from './ledger.mjs';

// A separate per-transfer TLS tunnel. Never meter the shared public relay.
// One private capability per direction. No URL secrets or raw TURN credentials.
const reject=(status=403)=>Response.json({error:'relay_unavailable'},{status,headers:{'Cache-Control':'no-store'}});
export async function packLink(req,env,url) {
  if(!relayOn(env)||env.ACCOUNT_ORIGIN!==url.origin)return reject(503);
  const id=req.headers.get('X-PeerFinch-Transfer');
  const role=req.headers.get('X-PeerFinch-Side');
  const token=req.headers.get('Authorization')?.match(/^Bearer ([a-f0-9]{64})$/)?.[1];
  if(req.method!=='GET'||url.search||req.headers.get('Upgrade')?.toLowerCase()!=='websocket'||
    req.headers.has('Origin')||req.headers.has('Cookie')||req.headers.has('Sec-WebSocket-Protocol')||
    !opaque(token)||!invoiceRef(id)||!['send','receive'].includes(role))return reject();
  try{
    if(env.ACCOUNT_LIMIT&&!(await env.ACCOUNT_LIMIT.limit({key:'pipe:'+req.headers.get('CF-Connecting-IP')})).success)return reject(429);
    const {bytes,expires}=await ledger(env,'open',null,{id,role,hash:await digest(token)});
    const room=env.ROOMS.get(env.ROOMS.idFromName('prepaid:'+id));
    return room.fetch('https://internal/pack',{headers:{
      Upgrade:'websocket','X-Side':role,'X-Bytes':String(bytes),'X-Expires':String(expires)
    }});
  }catch(e){return reject(e.status||503)}
}

export class PackChannel {
  constructor(){this.live=new Map();this.paired=false;this.ended=false}
  join(req) {
    const role=req.headers.get('X-Side'),n=Number(req.headers.get('X-Bytes'));
    const expires=Number(req.headers.get('X-Expires'));
    if(this.ended||this.paired||this.live.has(role)||!['send','receive'].includes(role)||
      !Number.isSafeInteger(n)||n<=0||!Number.isSafeInteger(expires)||expires<=Date.now()||
      (this.size && (n!==this.size || expires!==this.expires)))return reject();
    this.size=n;
    this.expires=expires;
    const [client,ws]=Object.values(new WebSocketPair());
    // The TLS record guard accepts only binary ArrayBuffers.
    ws.binaryType='arraybuffer';
    ws.accept();
    const peer={ws,first:true,frames:role==='send'?Math.ceil(n/1024)+512:Math.ceil(n/32768)+512,
      // Includes encoding, frame overhead and TLS. This limit only stops
      // excess upstream use. The customer's debit uses original file bytes.
      left:role==='send'?Math.ceil(n*1.65)+192*1024:Math.ceil(n/16)+96*1024};
    this.live.set(role,peer);
    ws.addEventListener('close',()=>this.end(1000));
    ws.addEventListener('error',()=>this.end(1011));
    ws.addEventListener('message',event=>{
      const other=this.live.get(role==='send'?'receive':'send');
      if(this.ended||!other||!this.paired||Date.now()>=expires||!records(event.data,peer.first))return this.end(1008);
      const n=event.data.byteLength;
      peer.left-=n;
      if(n>wireLimit||peer.left<0||--peer.frames<0)return this.end(1008);
      peer.first=false;
      try{other.ws.send(event.data)}catch{this.end(1011)}
    });
    if(this.live.size===2){
      clearTimeout(this.timer);
      this.paired=true;
      this.timer=setTimeout(()=>this.end(1000),Math.max(1,expires-Date.now()));
      for(const p of this.live.values())p.ws.send('paired');
    }else this.timer=setTimeout(()=>this.end(1000),60_000);
    return new Response(null,{status:101,webSocket:client});
  }
  end(code){
    if(this.ended)return;
    this.ended=true;
    clearTimeout(this.timer);
    for(const {ws} of this.live.values()){try{ws.close(code,'finished')}catch{}}
    this.live.clear();
  }
}
