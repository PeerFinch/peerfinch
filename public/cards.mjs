export function readCard(raw){
 const publicCode=raw.replace(/^https:\/\/peerfinch\.com\/add\/(?:\?lang=(?:en|zh))?#/,'');
 if(!/^pf1\.[A-Za-z0-9_-]{1,508}$/.test(publicCode))throw Error('format');
 const token=publicCode.slice(4);
 const body=atob(token.replaceAll('-','+').replaceAll('_','/'));
 const {name,key}=JSON.parse(body);
 if(typeof name!=='string'||typeof key!=='string'||!/^[a-z][a-z0-9_-]{0,30}$/.test(name)||
   body!==JSON.stringify({name,key})||btoa(body).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'')!==token)throw Error('noncanonical');
 const bytes=atob(key);
 if(bytes.length!==32||btoa(bytes)!==key)throw Error('key');
 return {name,key,publicCode,bytes:Uint8Array.from(bytes,c=>c.charCodeAt(0))};
}
