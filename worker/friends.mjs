import {wireLimit,requestPair,records} from "./friend-wire.mjs";
// PeerFinch's online rendezvous. This Worker is a separate deployment from
// the website, support desk, private TURN experiment and payment processor.
// A room consists solely of two live WebSocket handles. No storage or logs.
const json=(status,body)=>Response.json(body,{status,headers:{'Cache-Control':'no-store','X-Content-Type-Options':'nosniff'}});
const error=(status,message)=>json(status,{error:message});
const ready=1;
const waitingLifetime=15*60*1000;
const joinTimeout=45*1000;
export default {
  async fetch(request,env){
    const url=new URL(request.url);
    if(url.origin!==env.FRIENDS_ORIGIN)return error(403,'invalid_origin');
    const active=env.FRIENDS_ENABLED==='true' && !!env.PAIRS && !!env.ADMISSION;
    if(request.method==='GET'&&url.pathname==='/health'&&!url.search)
      return json(200,{service:'peerfinch',protocol:1,available:active,liveRelay:active&&env.LIVE_RELAY==='true',offlineStorage:false});
    if(!active)return error(503,'offline');
    const input=requestPair(request);
    if(!input)return error(400,'invalid_link');
    // Cloudflare supplies this header at the edge. Do not send it to a peer
    // or to the Durable Object. Rate limiting is per location, not an invoice cap.
    const ip=request.headers.get('CF-Connecting-IP');
    if(!ip && url.hostname!=='127.0.0.1')return error(403,'client_required');
    const bucket=ip||'local';
    const {success}=await env.ADMISSION.limit({key:bucket});
    if(!success)return error(429,'slow_down');
    const id=env.PAIRS.idFromName('pf-1/'+input.pair);
    return env.PAIRS.get(id).fetch('https://friends.internal/'+input.role,{headers:{Upgrade:'websocket'}});
  }
};

function close(ws,code=1000,reason='disconnected'){
  try{ws.close(code,reason)}catch{}
}

export class FriendPair{
  constructor(state,env){this.state=state;this.env=env}
  live(){
    return this.state.getWebSockets().filter(ws=>ws.readyState===ready);
  }
  async fetch(request){
    const role=new URL(request.url).pathname.slice(1);
    if(!['a','b'].includes(role)||request.headers.get('Upgrade')!=='websocket')return error(400,'invalid_link');
    const now=Date.now();
    const live=this.live();
    let peer;
    for(const socket of live){
      const info=socket.deserializeAttachment();
      if(!info||(!info.session&&now-info.at>waitingLifetime)||(info.session&&!info.started&&now-info.at>joinTimeout)){
        close(socket,1000,'expired');
        continue;
      }
      if(info.session||info.role===role||peer)return error(409,'busy');
      peer=socket;
    }
    const [client,socket]=Object.values(new WebSocketPair());
    this.state.acceptWebSocket(socket);
    if(!peer){
      socket.serializeAttachment({role,at:now});
    }else{
      const session=crypto.randomUUID();
      const relay=this.env.LIVE_RELAY==='true';
      const packet=JSON.stringify({type:'paired',nonce:session,relay});
      for(const [ws,side] of [[peer,role==='a'?'b':'a'],[socket,role]]){
        ws.serializeAttachment({role:side,at:now,session,started:false});
      }
      try{peer.send(packet);socket.send(packet)}catch{this.end(socket,1011,'link_lost')}
    }
    return new Response(null,{status:101,webSocket:client});
  }
  partner(ws,info){
    if(!info?.session)return;
    return this.live().find(p=>p!==ws&&p.deserializeAttachment()?.session===info.session);
  }
  webSocketMessage(ws,data){
    const info=ws.deserializeAttachment();
    const dest=this.partner(ws,info);
    if(!dest||this.env.FRIENDS_ENABLED!=='true')return this.end(ws,1008,'not_paired');
    if(!records(data,!info.started))return this.end(ws,1008,'bad_record');
    if(!info.started){
      if(Date.now()-info.at>joinTimeout)return this.end(ws,1008,'expired');
      info.started=true;
      ws.serializeAttachment(info);
    }
    // A direct-only deployment permits a bounded handshake for SDP exchange.
    if(this.env.LIVE_RELAY!=='true'){
      info.bytes=(info.bytes||0)+data.byteLength;
      if(info.bytes>wireLimit||Date.now()-info.at>joinTimeout)return this.end(ws,1008,'direct_only');
      ws.serializeAttachment(info);
    }
    try{dest.send(data)}catch{this.end(ws,1011,'link_lost')}
  }
  end(ws,code=1000,reason='disconnected'){
    const other=this.partner(ws,ws.deserializeAttachment());
    if(other)close(other,code,reason);
    close(ws,code,reason);
  }
  webSocketClose(ws){this.end(ws)}
  webSocketError(ws){this.end(ws,1011,'link_lost')}
}
