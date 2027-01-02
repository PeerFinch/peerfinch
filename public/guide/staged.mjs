// Only copy the visible request. No repository access, query inputs or telemetry.
// Only one destination can describe what was just copied. A delayed clipboard
// response must not bring back a previous prompt or select it for manual copy.
let lastCopy;
const twiceOption = document.getElementById('twice-option');
const panels = [twiceOption, document.getElementById('review')?.closest('details'), ...document.querySelectorAll('#reviewer details, #keep-one, #branch')].filter(Boolean);
const unchanged = attempt => panels.every((panel, index) => panel.open === attempt.open[index]);
// Leave the two-line requests readable without JS or behind a cached script.
const connected = document.getElementById('connected-review');
if (connected && !connected.contains(document.querySelector(':target'))) connected.open = false;
const linkedPanels = panels.filter(panel => ['patch-nearby','patch-compare','patch-tomorrow','patch-repeat','connected-review','keep-one','branch'].includes(panel.id));
if (linkedPanels.length) {
  // Following the same fragment twice does not dispatch hashchange.
  for (const panel of linkedPanels) {
    panel.querySelector('summary')?.addEventListener('click', clearCopy);
    for (const link of document.querySelectorAll('a[href="#' + panel.id + '"]')) {
      link.addEventListener('click', event => {
        if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
        clearCopy();
        if (location.hash === '#' + panel.id) panel.open = true;
      });
    }
  }
  const showPanel = () => {
    const panel = linkedPanels.find(item => location.hash === '#' + item.id);
    if (panel) panel.open = true;
  };
  showPanel();
  window.addEventListener('hashchange', event => {
    // The URL changes before hashchange runs. A keyboard user may have
    // already copied the prompt at the destination.
    if (lastCopy?.href !== location.href) clearCopy();
    if (connected && event.oldURL?.endsWith('#connected-review') && !connected.contains(document.querySelector(':target'))) {
      connected.open = false;
    }
    showPanel();
  });
}
function clearCopy() {
  if (!lastCopy) return;
  lastCopy.status.textContent = '';
  clearTimeout(lastCopy.timer);
  lastCopy.restore?.();
  const selection = getSelection();
  if (selection && lastCopy.prompt.contains(selection.anchorNode)) selection.removeAllRanges();
  lastCopy = null;
}
const newChat = document.getElementById('new-chat');
const onceLine = document.getElementById('once-request')?.firstChild;
const lookupHere = document.getElementById('lookup-here');
if (onceLine && (newChat || lookupHere)) {
  const twiceLine = document.getElementById('twice-request')?.firstChild;
  const first = onceLine.textContent.trimEnd(), second = twiceLine?.textContent.trimEnd();
  const example = document.getElementById('lookup-example'), manual = example?.textContent;
  if (lookupHere) {
    // Keep the unsigned app warning in the first 4 KiB of the static page.
    if (!lookupHere.closest('details')) onceLine.parentElement.closest('.once-prompt')?.before(lookupHere.parentElement);
    lookupHere.checked = false;
  }
  // Older modules only copy the example into the one-question request.
  if (newChat) newChat.disabled = false;
  for (const option of [newChat, lookupHere].filter(Boolean)) {
    option.checked = false;
    option.parentElement.hidden = false;
    option.addEventListener('change', () => {
      clearCopy();
      const question = newChat?.checked ? '网页和脚本分开缓存。新按钮和复制共用脚本。问另一个 Agent 要一条测试和预期。' : first;
      const ask = lookupHere?.checked ? '请先问我是否同意保存，方便在原对话按问题找回答复。' : '';
      onceLine.textContent = question + ask + '\n';
      if (twiceLine) twiceLine.textContent = (newChat?.checked ? question + '我还想追问一次。' : second) + ask + '\n';
      if (example) {
        const tip = ask ? '第一行已加上请求。第一问发出前，在 A 确认按问题找回。24 小时内，用确认过的问题里的词查，比如「找回关于预约的答复」。' : manual;
        example.textContent = newChat?.checked ? tip.replace('预约', '复制') : tip;
      }
    });
  }
  newChat?.addEventListener('change', () => {
    const release = document.getElementById('release-example');
    const traffic = document.getElementById('traffic-example');
    if (release && traffic) {
      release.hidden = !newChat.checked;
      traffic.hidden = newChat.checked;
    }
  });
}
// Clear the previous prompt even if a fast close and reopen coalesce into one toggle.
twiceOption?.querySelector('summary')?.addEventListener('click', clearCopy);
for (const panel of panels) panel.addEventListener('toggle', () => {
  if (lastCopy && !unchanged(lastCopy)) clearCopy();
  if (panel.id === 'branch' && panel.open && document.activeElement === panel.querySelector('summary')) {
    panel.scrollIntoView({block:'nearest'});
  }
  if (panel === twiceOption && panel.open) {
    panel.querySelector('#twice-request')?.parentElement.scrollIntoView({block:'nearest'});
  }
});
window.addEventListener('pagehide', clearCopy);
// Switching between a single question and ongoing setup also changes who
// should receive the copied lines. Discard delayed clipboard responses.
if (document.getElementById('copy-once')) window.addEventListener('hashchange', () => {
  clearCopy();
  if (twiceOption && location.hash !== '#once') twiceOption.open = false;
});
for (const button of document.querySelectorAll('button[data-prompt]')) {
  const prompt = document.getElementById(button.dataset.prompt);
  const status = document.getElementById(button.getAttribute('aria-describedby'));
  if (!prompt || !status) continue;
  const zh = document.documentElement.lang.startsWith('zh');
  const chat = connected?.contains(prompt) ? (prompt.id === 'ask-b' ? 'B' : 'A') : null;
  button.hidden = false;
  button.addEventListener('click', async () => {
    const text = prompt.textContent;
    clearCopy();
    const attempt = {status, prompt, href: location.href, open: panels.map(panel => panel.open)};
    lastCopy = attempt;
    const current = () => attempt === lastCopy && attempt.href === location.href && unchanged(attempt) && button.getClientRects().length > 0;
    try {
      await navigator.clipboard.writeText(text);
      if (!current()) return;
      const label = button.querySelector('.once-copy-label');
      if (label) {
        const initial = label.textContent;
        button.classList.add('done');
        label.textContent = zh ? '已复制' : 'Copied';
        attempt.restore = () => {
          label.textContent = initial;
          button.classList.remove('done');
        };
        attempt.timer = setTimeout(attempt.restore, 3500);
      }
      status.textContent = chat
        ? (zh ? '已复制。把两行贴到对话 ' + chat + '。' : 'Copied. Paste both lines into chat ' + chat + '.')
        : prompt.id === 'ask-branch'
        ? (zh?'已复制。贴给写代码的对话，确认本地 main、文件和问题。':'Copied. Paste into your coding chat to confirm local main, files and question.')
        : prompt.id === 'ask-patch-helper'
        ? (zh?'已复制。贴给写代码的 Agent，核对文件和问题。':'Copied. Paste into your coding chat to confirm the files and question.')
        : prompt.id === 'ask-patch'
        ? (zh?'已复制。贴到写代码的对话，再把它给你的邀请私下贴到第二个对话。':'Copied. Paste in your coding chat, then take its invitation to the second chat.')
        : prompt.id === 'ask-recheck' ? (zh?'已复制。先贴到原对话 A。等 A 确认已发起复查后，再到 B。':'Copied. Send to the original chat A. Wait for A to confirm the new round before going to B.')
        : prompt.id === 'ask-recheck-review' ? (zh?'已复制。贴到原复核对话 B，核对范围。':'Copied. Paste in the original review chat B and check the scope.')
        : prompt.id === 'ask-recheck-result' ? (zh?'已复制。回到原对话 A，查看本轮结论。':'Copied. Return to the original chat A for the new result.')
        : prompt.id === 'ask-patch-repeat' ? (zh?'已复制。贴到写代码的对话，确认后把新邀请私下贴到第二个对话。':'Copied. Paste in your coding chat, confirm the details, then share the new invitation privately in the second chat.')
        : prompt.id === 'ask-patch-nearby' ? (zh?'已复制。贴回原对话 A，确认后只把新邀请私下发给 B。':'Copied. Paste in the original chat (A), then share only the new invitation privately with B.')
        : prompt.id === 'ask-patch-compare' ? (zh?'已复制。贴回收到答复的原对话，确认后再比对。':'Copied. Paste in the original chat and confirm the files before comparing.')
        : prompt.id === 'ask-patch-save' ? (zh?'已复制。贴回核对结果的原对话 A。':'Copied. Paste in the chat that checked the result.')
        : prompt.id === 'ask-patch-resume' ? (zh?'已复制。贴到原文件夹里的新对话。':'Copied. Paste in a new chat in the same folder.')
        : prompt.id === 'ask-result' ? (zh?'已复制。等复核方答完，贴回原对话。':'Copied. Return to the original chat after the reviewer answers.')
        : zh && prompt.id === 'once-request' && newChat?.checked ? '已复制。贴给对话 A，确认它拟的问题。把邀请私下贴给可信的新对话 B，回 A 说「看答复」。'
        : zh && prompt.id === 'once-request' ? '已复制。贴到当前对话。\n确认它拟的问题，把邀请私下贴给可信的新对话。\n回原对话说「看答复」。'
        : zh && prompt.id === 'same-request' ? '已复制。只贴给原对话 A，别转发回执。'
        : zh && prompt.id === 'twice-request' ? '已复制。第一问前贴到当前对话 A。'
        : zh && prompt.id === 'ask-connect' ? '已复制两行。先贴给原对话 A。等 A 接入后，再贴给原来的 B，或同一应用里的新对话 B。接入后回 A，请它就手头的任务问问 B。'
        : zh && prompt.id === 'ask-review-repeat' ? '贴回原对话 A，说明你改了什么，确认原来的复核人和问题。'
        : zh && prompt.id === 'ask-first' ? '接入后只贴给 A。需要时补一句改了什么。'
        : zh && prompt.id === 'ask-second' ? '两行都贴回原对话 A。发送前确认问题内容。'
        : zh ? '已复制，粘贴到对应的对话里。' : 'Copied. Paste both lines into the chat.';
    } catch {
      if (!current()) return;
      const range = document.createRange();
      range.selectNodeContents(prompt);
      const selection = getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      status.textContent = chat
        ? (zh ? '手动复制选中的两行，贴到对话 ' + chat + '。' : 'Copy both selected lines manually for chat ' + chat + '.')
        : prompt.id === 'ask-branch' ? (zh?'手动复制选中的两行，贴给写代码的对话。':'Copy both selected lines manually into your coding chat.')
        : zh && prompt.id === 'once-request' && newChat?.checked ? '手动复制。贴给对话 A，确认它拟的问题。把邀请私下贴给可信的新对话 B，回 A 说「看答复」。'
        : zh && prompt.id === 'once-request' ? '手动复制两行，贴到当前对话。\n确认它拟的问题，把邀请私下贴给可信的新对话。'
        : zh && prompt.id === 'same-request' ? '手动复制选中的两行，只贴给原对话 A。'
        : zh && prompt.id === 'twice-request' ? '手动复制选中的两行，第一问前贴到当前对话 A。'
        : zh && prompt.id === 'ask-connect' ? '手动复制选中的两行，先发给 A。等 A 接入后再发给 B。接入后回 A，请它就手头的任务问问 B。'
        : ['ask-patch-nearby','ask-patch-compare','ask-patch-save'].includes(prompt.id) ? (zh?'手动复制选中的两行，贴回原对话 A。':'Copy the two selected lines manually for the original chat.')
        : prompt.id === 'ask-patch-resume' ? (zh?'手动复制选中的两行，贴到原文件夹里的新对话。':'Copy the two selected lines manually for a new chat in the same folder.')
        : zh && (['ask-first','ask-second','ask-review-repeat'].includes(prompt.id)) ? '手动复制选中的两行，只贴给 A。'
        : zh ? '请手动复制选中的文字。' : 'Copy the two selected lines manually.';
    }
  });
}
