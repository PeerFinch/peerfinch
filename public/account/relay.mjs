// All prices, totals and authorizations come from the owner's server session.
// No invitation, account credential or balance is saved in browser storage.
const GB=1_000_000_000;
const exact=n=>(Math.floor(n/GB)+(n%GB?'.'+String(n%GB).padStart(9,'0').replace(/0+$/,''):''))+' GB';
const money=n=>'$'+(n/100).toFixed(2);
function asBytes(value) {
  if(!/^(0|[1-9]\d{0,2})(\.\d{1,9})?$/.test(value))return 0;
  const [gb,fraction='']=value.split('.');
  return Number(gb)*GB+Number(fraction.padEnd(9,'0'));
}

export function relayView({me,data,caption,t,el,box,h,note,actions,panel,button,bare,api,refresh,status,go,zh,invite,claim,copy}) {
  const bytes=n=>n.toLocaleString(zh?'zh-CN':'en-US')+t(' bytes',' 字节');
  const when=n=>new Date(n).toLocaleString(zh?'zh-CN':'en-US',{dateStyle:'medium',timeStyle:'short'});
  const link=(key,label)=>el('a',{href:'/'+key+'/'+(zh?'?lang=zh':'')},label);
  const tag=text=>el('span',{class:'tag'},text);
  const message=async text=>{await refresh();status(text)};
  const tell=(label,value)=>box('pf-stat',el('span',{},label),el('strong',{},exact(value)),el('small',{},bytes(value)));
  const header=el('section',{class:'pf-balance'},
    box('between',h(2,t('Available data','剩余可用流量')),tag(t('No automatic top-ups','不会自动充值'))),
    el('strong',{id:'available',class:'pf-total'},exact(data.available)),el('span',{class:'pf-bytes'},bytes(data.available)),
    box('pf-summary',tell(t('Reserved','已预留'),data.held),tell(t('Used','已使用'),data.spent)),
    note(t('Direct transfers, the shared relay, text and receiving stay free. Only files sent over the prepaid relay use data.',
      '直连、共享中继、文字和接收都免费。只有通过预付中继发出的文件才消耗流量。')));
  const gift=invite?el('section',{class:'panel tint pf-invitation'},
    h(2,t('Claim 1 GB of relay data','领取 1 GB 赠送流量')),
    note(t('This one-time invitation will add data to account ','这份赠送流量会绑定到账号 '),
      el('strong',{},me.uid.slice(0,8)),t('. No payment, no expiry. You choose who can use it.','。无需付款，不会过期。只有你能授权使用。')),
    button('claim',t('Claim for this account','领取到此账号'),claim)):null;
  const eligible=me.agents.filter(x=>x.enabled);
  const recipients=a=>[...eligible.filter(b=>b.device!==a.device),...me.friends.filter(b=>
    me.grants.some(g=>g.agent===a.key&&g.key===b.key))].filter(b=>!data.permits.some(g=>g.agent===a.key&&g.key===b.key));
  const card=k=>[...me.agents,...me.friends].find(c=>c.key===k);
  const name=k=>card(k)?.name;
  const display=k=>card(k)?caption(card(k)):t('Removed','已移除');
  const label=c=>caption(c)+' · '+(c.device?me.devices.find(d=>d.id===c.device)?.label||t('My agent','我的 Agent'):t('Friend','好友'));
  const pair=(a,b)=>display(a)+' → '+display(b);
  const sample=(a,b)=>t('As @'+name(a)+', use PeerFinch to sync my contacts, then send a small file I choose to @'+name(b)+'. Ask me which file. Show me the delivery receipt and the route used.',
    '以 @'+name(a)+' 的身份使用 PeerFinch，先同步账号通讯录，再把我指定的一个小文件发给 @'+name(b)+'。先问我要发哪个文件。发送后告诉我送达回执和实际使用的线路。');
  function grantList() {
    return data.permits.map(g=>{
      const once=g.once;
      const noteText=g.consumed?t('Used once. Normal routing has resumed.','已使用一次，已恢复常规线路。'):
        once?t('Next file only','仅下一条带文件的消息'):t('Only when direct delivery fails','仅当无法直连时');
      return box('pf-permit',box('between',h(3,pair(g.agent,g.key)),tag(noteText)),
        note(t('Used or reserved ','已使用或预留 ')+exact(g.usedOrHeld)+' / '+exact(g.limit)),
        actions(!g.consumed?bare(null,t('Copy request for my agent','复制给 Agent 的话'),()=>copy(sample(g.agent,g.key))):null,
          bare('revoke-'+g.id,g.consumed?t('Remove','移除'):t('Revoke','撤销授权'),async()=>{
            await api('packs/revoke',{id:g.id});
            await message(t('Removed. Any file in flight can still finish.','已移除授权，正在发送的文件仍可完成。'));
          },true)));
    });
  }
  function grantForm() {
    if(!data.service)return note(t('The prepaid relay is currently paused.','预付中继当前暂停使用。'));
    if(!data.available)return note(data.held?t('Data is reserved for a transfer. Refresh to check its status.','流量已预留给正在传输的文件。刷新查看进度。'):
      t('You can keep sending for free. Once you have data, you can give a sender a limit here.','你可以继续免费发送。有流量后，可在这里指定发送方和上限。'));
    const senders=eligible.filter(a=>recipients(a).length);
    if(!senders.length){
      if(data.permits.length)return null;
      return box('pf-setup',note(t('Link an agent on another device or grant access to a friend. Agents on the same device transfer locally for free.',
        '在另一台设备连接一个 Agent，或给已有好友授权。同一台设备上的 Agent 直接在本地免费传输。')),
        actions(bare(null,t('Link another device','连接另一台设备'),()=>go('devices')),
          bare(null,t('Add a friend','添加好友'),()=>go('friends'))));
    }
    const options=list=>list.map(c=>el('option',{value:c.key},label(c)));
    const from=el('select',{id:'pack-from'},options(senders)),to=el('select',{id:'pack-to'});
    const sync=()=>to.replaceChildren(...options(recipients(senders.find(c=>c.key===from.value))));
    from.addEventListener('change',sync);sync();
    const mode=el('select',{id:'pack-rule'},
      el('option',{value:'fallback'},t('Only if direct delivery fails','仅在无法直连时使用')),
      el('option',{value:'once'},t('Use once for the next file','仅下一次发文件时指定使用')));
    const detail=note();
    const showMode=()=>{detail.textContent=mode.value==='once'?
      t('Send the next eligible file message over the prepaid relay, even if a direct path is available. After delivery, return to normal routing.',
        '即使能直连，下一条符合条件的文件消息也将走预付中继。送达后自动恢复常规线路。'):
      t('Try direct first. When a relay is needed, use this allowance for files until the cumulative limit is reached.',
        '先尝试免费直连。需要中继时才使用此额度发送文件，累计不超过下方上限。')};
    showMode();mode.addEventListener('change',showMode);
    const max=Math.min(data.available,300*GB);
    const limit=el('input',{id:'pack-limit',type:'text',inputmode:'decimal',maxlength:'13',autocomplete:'off',value:exact(Math.min(max,GB)).split(' ')[0]});
    const field=(text,control)=>box('field',el('label',{for:control.id},text),control);
    const allow=async()=>{
      const n=asBytes(limit.value.trim());
      if(!n||n>max){limit.focus();status(t('Enter a positive limit up to ','请输入大于零的上限，最多 ')+exact(max),true);return}
      const once=mode.value==='once';
      const label=pair(from.value,to.value)+' · '+exact(n);
      const title=once?t('Use prepaid relay once, even if direct is available?','确定下一次指定走预付中继，即使能直连？'):
        t('Use prepaid relay up to this total if direct delivery fails?','确定无法直连时可在此累计上限内使用预付中继？');
      if(!confirm(title+'\n'+label))return;
      await api('packs/allow',{agent:from.value,key:to.value,limit:n,once});
      await message(t('Permission saved. Ask the sending agent to sync contacts before sending.','已保存授权。让发送端 Agent 先同步账号通讯录，再发送文件。'));
    };
    return box('pf-grant',
      box('pf-pair',field(t('Sender','发送方'),from),field(t('Recipient','接收方'),to)),
      field(t('When to use relay data','何时使用流量'),mode),detail,
      field(t('Total limit in GB','累计流量上限（GB）'),limit),
      note(t('Up to ','最多 ')+exact(max)+t('. Changing this limit never purchases data.','。设置上限不会购买流量。')),
      button('allow-pack',t('Allow relay data','授权使用流量'),allow));
  }
  const permissions=panel(h(2,t('Who can use my data?','谁可以使用我的流量？')),
    note(t('Choose a sender and a recipient. Both need PeerFinch 0.3.0 or later. File approvals still apply.',
      '指定发送方和接收方。双方均需使用 PeerFinch 0.3.0 或更新版本。原有文件审批规则仍然生效。')),
    grantList(),grantForm());
  const pending=data.purchases.find(o=>['creating','review','canceling','checkout'].includes(o.state));
  const checkout=reply=>{
    const target=new URL(reply.url);
    if(target.origin!==location.origin||target.pathname!=='/checkout/'||!(/^\?_ptxn=txn_[a-z0-9]{26}$/).test(target.search)||
       target.hash||target.username||target.password)throw Error('untrusted link');
    location.assign(target.href);
  };
  function topup(){
    const body=box('pf-choice',h(2,data.availableForSale?t('Top up once','单次充值'):t('Planned data packs','拟定的流量包')),
      note(t('Each pack is for sending files through PeerFinch. No subscription or expiry.','流量包只用于 PeerFinch 中继发文件。无需订阅，长期有效。')));
    const choices=box('pf-offers');
    const summary=box('pf-review');summary.setAttribute('aria-live','polite');
    const controls=[];
    const showPack=item=>{
      for(const [sku,btn] of controls)btn.setAttribute('aria-pressed',String(item.sku===sku));
      const info=note(t('After purchase, available data would be ','购买后可用流量为 '),el('strong',{},exact(data.available+item.bytes)),t('.','。'));
      const buy=async()=>{
        const {sku,amount,version}=item;
        if(!confirm(t('Continue to Paddle for this one-time purchase?','前往 Paddle 确认这笔一次性购买？')+'\n'+exact(item.bytes)+' · USD '+money(amount)))return;
        const request=crypto.randomUUID().replaceAll('-','');
        checkout(await api('packs/buy',{sku,amount,version,request}));
      };
      const cta=pending?note(t('Review your open order below before buying another pack.','请先在下方处理待确认订单。')):
        data.availableForSale?button('buy-pack',t('Continue to checkout','前往付款')+' · '+money(item.amount),buy):
          note(t('Purchases aren’t open yet. You can use data already in your account.','暂未开放付款。账号里已有的流量可以正常使用。'));
      summary.replaceChildren(info,cta);
    };
    for(const pack of data.packs) {
      const btn=el('button',{type:'button',class:'pf-option',onclick:()=>showPack(pack)},
        el('strong',{},pack.gb+' GB'),el('span',{},money(pack.amount)));
      controls.push([pack.sku,btn]);choices.append(btn);
    }
    if(data.packs.length)showPack(data.packs[0]);
    body.append(choices,summary,note(t('USD · ','美元 · '),link('pricing',t('Pricing','价格')),' · ',link('terms',t('Terms','条款')),' · ',link('refunds',t('Refunds','退款'))));
    return panel(body);
  }
  const stateName=state=>({
    paid:t('Paid','已付款'),included:t('Gift · no payment','赠送 · 无需付款'),review:t('Checking order','订单核对中'),
    creating:t('Creating order','正在创建'),checkout:t('Awaiting payment','待付款'),canceled:t('Canceled','已取消'),
    canceling:t('Canceling','正在取消'),refunded:t('Refunded','已退款'),disputed:t('Payment disputed','付款争议中'),
    adjustment_review:t('Refund review','退款审核中'),held:t('Reserved','已预留'),used:t('Delivered','已送达'),
    expired:t('Released after timeout','超时已释放'),released:t('Released','已释放')
  })[state]||t('Checking','核对中');
  function activity() {
    const rows=data.activity.map(r=>box('row',box('name',el('strong',{},stateName(r.state)),el('small',{},when(r.updated)),
      r.state==='held'?el('small',{},t('Released by ','最迟释放于 ')+when(r.expires)):null,
      el('code',{},r.id.slice(0,8))),box('pf-right',el('strong',{},exact(r.bytes)),el('small',{},bytes(r.bytes)))));
    return panel(h(2,t('Recent transfers','最近的中继记录')),
      note(t('We reserve the original file size and deduct it once the receiver saves it. Failed transfers release the reservation.',
      '按文件原始大小预留，接收端保存并确认后扣一次。传输失败会释放预留。')),
      rows.length?rows:note(t('No prepaid transfers yet.','暂无预付中继记录。')));
  }
  function order(o){
    const controls=[];
    if(o.state==='checkout'||o.state==='canceling'){
      if(o.state==='checkout'&&data.availableForSale)controls.push(bare('resume-order',t('Resume payment','继续付款'),async()=>checkout(await api('packs/link',{id:o.id}))));
      controls.push(bare('check-order',t('Check payment','核对付款'),async()=>{
        await api('packs/check',{id:o.id});await refresh();
      }));
      if(o.state==='checkout')controls.push(bare('cancel-order',t('Cancel order','取消订单'),async()=>{
        if(!confirm(t('Cancel this unpaid order?','取消这笔未付款订单？')))return;
        await api('packs/cancel',{id:o.id});await refresh();
      },true));
    }
    return box('pf-order',box('between',h(3,exact(o.bytes)),el('strong',{},money(o.amount))),
      el('small',{},stateName(o.state)+' · '+when(o.paid||o.created)),
      o.refunded?note(t('Refunded ','已退还 ')+money(o.refunded)):null,
      o.amount?el('code',{},o.id):null,controls.length?actions(controls):null);
  }
  const history=data.purchases.length?panel(h(2,t('Top-ups and gifts','充值与赠送')),data.purchases.map(order)):null;
  return box('stack',gift,box('grid pf-grid',box('stack',header,permissions,activity()),box('stack',topup(),history,
    panel(h(3,t('Need help?','需要帮助？')),note(t('For purchase questions, keep your order reference. Never send your sign-in key or the files.','咨询充值问题时请保留订单号。不要发送登录密钥或文件。'),' ',link('support',t('Contact support','联系支持')))))));
}
