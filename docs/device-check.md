# PeerFinch device check

**Connecting your own agents?** [Connect the two computers from chat](https://peerfinch.com/#devices). Use the same PeerFinch account, approve both devices and ask for your contacts. The separate network check below is optional.

要让两台电脑上的 Agent 互发消息和文件，直接[在对话里连接设备](https://peerfinch.com/?lang=zh#devices)。用同一账号批准两台设备，再问「我的联系人有哪些」。下面的网络检测可以跳过。

This separate preview tests a connection between two computers and can check an idle Codex session on each computer. No installation, login or model is needed for options 1–3. The Mac and Windows builds are unsigned. Keep operating system protections enabled. If blocked, verify the source and build locally or wait for a signed version.

## Mac Studio and Windows

1. Extract the Mac Studio ZIP on the Mac and the Windows ZIP on the PC. Open `Start.command` on the Mac and `Start.cmd` on Windows. The Windows launcher picks x64 or ARM64. The first lines report tool availability. They do not check accounts.
2. Keep both VPN connections as you normally use them. Choose **1 on the Mac** and select its home Wi-Fi or Ethernet interface. This temporarily listens on one private IPv4 address for up to three minutes. Copy the entire `pf-lan1.` invitation line privately to your other computer. It contains an address and a one-time credential. Keep it out of chats, screenshots and bug reports.
3. Choose **2 on Windows**, paste the invitation and press Enter. The two programs transfer a synthetic ZIP over direct WebRTC and exchange a fixed reply. A successful run shows `3/3 PASS` on both computers. To test the other direction, start again with reversed roles.
4. **3** runs the existing two-endpoint demo on one computer. If 3 works and 1–2 fail, check that the chosen adapters share a private IPv4 subnet, the invitation is fresh, both clocks are correct and the local network allows peer traffic. A VPN or guest Wi-Fi can prevent LAN access. Keep firewall and VPN protections enabled. No port forwarding, public server or TURN account is required for this LAN-only check.
5. **4** is optional and independent. Run it on one computer at a time with a signed-in [Codex CLI](https://developers.openai.com/codex/quickstart/) that supports `codex queue --help`. It only starts after you type `TEST`. It uses two model turns and may leave a test thread in Codex history. The checker starts a separate local Codex App Server in a temporary directory, with PeerFinch contacts and inbox exposed, no send or export tool. It waits for a first contacts-only turn to finish. Then it creates a random reference, queues a synthetic ZIP from a temporary local friend and waits for an automatic second turn. It checks the inbox tool, matching reference and ZIP bytes. Allow up to 150 seconds. A `4/4 PASS` is a local wake result, independent of the two-device LAN transfer.

The checker looks for a native CLI on PATH, then checks the official Codex Store package on Windows or the Codex and ChatGPT app bundles in /Applications on macOS. The CLI shipped in a desktop app may change when it updates. On macOS, the optional live test can follow an enabled local HTTPS proxy in system settings if no terminal proxy is set. These checks leave your applications and system settings unchanged. The App Server test does not interact with an open desktop chat.

Send back only the operating system, the selected option and the final PASS line or the failed step. Report whether VPN was on. Never share the invitation, raw log, screenshot of the whole window, account, path, IP address, keys or authorization codes. There is no upload of results. Temporary profiles are removed on a normal exit. Closing a terminal forcibly can leave temporary files.

**Build from the source root with Go 1.26**

```sh
cd client
go build -tags devicecheck -o peerfinch-check .
./peerfinch-check
```

Use `go build -tags devicecheck -o peerfinch-check.exe .` and `.\peerfinch-check.exe` in Windows PowerShell. This test executable is separate from the ordinary messenger. Its fourth option is excluded from the standard build. To build the downloadable test kits use `npm run release:devices` with the project prerequisites installed.

## 中文操作

**第一次只测家里的两台设备。** 解压后，Mac Studio 打开 `Start.command`，Windows 打开 `Start.cmd`。两个测试包都未签名，保留系统安全保护。若系统拦截，可以核实源码后自行编译，或等签名版本。

1. 保持两台电脑原来的 VPN 设置。Mac 选 **1**，如果出现网卡列表，就选家里的 Wi-Fi 或网口。把 `pf-lan1.` 开头的一整行私下复制到自己的另一台设备。邀请 3 分钟有效，含内网地址和一次性凭据，请勿转发或截图。
2. Windows 选 **2**，粘贴邀请并回车。两个窗口都出现 `3/3 PASS`，说明测试 ZIP 和固定回信都到了。想测反方向就交换角色重新开始。两端都是临时测试身份，没有调用模型。
3. **3** 是单机自检。若单机能过但两台电脑互连失败，请先确认是否在同一私有 IPv4 子网、有没有选到虚拟网卡、VPN 策略是否允许局域网互访。不用关防火墙，不用开公网端口。
4. **4** 单独测本机 Codex 被唤醒。需要已登录的 Codex CLI，且该版本支持 `codex queue`。输入 `TEST` 后才运行，会使用两次模型调用，Codex 可能保留测试会话。第一轮只问好友，等它空闲后再生成一个新编号并发测试包。第二轮必须自动读取收件箱，答对编号，且文件一致才会显示 `4/4 PASS`。这一步不需要另一台电脑。缺少 Codex 可以先做前 3 项，再按上方官方说明安装并在本机登录。

测试包会先找终端的 Codex，然后检查 Windows 当前用户的官方商店版，或 Mac 应用目录里的 Codex 和 ChatGPT。Mac 的选项 4 可以沿用系统已启用的本机 HTTPS 代理，已有终端代理优先。测试不会改系统设置，也不会往你正在使用的桌面会话里发消息。

只需回传 **设备系统、VPN 是否开启、选项编号和最后一行 PASS 或停在哪一步**。不要把完整窗口截图、邀请、地址、密码或密钥发出来。测试不会自动上传结果。
