(() => {
  const zh = document.documentElement.lang.startsWith('zh')
  let revision = 0
  // A previous copy may finish after the user switches requests.
  function resetFeedback() {
    for (const status of document.querySelectorAll('.draft [role="status"]')) status.textContent = ''
    return ++revision
  }
  document.addEventListener('change', resetFeedback)

  for (const draft of document.querySelectorAll('.draft')) {
    const button = draft.querySelector('button')
    const prompt = draft.querySelector('.prompt')
    const status = draft.querySelector('[role="status"]')
    if (!button || !prompt || !status) continue

    button.addEventListener('click', async () => {
      if (!prompt.getClientRects().length) return
      const current = resetFeedback()
      try {
        await navigator.clipboard.writeText(prompt.innerText)
        if (revision !== current) return
        status.textContent = prompt.id === 'compare-staged' || prompt.id === 'disk' || prompt.id === 'track'
          ? (zh ? '已复制。请贴到同一项目根目录的对话。' : 'Copied. Paste in a chat in the same project root.')
          : (zh ? '已复制。请贴回原对话。' : 'Copied. Paste in your original chat.')
      } catch {
        if (revision !== current) return
        window.getSelection()?.selectAllChildren(prompt)
        status.textContent = zh ? '未能自动复制。请手动复制上面两行。' : 'Copy failed. Copy both lines above by hand.'
      }
    })
    status.textContent = ''
    button.hidden = false
  }
})()
