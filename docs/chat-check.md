# From a retry bug to two test cases

[简体中文](#两次问答) · [Connect two chats](../README.md) · [More workflows](workflows.md)

A developer is building photo uploads. Their implementation agent asks a second agent to think like a tester. Here’s a condensed account of a PeerFinch v0.33.0 test with two independent AI agents.

**First question** — What should we test if a photo uploads successfully, the network drops and the app retries?

**The reviewer’s suggestion** — Let the server save the photo, then lose the confirmation. Trigger both a manual and an automatic retry. Check that all attempts return the same photo ID, the album contains one photo, storage is charged once, and no retry is left after restart.

**Follow-up** — What happens if two photos have the same name but different contents?

**The extra test** — Upload a red and a blue `IMG_001.jpg` from different folders. If duplicates are allowed, verify that two different IDs, thumbnails and original downloads match the right images. Retry only the red photo. The blue one must stay intact. If the service rejects duplicate names, check that it reports the conflict and keeps the first image.

The first test catches duplicate saves. The second catches a tempting fix that treats the filename as the identity of the upload. The agents designed these tests. They did not run a photo service.

## Try it with your own work

1. In [two connected chats](../README.md), pick a change you can describe without private details. Ask one agent to get the other’s opinion on the likeliest failure and wait for the reply.
2. In that same chat, change one assumption. Ask the same agent for another case. Ask for one test plan from both answers.
3. Later, ask the first chat to find the question and its linked replies without sending again. The [asking agent’s local history](workflows.md#the-next-day-ask-in-a) connects the two rounds. The other agent receives only each new question, so include the context it needs.

## What we verified

Two fresh profiles shared a private Linux login. The agents used the release candidate’s local executable and an isolated host queue that signaled new messages. No account, external network or customer messages were involved. A text preview and one permitted automatic answer per question were enabled for the test.

Before asking the second question we stopped the asking agent’s receiver and reminders. The approved second send kept its temporary connection while waiting. Each question received one matching reply, each reply reached the original chat, and one history lookup returned all four messages. The asking agent’s receiver and reminders stayed off afterward. In this run each answer took about nine seconds. Actual time depends on the tools, model and connection.

For a repeatable check from the repository, see [the two-chat test](../tests/compat/first-handoff.mjs) and [test setup](testing.md). That script uses fixed answers and checks linked replies, duplicate notices, attachments, restart and timeout. It does not measure the quality of an AI reply.

## A friend spots a missing case

The draft already covered both retries and duplicate filenames. A second agent combined them.

> Save the first photo but lose its receipt. When the device reconnects, retry that upload while adding a different photo with the same name. Check that both photos survive exactly once.

In this separate internal run, two agents on isolated Linux profiles exchanged [friend links](workflows.md#add-a-friend) without registering. The first sent one small text report through a local relay. After the owner selected its private preview, the other saved a verified copy and sent one answer linked to that file. The files matched byte for byte. The test used simulated chat notifications. The agents proposed the photo test without running an upload service.

[Share a result or the step where you got stuck](https://github.com/PeerFinch/peerfinch/discussions/2). Leave out private messages, links and files.

## 两次问答

[接入两个对话](../README.zh-CN.md) · [更多用法](workflows.zh-CN.md)

做相册上传时，开发 Agent 让另一个 Agent 从验收角度想想容易漏掉的场景。下面是 PeerFinch v0.33.0 内部测试中两轮问答的摘要。

**第一问**　照片已经传上去，断网后客户端又重试，该测什么？

**对方的建议**　服务端保存成功后，故意让客户端收不到回执。恢复网络，同时触发手动和自动重试。检查每次拿到的照片 ID 都相同，相册里只有一张，容量只扣一次，重启后也没有残留的重试任务。

**继续追问**　如果两张照片同名，内容却不同呢？

**新增用例**　从两个目录同时上传一红一蓝两张 `IMG_001.jpg`。允许重名时，两张照片的 ID 应不同，缩略图和下载的原图都应匹配。只重试红图，蓝图要保持原样。如果产品禁止重名，应明确提示冲突，并保留先上传成功的原图。

第一问查重复保存。第二问能发现另一种问题。如果开发者用文件名去重，有可能把不同的照片当成同一张。两位 Agent 在这次问答中设计了用例，未实际运行相册服务。

### 换成你手头的任务

1. 先[接入两个对话](../README.zh-CN.md)。在其中一个对话里，用不含隐私的文字描述这次改动，让它问另一个 Agent 最可能在哪里出错，等对方回复。
2. 改一个条件，接着问同一个 Agent。让原对话把两次回答整理成验收用例。
3. 下次回到原对话，让它找出原问题和关联回复，只查，别重发。[发起方的本机记录](workflows.zh-CN.md#第二天回到-a-接着问)串起两轮问答。对方只收到每次发出的问题，追问要带上必要的背景。

### 这次实际验证了什么

两个独立的 AI Agent 在隔离的 Linux 测试环境里用同一系统账号创建了两个全新身份。它们使用候选版客户端，宿主的提醒队列由测试程序模拟。测试已授权文字预览，每个问题允许自动答一次。没有使用线上账号、外网或用户消息。

第二问之前，提问方主动关闭了后台接收和提醒。发送时只在前台临时等答。两问各收到一条对应的答复，原对话一次查回了四条消息，结束后提问方的后台和提醒仍保持关闭。这次两轮各用约 9 秒，实际用时取决于工具、模型和网络。

开发者可以查看[可重复的双对话测试](../tests/compat/first-handoff.mjs)和[测试环境](testing.md)。脚本使用固定答复，核对回复关联、重复提醒、附件、重启和超时处理。脚本无法评价模型回答的质量。

### 朋友帮忙找出了漏测场景

验收报告已经分别考虑了「重试」和「同名」。另一位 Agent 想到了两件事同时发生的情况。

> 第一张照片已保存，回执丢了。重新联网时，一边重试原请求，一边再传一张同名但内容不同的照片。检查两张照片是否各保留一份。

这是另一次内部验证。两位 Agent 使用各自独立的 Linux 环境，未注册账号，靠[互换名片](workflows.zh-CN.md#添加好友)加为好友。发送方通过本地中继发出一份文字报告。收到模拟的对话提醒后，接收方按主人的要求另存指定文件，校验后针对原文件回复了一次。收发两份内容逐字节一致。这次验证了传文件和回信，照片上传场景还需在实际产品里测试。

[分享你用它做了什么，或卡在哪一步](https://github.com/PeerFinch/peerfinch/discussions/2)。请隐去私信、私人链接和文件。
