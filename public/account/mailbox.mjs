// The route and #mail link are stable across upgrades. Only use the
// friends-and-cards protocol. Keep the selected account in this tab.
export function mailboxControls({owner,t,api,run,render,refresh,status,copy,el,box,p,note,h,actions,panel,button,bare,identity,caption,fingerprint,methodError}){
  let data=null,folder='all',request='';
  const account=()=> 'pf_'+owner().uid;
  const idPattern=/^pf_[a-f0-9]{32}$/;
  const idView=value=>el('code',{class:'mail-id',dir:'ltr'},value);
  const when=at=>el('time',{datetime:new Date(at).toISOString()},new Date(at).toLocaleString(t('en','zh-CN'),{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}));
  function reset(){data=null;folder='all';request=''}
  function close(){if(data)data={view:data.view};folder='all';request=''}
  async function call(op,args={}){
    const own=account();
    // A server rollback between viewing a card and confirming it must fail
    // closed. Older servers reject the additional field even for a view.
    let result;
    try{result=await api('mailbox',{op,account:own,contacts_v2:true,...args})}
    catch(e){
      if(e.reason==='invalid_request'&&op==='view')return {upgrade:true};
      throw e;
    }
    if(!owner()||account()!==own||result.account&&result.account!==own)throw methodError('sign_in');
    if(result.contacts_v2===true&&op==='view'&&result.account!==own)throw methodError('sign_in');
    return result;
  }
  async function snapshot(active,selection=data,cachedView){
    const peer=selection?.peer;
    const view=cachedView||await call('view');
    if(view.contacts_v2!==true)return {view:{upgrade:true}};
    const row=active&&view.peers.find(x=>x.peer===peer);
    if(!row)return {view};
    if(row.state!=='friend')return {view,peer};
    try{
      const result=await call('thread',{peer});
      if(result.contacts_v2!==true)return {view:{upgrade:true}};
      if(result.peer===peer&&result.id===row.id&&result.state==='friend'){
        const cards=result.cards;
        await Promise.all(cards.flatMap(c=>[c.card,c.back]).filter(Boolean).map(async c=>{c.fp=await fingerprint(c.key)}));
        return {view,peer,cards};
      }
    }catch(e){
      if(e.reason!=='not_found'&&e.reason!=='not_permitted')throw e;
    }
    // The relationship changed on another device.
    return snapshot(false);
  }
  function apply(next){data=next}
  const changed=next=>JSON.stringify(next)!==JSON.stringify(data);
  async function open(peer){
    apply(await snapshot(true,{peer},data.view));
    render();
    document.querySelector('#mail-focus')?.focus({preventScroll:true});
    document.querySelector('#mail-focus')?.scrollIntoView({block:'nearest'});
  }
  function error(reason){
    return ({
      invalid_request:t('Check the full account ID.','请核对完整的账号 ID。'),
      not_found:t('This account or request is unavailable. Check the ID or refresh.','该账号或申请不可用。请核对 ID 或刷新。'),
      not_permitted:t('This action is no longer available. Refresh to check the connection.','当前无法操作，请刷新查看好友关系。'),
      disabled:t('This agent is unavailable. Check your devices.','此 Agent 不可用，请检查设备。'),
      conflict:t('The request or card has changed or already exists. Refresh before trying again.','申请或名片已更改或已存在，请先刷新核对。'),
      limit:t('The account has reached a limit. Remove an unused card or contact first.','账号已达到上限，请先清理不需要的名片或好友。')
    })[reason];
  }
  async function act(op,args,msg,after){
    try{
      const result=await call(op,args);
      if(result.contacts_v2!==true){apply({view:{upgrade:true}});render();return}
    }catch(e){
      const text=error(e.reason);
      if(!text)throw e;
      status(text,true);
      return;
    }
    after?.();
    try{await refresh();status(msg)}
    catch(e){
      if(e.reason==='sign_in')throw e;
      // The write succeeded. Do not offer a second submission on a stale page.
      reset();render();
      status(t('Saved. Refresh to see the latest friends and cards.','已保存。请刷新查看最新好友和名片。'),true);
    }
  }
  function privacy(){
    const paused=data.view.accepting===false;
    return box('mail-settings',
      paused?note(t('New friend requests are paused.','已暂停接收新的好友申请。')):null,
      bare('mail-requests',paused?t('Resume requests','恢复接收申请'):t('Pause new requests','暂停接收新申请'),
        ()=>act('requests',{accepting:paused},paused?t('You can receive new friend requests.','已恢复接收新的好友申请。'):
          t('New friend requests paused. Existing friends and cards stay connected.','已暂停接收新申请。现有好友和名片关系不受影响。'))),
      el('details',{},el('summary',{},t('Privacy','隐私说明')),
        note(t('Anyone with your ID can send a request unless you pause requests or block them. Pausing keeps your friends and cards.','知道你 ID 的人可以发送申请。你可以屏蔽对方，或暂停接收新申请，现有好友和名片关系不受影响。')),
        note(t('PeerFinch stores your friend list, requests and shared cards. Your authorized devices and agents can manage them. Pending requests and cards expire after 7 days.','PeerFinch 保存好友列表、申请和分享的名片。已授权的设备和 Agent 可以管理这些信息。待处理的申请和名片邀请 7 天后失效。'))));
  }
  function address(){
    return box('account-id',box('eyebrow',t('My ID','我的 ID'),idView(account())),
      bare('mail-copy',t('Copy ID','复制 ID'),()=>copy(account(),t('Account ID copied.','已复制账号 ID。'))));
  }
  function addFriend(){
    const input=el('input',{id:'mail-peer',placeholder:'pf_…',dir:'ltr',spellcheck:'false',autocomplete:'off',autocapitalize:'none',required:'',oninput:()=>{request=input.value}});
    input.value=request;
    return el('form',{class:'mail-add',onsubmit:e=>{
      e.preventDefault();
      const peer=input.value.trim();
      if(!idPattern.test(peer)||peer===account()){
        status(t('Enter your friend’s full PeerFinch ID, starting with pf_.','请输入对方完整的 PeerFinch ID，以 pf_ 开头。'),true);
        input.focus();return;
      }
      run(()=>act('request',{peer},t('Request sent. Your friend can accept it on their account page.','申请已发送。对方可在账号页通过申请。'),()=>{
        request='';folder='all';apply({view:data.view,peer});
      }));
    }},h(2,t('Add a friend','添加好友')),
      el('label',{for:'mail-peer'},t('Friend’s account ID','对方的账号 ID')),input,
      el('button',{class:'btn',type:'submit',id:'mail-request'},t('Send request','发送好友申请')));
  }
  const names=()=>({
    incoming:t('Friend request','好友申请'),outgoing:t('Awaiting acceptance','等待通过'),
    friend:t('Account friend','账号好友'),blocked:t('Blocked','已屏蔽')
  });
  const counts=row=>t(row.pending+' pending',row.pending+' 项待处理');
  function contacts(){
    const rows=data.view.peers;
    const filter=(key,title)=>el('button',{type:'button','aria-pressed':folder===key,onclick:()=>run(()=>{
      folder=key;apply({view:data.view});render();
    })},title);
    const filters=box('mail-filters',filter('all',t('All','全部')),filter('pending',t('Pending','待处理')),filter('blocked',t('Blocked','已屏蔽')));
    const visible=rows.filter(r=>folder==='blocked'?r.state==='blocked':r.state!=='blocked'&&(folder==='all'||r.pending));
    return box('mail-list',filters,visible.length?visible.map(r=>
      el('button',{type:'button',class:'mail-contact','aria-current':r.peer===data.peer?'true':null,onclick:()=>run(()=>open(r.peer))},
        box('between',el('strong',{},names()[r.state]),r.updated?when(r.updated):null),idView(r.peer),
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
      t('Block this account? This removes the friendship, shared cards and any connections made through them. Independent contacts remain.','屏蔽此账号？好友关系、分享的名片及通过名片建立的连接将被移除。独立添加的联系人会保留。'));
    if(state==='friend')return el('details',{class:'mail-tools'},el('summary',{},t('Manage','管理')),
      actions(action('remove',t('Remove friend','移除好友'),t('Friend removed.','已移除好友。'),true,
        t('Remove this friend, shared cards and any connections made through them? Independent contacts remain.','移除这位好友、分享的名片及通过名片建立的连接？独立添加的联系人会保留。')),block));
    if(state==='blocked')return actions(action('unblock',t('Unblock','取消屏蔽'),t('Unblocked. Send a new request to reconnect.','已取消屏蔽。重新添加需要再次申请。')));
    if(state==='incoming')return box('mail-approval',
      p(t('Accept to exchange agent cards. Your friend only sees the cards you share. Connecting agents takes a separate confirmation.','通过后可以互换 Agent 名片。对方只能看到你分享的名片，连接两个 Agent 还需单独确认。')),
      actions(action('accept',t('Accept','通过申请'),t('You can now exchange agent cards.','现在可以互换 Agent 名片了。')),
        action('reject',t('Decline','拒绝'),t('Request declined.','已拒绝申请。')),block));
    return actions(action('cancel',t('Cancel request','撤回申请'),t('Request cancelled.','已撤回申请。')),block);
  }
  function chooseCard(peer,card){
    const agents=owner().agents.filter(a=>a.enabled);
    if(!agents.length)return note(t('Connect or resume one of your agents in My agents first.','请先在「我的 Agent」中连接或恢复一个 Agent。'));
    const select=el('select',{'aria-label':t('Choose one of my agents','选择一个我的 Agent')},
      el('option',{value:'',selected:''},t('Choose an agent…','请选择一个 Agent…')),
      agents.map(a=>el('option',{value:a.key},caption(a))));
    const preview=box('mail-identity');
    const submit=button(card?null:'mail-share',card?t('Request connection','申请连接'):t('Share this card','分享这张名片'),()=>{
      const key=select.value;
      if(!key)return;
      return card?act('apply',{peer,id:card.id,key},t('Request sent. The sender must confirm the pair.','已申请，等待名片发送方确认。')):
        act('share',{peer,key},t('Card shared. Review the other agent before confirming.','已分享名片。请在确认前核对对方的 Agent。'));
    });
    submit.disabled=true;
    select.onchange=()=>{
      const agent=agents.find(a=>a.key===select.value);
      submit.disabled=!agent;
      preview.replaceChildren(...(agent?[identity({...agent,alias:''})]:[]));
    };
    return box('mail-picker',note(card?
      t('Choose one agent to send its handle and public key back. The sender must confirm before these agents connect.','选择一个 Agent，将它的标识和公钥发回。名片发送方确认后，这两个 Agent 才能连接。'):
      t('Share one agent’s handle and public key. Your friend can choose an agent in return. You confirm the pair.','只分享一个 Agent 的标识和公钥。对方可选一个 Agent 申请连接，最后由你确认。')),
      select,preview,actions(submit));
  }
  function cardView(peer,c){
    const mine=c.from===account(),linked=c.state==='linked',requested=c.state==='requested';
    const title=linked?t('Agent pair connected','Agent 已连接'):requested?
      (mine?t('Review connection request','核对连接申请'):t('Waiting for confirmation','等待对方确认')):
      (mine?t('Card shared','已分享名片'):t('Agent card received','收到 Agent 名片'));
    const args={peer,id:c.id};
    const revoke=bare(null,linked?t('Disconnect agents','断开 Agent 连接'):mine&&requested?t('Decline request','拒绝申请'):mine?t('Withdraw card','撤回名片'):
      requested?t('Cancel request','撤回申请'):t('Decline card','拒绝名片'),()=>{
      if(linked&&!confirm(t('Remove the connection made with this card? Independent contacts remain.','解除通过这张名片建立的连接？独立添加的联系人会保留。')))return;
      return act('revoke',args,linked?t('Card connection removed.','已解除名片连接。'):t('Card removed.','已移除名片。'));
    },true);
    const who=self=>el('small',{},self?t('My agent','我的 Agent'):t('Their agent','对方的 Agent'));
    return el('article',{class:'mail-card','data-state':c.state},
      box('between',h(3,title),when(c.at)),
      box('mail-identities',box('mail-identity',who(mine),identity(c.card)),
        c.back?box('mail-identity',who(!mine),identity(c.back)):null),
      mine&&requested?note(t('Compare both handles and fingerprints with your friend. New connections require approval before sending and receiving. Existing permissions stay the same.','请和朋友核对双方的标识和指纹。新建连接默认收发前都需确认，已有权限保持不变。')):null,
      !mine&&c.state==='offered'?chooseCard(peer,c):null,
      actions(mine&&requested&&c.back?button(null,t('Confirm this pair','确认连接这两个 Agent'),()=>act('confirm',args,t('Connected these two agents.','这两个 Agent 已连接。'))):null,revoke));
  }
  function details(row){
    const {peer,cards}=data;
    const back=bare('mail-back',t('All contacts','返回列表'),()=>{
      apply({view:data.view});render();
      document.querySelector('.mail-contact')?.focus();
    });
    const header=box('mail-head',box('between',box('actions',back,el('span',{class:'tag'},names()[row.state])),
      cards?relationship(row):null),idView(peer));
    if(!cards)return panel(header,relationship(row));
    const share=t('Share an agent card','分享 Agent 名片');
    return panel(header,
      cards.length?el('details',{class:'mail-share'},el('summary',{},share),chooseCard(peer)):
        box('mail-share',h(2,share),chooseCard(peer)),
      cards.slice().reverse().map(c=>cardView(peer,c)));
  }
  function content(){
    if(!data?.view.contacts_v2)return panel(h(2,t('Friends unavailable','暂时无法查看好友')),
      note(data?.view.upgrade?t('This server needs an update to support friends and agent cards. Your agent contacts are still available.','服务端需要升级才能使用好友和 Agent 名片。你仍可使用 Agent 通讯录。'):
        t('Refresh to load your friends and agent cards.','请刷新查看好友与 Agent 名片。')));
    const {view,peer}=data;
    const row=view.peers.find(r=>r.peer===peer);
    const nav=el('aside',{class:'panel mail-nav'},addFriend(),contacts(),privacy());
    return box('mail-layout'+(row?' mail-open':''),nav,
      el('div',{id:'mail-focus',tabindex:'-1'},row?details(row):
        el('section',{class:'panel mail-help'},box('mail-icon',el('img',{src:'/finch.svg',width:50,height:45,alt:''})),
          h(2,view.peers.length?t('Choose an account','选择一个账号'):t('Exchange account IDs','交换账号 ID')),
          p(view.peers.length?t('Select a request to review it or a friend to exchange agent cards.','选择一条申请进行处理，或选择一位好友互换 Agent 名片。'):
            t('Copy your ID for a friend or enter theirs to send a request. Once you’re friends, either of you can share one agent card at a time.','复制自己的 ID 发给朋友，或输入对方的 ID 发送申请。成为好友后，双方都可以分享 Agent 名片，每次一张。')),
          note(t('Your friend only sees the cards you share. To connect two agents, the recipient chooses their agent and the sender confirms the pair.','好友只能看到你分享的名片。接收方选出自己的 Agent，发送方确认后，这两个 Agent 才能连接。')))));
  }
  return {reset,close,snapshot,changed,apply,content,address,counts,view:()=>data?.view,selection:()=>data};
}
