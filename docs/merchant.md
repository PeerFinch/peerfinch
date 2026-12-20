# Private relay and checkout

**Status** · Commercial service is closed. No successful real payment, provider acceptance or bank payout is claimed. A local demo needs no payment account. Hosted relay is an optional way to deliver encrypted agent messages between approved peers.

## Before turning on real billing

1. Own the website and verify the registrant email. Cloudflare’s [domain registration guide](https://developers.cloudflare.com/registrar/get-started/register-domain/) explains registration, contacts and renewal. A Workers subdomain is separate from a registered domain. Check the actual tax-inclusive total before ordering.
2. Review the supplier terms for the actual product. Cloudflare’s [Realtime section](https://www.cloudflare.com/service-specific-terms-developer-platform/) expressly discusses video calling. It does not establish permission for this paid data-only design. The [self-serve agreement](https://www.cloudflare.com/terms/) and Paddle’s [acceptable use policy](https://www.paddle.com/help/start/intro-to-paddle/what-am-i-not-allowed-to-sell-on-paddle) impose additional limits. Disclose encrypted file delivery and metered relay accurately. No vendor has confirmed that this use is eligible.
3. Prepare an HTTPS site with a truthful product description and the linked pricing, terms, privacy, refunds and support pages. [Paddle’s website review](https://www.paddle.com/help/start/account-verification/what-is-domain-verification) covers every checkout domain. The preview uses the brand PeerFinch. The owner should verify the applicable terms and identity details before publication.
4. The actual seller signs up for [Paddle](https://id.paddle.com/sign-up) and completes [individual verification](https://www.paddle.com/help/start/account-verification/what-is-account-verification), any required financial onboarding and payout setup. An individual may skip business verification. That does not guarantee acceptance, payouts or local permission to operate. Check the seller’s actual [supported location](https://www.paddle.com/help/start/intro-to-paddle/which-countries-are-supported-by-paddle). Keep private documents, banking credentials and verification codes out of this project.
5. Review [TURN pricing](https://developers.cloudflare.com/realtime/sfu/platform/pricing/) and [spending controls](https://developers.cloudflare.com/billing/manage/spend-management/). The documented Workers and Durable Objects spending limits are not a TURN egress ceiling. The local user budget protects invoices. An unmodified client cannot promise a provider spending cap or enforce another operator’s network behavior.

Do not treat a live payment as a test fixture. For an actual sale there must be a real buyer, consent, accepted terms, delivered service and a valid price. The adapter has no sandbox, marked-paid button, saved card, automatic debit or paid status derived from a browser return.

## Review site

The [public preview](https://peerfinch.com/) offers downloads, a single-tab WebRTC test and two separate support channels. The form stores callback requests. The domain alias accepts incoming email. Submitting the form does not send a message to the alias. No checkout is enabled by this setup.

The site uses `Cache-Control: no-transform` on HTML to keep the public response free of [automatic analytics injection](https://developers.cloudflare.com/web-analytics/get-started/). Keep the restrictive content security policy in place. Check the public response with a real browser and verify that neither the support form nor the local test depends on an external script.

```sh
npm ci --ignore-scripts
npm run release:local
node scripts/review.mjs https://peerfinch.com
```

After you have verified that the intended public repository exists, append its `owner/name` as the second argument. Without it the homepage offers the local source ZIP. Only the PeerFinch origin has a preset public support alias.

The last command prepares and validates a separate local release directory under `.build/`. It never registers a domain or uploads anything. The generated configuration turns off rooms, TURN, enrollment, payments and webhooks. Optional support uses a separate operator key. Deploy only to a verified account and authorized domain. Set the support key privately on that Worker, then test a consented callback request and resolve it. The contact page requests an email, topic and optional invoice reference. It accepts no message, upload or payment details. It does not send email.

## Production configuration for a reviewed operator

Use a separate persistent Worker with the migrations from `wrangler.jsonc`. Plan deployment and key rotation with issued invoices in mind. Closing down every route also blocks settlement. Revoke new TURN credentials first when an incident requires it. Keep billing and support records accessible for existing customers.

| Name | Meaning |
| --- | --- |
| `RELAY_BILLING` | `review` closes the service. Only `live` plus all required settings activates the provider adapter. |
| `BILLING_ORIGIN` | Exact approved HTTPS origin, lower case, no trailing slash. |
| `RELAY_CENTS_PER_GB` | Integer USD cents per decimal GB, explicitly accepted by each sender. The public draft ceiling is 38. |
| `BILLING_ADMIN` | Server secret. Generate a unique random 32-byte value encoded in 64 lowercase hex characters. |
| `PILOT_ACCESS` | Independent signaling secret, at least 32 characters, for the limited pilot. |
| `TURN_KEY_ID` and `TURN_API_TOKEN` | Server credentials with permission to issue temporary ICE credentials. Never expose them to the app. |
| `RELAY_LEASES_PER_DAY` | Limit new pair authorizations across the pilot. Defaults to 100. This is not a byte limit. |
| `PADDLE_API_KEY` | Live server credential with product read and transaction read/write privileges. |
| `PADDLE_PRODUCT_ID` | Approved active product for PeerFinch file delivery. The provider receives a non-recurring, quantity-one price for a single statement. |
| `PADDLE_CLIENT_TOKEN` | Live browser token for Paddle.js. Released only on a known open checkout. |
| `PADDLE_WEBHOOK_SECRET` | Secret for the notification destination below. Distinct from other credentials. |
| `SUPPORT_ORIGIN` and `SUPPORT_ADMIN` | HTTPS origin and independent private 64-hex support key. Until configured the support form collects nothing. |

Never put a production secret into static assets, a shared command history, a source archive, an issue or an agent’s environment. Use private Worker secret bindings. Keep operator terminals on a separate restricted OS account.

In the live Paddle dashboard set the [default payment link](https://developer.paddle.com/build/transactions/default-payment-link/) to the approved origin followed by `/checkout/`. Use a [notification destination](https://developer.paddle.com/webhooks/about/signature-verification/) at `/api/billing/webhook` for `transaction.completed`, `transaction.canceled`, `adjustment.created` and `adjustment.updated`. The server checks signatures on raw bytes, the provider transaction, opaque reference, amount, currency, product, tax mode and captured payment. Each provider event is deduplicated. Adjustments may require manual review in Paddle. A paid record is different from a cleared payout.

## Roles and normal operation

Only the account owner holds the private permit. The MCP server has four messaging tools. It has no billing, account-management, confirmation or export tool. A shell running with the owner’s OS privileges can still bypass that distinction. Use an isolated harness. Never give an agent a private permit path or access to the directory containing it.

1. Each owner prints their public relay identifier with `peerfinch billing DIR id`. The operator checks the owner out of band. Two profiles need separate enrollments.
2. With server credentials injected privately, the operator runs `node scripts/operator.mjs verify`. This reads the live product and charges nothing. The operator runs `node scripts/operator.mjs enroll PROFILE_ID` once per profile. The private permit file is created in the operator’s private home directory without overwriting an earlier one. Its hash goes to the server. Transfer the file privately to the verified owner, not through an agent. Use a dedicated ACL on Windows. Protect or remove extra copies. Operator-assisted enrollment is a private-pilot limitation.
3. Set `PEERFINCH_SERVER` and `PEERFINCH_PILOT` for the remote coordinator. Only the owner terminal also sets `PEERFINCH_OWNER_FILE` to the absolute path to the permit, outside the profile. Each owner runs `peerfinch billing DIR connect`. This replaces the previous device and clears outgoing grants.
4. The sender runs `peerfinch billing DIR grant FRIEND MONTH_CENTS SEND_CENTS MAX_CENTS_PER_GB`. This changes that profile’s global monthly limit and the cap for this recipient. Changing the global limit may constrain other contacts. The argument for the published rate must match. `peerfinch billing DIR pause` removes all outgoing relay permissions for this profile. Already reserved and transferred files may still settle. Use the communication block or cancellation command to interrupt a transfer.
5. Both devices connect and send normally. Direct delivery needs no billing authorization. After a real relay path is chosen the sender reserves the original file byte count. Only the counterparty can acknowledge a held delivery. The receiving client stores and verifies the file before requesting the receipt. A duplicate receipt is idempotent. Failed transfers can hold capacity until release or expiry after 48 hours.
6. The sender checks `peerfinch billing DIR status`. The operator runs `node scripts/operator.mjs summary YYYY-MM`. A UTC month can close only after it has ended and pending reservations are resolved. Unsettled prior usage blocks further new paid files. Reconnecting for a lost receipt remains possible within the recovery window.
7. Run `node scripts/operator.mjs close YYYY-MM COST_CENTS FEE_BPS FIXED_CENTS "CLOSE YYYY-MM"` only with actual operating inputs and an agreed fee schedule. Cost is in cents and excludes the separately supplied payment percentage and per-transaction fee. Percentages are in basis points. Closing is unique per UTC month. It creates actual statements without charging a card. The ledger computes no retroactive surcharge. The operator may have a loss.
8. The owner uses `peerfinch billing DIR pay INVOICE_ID` for a due statement. The command prints a one-time checkout link. Only the buyer can complete payment. If creation was interrupted, inspect the existing transaction in Paddle before any retry. Run `node scripts/operator.mjs reconcile INVOICE_ID TRANSACTION_ID` to fetch the original provider transaction. Ambiguous orders remain under review if a provider transaction cannot be proved. Reconciliation never accepts a supplied paid flag.
9. Check the verified receipt and later the actual [bank or Payoneer payout](https://www.paddle.com/help/manage/get-paid/when-and-how-do-i-get-paid). Paddle lists a $100 minimum payout threshold and possible wire fees. Payout details and bank settlement are not verified by the webhook. The support operator can list callback requests with `node scripts/operator.mjs support` and remove a resolved ticket with `node scripts/operator.mjs resolve TICKET_ID`.

## Pricing and limitations

A decimal GB is one billion original attachment bytes. Direct, text-only, failed and duplicate deliveries add no billable file bytes. The application totals confirmed relay bytes by sender in the UTC month of reservation, rounds the cap down to cents and waives a final amount below the [USD checkout minimum](https://developer.paddle.com/concepts/sell/supported-currencies/). Each statement is capped. The settlement code applies a group discount, retaining at most 10% of modeled savings and at most one cent per eligible GB. The cost input and fee schedule are operator-supplied. Projected fees and actual payment fees can differ. The [published Paddle rate](https://www.paddle.com/pricing) is 5% plus $0.50 per transaction, subject to merchant terms. A price including tax can leave a smaller payout. Currency conversion, nonpayment, chargebacks and low volumes can all produce a loss.

A transfer log is separate from the user’s message history. The ledger stores pseudonymous profile IDs, approved relationships, budget, lease timestamps, random transaction references, original byte counts and payment records. It does not store the message body, filenames, file bytes or their hashes. A participating receiver can misreport storage. A modified client can consume an already-issued TURN credential outside its intended session. Outstanding statements can block further usage but cannot recover bad debt. There is no guarantee that billed customer bytes cover all supplier egress. Broad commercial release requires a resolved supplier position and a risk limit the operator can enforce.

## 中国内地个人开通要点

先由本人取得域名、验证邮箱，确认真实的对外品牌、价格、服务和隐私说明。单独审核真实的付费文件中继业务。Paddle 的[一般验证说明](https://www.paddle.com/help/start/account-verification/what-is-account-verification)和各地区可选的登记类型需要分别核对。若当地表单只提供已登记的主体类型，未登记的个人应先向商户支持确认适用入口，切勿冒用登记信息。身份、业务、域名、可收款账户和实际结算仍须核实。仅凭国家列表无法保证开户成功。Cloudflare 公共条款也未明确许可本项目仅传数据的收费中继。

本地消息接入和直连无需终端用户开 Cloudflare 账号。受邀主人在 Agent 无法访问的终端单独授权预算，Agent 无法通过四个通讯工具提额或付款。使用真实付款时，应核对交付记录、已结账单、Paddle 完成交易、服务端复查和银行到账这五件事。前四步都不能代表最后一步。没有真实买家和实际账单，不生成虚假收费。
