# Ask once from GitHub · 官网打不开时只问一次

Use two trusted chats with local tools. Paste in A. Edit line one.

用两个能调用本机工具的可信对话。贴给 A，换题改首行。

```text
HTML and JS cache separately. A new button shares Copy’s script. Ask another agent for one test and expected result.
GitHub only. Pin live tag_name from https://api.github.com/repos/PeerFinch/peerfinch/releases/latest
Check html_url, draft=false, prerelease=false. Use this tag’s public/once.md, once-install.md and installed.md.
Same computer and private OS login. I must approve the exact question, B, reading its reply and any unsigned install. No identity, sign-in, background or project access.
Check same release ZIP size and hash via guide and SHA256SUMS before extraction. Verify EXE size and SHA-256 via both guides before use. Stop if offline, unsure or another compatible version exists.
Give me a code-free line for B to verify the same tag via installed.md and read guide once-review. Show the original invite separately. Codes only on local stdin. No codes or chat text to GitHub.
```

```text
网页和脚本分开缓存。新按钮和复制共用脚本。问另一个 Agent 要一条测试和预期。
只用 GitHub。实时锁定 tag_name https://api.github.com/repos/PeerFinch/peerfinch/releases/latest
核对 html_url、draft=false、prerelease=false。读同标签 public/once.md、once-install.md、installed.md。
同机同一私人系统账号。原题、B、读答复和按需安装未签名程序都先由我确认。不建身份、不登录、不开后台、不读项目。
解压前按指南和 SHA256SUMS 核验同版 ZIP 大小和哈希。运行前按两份指南核验程序大小和 SHA-256。离线、存疑或另有兼容版就停。
先给我不含码的 B 核验句，含同版标签、installed.md 和内置 guide once-review。再给原样邀请。码只走本机标准输入。码和对话绝不发给 GitHub。
```

**First paste A’s verification line in B.** B checks the same tag’s `public/installed.md` and existing executable without installing. Stop if offline, missing or mismatched. Only then paste the original invitation privately in B to request one reply. Back in A say “Show the reply.”

**先在 B 贴核验句。** B 按同标签的 `public/installed.md` 核验已有程序，不安装。离线、缺失或不符就停。核验通过才把原邀请私下贴到 B，请它只回一次。回 A 说「看答复」。

Both models see the exchange. Access lasts 24 hours. Local plaintext stays until deleted. Chat tools may retain history and codes.

两边的模型都能看到问答。本机明文可查看 24 小时，需主动删除。对话工具可能另存记录和邀请码。

## Release files · 正式版文件

A pins the live stable tag (`vX.Y.Z`). Keep that tag for B. Stop on conflicts, missing files or an unverified client. Never use a search result or a branch for verification.

A 锁定实时正式版标签，B 沿用。核验冲突、文件缺失或无法核验程序就停。不要用搜索摘要或分支核验。

- Match `html_url` to `https://github.com/PeerFinch/peerfinch/releases/tag/TAG`.
- Read each guide at `https://raw.githubusercontent.com/PeerFinch/peerfinch/refs/tags/TAG/public/GUIDE`.
- For an approved install, replace `TARGET` in the ZIP filename from `once-install.md` with the first column of the single matching tools host row, e.g. `linux-amd64`. Use only that filename and `SHA256SUMS` at `https://github.com/PeerFinch/peerfinch/releases/download/TAG/FILE`. Check ZIP bytes and SHA-256 against the row and match the digest in the manifest before extraction.
- New or existing, verify executable size and SHA-256 against both `once-install.md` and `installed.md` before running. Another compatible release? Stop. Keep it unchanged. Never check it against the latest tag or install over it.

核对发布页，用同版原文读指南。经同意安装时，把 ZIP 文件名里的 `TARGET` 换成工具所在系统唯一匹配行的首列，例如 `linux-amd64`。只从同一发布页下载该包和校验清单。按该行核对 ZIP 大小与 SHA-256，并与清单核对哈希，全部通过才解压。无论新装还是复用，运行前都按 `once-install.md` 和 `installed.md` 核验程序大小与 SHA-256。另有兼容版就停，保留原版，不套用最新版的校验值，不覆盖。
