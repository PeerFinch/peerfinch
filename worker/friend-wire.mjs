export const wireLimit=64*1024;

export function requestPair(req){
  const u=new URL(req.url);
  if(req.method!=='GET'||u.pathname!=='/v1/link'||u.search||u.hash||req.headers.get('Origin')!==u.origin||
    req.headers.get('Upgrade')?.toLowerCase()!=='websocket'||req.headers.get('X-PeerFinch')!=='1'||
    req.headers.has('Transfer-Encoding')||Number(req.headers.get('Content-Length')||'0')!==0)return null;
  const pair=req.headers.get('X-PeerFinch-Pair');
  const role=req.headers.get('X-PeerFinch-Role');
  if(!/^[0-9a-f]{64}$/.test(pair)||!['a','b'].includes(role))return null;
  return {pair,role};
}

// A size and format guard, not authentication. The clients authenticate each
// other with pinned keys during mutual TLS. No remote address is ever dialed.
export function records(data,first){
  if(!(data instanceof ArrayBuffer)||data.byteLength<6||data.byteLength>wireLimit)return false;
  const b=new Uint8Array(data);
  if(first&&b[0]!==22)return false;
  for(let i=0;i<b.length;){
    if(i+5>=b.length||b[i]<20||b[i]>23||b[i+1]!==3||![1,3].includes(b[i+2]))return false;
    const n=(b[i+3]<<8)+b[i+4];
    if(!n||n>16640||i+5+n>b.length)return false;
    i+=5+n;
  }
  return true;
}
