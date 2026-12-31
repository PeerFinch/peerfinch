const slider = document.querySelector('#mix')
const controls = slider.closest('.controls')
const estimates = document.querySelectorAll('[role="status"] .rate')

// Keep the observed purchase rates on desktop and mobile fixed for each version.
const rates = [[90 / 100, 9 / 100], [19 / 20, 20 / 180]]

function update() {
  const share = slider.valueAsNumber
  slider.setAttribute('aria-valuetext', share + '%')
  estimates.forEach((row, index) => {
    const [desktop, mobile] = rates[index]
    const weighted = (100 - share) * desktop + share * mobile
    const percent = Math.round(weighted * 10) / 10
    row.querySelector('.share').textContent = share + '%'
    row.querySelector('meter').value = percent
    row.querySelector('strong').textContent = percent.toFixed(1) + '%'
  })
}

slider.addEventListener('input', update)
controls.querySelector('button').addEventListener('click', () => {
  slider.value = slider.defaultValue
  update()
})
update()
controls.hidden = false

const tomorrow = document.querySelector('#tomorrow')
let lastCopy = 0
for (const button of tomorrow.querySelectorAll('[data-copy]')) {
  const prompt = document.getElementById(button.dataset.copy)
  const status = button.nextElementSibling
  button.addEventListener('click', async () => {
    const attempt = ++lastCopy
    tomorrow.querySelectorAll('[role=status]').forEach(label => { label.textContent = '' })
    try {
      await navigator.clipboard.writeText(prompt.textContent)
      if (attempt === lastCopy) status.textContent = tomorrow.dataset.copied
    } catch {
      if (attempt !== lastCopy) return
      window.getSelection()?.selectAllChildren(prompt)
      status.textContent = tomorrow.dataset.manual
    }
  })
  button.hidden = false
}
