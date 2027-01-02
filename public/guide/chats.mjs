// The setup request belongs in both chats. All other requests go only to A.
const zh = document.documentElement.lang.startsWith('zh')
// A cached guide may lack the new section. Keep no-install visitors in the
// manual guide instead of leaving them at the connection prompt.
if (['#missing-test', '#readme'].includes(location.hash) && !document.getElementById(location.hash.slice(1)) &&
    document.getElementById('by-hand')) location.replace('#by-hand')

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
// Clear the previous status before the browser measures the jump. Otherwise
// the heading can slide off screen when a two-line confirmation disappears.
document.querySelector('#by-hand a[href="#readme"]')?.addEventListener('click', clearCopy)
// hashchange is queued. A fast copy in the new section already belongs
// to that destination and must not be cleared by its own arrival.
window.addEventListener('hashchange', () => {
  if (current && current.href !== location.href) clearCopy()
})
document.querySelector('.start')?.addEventListener('change', clearCopy)
// Native toggle events are queued and can be coalesced. Invalidate a
// pending copy on either change, even if the panel immediately reopens.
const panel = document.querySelector('details')
const changes = new MutationObserver(clearCopy)
if (panel) changes.observe(panel, { attributes:true, attributeFilter:['open'] })

for (const button of document.querySelectorAll('[data-prompt], [data-copy-link]')) {
  const link = button.dataset.copyLink
  const prompt = document.getElementById(link || button.dataset.prompt)
  const status = document.getElementById(button.getAttribute('aria-describedby'))
  if (!prompt || !status) continue
  button.addEventListener('click', async () => {
    // Opening just before this click must not clear the new result.
    changes.takeRecords()
    clearCopy()
    const attempt = { status, prompt, href: location.href }
    current = attempt
    try {
      await navigator.clipboard.writeText(link ? prompt.href : prompt.textContent)
      if (current !== attempt || attempt.href !== location.href) return
      if (link) {
        status.textContent = zh ? '已复制。用电脑打开这一步。' : 'Copied. Open this step on your computer.'
        return
      }
      if (prompt.id === 'readme-ask') {
        status.textContent = zh ? '已复制。只贴给 A，核对摘录后再转给 B。' : 'Copied. Paste in A only. Check the excerpt before sharing with B.'
        return
      }
      if (prompt.id === 'missing-test-ask') {
        status.textContent = zh ? '已复制。只贴给 A，核对摘要后再转给 B。' : 'Copied. Paste in A only. Check its note before sharing with B.'
        return
      }
      if (prompt.id === 'by-hand-notice') {
        status.textContent = zh ? '已复制。只贴给 A，让它先整理材料。' : 'Copied. Paste in A only to prepare the brief.'
        return
      }
      if (prompt.id === 'by-hand-ask') {
        status.textContent = zh ? '已复制。贴到讨论方案的对话里。' : 'Copied. Paste into the chat with your plan.'
        return
      }
      status.textContent = prompt.id === 'connect'
        ? (zh ? '已复制两行，分别贴到 A 和 B。' : 'Copied. Paste both lines in A and B.')
        : (zh ? '已复制两行，只贴给 A。' : 'Copied. Paste both lines in A only.')
    } catch {
      if (current !== attempt || attempt.href !== location.href) return
      if (link) {
        button.hidden = true
        prompt.focus({ preventScroll:true })
        status.textContent = zh ? '请手动复制链接地址。' : 'Copy the link address manually.'
        return
      }
      attempt.manual = true
      window.getSelection()?.selectAllChildren(prompt)
      status.textContent = zh ? '请手动复制选中的文字。' : 'Copy the selected text manually.'
    }
  })
  button.hidden = false
}
