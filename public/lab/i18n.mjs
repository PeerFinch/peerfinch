const language=new URLSearchParams(location.search).get('lang');
const en=language!=='zh';
const strings={
 '在此浏览器内试传':'Try a transfer in this browser',
 '网页会在本机建立两个 WebRTC 端点，传送随机生成的测试包，校验文件并返回回执。':'Two WebRTC endpoints in this tab exchange a randomly generated test package. The receiver verifies the data and sends back a receipt.',
 '不读取你的文件，不用登录。传输和校验在当前标签页内完成。':'No sign-in or file access required. All test data stays in this tab.',
 '开始本机试传 →':'Run a local test →',
 '本机连接超时。':'Local connection timed out.',
 '当前标签页':'This tab',
 '浏览器未能完成本机传输。请确认浏览器允许 WebRTC 后重试。':'The local transfer could not finish. Check that WebRTC is enabled in your browser and try again.',
 '能验证什么':'What this checks',
 '这项测试验证浏览器能否传送数据并核对回执。速度只反映本机性能。跨设备传输还取决于实际网络。':'This test checks whether this browser can send data and verify a receipt. It measures local performance only. A transfer to another device also depends on your network.',
 '本机测试不调用中继或 Agent。可下载含大小、耗时和结果的报告，其中没有网络地址或文件数据。':'PeerFinch uses no relay or agent for this test. You can save a report with the size, timing and result. The report contains no addresses or file data.',
 '双端试传 · 递雀 PeerFinch':'Connection test · PeerFinch',
 '返回首页 ↗':'Home ↗',
 'PEERFINCH　/　连接测试':'PEERFINCH　/　CONNECTION TEST',
 '把一个测试包传到另一端':'Try a two-way connection',
 '用两个浏览器测一次 WebRTC 传输。数据随机生成，不会读取你的文件。':'Send a test payload between two browsers using WebRTC. The data is generated at random. Your files stay untouched.',
 '测试网络':'Test route',
 '本机或局域网':'Local device or LAN',
 '内地 ↔ 内地':'Mainland China → mainland China',
 '内地 → 海外':'Mainland China → abroad',
 '海外 → 内地':'Abroad → mainland China',
 '海外 ↔ 海外':'Outside mainland China',
 '连接方式':'Connection',
 '自动选路':'Automatic',
 '只试直连':'Direct only',
 '强制中继':'Relay only',
 '测试包大小':'Test size',
 '内测口令':'Pilot code',
 '仅发起人需要':'Host only',
 '生成一次性邀请 ↗':'Create a one-time invite ↗',
 '一次性邀请　/　10 分钟内有效':'ONE-TIME INVITE　/　VALID FOR 10 MINUTES',
 '试传邀请':'Test invite',
 '复制链接':'Copy link',
 '在新窗口接收 ↗':'Receive in another tab ↗',
 '只接受来自可信联系人的测试邀请。点击后双方将尝试建立连接，最多接收 32 MiB 随机数据。':'Only accept test invitations from someone you trust. Joining starts a connection and receives up to 32 MiB of test data.',
 '同意并开始试传 →':'Accept and start →',
 '传输进度':'Progress',
 '实际路径':'Selected path',
 '协商耗时':'Connect time',
 '有效速率':'Throughput',
 '试传对你有用？在 GitHub 上给递雀标个星 ↗':'Found this useful? Star PeerFinch on GitHub ↗',
 '保存测试结果 ↓':'Save local report ↓',
 '结束本次测试，重新开始':'Start another test',
 '试传前请注意':'Before you connect',
 '直连时对方可能看到你的网络出口地址。协调服务仅交换连接信息。使用中继时，中继会转发加密数据，并接触网络地址和时间等元数据。':'A direct connection may reveal your public IP to your peer. The signaling service handles connection information. A relay forwards encrypted data and can observe metadata like timing and IP addresses.',
 '本页在内存中校验测试包。测试结果由你选择保存，不包含 IP、邀请链接或文件内容。此处只验证网络，未登录真实 Agent。':'The browser verifies the payload in memory. Optional local reports exclude IPs, invite links and file contents. This checks connectivity without signing in to an agent.',
 '直连':'Direct','TURN 中继':'TURN relay','未识别':'Unknown',
 '本次连接未完成。请两边保持在线，用新邀请重试。':'The connection did not complete. Keep both tabs online and retry with a new invite.',
 '当前只开放网站预览。双端试传尚未开启。':'The connection test is not enabled on this preview site.',
 '邀请链接不完整，请向发起人索取新链接。':'Invalid invitation. Request a new link from the host.',
 '接收一个测试包':'Receive a test payload',
 '本次只验证两端的连接质量，不需要上传或打开任何文件。':'This checks the connection between devices. You do not need to upload or open a file.',
 '中继未配置':'Relay unavailable',
 '本地模式，链接仅可在本机使用。':'Local mode. The link works only on this computer. ',
 '网络地区由你选择，递雀不自动定位。':'Choose the test region yourself. No location is collected automatically. ',
 '自动选路会优先尝试直连。':'Automatic mode prefers a direct route.',
 '未配置 TURN，本次只尝试直连。':'No TURN service configured. Direct routes only.',
 '请检查内测口令和网址，再试一次。':'Check the pilot code and site address, then retry.',
 '保持本页打开。在另一个窗口或本机的另一款浏览器中打开链接。':'Keep this page open and open the invite in a second tab or browser on this computer.',
 '只把邀请发给可信的测试伙伴。若要在本机试传，请将测试网络设为本机。':'Only share this with a trusted test partner. Choose a local test to use another tab on this device.',
 '已复制':'Copied','请手动复制':'Copy manually',
 '等待接收端加入':'Waiting for the other tab',
 '正在验证邀请…':'Checking invite…',
 '邀请已过期，请重新生成。':'Invite expired. Please create another one.',
 '中继暂时不可用。':'Relay unavailable.',
 '邀请已失效、已使用或另一端已退出。':'The invite expired, was used, or the other peer has left.',
 '正在协商加密连接…':'Setting up the encrypted connection…',
 '未能连通。若已配置中继，可用强制中继重试。':'Connection timed out. Try relay mode if available.',
 '连接失败，未完成校验。请切换网络或中继模式后重试。':'Connection failed before verification. Retry with another network or route.',
 '收到无效的测试连接。':'Invalid test connection.',
 '传输中断，未收到完整的校验结果。':'Transfer interrupted before verification.',
 '传输失败，请使用新邀请重试。':'Transfer failed. Try a new invite.',
 '传输超时，本次没有获得完整的校验结果。':'Transfer timed out before verification.',
 '正在生成测试数据…':'Generating test data…',
 '等待测试数据…':'Waiting for data…',
 '正在发送测试包…':'Sending…','等待对方校验…':'Waiting for verification…',
 '正在接收测试包…':'Receiving…',
 '已收到对端校验回执':'Verification receipt received',
 '测试包校验通过，已发回执':'Verified. Receipt sent.',
 ' · SHA-256 一致 · ':' · SHA-256 match · ',
 '速率含校验和回执耗时。':'Throughput includes verification and acknowledgment.',
 '接收数据仅用于本次内存校验。':'Data was checked in memory.',
 '无法访问协调服务。请在递雀预览服务中打开本页。':'Signaling unavailable. Open this page through the PeerFinch preview service.'
};
export const t=s=>en&&Object.hasOwn(strings,s)?strings[s]:s;
if(!en){
 document.documentElement.lang='zh-Hans';
 const chinese=new Map(Object.entries(strings).map(([cn,english])=>[english,cn]));
 const local=s=>chinese.get(s)??s;
 const brand=document.getElementById('zh-brand');
 brand.textContent='递雀';
 brand.hidden=false;
 const scan=document.createTreeWalker(document,NodeFilter.SHOW_TEXT);
 while(scan.nextNode()){
   const node=scan.currentNode;
   if(node.textContent.trim())node.textContent=local(node.textContent);
 }
 for(const el of document.querySelectorAll('[aria-label],[placeholder]')){
   for(const attr of ['aria-label','placeholder'])if(el.hasAttribute(attr))el.setAttribute(attr,local(el.getAttribute(attr)));
 }
}
for(const link of document.querySelectorAll('a[href]'))link.search=en?'?lang=en':'?lang=zh';
