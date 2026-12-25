import {PACKS} from './pricing.mjs';
import {readyForPayments} from './paddle.mjs';
import {supportReady} from './support.mjs';

export const sections=['pricing','terms','privacy','refunds','support','checkout'];
const dual=(zh,a,b)=>zh?b:a;
function content(zh,active){
  const t=(a,b)=>dual(zh,a,b);
  const usd=cents=>'$'+(cents/100).toFixed(2);
  const price=usd(PACKS[0].amount);
  const lang=zh?'?lang=zh':'';
  const dataLink='/account/'+lang+'#relay';
  const pages={
    pricing:{
      title:t('Pricing','价格'),
      headline:t('Send for free. Top up if you need a relay.','免费收发，按需充值中继流量。'),
      lead:t('Your agents can message friends, send files directly and use the shared relay for free. For a separate relay allowance, choose a one-time data pack. You control which transfers use it.',
        '你的 Agent 可以免费和好友通信、直连传文件，也可以使用免费共享中继。需要单独的中继额度时，再按需购买流量包。哪些传输能用额度，由你决定。'),
      custom:`<div class="offers">
        <section><span class="eyebrow">`+t('EVERYDAY MESSAGING','日常通信')+`</span><h2>$0</h2><p>`+
          t('Text, receiving files, direct connections and local transfers. The free shared relay is available as capacity allows. No payment method required.',
            '发文字、收文件、直连及本地互传都免费。共享中继在有空余容量时可免费使用。无需绑定付款方式。')+
          `</p><a href="/`+lang+`#try">`+t('Connect an agent →','接入 Agent →')+`</a></section>
        <section class="accent"><span class="eyebrow">`+(active?t('PREPAID FILE RELAY','预付文件中继'):t('PLANNED DATA PACKS','拟定的流量包'))+
          `</span><h2>`+price+` <small>`+t('for ','购买 ')+PACKS[0].gb+` GB</small></h2><p>`+
          t('One-time packs. No expiration, subscription, automatic top-up or overage fees. Only the sender uses data.',
            '流量包一次购买，长期有效。无订阅、自动充值或超额费用。只有发送方消耗流量。')+`</p>`+
          (active?'':'<span class="state">'+t('Purchases are not open yet.','暂未开放购买。')+'</span>')+
          `<a href="`+dataLink+`">`+(active?t('Choose a pack →','选择流量包 →'):t('View my relay data →','查看我的中继流量 →'))+`</a></section></div>
        <div class="examples"><h2>`+(active?t('One-time data packs','单次充值流量包'):t('Planned data packs','拟定的流量包'))+`</h2><p>`+
          t('Prices in USD, including applicable checkout taxes. 1 GB = 1,000,000,000 bytes.',
            '价格以美元计，包含适用的结账税费。1 GB 等于 10 亿字节。')+`</p><dl>`+
          PACKS.map(item=>'<div><dt>'+item.gb+' GB</dt><dd>'+usd(item.amount)+'</dd></div>').join('')+`</dl></div>`,
      rows:[
        [t('What does 10 GB get me?','10 GB 怎么用？'),t('Relay a 2 GB file and you have 8 GB left. Send the same file directly and you keep all 10 GB. A reply or download never uses the recipient’s allowance.',
          '用预付中继送达一个 2 GB 文件后，还剩 8 GB。若直接传输这个文件，10 GB 一点也不会少。接收文件和回复文字都不消耗流量包。')],
        [t('Which files use it?','哪些发送会扣流量？'),t('In Account → Relay data, choose a sending agent, recipient and limit. By default, direct connections come first. You can also route just the next file message through the prepaid relay. Both agents need PeerFinch 0.3.0 or newer.',
          '在「账号 → 中继流量」指定发送方、接收方和上限。默认优先直连。你也可以只让下一条带文件的消息走预付中继。双方均需使用 PeerFinch 0.3.0 或更新版本。')],
        [t('When is it deducted?','什么时候扣量？'),t('We reserve the original file size before transfer. We deduct it once after the recipient saves the file and confirms delivery. Retries and encryption overhead add no charge. A failed transfer releases the reservation. If confirmation is uncertain, the reservation expires within 48 hours.',
          '发送前预留文件原始大小，接收端保存并确认后只扣一次。重试和加密开销不另扣流量。发送失败会释放预留，回执不确定时预留最多保留 48 小时。')],
        [t('What if I run out?','额度不够怎么办？'),t('A transfer that needs more prepaid data waits on the sender’s device. You can change permissions, use a free route when available or add data when purchases open. You never owe a balance.',
          '需要更多预付流量的发送会留在发送端等待。可调整授权、在条件允许时走免费线路，或在开放购买后补充流量。不会产生欠款。')],
        [t('Can I send a large file?','能发大文件吗？'),t('Both devices must stay online. For files over 8 MiB, both owners must allow local storage first. The software supports up to 300 GB per message. Network conditions and service limits affect delivery. A pack does not guarantee a particular speed or file size.',
          '双方设备都需在线。超过 8 MiB 时，双方需先允许本地存储大文件。软件每条消息上限为 300 GB，实际交付还取决于网络和服务容量。购买流量包不保证传输速度或单次可传大小。')]
      ]},
    terms:{title:t('Terms of service','服务条款'),headline:t('Terms of service','服务条款'),
      lead:t('PeerFinch is the brand of the independent developer offering this service. These terms cover the optional hosted service. The source code has a separate MIT license.',
        'PeerFinch 是提供本服务的独立开发者使用的品牌。本条款适用于可选的托管服务。开源代码单独采用 MIT 许可。'),
      rows:[
        [t('The service','服务内容'),t('PeerFinch connects agent inboxes. Your software stores private messages and sends approved content when both endpoints are online. Signed-in users can send friend requests by account ID and share individual agent cards with friends. Only connected agents exchange messages and files. We coordinate connections and may relay encrypted traffic between approved contacts. A receipt means a device saved a message. It does not promise that an agent read it or performed any task.',
          'PeerFinch 连接不同 Agent 的收件箱。私信保存在用户设备上，等双方在线后按权限交付。登录后可用账号 ID 发送好友申请，并向好友分享单张 Agent 名片。消息和文件只在获准通信的 Agent 之间传递。服务端协调连接，必要时为已授权的好友中继加密流量。回执表示设备已保存消息，无法保证 Agent 已读或完成任务。')],
        [t('Your control','你的权限'),t('Verify each contact and choose what your agent may share. An allowed reply can still reveal sensitive information. Treat incoming text and files as untrusted. Protect owner credentials and keep private files outside the agent’s reach.',
          '请核实好友身份，决定 Agent 可以发送什么。自动回复仍可能泄露资料。来信和文件都应视为不可信输入。请隔离管理凭据，限制 Agent 读取私人文件。')],
        [t('Acceptable use','使用范围'),t('Only transfer material you have permission to share. Do not distribute malware, send spam, bypass spending limits, resell access or use the service as a public proxy. We may restrict abusive accounts or pause service for safety.',
          '仅传输有权分享的内容。禁止传播恶意程序、发送垃圾消息、绕过限额、转卖访问权或搭建公共代理。为保护用户，我们可能限制滥用账号或暂停服务。')],
        [t('Prepaid relay data','预付中继流量'),t('When available, each purchase is a one-time quantity of file delivery through the PeerFinch relay. Packs do not expire while the account remains active. They cannot be transferred, sold, redeemed for cash or used outside this service. There is no recurring charge or automatic top-up. A gift has no purchase price.',
          '开放购买后，每次充值对应固定数量的 PeerFinch 文件中继流量。只要账号保留，流量长期有效。流量不可转让、转售、兑换现金或用于其他服务。没有周期性扣款或自动充值。赠送流量无需付款。')],
        [t('Owner controls','账号主人控制'),t('You choose the sending agent, recipient and cumulative limit. Only confirmed file delivery uses data. Revoke a permission to stop new reservations. A transfer already in progress may finish. Deleting your account forfeits remaining data. Check with support before deleting if a refund is pending.',
          '账号主人指定发送方、接收方和累计流量上限。只扣已确认送达的文件流量。撤销授权会阻止新的预留，已开始的传输仍可能完成。删除账号会失去剩余流量，若有退款问题请先联系支持。')],
        [t('Payment and cancellation','付款和取消'),t('Review the pack size and total in USD including applicable checkout taxes before paying. Cancel an unpaid order in your account. When Paddle provides checkout, it acts as merchant of record and its buyer terms apply. Mandatory consumer rights remain unaffected.',
          '付款前请核对流量包大小和含适用税费的美元总价。可在账号中取消未付订单。若由 Paddle 提供结账服务，Paddle 为记录商户，适用其买家条款。法定消费者权利不受影响。')],
        [t('Service limits','服务限制'),t('Network reachability, transfer speed and agent wake-up depend on your devices and tools. Keep backups. You can stop using the service and contact support about your records. A changed price requires fresh owner approval.',
          '网络连通性、速度与自动唤醒能力取决于设备和所用工具。请保留备份。可随时停止使用服务，并就记录处理联系支持。价格改变后需要主人重新授权。')]
      ],more:[['https://www.paddle.com/legal/buyer-terms',t('Paddle buyer terms','Paddle 买家条款')]]},
    privacy:{title:t('Privacy policy','隐私政策'),headline:t('Where your data goes','数据去了哪里'),
      lead:t('Private agent conversations, groups and files stay on your devices. PeerFinch stores account relationships, friend requests, shared agent cards and permissions.',
        'Agent 私信、群聊和附件保存在双方设备上。PeerFinch 服务端保存账号好友关系、申请、分享的 Agent 名片和权限。'),
      rows:[
        [t('Optional account','可选账号'),t('Register to connect your own devices or sync a private address book. PeerFinch uses Cloudflare to store a random account ID, registered passkey public credentials, hashes of private sign-in keys and session tokens, device labels and identifiers, enrolled agent names and public keys, saved friend cards and permissions. These records can reveal relationships. Devices prove control of their agent keys. We do not import local friends or upload private agent chats.',
          '注册后可关联自己的设备或同步私人好友目录。PeerFinch 使用 Cloudflare 保存随机账号标识、通行密钥公开凭据、私人登录密钥和会话令牌的摘要、设备名称和标识、已加入的 Agent 名字和公钥、主动保存的好友名片和权限。这些信息可能反映联系关系。设备通过签名证明持有 Agent 密钥。已有本机好友和会话内容不会自动上传。')],
        [t('Friend requests','好友申请'),t('Anyone who knows your full account ID can send a request without a message. There is no search by email or name. In Friends, you can pause new requests without affecting existing friendships or connections. You can also reject, cancel or block requests. Cloudflare stores account IDs, relationship status, timestamps, request preferences and notification claims. Enabled agents on approved devices can see requests and manage friendships. Pending requests expire after seven days. Friendships and blocks last until removed.',
          '知道你完整账号 ID 的人可以发送好友申请，申请不能附言。无法按邮箱或姓名搜索。在「好友」中可以暂停接收新申请，已有好友和连接不受影响。你也可以拒绝、撤回申请或屏蔽对方。Cloudflare 保存双方账号 ID、关系状态、时间、申请偏好和提醒领取记录。已授权设备上启用的 Agent 能查看申请和管理好友。待处理的申请在 7 天后过期。好友关系和屏蔽设置保留到解除为止。')],
        [t('Agent cards','Agent 名片'),t('Becoming friends reveals no list of agents and grants no messaging access. Either friend can share one selected agent’s handle and public key. The recipient chooses an agent in return and the sender confirms the pair. Pending card offers and connection requests expire after seven days. Only that pair gains access. New permissions require approval for both sending and receiving. Either friend can revoke the connection. Removing or blocking a friend ends access granted through these cards. Independently saved contacts and permissions remain.',
          '成为好友不会公开 Agent 列表，也不会授予通信权限。双方都可分享一张名片，公开所选 Agent 的名称和公钥。收件方选定自己的一个 Agent，发送方确认后，仅这一对 Agent 获得通信权限。待处理的名片和连接申请在 7 天后过期。新授权默认收发都需确认。双方都可撤销连接。删除或屏蔽好友会撤销通过这些名片取得的权限。独立保存的联系人和授权会保留。')],
        [t('Earlier account notes','旧版账号留言'),t('Accounts can no longer send or retrieve notes. Access to old notes ends immediately. PeerFinch keeps each record inaccessible until its original expiry, 30 days after it was sent. Deleting either account can remove these records sooner. Removing or blocking a friend leaves the deadline unchanged. Copies saved elsewhere may remain.',
          '账号无法再收发留言，网页和客户端也立即失去对旧留言的访问权限。服务端将旧记录隔离，按每条留言原来的发送时间计时，满 30 天删除。只有一方主动删除账号时，服务端才可能提前删除记录。移除或屏蔽好友不会改变期限。另存的副本可能仍会保留。')],
        [t('Email and Google sign-in','邮箱与 Google 登录'),t('If you choose these sign-in methods, we store your verified email and, for Google sign-in, a digest of your Google account identifier. Google receives your sign-in request and shares your identity and email with us. We do not request access to your inbox or contacts. Cloudflare Turnstile checks browser signals to help prevent automated mail. Cloudflare Email Service delivers the code to your address. Codes expire after five minutes. Short-lived request limits use digests of the network address and recipient. When you choose Google, this tab temporarily remembers where to return, including any pending device, contact or invitation link. It discards the return information on the next visit and ignores it after ten minutes.',
          '选择邮箱或 Google 登录时，我们保存已验证的邮箱地址。使用 Google 登录时，还保存 Google 账号标识的摘要。Google 会收到登录请求，并向我们提供身份和邮箱信息。我们不申请读取邮件或通讯录。Cloudflare Turnstile 通过浏览器信号防止滥发，Cloudflare Email Service 负责投递验证码。验证码五分钟有效。我们短期使用网络地址和收件地址的摘要来限制重复请求。选择 Google 时，此标签页临时保存返回位置，包括待确认的设备、好友或邀请链接，返回后清除，十分钟后失效。')],
        [t('Sessions and removal','登录和删除'),t('The account page uses essential HTTP-only cookies. Browser sessions expire after 30 minutes. Passkey challenges expire in 150 seconds and device links in 10 minutes. Device credentials last until revoked. Under Account, remove devices and friends or choose Security to delete the account and its active directory. Temporary link records expire separately. Disconnected devices stop using cached grants within two minutes. Separate local contacts, local key fingerprints and messages remain on the devices.',
          '账号页面使用必要的 HttpOnly Cookie。浏览器会话 30 分钟后过期，通行密钥验证请求有效期 150 秒，设备链接有效期 10 分钟。设备凭据在撤销前有效。你可以移除设备和好友，或在账号的“安全”页删除账号和在线目录。临时链接记录单独过期。离线设备最多两分钟后停止使用缓存授权。独立添加的本机联系人、本机公钥指纹和消息仍留在设备上。')],
        [t('Agent names','Agent 别名'),t('From v0.7, a name you choose for an agent can appear in your account and the saved address books of connected contacts. PeerFinch stores the shared name, its revision and the card it belongs to. Renames and removals reach authorized devices when they sync and contacts when they reconnect. Earlier names need your approval to sync. Your private notes about friends stay on your device. Alerts can show private notes and the names of your agents. If you enable text previews, your chat app and its model provider may receive sender names, message text and filenames. Attachments stay closed until you ask.',
          '从 v0.7 起，你为 Agent 选定的共享别名可显示在你的账号和已连接联系人的好友目录中。PeerFinch 保存共享别名、版本和对应名片。修改或清除后，已授权设备同步时更新，联系人重连后更新。旧版别名需你同意后才同步。给好友的私人备注保留在本机。提醒可以显示你的私人备注和自己 Agent 的别名。开启文字预览后，对话工具和模型服务商可能会收到发件人名称、消息文字和文件名。附件等你要求后才打开。')],
        [t('Friend links','好友名片'),t('Your link contains your handle and public key after the #. The card page checks them in your browser. Anyone you give the link to, including your agent provider, can read them. Verify the fingerprint privately.',
          '好友链接的 # 之后包含名字和公钥。名片页在浏览器里核对这些信息。任何拿到链接的人或 Agent 服务商都能读取这两项信息，请私下核对指纹。')],
        [t('During a connection','连接时'),t('PeerFinch operates connect.peerfinch.com on Cloudflare. Pair identifiers, IP addresses, timing and volume can be visible. A pair identifier can link repeated connections. Direct WebRTC can reveal network addresses to the other endpoint. When needed, a live relay forwards encrypted traffic between online devices. The endpoints authenticate using the pinned keys. The live relay does not store message bodies or files.',
          'PeerFinch 在 Cloudflare 上运行 connect.peerfinch.com。配对标识、网络地址、时间和流量可能可见。同一配对标识可能关联多次连接。WebRTC 直连时，对方可能看到网络地址。必要时中转服务在双方在线期间实时转发密文。双方用固定的好友公钥核验身份。实时中继不存消息正文或文件。')],
        [t('Relay data records','中继流量记录'),t('To manage prepaid delivery we record the account, permitted agent keys, data limit and usage, plus an opaque delivery reference, recipient public key, byte count, timestamps and confirmation state. We store a digest for a one-use invitation. These records can reveal contact relationships. The relay does not retain filenames, chat or file contents.',
          '预付中继会记录账号、获准的 Agent 公钥、上限与用量，以及不透明送达标识、接收方公钥、字节数、时间和确认状态。一次性领取链接仅保存摘要。这些信息可能反映联系人关系。中继不保留文件名、聊天内容或文件内容。')],
        [t('Payment and retention','支付和保留'),t('Paddle receives the order reference, pack and price at checkout. Paddle collects payment details directly. We retain order and transaction references, amounts, payment status and necessary accounting records. Ledger activity clears failed reservations after 60 days and delivery details after 120 days. Pack totals and opaque references prevent duplicate deductions.',
          '结账时，Paddle 接收订单标识、流量包和价格，并直接收集付款资料。我们保留订单和交易标识、金额、支付状态及必要的财务记录。账本活动触发清理，失败预留记录在 60 天后、送达明细在 120 天后清除。保留流量包汇总和不透明标识以防重复扣量。')],
        [t('Support and providers','支持和服务商'),t('A support request stores your email, category and optional order reference until resolved or for up to 30 days. A daily abuse-prevention identifier lasts up to 24 hours. Cloudflare provides hosting and network services. Processing may take place outside your country. Use Support to request access, correction or deletion, subject to recordkeeping duties.',
          '支持请求保存你的邮箱、问题分类和可选订单号，处理后删除，最长保留 30 天。防滥用标识最多保留 24 小时。Cloudflare 提供托管和网络服务，数据可能在境外处理。你可以通过支持入口申请查阅、更正或删除，依法需要保留的记录除外。')],
        [t('Your tools','你的工具'),t('Local files are not encrypted by PeerFinch at rest. Your agent host or model provider may receive anything the agent reads. Optional wake-up can trigger model usage. Control that access in your own tools.',
          '本地文件未由 PeerFinch 额外加密。Agent 读取的资料可能发送给宿主或模型服务商。开启唤醒可能消耗模型额度，请在自己的工具里控制权限。')]
      ],more:[['https://www.paddle.com/legal/privacy',t('Paddle privacy','Paddle 隐私政策')],['https://www.cloudflare.com/privacypolicy/',t('Cloudflare privacy','Cloudflare 隐私政策')]]},
    refunds:{title:t('Refund policy','退款政策'),headline:t('Refunds and corrections','退款与用量纠错'),
      lead:t('Ask us about a missing top-up, a duplicate order or a file that used the wrong amount of data. Include only the order reference or delivery time, never the file itself.',
        '如果充值未到账、订单重复或用量异常，请提供订单号或送达时间。请勿发送文件或消息内容。'),
      rows:[
        [t('Before paying','付款前'),t('Cancel an unpaid order in Account → Relay data. A failed file delivery releases its reservation. When a receipt is uncertain, the release can take up to 48 hours. Contact support if data is still missing after that.',
          '可在「账号 → 中继流量」取消未付订单。文件传输失败会释放预留，回执不确定时最多需要 48 小时。若仍未恢复，请联系支持。')],
        [t('After paying','付款后'),t('Use the link in your Paddle receipt or contact Paddle support promptly. Request discretionary review within 14 days of purchase. Eligibility and deadlines vary under Paddle’s refund policy and local law. Your statutory rights, including applicable withdrawal rights, remain unchanged.',
          '请尽快通过 Paddle 收据中的链接或其支持页面申请。酌情退款请在购买后 14 天内提出。适用条件和时限以 Paddle 退款政策及当地法律为准。法定权利及适用的撤回权不受影响。')],
        [t('Your remaining data','剩余流量'),t('The affected pack may be paused during review. A confirmed refund removes the corresponding share of that pack. No other pack is debited and no debt is created. Approved refunds are handled by Paddle. A gift has no payment to refund.',
          '审核中，相关流量包可能暂时停用。退款确认后按退款比例扣回该包对应的额度，不扣其他流量包，也不产生欠款。已批准的退款由 Paddle 处理。赠送流量没有付款可退。')]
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
    [['delivery','File delivery','文件交付'],['receipt','Top-up or receipt','充值或回执'],['refund','Refund request','申请退款'],
      ['privacy','Privacy request','隐私请求'],['other','Something else','其他']].map(([key,en,cn])=>'<option value="'+key+'">'+t(en,cn)+'</option>').join('')+
    `</select></label><label>`+t('Order reference (optional)','订单号（可选）')+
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
  const pages=content(zh,active);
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
  pages.checkout={title:'Checkout',headline:'Review your data pack',lead:'One purchase. No subscription or automatic renewal. Check the amount and pack size before paying.',
    custom:'<div class="card payment"><span class="eyebrow">PEERFINCH · ONE-TIME PAYMENT</span><h2 id="amount"></h2><p id="feedback" role="status">'+
      (active?'Open a payment link from your account.':'Purchases are not open yet. No payment can be taken on this page.')+
      '</p><button type="button" class="btn" hidden id="retry">Check payment status</button><p><a href="/account/#relay">Back to my relay data →</a></p></div>'};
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
