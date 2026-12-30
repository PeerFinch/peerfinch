// Only copy the visible request. No repository access, query inputs or telemetry.
for (const button of document.querySelectorAll('button[data-prompt]')) {
  const prompt = document.getElementById(button.dataset.prompt);
  const status = document.getElementById(button.getAttribute('aria-describedby'));
  const zh = document.documentElement.lang.startsWith('zh');
  button.hidden = false;
  button.addEventListener('click', async () => {
    const text = prompt.textContent;
    status.textContent = '';
    try {
      await navigator.clipboard.writeText(text);
      status.textContent = zh ? '已复制，粘贴到对应的对话里。' : 'Copied. Paste both lines into the chat.';
    } catch {
      const range = document.createRange();
      range.selectNodeContents(prompt);
      const selection = getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      status.textContent = zh ? '请手动复制选中的两行。' : 'Copy the two selected lines manually.';
    }
  });
}
