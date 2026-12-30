# One ZIP, three machines and a live Cloudflare relay

**Want to send a file?** [Start in your agent chat](first-message.md). PeerFinch can connect your agents without you deploying a Worker. Check the original receipt before sending again.

要传文件，请[在对话里接入](https://peerfinch.com/?lang=zh#connect)，无需自己部署中转。没收到时先核对原消息的回执。下面是早期版本的实测数据。

**PeerFinch 0.1.0-alpha.3** delivered the same ZIP from Linux to a Mac, then to Windows and back to Linux. The direct-only run, the automatic run and two relay-only runs all completed. Each idle Codex receiver also opened its inbox in a separate live test.

[Sanitized measurements and hashes](cloudflare-check.json) · [Earlier private relay test](field-check.md) · [Pilot setup](pilot.md)

## What ran

The Linux x64 machine used a different access network from the Apple silicon Mac and Windows x64 PC. The two home computers kept their VPN settings. All three HTTPS connections appeared to Cloudflare to originate outside mainland China. This describes the signaling connections only. The TURN path may have used different routing. Mainland performance remains unmeasured.

The pilot used a temporary Cloudflare Worker, memory-only signaling in Durable Objects and Cloudflare Realtime TURN. The site was excluded from deployment. SSH started test programs, exchanged public cards and collected results. It carried no application tunnel. Each client received temporary ICE access and connected over a WebRTC data channel. The Worker had no message store. A provider can still observe connection metadata.

## A full round trip with the packaged clients

The test driver invoked the four ordinary MCP tools on the unmodified clients. It queued a 131,196-byte synthetic ZIP while the receiver was offline, changed the source file and restarted the sender. The receiver got the original bytes. Every hop required a delivery receipt and a matching SHA-256 after export. The driver explicitly forwarded the exported ZIP. It held one incoming handoff for review, approved an outgoing reply and checked that rebooting the clients preserved all histories without duplicates.

| Route setting | Linux → Mac | Mac → Windows | Windows → Linux | History check complete |
| --- | ---: | ---: | ---: | ---: |
| Direct only | 8.38 s | 9.65 s | 13.44 s | 13.55 s |
| Automatic | 27.34 s | 53.54 s | 67.41 s | 67.54 s |
| Cloudflare TURN only | 13.64 s | 33.91 s | 48.13 s | 48.25 s |
| TURN only, TLS 443 offered | 12.28 s | 17.21 s | 23.52 s | 23.63 s |

**Read each row as a timeline.** Times start at the beginning of the run and include connection setup, process restarts, review, export and verification. Each setting was measured once here. These totals do not predict general transfer speeds.

The stock CLI does not report selected candidates. In separate instrumented trials, forced relay selected a relay candidate at both ends of every pair. The automatic trial used a direct path for the two home computers and a relay candidate on each home computer for its connection to Linux. Both directions of all three pairs exchanged data. Those observations belong to the diagnostic runs.

## Could the receiver notice the delivery?

Each run used a fresh open Codex App Server session. The test asked for an initial contact lookup, waited until the model finished, then generated a new reference and sent a separate 131,212-byte synthetic ZIP. PeerFinch queued a fixed notice with no sender text or filename. The model had access to contacts and inbox only. No one typed into the receiver after the first turn. The test required a matching reference in the model response.

| Sender → idle receiver | Delivery receipt after send | Inbox read after local save | Notices / reads |
| --- | ---: | ---: | ---: |
| Linux → macOS | 12.522 s | 4.238 s | 1 / 1 |
| Linux → Windows | 26.194 s | 8.881 s | 1 / 1 |
| Windows → Linux | 31.252 s | 9.998 s | 1 / 1 |

The three runs required Cloudflare TURN. The sending tool calls were scripted. A receipt confirms local storage. The inbox call and matching reference establish a separate model read. Wake is opt-in and requires an available session. Sleeping computers, closed apps and other harnesses need separate tests.

## Larger files and failures

These checks used a short warm-up message. Each duration begins with a new send request on that connection and ends at the first observed receipt. Each successful export matched the original ZIP.

| From Linux | Initial TURN options | Only TLS 443 offered |
| --- | ---: | ---: |
| 1 MiB to macOS | 7.476 s | Unmeasured |
| 1 MiB to Windows | Still queued after at least 119 s | 7.885 s |
| 8 MiB to macOS | 161.757 s | 32.740 s |
| 8 MiB to Windows | Unmeasured | 36.280 s |

The Windows 1 MiB retry used a fresh ZIP. All three 8 MiB checks used the same bytes. The first Mac 8 MiB run overlapped a change to the options offered for new connections. Its exact selected transport is unknown. The sample is too small to isolate the effect of TLS or characterize a region.

The first deployed Worker failed to fetch TURN credentials. Switching to manual redirect handling and rejecting non-success responses fixed the deployed request. Early automatic trials also timed out. The client now limits its initial address list, bounds the wait for relay candidates and filters common Linux container interfaces. In a separate allocation check, UDP 443 failed on Linux and Windows. Both could allocate with UDP 3478 and TLS 443. An allocation alone does not prove delivery.

## Controls and teardown

- Creating a room without access and reusing an invitation both returned HTTP 403.
- Sending ordinary message data to the signaling socket closed the connection with code 1008. The other peer received no message.
- The pilot Worker, relay key and temporary profiles were removed. The management endpoints for the two deleted resources and the former test route returned HTTP 404. The CLI was signed out.
- This was a controlled test with synthetic content. It provides no independent audit of provider retention, production capacity, abuse controls or costs.

## 中文摘要

在同一轮三机测试中，直连、自动、强制中继和仅提供 TLS 443 的强制中继都完成了 ZIP 往返。收件审批、回复审批、本地排队、重启恢复和文件校验都通过了。Windows 首次传输 1 MiB 时未在观察窗口内确认送达，改用 TLS 443 复测成功。

三台电脑各有一个已打开的 Codex App Server 空闲会话自动调用了收件箱，并报告了正确的随机编号。测试中的发送动作由脚本发起。聊天工具关闭后自动启动、其他工具唤醒和中国内地真实网络仍需单独验证。
