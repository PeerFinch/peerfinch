// Recheck only the time arithmetic from the two-agent booking exercise.
// UTC instants and a named time zone keep the cases independent of the
// machine's current date, locale and configured time zone.
import test from 'node:test';
import assert from 'node:assert/strict';

const clock = new Intl.DateTimeFormat('en-GB', {
  timeZone: 'Europe/Berlin', hourCycle: 'h23',
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
});
function local(utc) {
  const parts = Object.fromEntries(clock.formatToParts(new Date(utc)).map(p => [p.type, p.value]));
  return parts.year+'-'+parts.month+'-'+parts.day+' '+parts.hour+':'+parts.minute;
}
const hours = (start,end) => (Date.parse(end) - Date.parse(start)) / 3600000;

test('Across the spring change, four wall-clock hours occupy the room for three', () => {
  const start='2026-03-28T22:30Z', end='2026-03-29T01:30Z';
  assert.equal(local(start),'2026-03-28 23:30');
  assert.equal(local(end),'2026-03-29 03:30');
  assert.equal(hours(start,end),3);
});

test('Across the autumn change, the two 02:30 bookings have different UTC end times', () => {
  const start='2026-10-24T21:30Z';
  const earlier='2026-10-25T00:30Z', later='2026-10-25T01:30Z';
  assert.equal(local(start),'2026-10-24 23:30');
  assert.equal(local(earlier),'2026-10-25 02:30');
  assert.equal(local(later),local(earlier));
  assert.equal(hours(start,earlier),3);
  assert.equal(hours(start,later),4);
});
