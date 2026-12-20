// USD minor units. A decimal GB always means one billion delivered file bytes.
// Payments use whole cents. Round ceilings down on aggregate usage, never per packet.
export const GB = 1_000_000_000;
export const MINIMUM_USD = 70;
export const MAX_FILE = 300 * GB;
export const MAX_CUSTOMERS = 500;
export const MAX_CENTS = 100_000; // small private pilot, per sender per UTC month
export const cents = (n, max = MAX_CENTS) => Number.isSafeInteger(n) && n >= 0 && n <= max;
export const month = ms => new Date(ms).toISOString().slice(0, 7);
export const validMonth = m => typeof m === 'string' && /^20\d\d-(0[1-9]|1[0-2])$/.test(m);
const floorRatio = (a, b, d) => Number(BigInt(a) * BigInt(b) / BigInt(d));

export function ceiling(bytes, rate) {
  if (!Number.isSafeInteger(bytes) || bytes < 0 || !cents(rate, 1000) || !rate) throw Error('invalid_usage');
  return floorRatio(bytes, rate, GB);
}

// Conservative for admission. Do not reserve a rounded cent on each tiny file.
// The exact fraction carries forward within the month.
export function admits(bytes, rate, cap) {
  return cents(cap) && cap > 0 && Number.isSafeInteger(bytes) && bytes > 0 &&
    cents(rate, 1000) && rate > 0 && BigInt(bytes) * BigInt(rate) <= BigInt(cap) * BigInt(GB);
}

// Cost is documented monthly spend, in cents, excluding the percentage and
// per-payment fees below. No hypothetical usage or projected sales feed this.
export function settle(usage, cost, feeBps, fixed) {
  if (!cents(cost, 1_000_000_000) || !cents(feeBps, 9999) || !cents(fixed, 1000) ||
      usage.length > MAX_CUSTOMERS) throw Error('invalid_close');
  const ids = new Set();
  const rows = usage.map(({account,bytes,rate}) => {
    if (ids.has(account)) throw Error('duplicate_account');
    ids.add(account);
    const cap = ceiling(bytes,rate);
    if (cap > MAX_CENTS) throw Error('unbounded_invoice');
    return {account,bytes,rate,cap};
  });
  const sum = (list,k) => list.reduce((s,r)=>s+r[k],0);
  const eligible = rows.filter(r=>r.cap >= MINIMUM_USD);
  const max = sum(eligible,'cap');
  const volume = sum(eligible,'bytes');
  // Include every potential fixed fee. Final cash receipts may be lower if a
  // small balance is waived. Report that shortfall, never recover it by surprise.
  const floor = Math.ceil((cost+eligible.length*fixed)*10000/(10000-feeBps));
  const increment = Math.min(Math.floor(Math.max(0,max-floor)/10),ceiling(volume,1));
  const total = Math.min(max, floor+increment);
  for (const r of rows) {
    const share = max && r.cap >= MINIMUM_USD ? floorRatio(total,r.cap,max) : 0;
    r.amount = share >= MINIMUM_USD ? share : 0;
    r.discount = r.cap - r.amount;
  }
  const gross = sum(rows,'amount');
  const fees = rows.reduce((s,r)=>s+(r.amount ? fixed+Math.ceil(r.amount*feeBps/10000) : 0),0);
  return {cost,feeBps,fixed,volume,maximum:sum(rows,'cap'),floor,gross,fees,
    netAfterCosts:gross-fees-cost,rows};
}
