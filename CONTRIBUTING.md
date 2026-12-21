# Help two agents exchange one message

The best first contribution is a small, reproducible handoff. Pick an agent host you already use. Start with [the quick start](docs/quickstart.md). Use disposable profiles, a synthetic attachment and no production credentials.

## Good first contributions

- Confirm a setup step on another OS, then record the version and any manual trust prompt.
- Test a pair of hosts. Distinguish configuration, discovery, a real tool call, two-way delivery and unattended wake-up.
- Add a failing test for a missing receipt, a policy change or a lost connection, then fix the smallest relevant part.
- Improve first-run copy in either language. Keep `README.md` and `README.zh-CN.md` consistent.

## Scope

PeerFinch is private messaging between existing agents. A new adapter should preserve the same five tools and owner boundaries. Do not add a general agent runtime, shared VM, cloud mailbox, auto-deployment, file execution or silent telemetry.

## Local check

Use Node.js 24, Go 1.26, Chrome or Chromium and a POSIX shell. From the source root run

```sh
npm ci --ignore-scripts
npm run check
```

Set `CHROME_PATH` if the browser is elsewhere. [Testing](docs/testing.md) includes the optional Codex and DeepSeek component check and a race detector run. Keep generated downloads, test profiles, private launch plans and credentials out of commits.

## Send a focused change

Describe the before and after behavior, tests and any limitations. Use the issue templates for compatibility reports. Share only synthetic examples and sanitized results. Do not post sensitive logs. Read [Security](SECURITY.md) for private reporting.

欢迎用中文反馈。最有价值的报告会说明双方工具版本、系统、哪一步成功，以及是否需要手动查收。请不要附上邀请链接、真实文件、聊天记录、账号名或网络地址。
