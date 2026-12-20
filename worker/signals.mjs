// Signaling for two endpoints. Never accept a file,
// message, arbitrary ICE event, or a generic forward-to-peer envelope.
export const ROOM_TTL = 10 * 60 * 1000;
export const SIGNAL_LIMIT = 24 * 1024;
export const modes = ['auto', 'direct', 'relay'];

export function isLoopback(url) {
  return ['127.0.0.1', '[::1]', 'localhost'].includes(new URL(url).hostname);
}

export function readSignal(raw, expected, signed = false) {
  if (typeof raw !== 'string' || raw.length > SIGNAL_LIMIT) return null;
  let signal;
  try { signal = JSON.parse(raw); } catch { return null; }
  if (!signal || signal.type !== expected || !['offer','answer'].includes(expected)
      || typeof signal.sdp !== 'string' || Object.keys(signal).length !== (signed ? 3 : 2)
      || (signed && (typeof signal.proof !== "string" || !/^[a-zA-Z0-9_-]{86}$/.test(signal.proof)))) return null;
  const lines = signal.sdp.trimEnd().split(/\r?\n/);
  const media = lines.filter(l => l.startsWith('m='));
  if (lines[0] !== 'v=0' || media.length !== 1
    || !/^m=application \d+ UDP\/DTLS\/SCTP webrtc-datachannel$/.test(media[0])
    || !lines.some(l => l.startsWith('a=fingerprint:sha-256 '))
    || !lines.some(l => l.startsWith('a=ice-ufrag:'))
    || !lines.some(l => l.startsWith('a=ice-pwd:'))
    || !lines.every(l => /^(?:v=|o=|s=-$|t=|c=|m=|b=|a=(?:group:|msid-semantic:|extmap-allow-mixed$|ice-ufrag:|ice-pwd:|ice-options:|fingerprint:|setup:|mid:|sctp-port:|max-message-size:|candidate:|end-of-candidates$|sendrecv$|inactive$|bundle-only$|tls-id:))/.test(l))) return null;
  return { type: expected, sdp: signal.sdp, ...(signed ? { proof: signal.proof } : {}) };
}

export async function iceServers(env, local, mode, requestIce = fetch) {
  const direct = local ? [] : [{ urls: ['stun:stun.cloudflare.com:3478'] }];
  if (mode === 'direct') return direct;
  if (local && env.LOCAL_TEST_ICE) return JSON.parse(env.LOCAL_TEST_ICE);
  if (!env.TURN_KEY_ID || !env.TURN_API_TOKEN) {
    if (mode === 'relay') throw Error('relay_unavailable');
    return direct;
  }
  try {
    return await cloudServers(env, requestIce);
  } catch {
    // Automatic mode already allows direct connections. A relay-only
    // request must fail closed even when the provider is unavailable.
    if (mode === 'auto') return direct;
    throw Error('relay_unavailable');
  }
}

async function cloudServers(env, requestIce) {
  const response = await requestIce(
    'https://rtc.live.cloudflare.com/v1/turn/keys/' + encodeURIComponent(env.TURN_KEY_ID) + '/credentials/generate-ice-servers',
    {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + env.TURN_API_TOKEN, 'Content-Type': 'application/json' },
      body: JSON.stringify({ttl: 900}),
      signal: AbortSignal.timeout(8000),
      // Workers supports manual redirects. Never forward the key to another
      // location. The non-2xx check below also rejects all redirect responses.
      redirect: 'manual'
    }
  );
  if (!response.ok) throw Error('relay_unavailable');
  const { iceServers: raw } = await response.json();
  const result = [];
  for (const entry of [raw].flat()) {
    const urls = [entry?.urls].flat().filter(u => typeof u === 'string' &&
      /^(?:stun:stun|turns?:turn)\.cloudflare\.com:\d+(?:\?transport=(?:udp|tcp))?$/.test(u) &&
      !/:53(?:\?|$)/.test(u) &&
      (env.TURN_TLS_ONLY !== 'true' || u.startsWith('stun:') || u === 'turns:turn.cloudflare.com:443?transport=tcp'));
    if (!urls.length) continue;
    const server = { urls };
    if (urls.some(u => u.startsWith('turn'))) {
      if (!entry.username || !entry.credential) continue;
      server.username = entry.username;
      server.credential = entry.credential;
    }
    result.push(server);
  }
  if (!result.some(s => s.credential)) throw Error('relay_unavailable');
  return result;
}
