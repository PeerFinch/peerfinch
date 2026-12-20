const el=id=>document.getElementById(id);
const show=text=>{el('feedback').textContent=text};
const zh=document.documentElement.lang==='zh-Hans';
const post=async(path,body)=>{
  const res=await fetch('/api/'+path,{method:'POST',credentials:path.startsWith('account/')?'same-origin':'omit',cache:'no-store',redirect:'error',
    headers:{'Content-Type':'application/json'},body:JSON.stringify(body),signal:AbortSignal.timeout(12000)});
  if(!res.ok)throw Error('Request unavailable');
  return res.json();
};
const form=el('contact');
if(form)form.addEventListener('submit',async event=>{
  event.preventDefault();
  if(form.querySelector('button').disabled)return;
  const data=new FormData(form);
  form.querySelector('button').disabled=true;
  try{
    const {ticket}=await post('support/request',{email:data.get('email').trim(),topic:data.get('topic'),
      invoice:data.get('invoice').trim(),consent:data.has('consent')});
    if(!/^[a-f0-9]{32}$/.test(ticket))throw Error('Missing reference');
    form.reset();form.hidden=true;
    show((zh?'请求已记录，编号为 ':'Request saved. Your reference is ')+ticket);
  }catch{
    form.querySelector('button').disabled=false;
    show(zh?'未能确认请求。请稍后重试。':'We could not confirm your request. Try again later.');
  }
});

async function checkout(){
  const params=new URLSearchParams(location.search);
  const tx=params.get('_ptxn');
  if(!tx)return;
  if(params.size!==1 || !/^txn_[a-z0-9]{26}$/.test(tx) || location.hash) {
    show('Invalid link. Open a fresh link from your account.');return;
  }
  const button=el('retry');
  let final=false;
  const status=async()=>{
    const order=await post('account/packs/checkout',{tx});
    if(order.currency!=='USD'||!Number.isSafeInteger(order.amount)||order.amount<1||
      !Number.isSafeInteger(order.bytes)||order.bytes<1||!/^[a-f0-9]{32}$/.test(order.id))throw Error('Invalid order');
    el('amount').textContent=(order.bytes/1e9)+' GB · USD '+(order.amount/100).toFixed(2);
    if(order.state!=='checkout'){
      final=true;
      button.hidden=true;
      show(order.state==='paid'?'Payment verified. Check your relay data in your account.':
        'This payment is unavailable or under review. Please contact support.');
    }
    return order;
  };
  const checkAgain=async()=>{
    if(final||button.disabled)return;
    button.disabled=true;
    try{
      await post('account/packs/check',{id:order.id});
      await status();
      if(!final)show('Payment has not been verified. If you submitted payment, do not pay again. Check back shortly.');
    }catch{show('Verification is unavailable. Check your billing status before trying again.')}
    finally{button.disabled=false}
  };
  show('Checking the order in your account…');
  const order=await status();
  if(final)return;
  if(!/^live_[A-Za-z0-9_-]{20,}$/.test(order.clientToken||''))throw Error('No production checkout');
  button.onclick=checkAgain;
  show('Review this one-time data pack in Paddle Checkout before paying.');
  await new Promise((resolve,reject)=>{
    const script=document.createElement('script');
    script.src='https://cdn.paddle.com/paddle/v2/paddle.js';
    script.referrerPolicy='no-referrer';script.onload=resolve;script.onerror=reject;
    document.head.append(script);
  });
  // Paddle opens the transaction referenced in _ptxn once on initialization.
  // A browser callback is only a reason to check the server, never proof of payment.
  let polling=false;
  window.Paddle.Initialize({token:order.clientToken,
    checkout:{settings:{displayMode:'overlay',allowDiscountRemoval:false,showAddDiscounts:false}},
    eventCallback:event=>{
      if(event.name==='checkout.completed' && !polling){
        polling=true;
        show('Waiting for server verification. Please do not pay twice.');
        (async()=>{
          for(const delay of [900,2200,4800,8000,14000]){
            await new Promise(done=>setTimeout(done,delay));
            if(final)break;
            await checkAgain();
          }
        })();
      }else if(event.name==='checkout.closed' && !final)checkAgain();
    }});
  button.hidden=final;
}
if(el('amount'))checkout().catch(()=>show('Checkout could not be verified. Sign in to the account that started this order or contact support.'));
