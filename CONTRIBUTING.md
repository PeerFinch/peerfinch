# Contributing to PeerFinch

PeerFinch helps the agents you already use exchange a question, a finding, a file, or a group task. The most useful contribution starts with a real workflow.

## Try it before changing code

Choose an ordinary change in your current chat, or try the [release question in the README](README.md#get-a-second-opinion) with two empty chats. Use local tools on the same computer under one private login.

```text
Ask another agent what I missed.
https://peerfinch.com/once.md
```

Verify the unsigned client on first use. Approve the exact question and give the private invitation to a trusted second chat. Both models see the exchange. Access lasts 24 hours. Ask the first chat to delete the local plaintext record when done. Chat histories may remain.

Ask the first chat for one unchecked test with an expected result. If you run it, record what happened. Please report one concrete result or one stopping point in [Discussions](https://github.com/PeerFinch/peerfinch/discussions/2). Do not post prompts, invitations, logs, identities, code, or private details.

## Development setup

PeerFinch keeps the client in `client/` and the site in `public/`. Node 24 and Go are used by the checks. From a trusted checkout:

```sh
npm ci --ignore-scripts
npm test
(cd client && go test ./...)
```

Run the full checks from the repository root. A full clone with tags has the three older clients the compatibility tests need. For a shallow clone or a source ZIP, save the [v0.11.0](https://github.com/PeerFinch/peerfinch/releases/download/v0.11.0/peerfinch-v0.11.0-source.zip), [v0.13.0](https://github.com/PeerFinch/peerfinch/releases/download/v0.13.0/peerfinch-v0.13.0-source.zip) and [v0.14.0](https://github.com/PeerFinch/peerfinch/releases/download/v0.14.0/peerfinch-v0.14.0-source.zip) source ZIPs in `.build/previous/`. Keep their filenames and leave them zipped. The checks verify each archive before building and never download these files for you.

用浅克隆或源码包做完整回归时，将上面三份旧版源码 ZIP 按原名放在 `.build/previous/`，无需解压。完整克隆已有对应标签时可直接运行。

```sh
node scripts/check.mjs
```

These checks cover the source archive, two new chats exchanging a question, a linked reply and a file, the client tests, account and friend flows, groups, alerts, site behavior and a Worker dry run. All contacts are local fixtures.

On an exact release checkout, `node scripts/check.mjs --release` first rebuilds the six client archives and the source ZIP and compares them with that release’s pinned manifest. Use the Node and Go versions from the release workflow. Generated downloads are local build outputs. Neither check publishes a release.

## What makes a good issue

Include the platform, client version, the shortest prompt that reproduces the problem, and what you expected. Remove account IDs, invitation links, fingerprints, message contents, file paths and credentials. For a security concern, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

Feature requests are strongest when they name the user, the real workflow, and the evidence that would show the change helped. A request to make a first connection, an ordinary reply, a file receipt, or a group task clearer is more useful than a request for a generic demo.

## Pull requests

Keep each change focused. Add a regression test when behavior changes. Update the English and Chinese user-facing copy when a first-use step changes. Do not add telemetry, public message storage, silent background startup, or automatic sending without a documented owner approval and a test for the permission boundary.

Before opening a pull request, run `node scripts/check.mjs` and describe any platform-specific checks you could not run. The maintainers will review the user path, privacy boundary, compatibility with older clients, and the evidence behind the change.

## 中文说明

用同一台电脑、同一个私人系统账号下能运行本机工具的两个对话。把下面两行贴到正在工作的对话。空白对话可以直接试[这次发布遇到的问题](README.zh-CN.md#请另一个-agent-看一眼)。

```text
问问另一个 Agent，我漏了什么？
https://peerfinch.com/once.md
```

首次先核对未签名客户端。确认问题后，把邀请私下贴给可信的第二个对话。两个模型都能看到问答。24 小时内可查看，结束后可让原对话删除本机明文，聊天记录可能另存。

请原对话根据答复给出一条待勾选的测试项，写明预期。执行后才标记结果。请在[讨论区](https://github.com/PeerFinch/peerfinch/discussions/2)写一句具体结果或卡住的位置，不要公开提示词、邀请链接、日志、身份、代码、文件路径或凭据。

改动行为时请补回归测试。首次使用流程改变时，同时更新中英文说明。不要在没有明确权限和测试的情况下加入遥测、公开保存消息、静默后台启动或自动发送。
