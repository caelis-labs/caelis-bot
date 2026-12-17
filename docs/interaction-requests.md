# 请求抽屉与原始决定

主聊天和 Worker 共用请求组件与现有的决定路由。主聊天显示常驻会话及可见的 Worker 交互。宽分栏使用对齐主输入框的共用抽屉。窄屏进入某个 Worker 或打开独立 Worker 窗口后，入口跟随该 Worker 的输入框，只显示它的请求。窄屏可返回主聊天查看其余请求。收起时可用同一位置的折叠入口重开。没有可处理请求或回执时，抽屉与折叠入口均消失。

## 来源与响应

| 来源 | 请求字段及选项 | 提交与取消 | 结束及特殊情况 |
| --- | --- | --- | --- |
| ACP v1 权限 | `session/request_permission` 带 `sessionId`、`toolCall`、按原顺序的 `options`。每项保留 `optionId`、`name`、`kind`。工具描述可含命令、位置、原始输入。 | `Decide` 经创建请求的 stdio 连接回复 `selected` 和原 `optionId`，拒绝也是一个原选项。Turn 取消时客户端答 `cancelled`。 | `allow_once`、`allow_always`、`reject_once`、`reject_always` 指示呈现。记忆范围和期限由 Agent 管理，显示原名称。协议没有该权限卡的独立 TTL。 |
| ACP v2 权限 | Bot 使用 `acp-go-sdk v1.13.0` 中锁定的 `schema-v2.0.0-beta.8`，优先协商 v2，再兼容 v1。v2 请求使用 `sessionId`、`title`、可选 `description`、可选 `subject` 和原 `options`。 | 同一原始响应路径返回 `selected(optionId)`。v2 中 Agent 用 `$/cancel_request` 通知取消等待，Client 使用 `cancelled` 收尾。 | 对含扩展或复杂主体的请求保留原始详情和原生选项，仅向兼容的直接交互面投射，按原连接、原请求查回执。 |
| ACP v1/v2 Elicitation | 已协商的 `elicitation/create` form 模式，绑定原 Session，保留每个字符串字段、必填项及枚举或 `oneOf`。当前适配器接受其已识别的字符串约束。 | `accept` 加按字段 ID 的内容或 `decline`。请求被取消时回 `cancel`。 | URL 模式、无 Session 的 form 及不支持的 schema 由适配器按原协议拒绝。 |
| Codex 命令与网络 | `item/commandExecution/requestApproval`。原 thread、turn、item、RPC request，命令、工作目录、理由、网络及额外权限，可提供一次、会话、规则修订、拒绝、取消。 | `Decide` 把展现的 ID 映回原 `availableDecisions` 的 JSON 值，在原 request 上回复。 | 缺少或无法识别的可选项时保留源提示与收起。Turn 完结、原请求已处理、连接丢失按原事件与发送回执对账。 |
| Codex 文件与权限 | `item/fileChange/requestApproval` 展示路径、diff 与可选目录；`item/permissions/requestApproval` 展示目录和请求的网络或文件权限。 | 文件回复原协议的允许一次、按会话、拒绝或取消，按可核验详情提供授权项。权限回复以 `scope: turn` 返回明确对象或空权限。 | 文件变更的授权范围与 Turn 权限是不同的原生语义。 |
| Codex 同步输入 | `item/tool/requestUserInput` 携带多个字段、原选项、`isOther`、`isSecret`。 | `Decide` 回复按原字段 ID 索引的答案数组。此请求的响应提供提交。 | 支持多个字段、自由文本和指定选项。收起保留请求；停止原 Turn 由 Runtime 处理。 |
| Codex MCP Elicitation | `mcpServer/elicitation/request`；受支持的 form（字符串、数字、布尔、枚举、多选、secret）、消息型工具审批或安全 URL。 | 原 request 返回 `accept` 与内容、`decline` 或 `cancel`，按原模式选择。仅原元数据提供会话或持久授权时展示对应选项；URL 由已有本机打开或受限 Web 授权页面处理。 | 用户关闭外部页面只返回卡片。原 Turn 停止时按源取消；存储或写回结果未知时核对原回执。 |
| Codex 异步问题，含 Worker | 完成的 `request_user_input_async` 项具有原 call/item、字段顺序、问题正文、原选项或自由回答，宿主持久化编号和绑定。Worker 项经 `interactions answer + present:true` 才进共享聊天。 | `AnswerQuestion`、原渠道 `/answer` 或 `interactions answer` 经同一账本，向原常驻会话或 Worker 提交精确字段。忽略只关闭这个临时问题。 | 最长 24 小时并服从原 Worker 更早截止。明确终止或替换按原身份关闭，暂时离线或历史读取窗口缺项保留。发送未知时保留原操作 ID，截止后仍可读回执。 |
| Caelis Core | Control API `ActiveApproval` 带原 Session、请求、TurnTarget、权限对象及可选 subject。保留工具、操作、影响和范围的可展示部分，以及原选项 ID、名称和 kind。 | 原 owner 查当前 head，验证 request、Session、target 后提交 `/sessions/{session}/approvals/{request}/resolve`，沿原 operation ID 对账。 | opaque 或 sensitive subject 只显示允许披露的字段，Guardian 自动审查保留原生结果。无独立客户端 TTL，按 Core 快照和操作结果收尾。 |
| Bot 的 Codex 工作目录信任 | Bot 在发现自己的工作目录明确标为 untrusted 时生成卡片，目标是该目录。原选项仅信任该目录和拒绝。 | 由 Codex 适配器读写并回读目录信任配置，沿专用确认路径。 | 原配置写入未知时保留未知，禁止盲目重写。收起可回到聊天；连接恢复仍等原决定。 |
| Bot 的 Worker 通知、配对和系统交互 | Worker 唤醒与 `interactions` 只是转呈原请求。远端机器配对、Telegram/微信配对、系统授权属于各自设置入口，带独立目标和有效期。 | Worker 决定沿原本机或 peer 的 owner 和原操作回执。配对和操作系统授权继续从各自入口确认。 | 转呈、系统唤醒、编辑草稿和展开/收起都无决定副作用。消息渠道只承载适配器可安全表示的同一原请求。 |

[ACP v1 权限](https://agentclientprotocol.com/protocol/v1/tool-calls#requesting-permission) · [ACP v1 取消](https://agentclientprotocol.com/protocol/v1/prompt-turn#cancellation) · [ACP v2 权限与取消](https://agentclientprotocol.com/protocol/v2/tool-calls#requesting-permission) · [Bot 当前所用的 v2 schema 版本](https://github.com/agentclientprotocol/agent-client-protocol/releases/tag/schema-v2.0.0-beta.8) · [ACP Elicitation](https://agentclientprotocol.com/protocol/v1/elicitation) · [Codex App Server](https://learn.chatgpt.com/docs/app-server) · [Caelis Control schema](../protocol/caelis/openapi.json)

本仓 [ACP 稳定适配器](../internal/backend/acp/events.go)、[ACP v2 适配器](../internal/backend/acp/draft.go)、[Codex 处理器](../internal/backend/codex/approvals.go)、[Caelis 处理器](../internal/backend/caelis/commands.go) 和 [问题账本](../internal/textchannel/question_lifecycle.go) 限定实际支持范围。

## 抽屉与交互状态

- 一次显示一张卡片。卡片保留原始描述、来源、可披露目标、选项与明确范围。左右分页保留已填写内容，当前位置可读。当前项消失后显示其后的存量项，末项消失则选前一项。零项时自动收起。
- 展开保留当前聊天草稿和阅读位置。通过卡片右上角的「收起」或 Escape 退出。键盘可从折叠入口进入卡片，关闭后回到折叠入口或原输入框。抽屉可以在有限高度内滚动。
- 「忽略问题」只应用于已有关闭语义的异步问题。同步表单呈现源提供的提交、拒绝或取消；权限卡只呈现实际提供的决定。没有适用选项时仍可收起并回到原页面。
- 明确拒绝提交且无副作用时可更正。正在提交时禁用决定按钮。已提交待原 owner 确认、投递未知或回执异常时保留原 ID，只读核对。可关闭回执通知，关闭仅写本地显示偏好并保留原记录。
- 跨端回复或过期通过原账本同步。未决控件移除后，历史提问和真实答案仍可回看。成功无附加状态标签；等待和失败继续原位显示。越过截止时，历史中的未知回执仍保留原操作身份。
- Telegram 按主会话已确认的目的地代次准入。只向当前合法配对推送新卡；到期后不会首次发送。曾确认投递的卡片使用原配对及消息 ID 清理旧按钮。未能证明会话来源的旧卡或标准 MCP 调用留在本机访问路径。

常见审批提供可扫描的标题、申请说明、对象和目标入口、明确选择与处理结果。涉及工件或范围的字段要可核验，有限展示空间可用展开详情。键盘要能进入、退出并恢复上下文。 [Microsoft Power Automate 审批](https://learn.microsoft.com/en-us/power-automate/all-assigned-must-approve) · [GitHub 部署审查](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/review-deployments) · [WAI-ARIA 对话框键盘和焦点指引](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/)
