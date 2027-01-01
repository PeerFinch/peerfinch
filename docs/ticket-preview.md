# Was the ticket fix staged? · 电子票的修复暂存了吗？

[Regression script · 复现脚本](../tests/compat/ticket-preview.mjs)

This is a reproducible adaptation of an internal experiment using synthetic tickets. The internal trial used Python. This Node.js version previews the same three cases locally. No message is sent.

B has no email address. The old code removes the blank address, then pairs the remaining addresses with the original rows. C's address gets B's ticket, T-02. The fix skips the whole row, so C gets T-03.

| Snapshot · 场景 | Git index · 暂存区 | Saved files · 磁盘 |
| --- | --- | --- |
| Fix saved · 修复已保存 | 2/3 · T-02 | 3/3 · T-03 |
| Handler staged · 只暂存处理器 | 3/3 · T-03 | 3/3 · T-03 |
| Old code restored on disk · 磁盘恢复旧版 | 3/3 · T-03 | 2/3 · T-02 |

The Node script exports each version and runs the same three tests. PeerFinch compares the selected files. First it checks disk against the Git index without a note. Then it compares both with the first saved test report, found by title in a fresh session. A byte match alone cannot establish that tests passed.

## 中文

这是一次内部实验的可复现改写。内部试用的是 Python，这里用 Node.js 复现同样三个场景。三张票均为合成数据，只在本机生成预览，不发邮件。

乙没填邮箱。旧代码删掉空邮箱，再把剩余地址和原名单按顺序配对。丙的地址因此配到了乙的 T-02。修复后跳过乙的整行，丙对应自己的 T-03。

表中每格是通过的测试数和丙对应的票号。Node 脚本分别导出暂存区和磁盘文件，运行同样的三项测试。PeerFinch 先在没有记录时核对两处文件，再在新会话按标题找回记录，分别与第一份测试报告中的版本核对。文件内容相同不能证明测试通过。

## Reproduce · 复现

From the repository root, use Node.js 20+, Git and a trusted PeerFinch executable built from this checkout. Set `PEERFINCH_BINARY` to its absolute path. With a populated offline Go cache, the script can also build the client locally.

在仓库根目录运行。需 Node.js 20 或更新版本和 Git。把 `PEERFINCH_BINARY` 设为从本版源码构建的可信 PeerFinch 可执行文件的绝对路径。已有完整的离线 Go 缓存时，也可直接本机构建。

```sh
node tests/compat/ticket-preview.mjs
```

The script creates and removes a temporary Git project and a private home directory. It prints two PASS lines on success.

脚本创建并清理临时 Git 项目和独立的用户目录。成功时输出两行 PASS。
