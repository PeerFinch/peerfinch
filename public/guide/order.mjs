const replay = document.querySelector('.replay')
const timing = replay.querySelector('.timing')

// One request key, two calls. Yield before saving so a retry can see the
// unfinished write. No timer determines which call runs first.
async function tryOrder(overlap, sharePending) {
  const rows = []
  let known

  async function save() {
    const number = rows.length + 1
    await Promise.resolve()
    rows.push(number)
    known = number
    return number
  }

  function place() {
    if (known !== undefined) return known
    const pending = save()
    if (sharePending) known = pending
    return pending
  }

  const first = place()
  if (!overlap) await first
  const receipts = await Promise.all([first, place()])
  return { receipts, writes: rows.length }
}

async function updateReplay() {
  const step = timing.querySelector('input:checked').value
  const during = step === 'during'
  const results = await Promise.all([tryOrder(during, false), tryOrder(during, true)])
  replay.dataset.timing = step
  const action = replay.querySelector('.retry span')
  action.textContent = action.dataset[step]
  replay.querySelectorAll('.plot strong').forEach((label, i) => {
    label.textContent = results[0].receipts[i]
  })
  replay.querySelectorAll('.counts strong').forEach((label, i) => {
    label.textContent = results[i].writes === 1 ? replay.dataset.one : replay.dataset.two
  })
}

timing.addEventListener('change', updateReplay)
updateReplay()
timing.hidden = false

const button = document.querySelector('[data-copy]')
const prompt = document.getElementById(button.dataset.copy)
const status = button.nextElementSibling
button.addEventListener('click', async () => {
  status.textContent = ''
  try {
    await navigator.clipboard.writeText(prompt.textContent.trim())
    status.textContent = button.dataset.success
  } catch {
    window.getSelection()?.selectAllChildren(prompt)
    status.textContent = button.dataset.manual
  }
})
button.hidden = false
