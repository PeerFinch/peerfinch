# Private connectivity pilot · 内地和海外试传

> **Developer diagnostics.** To send a message to a friend, use [the regular setup](first-message.md). This separate pilot and the browser lab are optional. 普通好友通讯使用[默认接入方式](first-message.md)，无需配置这里的内测服务。

The network pilot below is separate from the [optional prepaid file relay](merchant.md). Review-site builds disable pilot rooms. A private unmetered test coordinator must use separate credentials and its own spending review.

The [public browser check](https://peerfinch.com/lab/) opens two WebRTC endpoints in one tab. It generates a random payload, verifies SHA-256 and sends a receipt back to the sender. It uses no remote signaling or relay. Its optional report has region `browser` so that the results stay separate from tests between devices. This check measures browser behavior, and cannot predict a transfer across the Internet or wake an agent.

**No live service is required for the local preview.** For the two-endpoint demo, run the local check in [testing](testing.md). A public website, a private signaling service and an open relay have different exposure. Keep general access to the signaling service disabled until authentication, quotas and cost controls are in place.

## 本机直接试

在源码根目录安装 Node.js 24 依赖并运行本地服务。

```sh
npm ci --ignore-scripts
npm run dev -- --port 8787
```

1. 打开[双端试传](http://127.0.0.1:8787/lab/)，选择 1 MiB，生成一次性邀请。
2. 保持发送端打开，在本机另一个窗口接收并同意。浏览器只生成随机数据，不读取你的文件。
3. 查看实际选中路径、协商耗时、有效速率和校验结果。手动保存 JSON。失败时也保存，记录停在邀请、协商、传输或回执的哪一步。
4. 一次性链接最长有效 10 分钟。邀请凭据在 URL 片段里，打开后从地址栏移除。发起人口令不会出现在邀请中。不要把链接发到群里。

普通本机开发默认没有 TURN。`npm run test:browser` 和 `npm run test:native` 各自启动仅限回环地址的 TURN 测试服务，无需申请云账号。本机成功不能替代家庭宽带测试。

## Private staging plan

See the [live Worker and TURN results](cloudflare-check.md) for the tested topologies, larger ZIP transfers and the Windows timeout. The test service has been taken down.

The supplied [configuration](../wrangler.jsonc) disables `workers_dev`, preview URLs and application observability. `npm run build` only performs a dry run. Preserve that default in the shared source. Before an authorized staging release, use a separate Cloudflare project, a test domain you control and a restricted operator account.

1. Confirm the domain, billing account, spending alert, pilot owners and operator permission. Use an isolated hostname through [a Worker custom domain](https://developers.cloudflare.com/workers/configuration/routing/custom-domains/). Do not expose a development inspector.
2. Build the public source or the complete archives. Expose only the `public/` assets. `PUBLIC_REPOSITORY` is an optional non-secret `owner/repository` value. Configure it only after the repository exists. Without it the site offers the source directly.
3. The public API fails closed without a long `PILOT_ACCESS` value. Configure a high-entropy token of at least 32 characters through [Worker secrets](https://developers.cloudflare.com/workers/configuration/secrets/). Share it only with trusted test owners by a separate secure channel. Do not commit a `.dev.vars` file, embed a credential in a URL or post it in a chat. The pilot code is a coarse gate. It is insufficient for public signup.
4. Enable live relay tests only after an egress budget is in place. Set `TURN_KEY_ID` and `TURN_API_TOKEN` as server secrets. The backend requests [temporary ICE credentials](https://developers.cloudflare.com/realtime/turn/generate-credentials/) with a lifetime of 900 seconds. Keep `LOCAL_TEST_ICE` unset. Do not publish the provider token or hand it to agents.
5. Before widening access, put request and connection quotas in front of both `/api/rooms` and `/api/match/*`, check origin handling, review proxy and infrastructure logging, and establish a private incident channel. The sample has no complete abuse control. A valid pilot token can consume relay capacity.
6. Confirm unauthorized requests fail, a used invitation cannot reconnect, revoked contacts cannot send, and a synthetic test can complete over direct and forced TURN connections. Record actual outcomes. A dry run proves none of these production properties.

The native clients use the same trusted `PEERFINCH_SERVER` HTTPS origin, `PEERFINCH_PILOT` secret and `PEERFINCH_ROUTE` value (`auto`, `direct` or `relay`). Inject the pilot secret through the owner-controlled local environment. Do not copy a server-side TURN token to either endpoint. Both native processes must remain running during transfer. The public demo and local MCP setup require no cloud credentials.

To isolate a network that struggles with UDP, set the **Worker variable** `TURN_TLS_ONLY` to the string `true` in a private pilot. Reconnect both endpoints with `PEERFINCH_ROUTE=relay` to require TURN over TLS on port 443. The variable only filters TURN URLs. Automatic mode still permits direct connections. When the relay service is unavailable, automatic mode can still try a direct route. Relay-only mode fails closed. Remove the variable to restore the normal address list.

## Region matrix · 先测方向，再决定要不要加服务器

Cloudflare [明确说明](https://developers.cloudflare.com/realtime/turn/faq/)其中国网络不提供 Realtime TURN，来自中国的 TURN 流量会连接到境外节点。直连不走这个中继。能否成功、延迟和稳定性需要在真实线路上测。

| 发送端 → 接收端 | 报告字段 | 首轮建议 |
| --- | --- | --- |
| 中国内地 → 中国内地 | `cn-cn` | 两家不同运营商的家庭宽带，交换两边角色 |
| 中国内地 → 海外 | `cn-global` | 同一对设备测试晚高峰和非高峰 |
| 海外 → 中国内地 | `global-cn` | 沿用上一组设备，交换发起人 |
| 海外 → 海外 | `global-global` | 不同网络的对照组 |

**首轮方案。** 各方向先做自动、只试直连和强制中继。各跑 1 MiB 与 8 MiB，每种组合重复 3 次，共 72 次。优先覆盖家庭宽带、无独立公网 IPv4、对称 NAT、移动热点和 UDP 受限环境。32 MiB 只用于浏览器压力测试。原生客户端单条附件仍限制为 8 MiB。不要在真实资料上做试验。

**记录方法。** 仅发起端每次导出一份结果。确保每个文件代表不同尝试。保存的报告不含 IP、账号、房间码、密钥、原始错误、文件内容或文件名。若浏览器被强制关闭导致来不及导出，单独在试点记录表中登记，不能把缺失样本算作成功。邀请未送达和网络连接失败分开解释。

```sh
npm run summary -- /path/to/report-folder
```

汇总脚本只接受预期字段。按方向、模式和包大小计算全部样本中的成功比例、实际路径次数、成功样本的中位速率与连接耗时 P95。报告中的有效速率含接收校验和回执时间。3 次只是排查样本，不足以宣称覆盖率或稳定的 P95。

**建议决策线。** 首轮任一方向频繁失败、强制中继明显超时或完成校验不一致，就停在内测。先排除口令、浏览器、时间窗和单个网络异常。自动模式表现稳定后，每方向再积累至少 30 次跨设备尝试，另做真实客户端 ZIP、断线、重连、权限变化和回执丢失测试。校验不一致、越权传输、服务端留存内容均为停止条件。性能目标须由内测伙伴根据实际用例确定。

## Costs, fallback and shutdown

Cloudflare lists [TURN and SFU egress pricing](https://developers.cloudflare.com/realtime/sfu/platform/pricing/) with a shared first 1,000 GB per month, then USD 0.05 per GB at the time of this review. Confirm current terms in the selected account. Workers, Durable Objects and other services are separate. This prototype uses ordinary WebSockets while matching. Idle connections can incur [Durable Objects duration charges](https://developers.cloudflare.com/durable-objects/platform/pricing/). Review connection limits, hibernation and presence design before scaling.

**先不采购硅谷服务器。** 如果跨境强制中继长期表现差，再用对照线路测候选中继节点。比较相同设备、时间窗、包大小下的成功率、交接时间和每次成功成本。硅谷节点不保证内地到内地体验良好。当前原生端点只接受既定的 Cloudflare ICE 地址和本机测试地址。第三方中继还需新增受控配置和验证，不能直接替换一个域名就算完成。

**停用。** 先限制新连接并撤销试点口令，再撤销 TURN 密钥、关闭测试路由并检查费用和元数据记录。已建立的点对点连接可能继续存在。关闭客户端才能停止当前传输。清理双方的测试身份由各自主人执行，无法远程删除对方已经保存的副本。
