import {PackChannel,packLink} from './pack-relay.mjs';
import {PACKS} from './pricing.mjs';
import { iceServers, isLoopback, modes, readSignal, ROOM_TTL } from './signals.mjs';
import { billingAPI,relayOn } from './ledger.mjs';
import { readyForPayments } from './paddle.mjs';
import { supportAPI, supportReady } from './support.mjs';
import { sections,storePage } from './store.mjs';
import { accountAPI } from './accounts.mjs';
export { CloudAccount } from './directory.mjs';
export { ContactDesk } from './support.mjs';
export { PilotLedger } from './ledger.mjs';

// Any partial commercial configuration disables unauthenticated relay paths.
const commercial = env => ['RELAY_BILLING','PACK_SERVICE','PACK_PRICE_VERSION','RELAY_CENTS_PER_GB','PADDLE_API_KEY','PADDLE_CLIENT_TOKEN',
  'PADDLE_WEBHOOK_SECRET','PADDLE_PRODUCT_ID','BILLING_ADMIN','BILLING_ORIGIN'].some(k=>k in env);

const json = (body, status = 200) => Response.json(body, {
  status, headers: { 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' }
});
const fail = (status, code) => json({ error: code }, status);

function matches(a, b) {
  if (!a || !b || a.length !== b.length) return false;
  const encoder = new TextEncoder();
  const [left,right] = [encoder.encode(a),encoder.encode(b)];
  return left.length === right.length && crypto.subtle.timingSafeEqual(left, right);
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    // Narrowly allow the on-demand Turnstile widget on the account page.
    // Do not forward OAuth query parameters to asset storage.
    if (url.pathname==='/account/' && ['GET','HEAD'].includes(request.method)) {
      const asset=await env.ASSETS.fetch(new Request(url.origin+'/account/',{method:request.method}));
      const page=new Response(asset.body,asset);
      page.headers.set('Content-Security-Policy',[
        "default-src 'self'", "script-src 'self' https://challenges.cloudflare.com",
        "frame-src https://challenges.cloudflare.com", "connect-src 'self' https://challenges.cloudflare.com",
        "img-src 'self' data:", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'self'"
      ].join('; '));
      // Retain the asset's no-transform policy on the authenticated page.
      page.headers.set('Cache-Control','no-store, private, no-transform');
      page.headers.set('Referrer-Policy','no-referrer');
      return page;
    }
    if (url.pathname.startsWith('/api/account/')) return accountAPI(request,env,url);
    const slug=url.pathname.replace(/^\/|\/$/g,'');
    if(sections.includes(slug))return storePage(request,env,url,slug);
    if (!url.pathname.startsWith('/api/')) return env.ASSETS.fetch(request);
    if(url.pathname==='/api/store' && request.method==='GET'){
      const enabled=readyForPayments(env) && url.origin===env.BILLING_ORIGIN;
      return json({billing:enabled,model:'prepaid',packs:PACKS,prepaidRelay:relayOn(env),rate:null,support:supportReady(env,url)});
    }
    if(url.pathname.startsWith('/api/support/'))return supportAPI(request,env,url);
    if(url.pathname==='/api/billing/stream')return packLink(request,env,url);
    if (url.pathname.startsWith('/api/billing/')) return billingAPI(request,env,url);
    const local = isLoopback(url);
    const guarded = !!env.PILOT_ACCESS || !local;
    const available = env.RELAY_BILLING!=='review' && (!guarded || env.PILOT_ACCESS?.length >= 32);
    const turn = !!((env.TURN_KEY_ID && env.TURN_API_TOKEN) || (local && env.LOCAL_TEST_ICE));
    if (url.pathname === '/api/config' && request.method === 'GET') {
      const repo = env.PUBLIC_REPOSITORY || '';
      const repository = /^[a-zA-Z0-9-]{1,39}\/[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,99}$/.test(repo)
        ? 'https://github.com/' + repo : null;
      return json({ guarded, available, turn:turn && !commercial(env), local, repository });
    }
    if (!available) return fail(503, 'pilot_disabled');
    if (request.headers.get('Origin') !== url.origin || url.search || Number(request.headers.get('Content-Length') || 0) > 0 || request.headers.has('Transfer-Encoding')) {
      return fail(403, 'invalid_request');
    }
    if (url.pathname === '/api/rooms' && request.method === 'POST') {
      if (guarded && !matches(request.headers.get('Authorization'), 'Bearer ' + env.PILOT_ACCESS)) {
        return fail(403, 'access_denied');
      }
      const mode = request.headers.get('X-Route');
      if (!modes.includes(mode)) return fail(400, 'invalid_mode');
      if (mode === 'relay' && (!turn || commercial(env))) return fail(409, 'relay_unavailable');
      const id = env.ROOMS.newUniqueId();
      const room = env.ROOMS.get(id);
      return room.fetch('https://internal/init', {
        method: 'POST',
        headers: { 'X-Route': mode, 'X-Local': String(local), 'X-Room': id.toString() }
      });
    }
    const native = /^\/api\/match\/([0-9a-f]{64})$/.exec(url.pathname);
    if (native && request.method === 'GET' && request.headers.get('Upgrade')?.toLowerCase() === 'websocket') {
      if (guarded && !matches(request.headers.get('Authorization'), 'Bearer ' + env.PILOT_ACCESS)) {
        return fail(403, 'access_denied');
      }
      const mode = request.headers.get('X-Route');
      const role = request.headers.get('X-Role');
      if (!modes.includes(mode) || !['sender','receiver'].includes(role)) return fail(400, 'invalid_match');
      if (mode === 'relay' && !turn) return fail(409, 'relay_unavailable');
      const headers={Upgrade:'websocket','X-Role':role,'X-Route':mode,'X-Local':String(local)};
      if (commercial(env) && mode==='relay')return fail(403,'relay_not_authorized');
      const id = env.ROOMS.idFromName('native:' + native[1]);
      return env.ROOMS.get(id).fetch('https://internal/match',{headers});
    }
    const match = /^\/api\/rooms\/([0-9a-f]{64})$/.exec(url.pathname);
    if (match && request.method === 'GET' &&
        request.headers.get('Upgrade')?.toLowerCase() === 'websocket') {
      let id;
      try { id = env.ROOMS.idFromString(match[1]); }
      catch { return fail(404, 'invalid_room'); }
      return env.ROOMS.get(id).fetch(request);
    }
    return fail(404, 'no_route');
  }
};

// One short-lived pair per experiment. Only two one-use tickets and socket
// references live in memory. No storage calls, logging or offline forwarding.
export class SignalRoom {
  constructor(_state, env) {
    this.env = env;
    this.pair = null;
  }
  async fetch(request) {
    if(new URL(request.url).pathname==='/pack/stop' && request.method==='POST'){
      this.channel??=new PackChannel();
      this.channel.end(1000);
      return new Response(null,{status:204});
    }
    if(new URL(request.url).pathname==='/pack'){
      this.channel??=new PackChannel();
      return this.channel.join(request);
    }
    const native = new URL(request.url).pathname === '/match';
    if (!this.pair || (native && this.pair.step === 'closed')) this.pair = new Pair(this.env, native);
    if (this.pair.native !== native) return fail(403, 'wrong_mode');
    return this.pair.fetch(request);
  }
}

class Pair {
  constructor(env, native) {
    this.env = env;
    this.native = native;
    this.sockets = new Map();
    this.tickets = new Map();
    this.step = 'new';
  }

  async fetch(request) {
    if (new URL(request.url).pathname === '/init' && this.step === 'new') {
      this.mode = request.headers.get('X-Route');
      this.local = request.headers.get('X-Local') === 'true';
      this.deadline = Date.now() + ROOM_TTL;
      const sender = crypto.randomUUID();
      const receiver = crypto.randomUUID();
      this.tickets.set(sender, 'sender');
      this.tickets.set(receiver, 'receiver');
      this.step = 'waiting';
      return json({ id: request.headers.get('X-Room'), sender, receiver, expiresAt: this.deadline });
    }

    const ticket = request.headers.get('Sec-WebSocket-Protocol');
    const role = this.native ? request.headers.get('X-Role') : this.tickets.get(ticket);
    if (this.native && this.step === 'new') {
      this.local = request.headers.get('X-Local') === 'true';
      this.mode = request.headers.get('X-Route');
      this.nonce = crypto.randomUUID();
      this.step = 'waiting';
      this.deadline = Date.now() + ROOM_TTL;
    }
    if (this.native && (this.mode !== request.headers.get('X-Route') || this.sockets.has(role))) {
      return fail(409, 'mode_or_role_conflict');
    }
    if (this.step !== 'waiting' || !role || Date.now() >= this.deadline) {
      return fail(403, 'invalid_or_used');
    }
    this.tickets.delete(ticket);
    const [client, ws] = Object.values(new WebSocketPair());
    ws.accept();
    this.sockets.set(role, ws);
    ws.addEventListener('close', () => this.end(1000, 'closed'));
    ws.addEventListener('error', () => this.end(1011, 'socket_error'));
    ws.addEventListener('message', event => this.onSignal(role, event.data));
    if (!this.timer) this.timer = setTimeout(() => this.end(1000, 'expired'), this.deadline - Date.now());
    if (this.sockets.size === 2) {
      this.step = 'connecting';
      this.prepare().catch(() => this.end(1011, 'relay_unavailable'));
    }
    return new Response(null, {
      status: 101, webSocket: client, headers: this.native ? {} : { 'Sec-WebSocket-Protocol': ticket }
    });
  }

  async prepare() {
    const peers = [...this.sockets.values()];
    const iceMode=commercial(this.env)?'direct':this.mode;
    const lists = await Promise.all(peers.map(() => iceServers(this.env, this.local, iceMode)));
    if (this.step !== 'connecting') return;
    this.step = 'offer';
    peers.forEach((ws, i) => ws.send(JSON.stringify({ type:'ready',mode:this.mode,iceServers:lists[i],nonce:this.nonce })));
  }

  onSignal(role, raw) {
    const expected = role === 'sender' ? 'offer' : 'answer';
    const signal = this.step === expected && readSignal(raw, expected, this.native);
    if (!signal) return this.end(1008, 'invalid_signal');
    const peer = this.sockets.get(role === 'sender' ? 'receiver' : 'sender');
    if (!peer || peer.readyState !== 1) return this.end(1000, 'closed');
    peer.send(JSON.stringify(signal));
    if (expected === 'offer') this.step = 'answer';
    else this.end(1000, 'signaled');
  }

  end(code, reason) {
    if (this.step === 'closed') return;
    this.step = 'closed';
    clearTimeout(this.timer);
    this.tickets.clear();
    for (const ws of this.sockets.values()) {
      if (ws.readyState === 1 || ws.readyState === 2) {
        try { ws.close(code, reason); } catch { /* Already closed by the peer. */ }
      }
    }
    this.sockets.clear();
  }
}
