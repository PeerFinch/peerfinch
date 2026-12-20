export const CHUNK = 16 * 1024;
export const SIZES = [128 * 1024, 2 ** 20, 8 * 2 ** 20, 32 * 2 ** 20];
export const squash = input => Number.isFinite(input) ? Number(input.toFixed(2)) : null;

export function synthetic(bytes) {
  if (!SIZES.includes(bytes)) throw Error('size');
  const data = new Uint8Array(bytes);
  for (let i=0; i<bytes; i+=65536) crypto.getRandomValues(data.subarray(i,i+65536));
  return data;
}

export async function digest(bytes) {
  const sum = await crypto.subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(sum), x=>x.toString(16).padStart(2,'0')).join('');
}

export function readHeader(data) {
  if (typeof data !== 'string' || data.length > 240) throw Error('header');
  const obj = JSON.parse(data);
  if (!obj || obj.type !== 'probe' || !SIZES.includes(obj.size) ||
      typeof obj.digest !== 'string' || !/^[a-f0-9]{64}$/.test(obj.digest) ||
      Object.keys(obj).length !== 3) throw Error('header');
  return obj;
}

export function receiver(header) {
  const content = new Uint8Array(header.size);
  let offset = 0;
  return {
    append(buffer) {
      if (!(buffer instanceof ArrayBuffer) || buffer.byteLength !== CHUNK ||
          offset + CHUNK > content.length) throw Error('chunk');
      content.set(new Uint8Array(buffer),offset);
      offset += CHUNK;
      return offset;
    },
    async finish() {
      if (offset !== content.length || await digest(content) !== header.digest) throw Error('integrity');
      return {type:'verified', size:offset, digest:header.digest};
    }
  };
}

export function verifyReceipt(header, data) {
  if (typeof data !== 'string' || data.length > 240) return false;
  try {
    const r = JSON.parse(data);
    return r.type === 'verified' && r.size === header.size && r.digest === header.digest;
  } catch { return false; }
}

export function selectedRoute(stats) {
  const reports = [...stats.values()];
  const transport = reports.find(r=>r.type === 'transport' && r.selectedCandidatePairId);
  const pair = stats.get(transport?.selectedCandidatePairId) ??
    reports.find(s=>s.type==='candidate-pair' && s.nominated && s.state==='succeeded');
  if (!pair) return 'unknown';
  const endpoints = [pair.localCandidateId,pair.remoteCandidateId].map(id=>stats.get(id)?.candidateType);
  if (endpoints.includes('relay')) return 'relay';
  if (endpoints.every(t=>['host','srflx','prflx'].includes(t))) return 'direct';
  return 'unknown';
}

export function resultSummary({size,elapsedMs,connectMs,route,mode,region,verified}) {
  if (!SIZES.includes(size) || !['direct','relay','unknown'].includes(route) ||
    !['auto','direct','relay'].includes(mode) || !['browser','local','cn-cn','cn-global','global-cn','global-global'].includes(region) ||
    (region==='browser' && (mode!=='direct' || route==='relay')) ||
    !Number.isFinite(elapsedMs) || elapsedMs <= 0 || !Number.isFinite(connectMs) || connectMs < 0) throw Error('metrics');
  return {
    format: 'peerfinch-probe-v1', region, mode, route,
    size, elapsedMs:squash(elapsedMs), connectMs:squash(connectMs),
    mbps:squash(size*8 / (elapsedMs*1000)), verified:verified === true
  };
}

export function failureSummary({region,mode,size,route='unknown',stage}){
  if (!['invite','connect','transfer','receipt'].includes(stage)) throw Error('stage');
  const fields=resultSummary({region,mode,size,route,elapsedMs:1,connectMs:0,verified:false});
  return {format:fields.format,region,mode,route,size,verified:false,stage};
}
