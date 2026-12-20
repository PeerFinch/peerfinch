// One pack is a quantity of this service. Only purchase prices use money.
// All delivery accounting uses exact decimal bytes, including sub-GB files.
export const GB = 1_000_000_000;
export const MAX_FILE = 300 * GB;
export const PRICE_VERSION = 'packs-1';
export const PACKS = Object.freeze([3,10,100,300].map(gb=>Object.freeze({
  sku:'relay-'+gb, bytes:gb*GB, gb, amount:gb*38, currency:'USD', version:PRICE_VERSION
})));
export function findPack(sku) {
  return PACKS.find(p=>p.sku===sku);
}
export const validBytes = n => Number.isSafeInteger(n) && n>0 && n<=MAX_FILE;
export const month = ms => new Date(ms).toISOString().slice(0,7);
export const validMonth = m => typeof m==='string' && /^20\d\d-(0[1-9]|1[0-2])$/.test(m);
// Refunds remove service in proportion to the adjusted purchase price.
// Round in the customer's favor. Never turn past usage into a bill.
export function retainedBytes(bytes, amount, refunded) {
  if (!validBytes(bytes) || !Number.isSafeInteger(amount) || amount<1 ||
      !Number.isSafeInteger(refunded) || refunded<0 || refunded>amount) throw Error('invalid_adjustment');
  return bytes - Number(BigInt(bytes)*BigInt(refunded)/BigInt(amount));
}
export function balance(issued,spent,held) {
  if (![issued,spent,held,spent+held].every(n=>Number.isSafeInteger(n)&&n>=0)) throw Error('invalid_balance');
  return {issued,spent,held,available:Math.max(0,issued-spent-held)};
}
