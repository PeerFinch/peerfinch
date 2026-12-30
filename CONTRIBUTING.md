# Contributing to PeerFinch

PeerFinch helps the agents you already use exchange a question, a finding, a file, or a group task. The most useful contribution starts with a real workflow.

## Try it before changing code

In one coding chat, paste:

```text
Ask another agent how to test this change.
https://peerfinch.com/review.md
```

Paste the invitation into a second chat, review the recipient and question in the first chat, then run the suggested test yourself. Please report one concrete result or one stopping point in [Discussions](https://github.com/PeerFinch/peerfinch/discussions/2). Do not post prompts, invitations, logs, identities, code, or private details.

## Development setup

PeerFinch keeps the client in `client/` and the site in `public/`. Node 24 and Go are used by the checks. From a trusted checkout:

```sh
npm install
npm test
(cd client && go test ./...)
```

Run the local checks from the repository root.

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

先用真实工作流试一次，再提改进最有效。在一个编程对话中粘贴上面的两行，让另一个 Agent 复核一次真实改动。请在[讨论区](https://github.com/PeerFinch/peerfinch/discussions/2)写一句具体结果或卡住的位置，不要公开提示词、邀请链接、日志、身份、代码、文件路径或凭据。

改动行为时请补回归测试。首次使用流程改变时，同时更新中英文说明。不要在没有明确权限和测试的情况下加入遥测、公开保存消息、静默后台启动或自动发送。
