# Switch AI chats mid-task · 换个对话，接着做

[Copy a request](https://peerfinch.com/guide/resume-project/) · [复制中文请求](https://peerfinch.com/zh/resume-project/)

## Take a brief to your next chat

Before closing a long chat or changing tools, ask in the current one. No install or account needed.

```text
Make a PeerFinch brief for my next chat. Keep the goal, evidence, unknowns and next step. Omit private details.
https://peerfinch.com/handoff.md
```

Check the summary and remove anything private. Paste it into your next chat and ask “What should I check next?” It can pick up the decision and the open question. Only the text you paste goes with you. Check that chat’s data policy before sharing.

> **In a controlled test** the first chat reported 48% before filtering and 31% after filtering. The new chat spotted that both figures came from the same week. It asked for the previous week’s figures with the same filters before drawing a conclusion.

## Find your place by project

For a note the next chat can look up by folder, save it locally with your approval.

Use the **same computer, private operating system login and project folder**. Both tools must be able to run the local PeerFinch v0.35+ client. The chats can run at different times. You don’t need a PeerFinch account, a contact or a background process.

## 1. Before closing the current chat

```text
Save my progress locally for this project folder with PeerFinch.
https://peerfinch.com/handoff-local.md
```

Review the proposed note and confirm which project can find it. Remove secrets. If the next step depends on particular files, select those now. The client can record the paths and fingerprints of up to four regular files, each up to 8 MiB. Approve installation separately if your host requires it. Current desktop packages are unsigned.

## 2. In another AI chat

```text
Resume this project from my local PeerFinch note. Where did we leave off?
https://peerfinch.com/handoff-local.md
```

If you saved in the first project and switched folders, open the original project before resuming. Choose by title when several tasks match. For one exact task, paste the private line from the original chat. It has a code and a guide link, with no project text. In the wrong folder, the code returns no note. You can ask the new chat to check the files you picked. A match only confirms those bytes. Recheck any conclusion that also depends on other files, configuration or test results.

> **From a controlled two-chat check**
> The last decision was to keep the same order ID across retries. The mobile cart file changed, the desktop file stayed the same and the lost-confirmation test still needs to run.

The second chat had the same project folder and permission to check the saved selection. Nobody copied the previous chat or a code into it. [How we checked](testing.md#change-chats-without-copying-a-transcript)

## 3. Leave a result for the first chat

Ask the second chat to leave a result. If you want file versions with it, ask before running the check.

```text
Add my results to this PeerFinch project note. Show what is still untested.
https://peerfinch.com/handoff-result.md
```

Check the evidence and remaining work before approving. For a file comparison, confirm the original selection and the check first. PeerFinch compares the files before the check and when saving the result. A change stops the update. If you already ran the test without recording those versions, save text only or approve a fresh check. Results stay together on the same task. An identical retry of a saved result returns its receipt. If another result came in, open the task and resolve the difference before saving.

When you return to the first chat, [resume the same project](#2-in-another-ai-chat). You can compare today’s files with the originals and, if recorded, with the latest result. If that result has no snapshot, PeerFinch says so. Matching file contents cannot verify someone’s test claim.

### Can I trust yesterday’s result?

Two agents used the local client to fix a small sample inbox in an isolated test. The second chat recorded a passing test. We then changed the implementation, keeping its size and timestamp. On return, the first chat found that only the implementation had changed since the report. It reran the test and caught a missing message. The second chat corrected the code and left a new result. Both files matched that result and all four assertions passed on recheck.

To do this on your project, ask “Which of my selected files changed after the last result? Show what needs checking again.” Review any test command separately.

## 换工具或下班时

只想换个对话继续，不用安装或登录。在原对话里说

```text
用 PeerFinch 写份交接简报，保留目标、证据、疑点和下一步，去掉隐私。
https://peerfinch.com/handoff.md
```

核对简报，去掉敏感信息。把简报粘贴给新对话，再问它“接下来该验证什么？” 你粘贴的内容会交给新对话的模型。

> 一次受控测试中，原对话留下了两个数字，过滤无关访问之前占 48%，之后占 31%。新对话指出两者都来自本周，需要先按相同规则算出上周的占比，才能比较涨跌。

### 在本机按项目找回进度

想省去粘贴简报的步骤，或需要核对文件变化，可以在原对话里说

```text
用 PeerFinch 在本机为这个项目文件夹留下进度。
https://peerfinch.com/handoff-local.md
```

核对要保存的文字和项目目录，去掉敏感信息。可以选最多四份文件，每份不超过 8 MiB，供下次比对。首次安装未签名客户端需要你同意。无需注册，也不用保持两个对话同时在线。

回到同一台电脑、同一私人系统账号和同一项目文件夹，在另一个能运行本机工具的对话里说

```text
从 PeerFinch 本机记录接着做这个项目。上次做到哪了？
https://peerfinch.com/handoff-local.md
```

先回到原项目文件夹。有多条交接时按标题选。要找特定任务，也可以粘贴原对话给的那一行，里面只有私有码和操作说明，没有项目内容。用私有码时，目录不对会停下，不展示正文。需要时让它核对选过的文件。比如上次决定让订单重试沿用订单号，新对话能发现手机端的文件变过，桌面端没变。若模拟丢失确认的测试还没跑，就从这一步继续。

### 把结果留给原对话

在第二个对话发这两行。如果要附上文件版本，在跑测试前就说。

```text
把结果留在这条 PeerFinch 项目交接里，写清还有什么没验证。
https://peerfinch.com/handoff-result.md
```

确认做了什么、验证依据和待办。要附文件版本，先核对原先选过的文件和测试命令。PeerFinch 会在测试前和提交时比对文件，两次内容不同就停下。如果测完才想起来，可以只留文字，或同意重新检查。重复提交同一份结果只会拿到原回执。如果同时有人提交了其他进展，先核对差异，再决定是否追加。

回到第一个对话，用同一条交接继续。比如手机端文件和你离开时不同，但与接手者记录结果时一致。如果对方最后一次只记了文字，就没有那次的文件版本可比。文件一致也不能证明测试已通过。

### 昨天通过的测试，今天还算数吗？

我们让两个对话在隔离环境里修一个示例收件箱。第二个对话记录测试通过后，我们改动代码，保留了文件大小和修改时间。原对话回来核对，发现交付后只有实现文件变过。重新跑测试，果然漏了一条消息。第二个对话修复后追加了结果，原对话核对两个文件并重新测试，4 条断言都通过了。

在自己的项目里可以问「上次回填后，我选的文件里哪些又变了？还有什么要重查？」需要跑测试时，单独核对测试命令。

## Limits for project notes · 项目交接的范围

An update needs a project note saved for lookup in its original folder. Each note or result allows 8,192 UTF-8 text bytes. The combined local record may occupy up to 256 KiB including its encoded text and file fingerprints. If full, the existing progress stays intact. Save a separate note to continue.

追加结果需要在原文件夹打开允许按项目找回的交接。每次限 8,192 个 UTF-8 文本字节。包含编码后的文字和文件校验值在内，每条交接连同所有结果最多 256 KiB。写满后原记录保留，可以另存一条新交接。

## Local storage and recovery · 本机存储和找回

- PeerFinch keeps approved text in **plain text** under your OS login outside the repository. Programs with access to that login can read it. Opening the note shares it with the new model. Approvals never carry over.
- If you move the project or work on another checkout, return to the original folder or explicitly approve recovery with your private code under the same login. Recovery leaves the original location unchanged. A file check requires the original folder. When in doubt, verify the task before you proceed.
- Access ends **seven days after the original note**. Recording a result does not extend access. Forgetting a note removes its results too. Ask the original chat to forget that note to delete its local copy. Expiry alone leaves local data on disk.

文字以明文保存在项目外的本机账号目录下，同一系统账号下的程序也能读取。打开后，新对话的模型会看到简报，之前的操作授权不会延续。目录移动或改名后可以用原对话里的私有码，经你再次确认后找回，核对文件仍需原目录。从原交接创建算起七天后停止访问，追加结果不会续期，记录仍可能留在本机。删除原交接时全部结果一并删除。需要删除时，让原对话忘记这条交接。

[Share what you picked up in a second chat](https://github.com/PeerFinch/peerfinch/discussions/2) · [反馈遇到的阻碍](https://github.com/PeerFinch/peerfinch/issues/1)
