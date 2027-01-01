// Run with node tests/handoff-goal.mjs /absolute/path/to/peerfinch.
// No account, network, host state or project required. Test IDs only.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, mkdirSync, readdirSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { isAbsolute, join } from 'node:path'

const cli = process.argv[2]
assert(cli && isAbsolute(cli))
const baseline = process.argv[3] === '--baseline'
const home = mkdtempSync(join(tmpdir(), 'decision-'))
const project = join(home, 'project')
const other = join(home, 'other')
const day = 86_400_000
function call(chat, args, body, {cwd = project, reject = false} = {}) {
  const env = {
    HOME: home, USERPROFILE: home, XDG_CONFIG_HOME: join(home, 'config'),
    APPDATA: join(home, 'cfg'), LOCALAPPDATA: home, PATH: join(home, 'empty'),
    SYSTEMROOT: process.env.SYSTEMROOT, WINDIR: process.env.WINDIR, TMPDIR: home, TEMP: home, TMP: home,
    CODEX_THREAD_ID: '00000000-0000-0000-0000-' + String(chat).padStart(12, '0')
  }
  const p = spawnSync(cli, [...args, '--approved'], {
    cwd, env, encoding: 'utf8', input: body ? JSON.stringify(body) : '', timeout: 20000, windowsHide: true
  })
  // Never include raw command arguments, receipts or note contents in a failure.
  assert(!p.error && p.signal === null, 'CLI process failed')
  if (reject) {
    assert(p.status !== 0 && !p.stdout && !!p.stderr, 'expected refusal with no data')
    return
  }
  assert(p.status === 0 && !p.stderr, args[0] + ' ' + args[1] + ' failed')
  let result
  try { result = JSON.parse(p.stdout) } catch { assert.fail('expected JSON') }
  return result
}

function ask(a, b, question, answer, lookup = false) {
  const flags = ['once', 'ask', '--lang', 'en']
  if (lookup) flags.push('--keep-here')
  const invitation = call(a, flags, {text: question})
  assert(invitation.state === 'waiting')
  const review_code = invitation.invitation.match(/PFOQ-[0-9a-f]{32}/)?.[0]
  assert(review_code)
  const read = call(b, ['once','read'], {review_code})
  assert(read.state === 'question' && read.text === question)
  const reply = call(b, ['once','reply'], {answer_code:read.answer_code,text:answer})
  assert(reply.state === 'answered')
  const result = call(a, ['once','result'], {result_code:invitation.result_code})
  assert(result.state === 'answered' && result.text === answer)
}

try {
  mkdirSync(project)
  mkdirSync(other)
  const a=1, b=2, c=3, d=4
  const goal='同款多行扣库存'
  const note = {goal, context:'Only single-line limits are covered.', next:'With 5 in stock, reject 3 plus 3 of one item and leave all 5.'}
  ask(a,b,'Checkout checks stock per line. What might we miss?', 'Try the same item twice, three per line, with five left. Refuse the order without deducting stock.',true)
  assert(call(a,['once','here'],{keyword:'Checkout'}).state === 'answered')
  const save = ['handoff','save','--here']
  const chosen = call(a,save,note)
  assert(chosen.state === 'saved' && chosen.here && chosen.expires-chosen.created === 7*day)
  const otherNote = call(a,save,{...note,goal:goal+'的备选方案'})
  // Original chats stop here. C receives only the approved title.
  call(c,['once','here'],{keyword:'Checkout'},{reject:true})
  const find = ['handoff','here','--goal']
  if (baseline) {
    call(c,find,{goal},{reject:true})
    const all = call(c,['handoff','here'])
    assert(all.choices.length === 2 && all.choices.some(row=>row.code === otherNote.code))
    console.log('Baseline confirmed: C cannot use once lookup. Folder discovery returns both titles and both private selectors.')
  } else {
    assert(call(c,find,{goal},{cwd:other}).state === 'empty')
    assert(call(c,find,{goal:goal.slice(0,-1)}).state === 'empty')
    const found=call(c,find,{goal})
    assert(found.state === 'found' && found.choices.length === 1)
    const [{code}]=found.choices
    assert(code === chosen.code && !JSON.stringify(found).includes(otherNote.code))
    const selected=call(c,['handoff','open',code])
    assert(selected.state === 'open' && selected.here && selected.note.next === note.next)
    // A deliberately tiny local regression fixture. No commands are derived from saved text.
    const stock = {red:5, blue:5}
    const order = [['red',3],['red',3]]
    const old = order.every(([id,qty]) => qty <= stock[id])
    function checkout(lines) {
      const requested = new Map()
      for (const [id,qty] of lines) requested.set(id,(requested.get(id) ?? 0)+qty)
      for (const [id,qty] of requested) {
        if (qty > stock[id]) return {accepted:false, left:{...stock}}
      }
      const left = {...stock}
      for (const [id,qty] of requested) left[id] -= qty
      return {accepted:true, left}
    }
    assert(old)
    assert.deepEqual(checkout(order), {accepted:false,left:{red:5,blue:5}})
    const report=call(c,['handoff','report',code],{
      after:selected.revision ?? 0, done:'Checked grouped quantities.',
      evidence:'The old rule allowed 6 of 5. The updated fixture rejected the order and kept 5.',
      remaining:'Multiple products', next:'Check different item IDs separately.'
    })
    assert(report.state === 'reported' && report.revision === 1 && report.expires === chosen.expires)
    ask(c,d,'Checkout now sums quantities per item. Which order should still pass?', 'Order three of two distinct items with five each. Each item should have two left.')
    assert.deepEqual(checkout([['red',3],['blue',3]]), {accepted:true,left:{red:2,blue:2}})
    const reopened=call(c,['handoff','open',code])
    assert(reopened.revision === 1 && reopened.reports.length === 1)
    assert(call(c,['handoff','forget',code]).state === 'forgotten')
    assert(call(c,find,{goal}).state === 'empty')
    const remaining = call(c,find,{goal:goal+'的备选方案'})
    assert(remaining.choices.length === 1 && remaining.choices[0].code === otherNote.code)
    console.log('PASS: new-chat scoped discovery, local regression, approved report, fresh question, independent deletion.')
  }
  assert(readdirSync(project).length === 0 && readdirSync(other).length === 0)
} finally {
  rmSync(home,{recursive:true,force:true,maxRetries:5,retryDelay:200})
}
