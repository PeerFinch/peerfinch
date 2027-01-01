# Two identical changes. Which one hides the spinner too early?

[简体中文](#中文) · [Review your staged changes](https://peerfinch.com/guide/review-staged-changes/)

Search for “red”. Before it finishes, search for “blue”. The red response arrives first. Should the loading indicator disappear while blue is still loading?

Two reviewers saw the same one-line change in separate chats.

```diff
-    state["loading"] = request != state["latest"]
+    state["loading"] = False
```

Both said they needed to see whether an older response could reach this line. That check was seven lines above the edit, outside the three lines of context.

<details>
<summary>See what each reviewer found</summary>

We kept each invitation, question and staged version. Both sides approved a wider read. In these short files, the reviewer could see all ten lines.

| Line 2 returns early when… | Request 1 arrives while request 2 is pending | After request 2 |
| --- | --- | --- |
| `request > state["latest"]` | **Blocked in review.** 1 is less than 2. The old response hides the indicator. | Hidden |
| `request != state["latest"]` | **Passed.** The old response returns early. The indicator stays visible. | Hidden |

We ran both versions. The loading state matched both findings. We fixed the first guard and asked the same reviewer again. That third read returned to the default scope. The two edits were close enough that the reviewer could see both. The fixed version passed the same check.

</details>

**A test to keep**

- [ ] Hold both responses. Release the older one first. The indicator should stay visible until the current response finishes.

**When a reviewer needs more evidence**

Use [the same question](https://peerfinch.com/guide/review-staged-changes/#patch-nearby) in both original chats with PeerFinch v0.46+. The staged version must still match. Review the files first. Up to 40 lines on each side may expose the whole file to B and its model provider. The new round replaces the local finding when B reads. Older clients cannot read or erase the upgraded review.

This was an internal test with two independent AI reviewers and synthetic code. The [offline regression](../tests/compat/patch-context.py) runs both guards with the older response first with scripted verdicts and compares the two initial patches. No model access required.

## 中文

先搜“红色”，还没返回又搜“蓝色”。红色先返回时，蓝色还在加载。**加载提示会不会提前消失？**

两个独立的 Agent 都只看到了上面那一处修改。它们都要求先看旧响应有没有被拦住。关键判断在改动上方第 7 行，默认只显示前后各 3 行。

<details>
<summary>展开看两个判断和实际运行结果</summary>

两边重新确认后，复核者沿用原邀请查看同一个暂存版本。这两个文件都只有 10 行，这次可以看到整个文件。

| 第 2 行提前返回的条件 | 请求 1 先返回，请求 2 还没完成 | 请求 2 返回后 |
| --- | --- | --- |
| `request > state["latest"]` | **拦下改动**。1 小于 2，旧响应会关掉加载提示。 | 隐藏 |
| `request != state["latest"]` | **通过**。旧响应直接返回，加载提示还在。 | 隐藏 |

我们跑了两个版本，结果和复核结论一致。修正第一份代码后，原复核者在第 3 轮恢复了默认范围。两处改动相距很近，仍能看清这两行。修复通过了同一条测试。

</details>

**可以带走的测试用例**

- [ ] 暂缓两个请求，先放行旧响应。加载提示应保留到当前请求完成。

如果你的代码也缺少关键证据，在两个原对话里[沿用原题补看](https://peerfinch.com/zh/review-staged-changes/#patch-nearby)。两边都需要 v0.46+，暂存版本不能变。先确认范围，前后各 40 行可能会把整个文件交给复核者和它的模型服务商。复核者读取后，本机旧结论会被替换。旧版客户端无法读取或删除升级后的这条复核。

这是一次使用虚构代码的内部测试。[离线回归](../tests/compat/patch-context.py)按固定判定重放两个版本，核对最初看到的片段是否一致，并实际运行两份代码，无需调用模型。
