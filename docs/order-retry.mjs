// Reproduce two tests suggested by a second agent during a PeerFinch exercise.
// A single in-memory instance, with no network, packages or external writes.
// Run with Node.js 24. A failing assertion means this reproduction has changed.
import assert from 'node:assert/strict'

function original() {
  const known = new Map()
  const rows = []
  async function place(id, sku, commit) {
    const request = id + '/' + sku
    if (known.has(request)) return known.get(request)
    const record = await commit({ id, sku, number: rows.length + 1 })
    rows.push(record)
    known.set(request, record)
    return record
  }
  return {place, rows}
}

function revised() {
  const known = new Map()
  const rows = []
  let nextNumber = 1

  function place(id, sku, commit) {
    const key = JSON.stringify([id, sku])
    if (known.has(key)) return known.get(key)

    // Reserve before committing. A failed attempt can leave a gap.
    const item = { id, sku, number: nextNumber++ }
    // Register the promise before commit runs, even for synchronous callbacks.
    const receipt = Promise.resolve()
      .then(() => commit(item))
      .then(record => {
        rows.push(record)
        return record
      })
      .catch(error => {
        known.delete(key)
        throw error
      })

    known.set(key, receipt)
    return receipt
  }

  return { place, rows }
}

async function serial(make) {
  const shop = make()
  const save = async row => row
  await shop.place('k', 'b', save)
  await shop.place('k', 'b', save)
  assert.equal(shop.rows.length, 1)
  await shop.place('k', 'c', save)
  assert.equal(shop.rows.length, 2)
}

// Launch the second call while the first commit is still waiting. No timer
// controls which call wins. Record actual writes as well as the receipts.
async function overlap(make, secondSKU) {
  const shop = make()
  const started = Promise.withResolvers()
  const gate = Promise.withResolvers()
  const writes = []
  async function commit(row) {
    writes.push(row)
    started.resolve()
    await gate.promise
    return row
  }
  const first = shop.place('k', 'b', commit)
  await started.promise
  const second = shop.place('k', secondSKU, commit)
  gate.resolve()
  const receipts = await Promise.all([first, second])
  assert.deepEqual(receipts.map(x => x.sku), ['b', secondSKU])
  assert.deepEqual(shop.rows, writes)
  return {writes: writes.length, numbers: receipts.map(x => x.number)}
}

for (const make of [original, revised]) {
  await serial(make)
  const same = await overlap(make, 'b')
  const different = await overlap(make, 'c')
  assert.deepEqual(same, {writes: make === original ? 2 : 1, numbers: [1, 1]})
  assert.deepEqual(different, {writes: 2, numbers: make === original ? [1, 1] : [1, 2]})
  console.log(make.name, {serial: 'pass', same, different})
}

const shop = revised()
await assert.rejects(shop.place('k', 'b', () => { throw Error('no write') }), /no write/)
const saved = await shop.place('k', 'b', async row => row)
assert.equal(await shop.place('k', 'b', () => assert.fail('duplicate')), saved)
assert.deepEqual(shop.rows, [saved])
console.log('A failed attempt can be retried. A saved receipt is reused.')
