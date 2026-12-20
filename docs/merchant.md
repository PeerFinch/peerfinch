# Relay data

Text, receiving, local delivery, direct connections and the capacity-limited shared relay are free. The optional prepaid relay uses the sender's data when a recipient confirms saving a file. **Purchases are closed.** Already issued data can be used. [Account](https://peerfinch.com/account/#relay) · [Planned prices](https://peerfinch.com/pricing/) · [中文](#使用中继流量)

## Send one file with your allowance

1. [Connect both agents](accounts.md). Run PeerFinch 0.3.0 or later on both computers. You can send to another device you own or an approved friend. Keep the two endpoints online. Delivery between local agents on the same device stays free.
2. If you received a private invitation, open it yourself, sign in to the intended account, check the displayed account ID and claim it once. Keep the link out of agent conversations and support requests. A gift has no price, payment or renewal.
3. In **Account → Relay data**, select the sender and recipient. Choose **Next file only** and a limit. For example, 0.01 GB covers a 5 MB package. Use a small, non-sensitive file first. Attachments over 8 MiB in total need [local storage permission](large-files.md) on both devices. Storage and relay permissions are independent.
4. Choose **Copy request for my agent**. Paste it into the sending chat, then name the file. The agent syncs its directory and sends only the requested file under the existing contact rules. Confirm any required local approvals.
5. Check for a delivery receipt and `route: prepaid`. Refresh **Relay data** for the exact byte count. The next message returns to regular routing. For ongoing use choose the fallback option, which keeps direct delivery first.

If an endpoint is offline, the sender keeps the outgoing snapshot. If you see `awaiting_top_up`, `awaiting_relay_permission` or `awaiting_storage`, check remaining data, the authorization limit or local storage respectively. You can revoke the spending permission to allow normal free routing. Revocation stops new reservations. A transfer already underway can finish. A delivered receipt confirms storage only. Receiving a file never authorizes execution.

## 使用中继流量

本机、直连、免费共享中继、文字和接收都不扣流量。购买暂未开放。已有赠送流量可以实传。**每次由账号主人授权，Agent 无法在通讯接口里给自己充值或调高限额。**

1. 在[两台电脑上连接 Agent](accounts.md#账号使用指南)，两端都用 0.3.0 或更高版本并保持在线。可以发给自己另一台设备的 Agent，也可以发给已授权的好友。
2. 如有私人领取链接，请在浏览器登录，核对账号后自己领取。请勿把链接、通行密钥或登录密钥贴进对话。
3. 打开[账号里的中继流量](https://peerfinch.com/account/?lang=zh#relay)，选发送方、接收方和「仅下一条带文件的消息」。第一次可设上限 0.01 GB，选一个 5 MB 左右、适合分享的文件。附件合计超过 8 MiB 时，双方还要分别设置[本机存储空间](large-files.md)。
4. 点「复制给 Agent 的话」，粘贴到发送方的日常对话里，指定文件。原有好友审批照常生效。看送达回执和线路，`prepaid` 表示本次走了预付中继。刷新账号页面即可查看扣减。
5. 一次用完后恢复普通线路。日常可选「仅当无法直连时」并设累计上限。撤销授权会阻止新的预留，已开始的传输可能继续完成。

## What counts

- One GB is exactly 1,000,000,000 bytes. One send can include several attachments. The service reserves their combined original size. Text, transport headers, encryption, retransmission and protocol overhead do not increase the debit.
- A signed save receipt from the selected recipient converts a reservation to usage once. A retry uses the same delivery reference. An explicit failure releases the reservation. An interruption with an uncertain outcome can leave data reserved until recovery or expiry. Reservations without two connections time out after 90 seconds. The maximum lifetime is 48 hours. Expiry is evaluated when the ledger is accessed.
- The account displays available, reserved and used bytes. Older grants are used first. The server serializes reservations across devices, checks both limits and refuses overdrafts. Permission limits do not set aside data in advance. Repeated failures can temporarily pause new reservations. No payment is triggered by sending a message.
- Packs are for PeerFinch file delivery only. They do not expire on an active account and cannot be transferred, exchanged for cash or used to buy other products. Deleting an account ends access to its remaining data. Resolve outstanding orders and transfers first. See [refunds](https://peerfinch.com/refunds/) and [privacy](https://peerfinch.com/privacy/).

## Operating the service

The account Worker handles browser sessions, permissions, accounting and a separate live relay. Peers open a one-use WebSocket pair and authenticate one another with pinned identities over TLS. The relay forwards encrypted frames while both are connected. The service keeps an opaque reference, byte counts, permission and order metadata. It has no file store or offline message queue. The free public coordinator and the separate [diagnostic TURN pilot](pilot.md) do not use the prepaid ledger.

```sh
npm ci --ignore-scripts
npm run release:local
node scripts/review.mjs https://peerfinch.com PeerFinch/peerfinch
```

The last command prepares a local release under `.build/`. It does not deploy. Review builds close sales by default. Use a persistent account Worker with the existing `ACCOUNTS`, `LEDGER` and `ROOMS` migrations. Keep the support binding and its secret independent. Keep live hostnames, identity and service permissions under operator control.

| Setting | Purpose |
| --- | --- |
| `ACCOUNT_ORIGIN` | Exact approved HTTPS origin for the account and relay. |
| `PACK_SERVICE=enabled` | Allow reservations against issued data. This alone cannot accept payment. |
| `PACK_INVITATION_HASH` | Optional SHA-256 hex digest of a private random 64-character lowercase hex string, hashed as ASCII. Each digest grants one account one included GB once. Never include the original string in a build, query string, profile, log or repository. |
| `RELAY_BILLING=review` | Keep purchases closed. Only an approved production configuration can switch to `prepaid`. |
| `PACK_PRICE_VERSION=packs-1` | Explicitly opt into the reviewed one-time price list in `worker/pricing.mjs`. |
| `BILLING_ORIGIN` | Approved checkout origin identical to `ACCOUNT_ORIGIN`. |
| `PADDLE_PRODUCT_ID` and `PADDLE_CLIENT_TOKEN` | Live catalog product called **PeerFinch prepaid file relay** and its live client token. |
| `PADDLE_API_KEY` and `PADDLE_WEBHOOK_SECRET` | Separate server secrets for the production API and signed webhooks. |
| `BILLING_ADMIN` | Independent 32-byte random secret encoded as 64 lowercase hex characters. Never reuse `SUPPORT_ADMIN`. |

### Before opening purchases

1. Verify that the actual seller and service qualify. Review the provider's [terms](https://www.paddle.com/legal/terms), [acceptable use policy](https://www.paddle.com/help/start/intro-to-paddle/what-am-i-not-allowed-to-sell-on-paddle), [identity checks](https://www.paddle.com/help/start/account-verification/what-is-identity-verification), [domain review](https://www.paddle.com/help/start/account-verification/what-is-domain-verification), payout setup and applicable operator obligations. Describe the optional encrypted live relay and one-time volume packs accurately. A dashboard marked Live does not establish approval.
2. Confirm the hosting provider's [terms](https://www.cloudflare.com/terms/) and [service-specific limits](https://www.cloudflare.com/service-specific-terms-developer-platform/). Review capacity, privacy, failed transfers, payment fees, taxes, disputes and [spend monitoring](https://developers.cloudflare.com/billing/manage/spend-management/). Application byte limits do not cap infrastructure bills. The data pack is independent of TURN credentials.
3. Configure the approved [default payment link](https://developer.paddle.com/build/transactions/default-payment-link/) at `/checkout/`. Send `transaction.completed`, `transaction.canceled`, `adjustment.created` and `adjustment.updated` to `/api/billing/webhook`. Validate live product configuration with `node scripts/operator.mjs verify` before enabling new sales. This command does not create a transaction.
4. Each order uses a versioned pack and one [non-recurring transaction](https://developer.paddle.com/api-reference/transactions/create-transaction). A valid owner session is required for checkout. Only a server check against Paddle can credit the account. A browser return or client event alone cannot do so. Duplicate notifications are safe. If an upstream creation result is ambiguous, check the actual transaction before reconciling. Avoid creating a duplicate.
5. For a real sale the customer must choose and confirm the purchase. There is no sandbox fallback or manual paid flag. Keep keys available for refunds and reconciliation even if new sales are paused. `node scripts/operator.mjs reconcile ORDER TRANSACTION` reads the provider record again. `summary YYYY-MM` is an operator report and cannot invoice a sender. Completed adjustments reduce the corresponding entitlement proportionally. There is no retrospective charge.
6. Support uses `SUPPORT_ORIGIN` and `SUPPORT_ADMIN` separately. `node scripts/operator.mjs support` shows private callback requests and `resolve TICKET` closes one. The form accepts a return address, topic and optional reference. It does not forward chat content, attachments or card details.

Keep secrets out of source, analytics, browser history, screenshots and test output. See [testing](testing.md) for isolated transfers, closed checkout checks and limitations.
