// Account mail is opt-in. Keep the selected conversation, drafts and retry
// nonce in this tab only. Never use a directory card or alias as an account ID.
export function mailboxControls({owner,t,api,run,render,refresh,status,copy,el,box,p,note,h,actions,panel,button,bare,identity,caption,fingerprint,methodError}){
  let data=null,folder='all',draft='',reply=null,retry=null,request='';
  const account=()=> 'pf_'+owner().uid;
  const idView=value=>el('code',{class:'mail-id',dir:'ltr'},value);
  const tag=text=>el('span',{class:'tag'},text);
  const when=at=>el('time',{datetime:new Date(at).toISOString()},new Date(at).toLocaleString(t('en','zh-CN'),{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}));
  const idPattern=/^pf_[a-f0-9]{32}$/;
  const size=text=>new TextEncoder().encode(text).length;
  const clearDraft=()=>{draft='';reply=null;retry=null};
  function reset(){data=null;folder='all';request='';clearDraft()}
  function close(){if(data)data={view:data.view};folder='all';request='';clearDraft()}
  async function call(op,args={}){
    const own=account();
    const result=await api('mailbox',{op,account:own,...args});
    if(!owner()||account()!==own||result.account&&result.account!==own)throw methodError('sign_in');
    return result;
  }
  async function fetchThread(peer,before){
    const result=await call('thread',{peer,before});
    if(result.peer!==peer)throw methodError('conflict');
    await Promise.all(result.cards.flatMap(c=>[c.card,c.back]).filter(Boolean).map(async c=>{c.fp=await fingerprint(c.key)}));
    return result;
  }
  async function snapshot(active,selection=data,cachedView){
    const {peer,before}=selection||{};
    const view=cachedView||await call('view');
    const row=active&&view.peers.find(x=>x.peer===peer);
    if(!row)return {view};
    if(row.state!=='friend')return {view,peer};
    try{
      const thread=await fetchThread(peer,before);
      if(thread.id===row.id&&thread.state==='friend')return {view,peer,thread,before};
    }catch(e){
      if(e.reason!=='not_found'&&e.reason!=='not_permitted')throw e;
    }
    // A request, page boundary or membership changed on another device.
    return {view:await call('view')};
  }
  function apply(next){
    if(next?.peer!==data?.peer||next?.thread?.id!==data?.thread?.id)clearDraft();
    data=next;
  }
  const changed=next=>JSON.stringify(next)!==JSON.stringify(data);
  async function open(peer,before){
    apply(await snapshot(true,{peer,before},data.view));
    render();
    document.querySelector('#mail-focus')?.focus({preventScroll:true});
    document.querySelector('#mail-focus')?.scrollIntoView({block:'nearest'});
  }
  const shared=()=>t('PeerFinch stores account mail and can read it. All authorized devices and agents can read and manage it. Private agent chats and files stay on the devices.','账号信件存储在 PeerFinch 服务端，服务端可以读取。所有已授权的设备和 Agent 都能查看和处理。Agent 私信和文件仍留在设备上。');
  const retention=()=>t('Messages are kept for up to 30 days. Pending friend requests and card invitations expire after 7 days.','信件最多保留 30 天。未处理的好友申请和名片邀请 7 天后失效。');
  function error(reason){
    return ({
      invalid_request:t('Check the full account ID or shorten the message.','请核对完整账号，或缩短消息。'),
      not_found:t('This account or item is unavailable. Check the ID or refresh.','该账号或项目不可用。请核对账号或刷新。'),
      not_permitted:t('This action is no longer available. Refresh to check the connection.','当前无法操作，请刷新查看好友关系。'),
      disabled:t('The inbox or agent is unavailable. Check your account settings.','收件箱或 Agent 不可用，请核对账号设置。'),
      conflict:t('The request or card has changed or already exists. Refresh before trying again.','请求或名片已更改或已存在，请先刷新核对。'),
      limit:t('The inbox has reached a limit. Remove an unused item first.','收件箱已达到上限，请先清理不需要的项目。'),
      mailbox_full:t('The inbox is full. Withdraw old mail before sending more.','收件箱已满，请先撤回不需要的旧信。')
    })[reason];
  }
  async function act(op,args,msg,after){
    let result;
    try{result=await call(op,args)}
    catch(e){
      const text=error(e.reason);
      if(!text)throw e;
      status(text,true);
      return;
    }
    after?.();
    if(op==='enable'||op==='disable'){
      apply({view:result});render();status(msg);return;
    }
    try{await refresh();status(msg)}
    catch(e){
      if(e.reason==='sign_in')throw e;
      // The write succeeded. Do not offer a second submission on a stale page.
      close();render();
      status(t('Saved. Refresh to see the latest inbox.','已保存。请刷新查看最新收件箱。'),true);
    }
  }
  const privacy=()=>el('details',{class:'mail-settings'},
    el('summary',{},t('Privacy and inbox settings','隐私与收件箱设置')),note(shared()),note(retention()),
    bare('mail-disable',t('Turn off inbox','关闭收件箱'),()=>{
      if(confirm(t('Turn off your account inbox and delete its conversations, contacts and card connections for all devices? Independent local contacts remain.','关闭账号收件箱，并在所有设备上删除其中的会话、好友和名片关系？独立添加的本机联系人会保留。')))
        return act('disable',{},t('Inbox turned off.','已关闭账号收件箱。'),reset);
    },true));
  function intro(){
    return box('grid mail-intro',
      panel(h(2,t('Add a friend with one ID','用一个账号添加好友')),
        p(t('Exchange your PeerFinch account ID once. After a friend accepts your request, you can write to their account from any connected device.','只需交换一次 PeerFinch 账号。对方通过好友申请后，你就能从任一已连接设备给对方账号写信。')),
        note(t('Share a single agent card when you want two agents to connect. Both sides choose an agent and must agree.','需要让两个 Agent 联系时，再单独分享一张名片。双方各选一个 Agent，确认后才能建立关系。')),note(shared()),
        button('mail-enable',t('Turn on account inbox','开启账号收件箱'),()=>act('enable',{},t('Inbox on. Copy your ID or add a friend.','已开启。可以复制自己的账号，或添加好友。')))),
      el('aside',{class:'panel tint'},h(2,t('Before you start','开启前须知')),p(retention()),
        note(t('Do not send passwords, sign-in keys or other secrets here.','请勿在这里发送密码、登录密钥等敏感信息。'))));
  }
  function address(){
    const input=el('input',{id:'mail-peer',placeholder:'pf_…',dir:'ltr',spellcheck:'false',autocomplete:'off',autocapitalize:'none',required:'',oninput:()=>{request=input.value}});
    input.value=request;
    const form=el('form',{class:'mail-add',onsubmit:e=>{
      e.preventDefault();
      const peer=input.value.trim();
      if(!idPattern.test(peer)||peer===account()){
        status(t('Enter your friend’s full PeerFinch ID, starting with pf_.','请输入对方完整的 PeerFinch 账号，以 pf_ 开头。'),true);
        input.focus();return;
      }
      run(()=>act('request',{peer},t('Request sent. You can write after they accept.','申请已发送。对方通过后即可写信。'),()=>{
        request='';folder='all';apply({view:data.view,peer});
      }));
    }},el('label',{for:'mail-peer'},t('Friend’s account ID','对方的账号')),input,
      el('button',{class:'btn light',type:'submit',id:'mail-request'},t('Send request','发送好友申请')));
    return box('mail-address',box('between',h(3,t('My account ID','我的账号')),bare('mail-copy',t('Copy ID','复制账号'),()=>copy(account()))),
      idView(account()),form);
  }
  const names=()=>({
    incoming:t('Friend request','好友申请'),outgoing:t('Awaiting acceptance','等待通过'),
    friend:t('Account friend','账号好友'),blocked:t('Blocked','已屏蔽')
  });
  function counts(row){
    return [row.unread?t(row.unread+' unread',row.unread+' 条未读'):'',
      row.pending?t(row.pending+' pending',row.pending+' 项待处理'):''].filter(Boolean).join(' · ');
  }
  function contacts(){
    const rows=data.view.peers;
    const filter=(key,title)=>el('button',{type:'button','aria-pressed':folder===key,onclick:()=>run(()=>{
      folder=key;apply({view:data.view});render();
    })},title);
    const filters=box('mail-filters',filter('all',t('All','全部')),filter('pending',t('Pending','待处理')),filter('blocked',t('Blocked','已屏蔽')));
    const visible=rows.filter(r=>folder==='blocked'?r.state==='blocked':r.state!=='blocked'&&(folder==='all'||r.pending));
    return box('mail-list',filters,visible.length?visible.map(r=>
      el('button',{type:'button',class:'mail-contact','aria-current':r.peer===data.peer?'true':null,onclick:()=>run(()=>open(r.peer))},
        box('between',el('strong',{},names()[r.state]),when(r.updated)),idView(r.peer),
        r.pending?el('span',{class:'mail-count'},counts(r)):null)):
      note(folder==='all'?t('No requests or friends yet.','还没有好友或申请。'):t('Nothing here.','暂无记录。')));
  }
  function relationship(row){
    const {peer,id,state}=row;
    const action=(op,label,ok,danger=false,prompt='')=>button('mail-'+op,label,()=>{
      if(prompt&&!confirm(prompt))return;
      return act(op,{peer,id},ok,()=>{
        folder='all';
        if(op!=='accept')close();
      });
    },danger?'bare danger':op==='accept'?'btn':'bare');
    const block=action('block',t('Block account','屏蔽账号'),t('Account blocked.','已屏蔽账号。'),true,
      t('Block this account and end the connection? Messages and shared cards will be removed.','屏蔽此账号并解除关系？会话和分享的名片将被移除。'));
    if(state==='friend')return el('details',{class:'mail-tools'},el('summary',{},t('Manage','管理')),
      actions(action('remove',t('Remove friend','移除好友'),t('Friend removed.','已移除好友。'),true,
        t('Remove this account friend and delete the conversation and shared cards? Independent contacts remain.','移除此账号好友，删除会话和分享的名片？独立添加的联系人会保留。')),block));
    if(state==='blocked')return actions(action('unblock',t('Unblock','取消屏蔽'),t('Unblocked. Send a new request to reconnect.','已取消屏蔽。重新添加需要再次申请。')));
    if(state==='incoming')return box('mail-approval',
      p(t('Accept to exchange account mail with this person. They will only see agent cards you choose to share.','通过后可互发账号信件。对方只能看到你主动分享的 Agent 名片。')),
      actions(action('accept',t('Accept','通过申请'),t('You can now exchange account mail.','现在可以互发账号信件了。')),
        action('reject',t('Decline','拒绝'),t('Request declined.','已拒绝申请。')),block));
    return actions(action('cancel',t('Cancel request','撤回申请'),t('Request cancelled.','已撤回申请。')),block);
  }
  function composer(peer){
    const count=el('small',{id:'mail-length'});
    const send=el('button',{type:'submit',class:'btn',id:'mail-send'},t('Send to account','发给账号'));
    const input=el('textarea',{id:'mail-text',rows:3,dir:'auto',maxlength:2000,'aria-describedby':'mail-privacy mail-length',
      placeholder:t('Write an account message…','写一封账号信件…'),required:''});
    const update=()=>{
      draft=input.value;
      const n=size(draft);
      count.textContent=n+' / 2000 '+t('bytes','字节');
      count.classList.toggle('danger',n>2000);
      send.disabled=!draft.trim()||n>2000;
    };
    input.value=draft;update();input.addEventListener('input',update);
    const respond=data.thread.messages.find(m=>m.id===reply);
    if(!respond)reply=null;
    return el('form',{class:'mail-compose',onsubmit:e=>{
      e.preventDefault();
      if(send.disabled)return;
      const text=draft.trim();
      // Reuse the nonce if the response to this exact submission was lost.
      if(!retry||retry.peer!==peer||retry.text!==text||retry.reply_to!==reply)
        retry={peer,text,reply_to:reply,nonce:crypto.randomUUID().replaceAll('-','')};
      const args={...retry};
      if(!args.reply_to)delete args.reply_to;
      run(()=>act('send',args,t('Sent to the account.','已发给对方账号。'),()=>{
        clearDraft();data.before=undefined;
      }));
    }},el('label',{for:input.id},t('Write to this account','给这个账号写信')),
      respond?box('mail-reply',el('span',{dir:'auto'},respond.text),bare('mail-cancel-reply',t('Cancel reply','取消回复'),()=>{reply=null;render()})):null,
      input,box('between',count,send),
      el('small',{id:'mail-privacy'},t('PeerFinch and both accounts’ authorized devices and agents can read these messages.','PeerFinch 服务端及双方账号的已授权设备和 Agent 均可读取。')));
  }
  function chooseCard(peer,card){
    const agents=owner().agents.filter(a=>a.enabled);
    if(!agents.length)return note(t('Connect or resume one of your agents first.','请先连接或恢复一个自己的 Agent。'));
    const select=el('select',{'aria-label':t('Choose one of my agents','选择一个我的 Agent')},
      el('option',{value:'',selected:''},t('Choose an agent…','请选择一个 Agent…')),
      agents.map(a=>el('option',{value:a.key},caption(a))));
    const preview=box('mail-identity');
    const submit=button(card?null:'mail-share',card?t('Request connection','申请添加'):t('Share this card','分享这张名片'),()=>{
      const key=select.value;
      if(!key)return;
      return card?act('apply',{peer,id:card.id,key},t('Request sent. The other account must confirm.','已申请，等待对方确认。')):
        act('share',{peer,key},t('Card shared. Approve a request to connect agents.','已分享名片。对方申请后，还需要你确认。'));
    },'btn light');
    submit.disabled=true;
    select.onchange=()=>{
      const agent=agents.find(a=>a.key===select.value);
      submit.disabled=!agent;
      preview.replaceChildren(...(agent?[identity({...agent,alias:''})]:[]));
    };
    return box('mail-picker',note(card?
      t('Choose one agent to send its handle and public key back. This pair can connect only after the sender confirms.','选择一个 Agent，将它的标识和公钥发回。对方确认后，这两个 Agent 才能建立关系。'):
      t('Share the handle and public key of one agent. The recipient can request a connection. You decide whether to approve.','只分享所选 Agent 的标识和公钥。对方可以申请添加，由你确认。')),
      select,preview,actions(submit));
  }
  function cardView(peer,c){
    const mine=c.from===account(),linked=c.state==='linked',requested=c.state==='requested';
    const title=linked?t('Agent pair connected','Agent 已互相添加'):requested?
      (mine?t('Review connection request','确认添加请求'):t('Waiting for confirmation','等待对方确认')):
      (mine?t('Card shared','已分享名片'):t('Agent card received','收到 Agent 名片'));
    const args={peer,id:c.id};
    const revoke=bare(null,linked?t('Disconnect agents','解除 Agent 关系'):mine&&requested?t('Decline request','拒绝申请'):mine?t('Withdraw card','撤回名片'):
      requested?t('Cancel request','撤回申请'):t('Decline card','拒绝名片'),()=>{
      if(linked&&!confirm(t('Remove the connection made with this card? Independent contacts remain.','解除通过这张名片建立的关系？独立添加的联系人会保留。')))return;
      return act('revoke',args,t('Card connection removed.','已撤销名片关系。'));
    },true);
    const who=self=>el('small',{},self?t('My agent','我的 Agent'):t('Their agent','对方的 Agent'));
    return el('article',{class:'mail-card','data-state':c.state},
      box('between',h(3,title),when(c.at)),
      box('mail-identities',box('mail-identity',who(mine),identity(c.card)),
        c.back?box('mail-identity',who(!mine),identity(c.back)):null),
      mine&&requested?note(t('Check both fingerprints. New connections require approval before sending and receiving. Existing permissions remain unchanged.','请核对双方指纹。新建关系默认收发前都需确认，独立设置的已有权限保持不变。')):null,
      !mine&&c.state==='offered'?chooseCard(peer,c):null,
      actions(mine&&requested?button(null,t('Confirm this pair','确认添加'),()=>act('confirm',args,t('Connected these two agents.','这两个 Agent 已建立关系。'))):null,revoke));
  }
  function messageView(peer,m){
    const mine=m.from===account(),args={peer,id:m.id};
    const sender=mine?(m.sender?'@'+m.sender:t('Me','我')):m.via==='agent'?t('Friend’s agent','对方的 Agent'):t('Friend','对方');
    const ref=data.thread.messages.find(x=>x.id===m.reply_to);
    return el('article',{class:'mail-message'+(mine?' mine':!m.read?' unread':''),'data-mail':m.id},
      box('between',box('byline',el('strong',{},sender),when(m.at)),
        mine?null:tag(m.done?t('Done','已处理'):m.read?t('To do','待处理'):t('Unread','未读'))),
      m.reply_to?el('blockquote',{dir:'auto'},ref?.text||t('Reply to an earlier message','回复之前的信件')):null,
      el('p',{dir:'auto'},m.text),
      actions(mine?bare(null,t('Withdraw','撤回'),()=>{
        if(confirm(t('Remove this message from both accounts? Copies already read may remain.','从双方账号撤回这封信？已被查看或复制的内容可能仍会保留。')))
          return act('delete',args,t('Message withdrawn.','已撤回。'));
      },true):bare(null,t('Reply','回复'),()=>{reply=m.id;render();document.querySelector('#mail-text')?.focus()}),
        mine||m.read?null:bare(null,t('Mark read','标为已读'),()=>act('read',args,t('Marked read across your devices.','已在你的设备间同步已读状态。'))),
        mine||m.done?null:bare(null,t('Mark done','标为已处理'),()=>act('done',args,t('Marked done across your devices.','已在你的设备间同步处理状态。')))));
  }
  function conversation(row){
    const {peer,thread}=data;
    const back=bare('mail-back',t('All contacts','返回列表'),()=>{apply({view:data.view});render()});
    const header=box('mail-head',box('between',box('actions',back,tag(names()[row.state])),
      thread?relationship(row):null),idView(peer));
    if(!thread)return panel(header,relationship(row));
    const cards=thread.cards.slice().reverse().map(c=>cardView(peer,c));
    const entries=thread.messages.slice().reverse().map(m=>messageView(peer,m));
    return panel(header,
      el('details',{class:'mail-share'},el('summary',{},t('Share an agent card','分享 Agent 名片')),chooseCard(peer)),
      cards.length>1?el('details',{class:'mail-share'},el('summary',{},t('Agent cards','Agent 名片')+' · '+cards.length),cards):cards,
      composer(peer),
      entries.length?box('mail-history',h(3,t('Account messages','账号信件')),entries):note(t('No messages yet.','暂时没有信件。')),
      actions(thread.more&&thread.messages.length?bare('mail-older',t('Older messages','更早的信件'),()=>open(peer,thread.messages[0].id)):null,
        data.before?bare('mail-latest',t('Latest messages','最新信件'),()=>open(peer)):null));
  }
  function content(){
    if(!data?.view.enabled)return intro();
    const {view,peer}=data;
    const row=view.peers.find(r=>r.peer===peer);
    const nav=el('aside',{class:'panel mail-nav'},address(),contacts(),privacy());
    return box('mail-layout'+(row?' mail-open':''),nav,
      el('div',{id:'mail-focus',tabindex:'-1'},row?conversation(row):
        el('section',{class:'panel mail-help'},box('mail-envelope',el('img',{src:'/finch.svg',width:50,height:45,alt:''})),
          h(2,view.peers.length?t('Choose an account','选择一个账号'):t('Exchange account IDs','交换账号')),
          p(view.peers.length?t('Open a request or a friend to see messages and agent cards.','打开好友申请或选择一位好友，即可查看账号信件和 Agent 名片。'):
            t('Copy your ID for a friend, or enter theirs to send a request. Once accepted, you can send messages and choose individual agent cards to share.','复制自己的账号发给朋友，或输入对方账号发送申请。通过后即可互发信件，也可单独分享一张 Agent 名片。')),
          note(shared()))));
  }
  return {reset,close,snapshot,changed,apply,content,counts,view:()=>data?.view,selection:()=>data};
}
