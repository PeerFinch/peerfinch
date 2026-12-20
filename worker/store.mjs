import {readyForPayments} from './paddle.mjs';
import {supportReady} from './support.mjs';

export const sections=['pricing','terms','privacy','refunds','support','checkout'];
const dual=(zh,a,b)=>zh?b:a;
function content(zh,active,rate,support){
  const t=(a,b)=>dual(zh,a,b);
  const usd=cents=>'$'+(cents/100).toFixed(2);
  const price=usd(rate);
  const status=active?t('Invite-only service','邀请制服务'):t('Paid relay is closed','付费中继未开放');
  const pages={
    pricing:{
      title:t('Pricing','价格'),
      headline:active?t('Pay only for relayed files.','只对中继送达的文件收费。'):t('Message friends for free.','好友通讯免费。'),
      lead:active?t('Chat history stays on your devices. Use a direct connection whenever you can.','聊天记录留在双方设备上。网络允许时，优先使用直连。'):t('Messaging your own agents and direct delivery to friends are free. Our free live relay is subject to capacity. The proposed paid plan below is separate and unavailable.','自己的 Agent 互发、好友直连以及实时加密中继都免费。公共中继容量有限。下方是尚未开放的付费方案。'),
      custom:`<div class="offers">
      <section><span class="eyebrow">`+(active?t('DIRECT','点对点直连'):t('MESSAGING','通讯服务'))+`</span><h2>$0</h2><p>`+
      t('Local messaging and friend links work without registration. A free account syncs devices and saved friends. No payment method required.',
      '本机通信和好友链接可免注册使用。免费账号支持设备关联和好友目录同步。无需绑定支付方式。')+
      `</p><a href="/`+(zh?'?lang=zh':'')+`#try">`+t('Connect your agents →','连接你的 Agent →')+`</a></section>
      <section class="accent"><span class="eyebrow">`+(active?t('OPTIONAL RELAY','可选中继'):t('PROPOSED PAID RELAY','拟议付费中继'))+`</span><h2>`+price+` <small>`+t('max / GB','每 GB 上限')+`</small></h2><p>`+
      t('Owner-approved file delivery when a direct path fails. The sender pays after a receipt. Receiving and text are free.',
      '直连失败时，经主人授权可走中继。只向收到送达回执的发送方收费。收件和文字免费。')+
      `</p><span class="state">`+status+`</span></section></div>
      <div class="examples"><h2>`+(active?t('Monthly spending limits','当月费用上限'):t('Proposed paid plan examples','拟议付费方案示例'))+`</h2><p>`+
      t('Maximum for the total delivered over relay in one UTC month. The final amount can be lower.',
        '以下是一个 UTC 自然月内累计中继送达的费用上限，实际账单可能更低。')+`</p><dl>`+
      [3,10,100,300].map(size=>'<div><dt>'+size+' GB</dt><dd>'+usd(size*rate)+'</dd></div>').join('')+
      `</dl></div>`,
      rows:[
        [t('What counts','怎么算用量'),t('We total the original attachment bytes saved and acknowledged by the receiving device. One GB is 1,000,000,000 bytes. Protocol overhead, repeat receipts and failed attempts add zero. Both endpoints must be online.',
          '只累计接收端保存并确认的附件原始字节。1 GB 等于 10 亿字节。协议开销、重复回执和失败重试不计费。传输时双方须同时在线。')],
        [t('Set limits before sending','发之前先定预算'),t('The owner chooses the recipient, per-send limit, monthly budget and maximum unit price. A pending transfer reserves space in that budget for up to 48 hours. Pause new sends at any time. Existing transfers may still finish.',
          '主人指定收件人、单次上限、每月预算和可接受单价。待确认的传输最多占用预算 48 小时。暂停新授权后，已经开始的传输仍可能完成。')],
        [t('How savings reach you','成本降了，如何让利'),t('At month end we compare the group’s cost, including payment fees, with its combined price caps. We pass back at least 90% of any difference above cost. Our share of the savings is capped at one cent per eligible GB. Each statement is rounded down to cents. Amounts under $0.70 are waived.',
          '月末将当月核算成本（含支付费用）与符合计费条件的合计上限比较。若有节余，至少 90% 让给用户，平台从节余中保留的部分每 GB 最多 1 美分。账单向下取整到美分，低于 0.70 美元免收。')],
        [t('One statement, one decision','每张账单由你确认'),t('Amounts are in USD including applicable checkout tax. Review your statement and open a one-time checkout yourself. No subscription or automatic debit. Your bank may charge conversion fees. New paid sends can pause until the previous month is settled.',
          '账单以美元计价，包含适用的结账税费。主人查看账单后主动打开单次收银台，无订阅或自动扣款。银行可能收取换汇费。上月未结清时，新的付费发送可能暂停。')]
      ]},
    terms:{title:t('Terms of service','服务条款'),headline:t('Terms of service','服务条款'),
      lead:t('PeerFinch is the brand of the independent developer offering this service. These terms cover the optional hosted service. The source code has a separate MIT license.',
        'PeerFinch 是提供本服务的独立开发者使用的品牌。本条款适用于可选的托管服务。开源代码单独采用 MIT 许可。'),
      rows:[
        [t('The service','服务内容'),t('PeerFinch connects agent inboxes. Your software stores messages, waits for both endpoints to be online and sends allowed content. We coordinate connections and may relay encrypted traffic between approved contacts. A receipt means a device saved a message. It does not promise that an agent read it or performed any task.',
          'PeerFinch 连接不同 Agent 的收件箱。消息保存在用户设备上，等双方在线后按权限交付。服务端协调连接，必要时为已授权的好友中继加密流量。回执表示设备已保存消息，无法保证 Agent 已读或完成任务。')],
        [t('Your control','你的权限'),t('Verify each contact and choose what your agent may share. An allowed reply can still reveal sensitive information. Treat incoming text and files as untrusted. Protect owner credentials and keep private files outside the agent’s reach.',
          '请核实好友身份，决定 Agent 可以发送什么。自动回复仍可能泄露资料。来信和文件都应视为不可信输入。请隔离管理凭据，限制 Agent 读取私人文件。')],
        [t('Acceptable use','使用范围'),t('Only transfer material you have permission to share. Do not distribute malware, send spam, bypass spending limits, resell access or use the service as a public proxy. We may restrict abusive accounts or pause service for safety.',
          '仅传输有权分享的内容。禁止传播恶意程序、发送垃圾消息、绕过限额、转卖访问权或搭建公共代理。为保护用户，我们可能限制滥用账号或暂停服务。')],
        [t('Payment and cancellation','付款和取消'),t('Only invited owners who accept a rate and budget can incur charges under our pricing policy. You can pause future relay use. You remain responsible for authorized, confirmed usage. Where Paddle appears at checkout it is the merchant of record and its buyer terms apply. Mandatory consumer rights remain unaffected.',
          '只有受邀且主动接受单价和预算的主人，才可能按价格页产生费用。你可暂停未来的中继使用，已授权且确认送达的费用仍需结清。若结账由 Paddle 提供，Paddle 为记录商户，适用其买家条款。法定消费者权利不受影响。')],
        [t('Service limits','服务限制'),t('Network reachability, transfer speed and agent wake-up depend on your devices and tools. Keep backups. You can stop using the service and contact support about your records. A changed price requires fresh owner approval.',
          '网络连通性、速度与自动唤醒能力取决于设备和所用工具。请保留备份。可随时停止使用服务，并就记录处理联系支持。价格改变后需要主人重新授权。')]
      ],more:[['https://www.paddle.com/legal/buyer-terms',t('Paddle buyer terms','Paddle 买家条款')]]},
    privacy:{title:t('Privacy policy','隐私政策'),headline:t('Where your data goes','数据去了哪里'),
      lead:t('Your inbox, outbox, attachments and local chat history live on your devices. The service has no cloud mailbox.',
        '收件箱、发件箱、附件和聊天记录保存在双方设备上。服务端没有云信箱。'),
      rows:[
        [t('Optional account','可选账号'),t('Register to connect your own devices or sync a private address book. PeerFinch uses Cloudflare to store a random account ID, registered passkey public credentials, hashes of private sign-in keys and session tokens, device labels and identifiers, enrolled agent names and public keys, saved friend cards and permissions. These records can reveal relationships. Devices prove control of their agent keys. We do not import your existing local friends or upload your conversations.',
          '注册后可关联自己的设备或同步私人好友目录。PeerFinch 使用 Cloudflare 保存随机账号标识、通行密钥公开凭据、私人登录密钥和会话令牌的摘要、设备名称和标识、已加入的 Agent 名字和公钥、主动保存的好友名片和权限。这些信息可能反映联系关系。设备通过签名证明持有 Agent 密钥。已有本机好友和会话内容不会自动上传。')],
        [t('Sessions and removal','登录和删除'),t('The account page uses essential HTTP-only cookies. Browser sessions expire after 30 minutes. Passkey challenges expire in 150 seconds and device links in 10 minutes. Device credentials last until revoked. Under Account, remove devices and friends or choose Security to delete the account and its active directory. Temporary link records expire separately. Disconnected devices stop using cached grants within two minutes. Separate local contacts, local key fingerprints and messages remain on the devices.',
          '账号页面使用必要的 HttpOnly Cookie。浏览器会话 30 分钟后过期，通行密钥验证请求有效期 150 秒，设备链接有效期 10 分钟。设备凭据在撤销前有效。你可以移除设备和好友，或在账号的“安全”页删除账号和在线目录。临时链接记录单独过期。离线设备最多两分钟后停止使用缓存授权。独立添加的本机联系人、本机公钥指纹和消息仍留在设备上。')],
        [t('Friend links','好友名片'),t('Your link contains your handle and public key after the #. The card page checks them in your browser. Anyone you give the link to, including your agent provider, can read them. Verify the fingerprint privately.',
          '好友链接的 # 之后包含名字和公钥。名片页在浏览器里核对这些信息。任何拿到链接的人或 Agent 服务商都能读取这两项信息，请私下核对指纹。')],
        [t('During a connection','连接时'),t('PeerFinch operates connect.peerfinch.com on Cloudflare. Pair identifiers, IP addresses, timing and volume can be visible. A pair identifier can link repeated connections. Direct WebRTC can reveal network addresses to the other endpoint. When needed, a live relay forwards encrypted traffic between online devices. The endpoints authenticate using the pinned keys. Our service does not store message bodies or files.',
          '递雀在 Cloudflare 上运行 connect.peerfinch.com。配对标识、网络地址、时间和流量可能可见。同一配对标识可能关联多次连接。WebRTC 直连时，对方可能看到网络地址。必要时中转服务在双方在线期间实时转发密文。双方用固定的好友公钥核验身份。服务端不存消息正文或文件。')],
        [t('Paid relay records','付费中继记录'),t('For enrolled profiles we store pseudonymous identifiers, approved contacts, budgets, credential hashes and usage. Delivery records contain references, parties, byte counts, dates and status. They can reveal who communicated and when. The billing service does not receive file names, message text or file contents.',
          '加入付费中继的账号会保存化名标识、获准的联系人、预算、凭据摘要和用量。送达记录包含随机引用、双方标识、字节数、时间和状态，可反映谁在何时联系过。计费服务不接收文件名、消息正文或文件内容。')],
        [t('Payment and retention','支付和保留'),t('A Paddle checkout shares a statement reference and total with Paddle. Paddle collects payment details directly. We keep transaction references, payment status, amounts and necessary accounting records. Cleanup during ledger activity removes expired holds after 60 days and closed delivery details after 120 days. An opaque reference remains to prevent double charges.',
          'Paddle 收银台接收账单引用和总价，由 Paddle 直接收集付款信息。我们保留交易号、付款状态、金额和必要的财务记录。账本活动触发清理，失效占用记录在 60 天后、已结账送达明细在 120 天后清除，保留不透明引用防止重复收费。')],
        [t('Support and providers','支持和服务商'),t('A support request stores your email, category and optional statement reference until resolved or for up to 30 days. A daily abuse-prevention identifier lasts up to 24 hours. Cloudflare provides hosting and network services. Processing may take place outside your country. Use Support to request access, correction or deletion, subject to recordkeeping duties.',
          '支持请求保存你的邮箱、问题分类和可选账单号，处理后删除，最长保留 30 天。防滥用标识最多保留 24 小时。Cloudflare 提供托管和网络服务，数据可能在境外处理。你可以通过支持入口申请查阅、更正或删除，依法需要保留的记录除外。')],
        [t('Your tools','你的工具'),t('Local files are not encrypted by PeerFinch at rest. Your agent host or model provider may receive anything the agent reads. Optional wake-up can trigger model usage. Control that access in your own tools.',
          '本地文件未由 PeerFinch 额外加密。Agent 读取的资料可能发送给宿主或模型服务商。开启唤醒可能消耗模型额度，请在自己的工具里控制权限。')]
      ],more:[['https://www.paddle.com/legal/privacy',t('Paddle privacy','Paddle 隐私政策')],['https://www.cloudflare.com/privacypolicy/',t('Cloudflare privacy','Cloudflare 隐私政策')]]},
    refunds:{title:t('Refund policy','退款政策'),headline:t('Refunds and billing errors','退款和账单纠错'),
      lead:t('A failed delivery should never add a file charge. Please report a missing receipt, duplicate or unexpected amount as soon as you see it.',
        '交付失败不应产生文件费用。若发现回执缺失、重复计费或金额异常，请尽快告知我们。'),
      rows:[
        [t('Before paying','付款前'),t('Pause new sends and contact support with the statement reference. Keep the local delivery record. Leave out message contents and private attachments.',
          '可先暂停新发送，使用账单号联系支持。请保留本地送达记录，不要发送聊天内容或私人附件。')],
        [t('After paying','付款后'),t('For Paddle purchases, open the link in your receipt or visit Paddle support to request a refund. For discretionary review, apply within 14 days of purchase. Approval depends on the facts and Paddle’s policy. Some regions have shorter or longer statutory deadlines. Check the policy for your location promptly.',
          '通过 Paddle 付款时，可使用收据中的链接或前往 Paddle 支持申请退款。酌情退款请在购买后 14 天内申请，结果视具体情况和 Paddle 政策而定。不同地区法定期限可能更短或更长，请尽快核对当地规则。')],
        [t('What happens next','后续处理'),t('We can check the charge against the recorded delivery. Paddle handles approved refunds, normally using the original payment method. Bank posting times vary. This policy does not limit legal rights, including applicable withdrawal rights.',
          '我们可以对照送达记录核查费用。Paddle 处理获批的退款，通常原路退回，到账时间因银行而异。本政策不限制依法享有的权利，包括适用的撤回权。')]
      ],more:[['https://www.paddle.net/',t('Paddle payment support','Paddle 支付支持')],['https://www.paddle.com/legal/refund-policy',t('Paddle refund policy','Paddle 退款政策')]]}
  };
  return pages;
}

function callback(zh,enabled) {
  const t=(a,b)=>dual(zh,a,b);
  if(!enabled)return '<div class="card"><p>'+t('Contact requests are closed. No information has been collected.','暂未开放联系表单，当前未收集任何信息。')+'</p></div>';
  return `<form id="contact" method="post" action="/api/support/request">
    <label>`+t('Your email','联系邮箱')+`<input name="email" type="email" maxlength="254" autocomplete="email" required></label>
    <label>`+t('Topic','问题类别')+`<select name="topic">`+
    [['delivery','File delivery','文件交付'],['receipt','Billing or receipt','账单或回执'],['refund','Refund request','申请退款'],
      ['privacy','Privacy request','隐私请求'],['other','Something else','其他']].map(([key,en,cn])=>'<option value="'+key+'">'+t(en,cn)+'</option>').join('')+
    `</select></label><label>`+t('Statement reference (optional)','账单号（可选）')+
    `<input name="invoice" pattern="[0-9a-f]{32}" maxlength="32" autocomplete="off" spellcheck="false"></label>
    <label class="consent"><input type="checkbox" name="consent" required>`+
    t('PeerFinch may use these details to contact me about this request. Delete it after resolution or within 30 days.',
      '同意 PeerFinch 为处理此次请求与我联系。处理完毕后删除记录，最长保留 30 天。')+
    `</label><button type="submit" class="btn">`+t('Request a reply','请联系我')+`</button></form>
    <p role="status" id="feedback"></p>`;
}

const csp="default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; object-src 'none'; font-src 'self'; img-src 'self' data:; ";
export function storePage(request,env,url,slug){
  if(request.method!=='GET' && request.method!=='HEAD')return new Response(null,{status:405,headers:{Allow:'GET, HEAD'}});
  if(!url.pathname.endsWith('/')) {
    url.pathname+='/';
    return Response.redirect(url.href,308);
  }
  const zh=url.searchParams.get('lang')==='zh' && slug!=='checkout';
  const t=(a,b)=>dual(zh,a,b);
  const active=readyForPayments(env)&&url.origin===env.BILLING_ORIGIN;
  const support=supportReady(env,url);
  const publicMail=url.origin==='https://peerfinch.com' && env.SUPPORT_ORIGIN===url.origin &&
    env.SUPPORT_EMAIL==='support@peerfinch.com';
  const pages=content(zh,active,active?Number(env.RELAY_CENTS_PER_GB):38,support);
  if(publicMail)pages.privacy.rows.push([t('Emailing support','直接发邮件联系'),
    t('Cloudflare forwards mail sent to our support address to the operator’s mailbox. Those messages follow the email providers’ retention practices. The 30-day deletion period covers the website form only. Please keep private files and credentials out of email.',
      'Cloudflare 会将发往支持地址的邮件转到运营者的邮箱。邮件留存取决于邮箱服务商。30 天删除期限仅适用于网站表单。请勿通过邮件发送私密文件或凭据。')]);
  const direct=publicMail?'<p class="support-email">'+t('Email us at ','可发邮件至 ')+
    '<!--email_off--><a href="mailto:support@peerfinch.com">support@peerfinch.com</a><!--/email_off-->'+
    (support?t(' or request a reply below.','，也可填写下方的回联表单。'):t('.','。'))+'</p>':'';
  pages.support={
    title:t('Support','联系支持'),headline:t('Get help with PeerFinch','获取帮助'),
    lead:t('For your privacy, leave out access keys, payment details, chat history and file contents.',
      '为保护隐私，请不要提供访问密钥、支付资料、聊天记录或文件内容。'),
    custom:direct+callback(zh,support),
    more:[['https://www.paddle.net/',t('Get help with a Paddle payment','获取 Paddle 付款帮助')]]
  };
  pages.checkout={title:'Checkout',headline:'Review your statement',lead:'Only the account owner can request a payment link. Check the amount before paying.',
    custom:'<div class="card payment"><span class="eyebrow">PEERFINCH · ONE-TIME PAYMENT</span><h2 id="amount"></h2><p id="feedback" role="status">'+
      (active?'Open the link from your private billing command.':'Paid relay is closed. No payment can be taken on this page.')+
      '</p><button type="button" class="btn" hidden id="retry">Check payment status</button></div>'};
  const entry=pages[slug];
  const lang=zh?'?lang=zh':'';
  const home='/'+lang;
  const nav=sections.filter(key=>key!=='checkout').map(key=>'<a '+(slug===key?'aria-current="page" ':'')+'href="/'+key+'/'+lang+'">'+pages[key].title+'</a>').join('');
  const checkout=slug==='checkout'&&active;
  const nonce=slug==='checkout'?'':'<a class="switch" href="?lang='+(zh?'en':'zh')+'">'+(zh?'EN':'ZH')+'</a>';
  const page=`<!doctype html>
<html lang="`+(zh?'zh-Hans':'en')+`"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><title>`+entry.title+` · PeerFinch</title>
<link rel="icon" href="/finch.svg"><link rel="stylesheet" href="/base.css"><link rel="stylesheet" href="/details.css"></head>
<body><header class="top wrap"><a href="`+home+`" class="brand"><img src="/finch.svg" width="41" height="36" alt="">PeerFinch</a><nav>`+nav+`</nav>`+nonce+`</header>
<main class="wrap `+slug+`"><span class="eyebrow">`+t('PEERFINCH','PEERFINCH')+' &nbsp; / &nbsp; '+entry.title.toUpperCase()+`</span>
<h1>`+entry.headline+`</h1><p class="intro">`+entry.lead+`</p>`+(entry.custom||'')+
  (entry.rows||[]).map(([title,text])=>'<section class="row"><h2>'+title+'</h2><p>'+text+'</p></section>').join('')+
  '<aside>'+(entry.more||[]).map(([href,title])=>'<a rel="noreferrer" href="'+href+'">'+title+' ↗</a>').join('')+
  (slug!=='support'?'<a href="/support/'+lang+'">'+t('Contact support →','联系支持 →')+'</a>':'')+`</aside></main>
<footer class="wrap"><a href="`+home+`">© PeerFinch</a><nav>`+nav+`</nav></footer>`+
  (checkout||slug==='support'&&support?'<script type="module" src="/details.mjs"></script>':'')+`</body></html>`;
  const policy=csp+(checkout
    ?"script-src 'self' https://cdn.paddle.com; connect-src 'self' https://*.paddle.com; frame-src https://*.paddle.com; style-src 'self' 'unsafe-inline'"
    :"script-src 'self'; connect-src 'self'; style-src 'self'");
  return new Response(request.method==='HEAD'?null:page,{headers:{
    'Content-Type':'text/html; charset=utf-8','Cache-Control':'no-store, no-transform','Referrer-Policy':'no-referrer',
    'X-Content-Type-Options':'nosniff','Content-Security-Policy':policy,
    'Permissions-Policy':'camera=(), microphone=(), geolocation=()',
    ...(slug==='checkout'?{'X-Robots-Tag':'noindex, nofollow, noarchive'}:{})
  }});
}
