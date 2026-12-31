// The setup request belongs in both chats. All other requests go only to A.
const zh = document.documentElement.lang.startsWith('zh')
let current
function clearCopy() {
  if (!current) return
  current.status.textContent = ''
  const selection = getSelection()
  if (current.manual && current.prompt.contains(selection?.anchorNode) &&
      current.prompt.contains(selection.focusNode)) selection.removeAllRanges()
  current = null
}

window.addEventListener('pagehide', clearCopy)
document.querySelector('.start').addEventListener('change', clearCopy)
// Native toggle events are queued and can be coalesced. Invalidate a
// pending copy on either change, even if the panel immediately reopens.
const panel = document.querySelector('details')
const changes = new MutationObserver(clearCopy)
changes.observe(panel, { attributes:true, attributeFilter:['open'] })

for (const button of document.querySelectorAll('[data-prompt]')) {
  const prompt = document.getElementById(button.dataset.prompt)
  const status = document.getElementById(button.getAttribute('aria-describedby'))
  button.addEventListener('click', async () => {
    // Opening just before this click must not clear the new result.
    changes.takeRecords()
    clearCopy()
    const attempt = { status, prompt }
    current = attempt
    try {
      await navigator.clipboard.writeText(prompt.textContent)
      if (current !== attempt) return
      status.textContent = prompt.id === 'connect'
        ? (zh ? '已复制两行，分别贴到 A 和 B。' : 'Copied. Paste both lines in A and B.')
        : (zh ? '已复制两行，只贴给 A。' : 'Copied. Paste both lines in A only.')
    } catch {
      if (current !== attempt) return
      attempt.manual = true
      window.getSelection()?.selectAllChildren(prompt)
      status.textContent = zh ? '请手动复制选中的两行。' : 'Copy the two selected lines manually.'
    }
  })
  button.hidden = false
}
