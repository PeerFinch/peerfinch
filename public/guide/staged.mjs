// Only copy the visible request. No repository access, query inputs or telemetry.
// Only one destination can describe what was just copied. A delayed clipboard
// response must not bring back a previous prompt or select it for manual copy.
let lastCopy;
const review = document.getElementById('review')?.closest('details');
function clearCopy() {
  if (lastCopy) lastCopy.status.textContent = '';
  lastCopy = null;
}
review?.addEventListener('toggle', () => {
  if (lastCopy && lastCopy.reviewOpen !== review.open) clearCopy();
});
window.addEventListener('pagehide', clearCopy);
for (const button of document.querySelectorAll('button[data-prompt]')) {
  const prompt = document.getElementById(button.dataset.prompt);
  const status = document.getElementById(button.getAttribute('aria-describedby'));
  const zh = document.documentElement.lang.startsWith('zh');
  button.hidden = false;
  button.addEventListener('click', async () => {
    const text = prompt.textContent;
    clearCopy();
    const attempt = {status, reviewOpen: review?.open};
    lastCopy = attempt;
    const current = () => attempt === lastCopy && attempt.reviewOpen === review?.open;
    try {
      await navigator.clipboard.writeText(text);
      if (!current()) return;
      status.textContent = zh && prompt.id === 'ask-connect' ? '已复制两行。原对话 A 和同一应用里的新对话 B 各贴一次。接入后回 A，请它就手头的任务问问 B。'
        : zh && prompt.id === 'ask-first' ? '接入后只贴给 A。可以把示例换成你手头的问题。'
        : zh ? '已复制，粘贴到对应的对话里。' : 'Copied. Paste both lines into the chat.';
    } catch {
      if (!current()) return;
      const range = document.createRange();
      range.selectNodeContents(prompt);
      const selection = getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      status.textContent = zh && prompt.id === 'ask-connect' ? '手动复制选中的两行，整段发给 A 和 B。接入后回 A，请它就手头的任务问问 B。'
        : zh ? '请手动复制选中的文字。' : 'Copy the two selected lines manually.';
    }
  });
}
