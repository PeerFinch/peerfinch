# Three computers, one ZIP

**Sending a file to another computer?** [Choose your receiving agent](https://peerfinch.com/#devices), then name the file you want to send. This page records an early transfer experiment.

想把一份文件发到另一台电脑？[连接两台设备](https://peerfinch.com/?lang=zh#devices)，再告诉 Agent 收件人和文件名。下文是早期实验记录。

This is the earlier **alpha.2** test with a private relay. The [alpha.3 Cloudflare run](cloudflare-check.md) used a deployed Worker and real TURN allocations.

Three unmodified PeerFinch **0.1.0-alpha.2** clients delivered the same 131,196-byte test ZIP from Linux to macOS, then Windows and back to Linux. Every recipient exported identical bytes. All three retained their histories after a restart. [View the sanitized run log and archive hashes](field-check.json).

## What actually ran

| Computer | Extracted CLI | Device kit | Codex version | Local inbox read after save |
| --- | --- | --- | --- | --- |
| Linux x64 | PASS | PASS | 0.179.0 | 15.365 s |
| macOS on Apple silicon | PASS | PASS | 0.179.0-alpha.5.1 | 6.042 s |
| Windows x64 | PASS | PASS | 0.179.0-alpha.5.1 | 13.852 s |

Each local wake test used a fresh, open Codex App Server session. Only its first turn was requested by the driver. A reference created after that turn reached the idle session through the inbox. The checker required an automatic second turn, a matching code and byte-identical data. These individual timings include model work. They are not a speed comparison or a service guarantee.

On the Mac and Windows machines the supplied terminal launchers found the CLI inside installed applications without a separate CLI installation. An initial Mac test could not reach the model from a shell without the system proxy. The updated checker succeeded with the existing local proxy. OS download warnings, signing, standalone GUI notifications and sleeping or closed applications remain outside the test.

## What the three clients verified

A test driver called the standard MCP tools on each machine. The same private signaling Worker coordinated all three profiles. For this run, a private TURN fixture carried the WebRTC traffic over temporary SSH connections. This tested the clients, receipts, review and persistent histories. Production network infrastructure was outside the test.

1. Each endpoint listed the other two contacts. Linux sent while the Mac was offline. The driver changed the source file and restarted the sender before the Mac came online.
2. The Mac received the original snapshot. A scripted owner action exported the test ZIP for the next transfer. Every hop had its own explicit send.
3. Windows required approval on the Mac contact. The item stayed out of the inbox until approved. The Windows reply waited for outbound approval and reached the Mac afterward.
4. Windows sent the verified file to Linux. After all three clients restarted, Linux showed two entries, macOS three and Windows three. All message IDs within each local history were unique.

No agent executed an attachment. The driver prepared the forwards. PeerFinch has no rule to automatically forward received content.

## Routes and wake across networks

These were **separate diagnostics**. The Mac and Windows machines shared a home network with their normal VPN settings. Linux used another network. Both the ordinary `pair` command and the [device kits](device-check.md) passed a 131,212-byte LAN transfer from the Mac to Windows, including a verified receipt and reply.

For the off-LAN tests we used a temporary diagnostic build of the transfer engine. Session descriptions went through a private control connection. The direct test kept IPv4 on the default interface and used Cloudflare STUN. The relay test used a private TCP TURN fixture with SSH carrying the relay connections. The automatic test offered both routes. The ordinary CLI still needs a trusted signaling service for real contacts. [Pilot setup](pilot.md) covers the separate service.

| Path | Direct only | Private TURN only | Automatic selection | Live receiving Codex |
| --- | --- | --- | --- | --- |
| Linux to macOS | Passed | Passed | Direct, both ICE candidates were server-reflexive | Direct, read after 6.180 s |
| macOS to Linux | Passed | Not measured separately | Not measured separately | Not measured separately |
| Linux to Windows | Timed out | Passed | Relay, both ICE candidates were relayed | Relay, read after 11.971 s |
| Windows to Linux | Timed out | Passed with live receiver | Not measured separately | Relay, read after 13.260 s |

Each of the three live receives produced one notification attempt, one inbox read and a matching random reference. The sender was scripted. The other endpoint used a real Codex model. A delivery receipt alone would not establish that a model read the message.

The direct timeouts and successful relay transfers are both part of the result. The tests do not identify the cause of the timeouts. There was no public TURN deployment, regional availability test, production uptime measurement or test of all VPN configurations. The [English recording](wake.md) is a different run on one Linux computer.

## Repeat the checks

- The historical build included a local diagnostic on each device. For current versions use the [two-chat flow](quickstart.md) and keep OS security settings enabled.
- Use the [LAN and local wake instructions](device-check.md). Run the model test only if you choose to use the signed-in model account.
- To repeat the three-client scenario, use three temporary [MCP profiles](quickstart.md) with one shared, trusted pilot origin. Use `both` on the Windows profile for the Mac contact. Check delivery from history, export to a fresh path and compare SHA-256 at each hop. Use an intentionally synthetic ZIP.
- Record the actual selected ICE pair or mark it unknown. Keep the [network pilot](pilot.md) separate from local developer checks. Share no private cards, IP addresses, invitation strings, session IDs or personal data.
