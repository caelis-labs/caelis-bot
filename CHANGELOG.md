# Changelog

## [0.42.0](https://github.com/caelis-labs/caelis-bot/compare/v0.41.0...v0.42.0) (2027-01-01)


### Features

* **appearance:** 支持单件 GLB 混搭和独立内容扩展管理 ([#686](https://github.com/caelis-labs/caelis-bot/issues/686)) ([1d2fdcf](https://github.com/caelis-labs/caelis-bot/commit/1d2fdcf8b881c5b7b9500c58a02cc95fd83bf299))
* **appearance:** 放大 Ne10 桌宠并保留全局大小设置 ([#697](https://github.com/caelis-labs/caelis-bot/issues/697)) ([e08359b](https://github.com/caelis-labs/caelis-bot/commit/e08359bd837eb15f5a4beaaf750acd1447b69b6a))
* **appearance:** 新增可换装角色 Ne10，提供棱彩裙和水手服 ([#695](https://github.com/caelis-labs/caelis-bot/issues/695)) ([202f427](https://github.com/caelis-labs/caelis-bot/commit/202f4270152621587454223336a031dbbe618bf3))
* **composer:** suggest the next message after Codex replies ([#694](https://github.com/caelis-labs/caelis-bot/issues/694)) ([aab326d](https://github.com/caelis-labs/caelis-bot/commit/aab326d9e88b8aa634e74d9a3c1c0828288eb173))
* **settings:** 简化插件连接流程，支持直接编辑截屏和贴图快捷键 ([#689](https://github.com/caelis-labs/caelis-bot/issues/689)) ([3a83bce](https://github.com/caelis-labs/caelis-bot/commit/3a83bce7aff2761d5d95839be83ff2c6f3599765))
* **workbench:** group consecutive tool calls and preview images ([#692](https://github.com/caelis-labs/caelis-bot/issues/692)) ([7926656](https://github.com/caelis-labs/caelis-bot/commit/79266565b9150716a2fc8508465f48b2b383e7ed))


### Bug Fixes

* **macos:** 退役 Worker 外部终端，隐私与权限仅保留截图和通知 ([#688](https://github.com/caelis-labs/caelis-bot/issues/688)) ([c8be81f](https://github.com/caelis-labs/caelis-bot/commit/c8be81ff7160c0d24a887b8b7f936feb32dd4935))
* **workbench:** unify scrolling in Worker Shell details ([#693](https://github.com/caelis-labs/caelis-bot/issues/693)) ([2a5344a](https://github.com/caelis-labs/caelis-bot/commit/2a5344a5c895873c8d130ca5048c782c9b6b5023))
* **workbench:** 恢复已完成 Worker 的继续输入 ([#696](https://github.com/caelis-labs/caelis-bot/issues/696)) ([fbca47b](https://github.com/caelis-labs/caelis-bot/commit/fbca47b80157998b001ac46e92e0d5154d5dbab9))
* **worker:** recover large Codex history reads without losing result ownership ([#691](https://github.com/caelis-labs/caelis-bot/issues/691)) ([2eefe53](https://github.com/caelis-labs/caelis-bot/commit/2eefe537a2cee94e26febcebd13c4fc7db676254))

## [0.41.0](https://github.com/caelis-labs/caelis-bot/compare/v0.40.0...v0.41.0) (2026-12-28)


### Features

* **chat:** render built-in portraits from local character models ([#678](https://github.com/caelis-labs/caelis-bot/issues/678)) ([60edcfe](https://github.com/caelis-labs/caelis-bot/commit/60edcfe56313af3453dfa83863310752b30a8745))
* **settings:** 将外观改为可混搭试穿的极简衣橱 ([#683](https://github.com/caelis-labs/caelis-bot/issues/683)) ([386120e](https://github.com/caelis-labs/caelis-bot/commit/386120ec0b6b832f9377673671034e8c9bbeac2a))
* share Caelis authoring stock and deduplicate bundled outfits ([#679](https://github.com/caelis-labs/caelis-bot/issues/679)) ([f8a6dda](https://github.com/caelis-labs/caelis-bot/commit/f8a6dda3a482df9f4119fcb4b8d92b53b83d1e68))

## [0.40.0](https://github.com/caelis-labs/caelis-bot/compare/v0.39.3...v0.40.0) (2026-12-27)


### Features

* **appearance:** add Berry Winter (莓果冬日) and refine hands and motion ([#675](https://github.com/caelis-labs/caelis-bot/issues/675)) ([ead78bd](https://github.com/caelis-labs/caelis-bot/commit/ead78bd4ed6035d8baf12994602a03fd6f861c9c))
* **appearance:** add Sakura Tea (樱粉茶会) and reposition sleep indicator ([#676](https://github.com/caelis-labs/caelis-bot/issues/676)) ([c388a31](https://github.com/caelis-labs/caelis-bot/commit/c388a31e7ba8259bfa74f3c88a62aa6e2adb3e95))


### Bug Fixes

* **character:** smooth Whale Girl wrist motion, blinking and sleep transitions ([#677](https://github.com/caelis-labs/caelis-bot/issues/677)) ([deefc45](https://github.com/caelis-labs/caelis-bot/commit/deefc450e4d183a0356d694f4a86bfb8472c5008))
* **web:** keep settings responsive and bound appearance previews ([#672](https://github.com/caelis-labs/caelis-bot/issues/672)) ([14d3e7a](https://github.com/caelis-labs/caelis-bot/commit/14d3e7af573174757b511f00388a55d1d58f8c6d))

## [0.39.3](https://github.com/caelis-labs/caelis-bot/compare/v0.39.2...v0.39.3) (2026-12-26)


### Bug Fixes

* bundle Caelis v0.99.0 and verify Host compatibility ([#669](https://github.com/caelis-labs/caelis-bot/issues/669)) ([9e13836](https://github.com/caelis-labs/caelis-bot/commit/9e1383626df9001a8ac9ced9191870ab4d813763))
* prevent duplicate work and stale approvals during recovery ([#671](https://github.com/caelis-labs/caelis-bot/issues/671)) ([ff58398](https://github.com/caelis-labs/caelis-bot/commit/ff583987ffd1fac1f735c4aef1d107ab3225a826))

## [0.39.2](https://github.com/caelis-labs/caelis-bot/compare/v0.39.1...v0.39.2) (2026-12-24)


### Bug Fixes

* **weixin:** merge unattempted same-turn progress with final reply in order ([#666](https://github.com/caelis-labs/caelis-bot/issues/666)) ([5e195ff](https://github.com/caelis-labs/caelis-bot/commit/5e195ff9da6a1f66e40068787b9c193f6fc36896))

## [0.39.1](https://github.com/caelis-labs/caelis-bot/compare/v0.39.0...v0.39.1) (2026-12-24)


### Bug Fixes

* **caelis:** preserve worker tool output, refusal explanations and running task badges ([#659](https://github.com/caelis-labs/caelis-bot/issues/659)) ([7c1f664](https://github.com/caelis-labs/caelis-bot/commit/7c1f66440df3c8e60e94198d747eeee2ce3dc733))
* **models:** share model snapshots and sign in to ChatGPT before selection ([#661](https://github.com/caelis-labs/caelis-bot/issues/661)) ([3faa396](https://github.com/caelis-labs/caelis-bot/commit/3faa3961c36685c7e6f79061d4ca374420ed70e9))
* **workbench:** send pasted attachments to the current Worker ([#665](https://github.com/caelis-labs/caelis-bot/issues/665)) ([149f50c](https://github.com/caelis-labs/caelis-bot/commit/149f50ce51bfc8130e3b1aacce6e4616088c950d))

## [0.39.0](https://github.com/caelis-labs/caelis-bot/compare/v0.38.4...v0.39.0) (2026-12-23)


### Features

* **chat:** stream everyday A2UI cards and deliver HTML prototypes as files ([#651](https://github.com/caelis-labs/caelis-bot/issues/651)) ([db46336](https://github.com/caelis-labs/caelis-bot/commit/db46336b964dbdf2c8c1cb70b04001a5cbf55dc2))


### Bug Fixes

* **appearance:** remove day/night auto outfit and shorten outfit names ([#658](https://github.com/caelis-labs/caelis-bot/issues/658)) ([067f628](https://github.com/caelis-labs/caelis-bot/commit/067f628eb7a27f4228b43e5caa4c7df10f5dd5c3))
* **caelis:** restart resident stream on reconnect and track detached macOS hosts ([#657](https://github.com/caelis-labs/caelis-bot/issues/657)) ([2b42abc](https://github.com/caelis-labs/caelis-bot/commit/2b42abcc1807de19c18af6bd4290e6490b45df06))
* **caelis:** restore legacy callback upgrade from v0.85.0 to v0.97.3 ([#656](https://github.com/caelis-labs/caelis-bot/issues/656)) ([c00d597](https://github.com/caelis-labs/caelis-bot/commit/c00d5973ab735a283a70833abf28d63463610b01))
* **deps:** integrate [#653](https://github.com/caelis-labs/caelis-bot/issues/653) Dependabot updates and [#654](https://github.com/caelis-labs/caelis-bot/issues/654) Caelis v0.97.3 pin ([#655](https://github.com/caelis-labs/caelis-bot/issues/655)) ([474dd3c](https://github.com/caelis-labs/caelis-bot/commit/474dd3cf2d0a822903d5297bfb23faaa6184a285))

## [0.38.4](https://github.com/caelis-labs/caelis-bot/compare/v0.38.3...v0.38.4) (2026-12-21)


### Bug Fixes

* **approval:** preserve native approval payloads on the lightweight bridge ([#635](https://github.com/caelis-labs/caelis-bot/issues/635)) ([ad2743d](https://github.com/caelis-labs/caelis-bot/commit/ad2743dcb21229f54cc44ac535a7538613a08599))
* **caelis:** avoid implicit resident capability rebind ([#638](https://github.com/caelis-labs/caelis-bot/issues/638)) ([0c7617a](https://github.com/caelis-labs/caelis-bot/commit/0c7617a5bc7c41bd8a0760fc5c74e93e2f447445))
* **caelis:** bundle v0.97.2, restore plugin choices and preserve live Worker state ([#649](https://github.com/caelis-labs/caelis-bot/issues/649)) ([eda339b](https://github.com/caelis-labs/caelis-bot/commit/eda339b1ea243e66f0064dea9313f2c289ee2dd2))
* **chat:** keep highlighted code columns aligned ([#631](https://github.com/caelis-labs/caelis-bot/issues/631)) ([a5c8b66](https://github.com/caelis-labs/caelis-bot/commit/a5c8b66767ff2ddea5e0c0a4916800fe1a432f41))
* **license:** switch Caelis Bot own content to MITNC-1.0 from v0.38.4 and bump character pack to 0.7.1 ([#647](https://github.com/caelis-labs/caelis-bot/issues/647)) ([de67de8](https://github.com/caelis-labs/caelis-bot/commit/de67de8f7f1d2aabf310b9ad925769b8e5c38f2e))
* preserve retained approval routing ([#640](https://github.com/caelis-labs/caelis-bot/issues/640)) and per-field Telegram question binding ([#643](https://github.com/caelis-labs/caelis-bot/issues/643)) ([#650](https://github.com/caelis-labs/caelis-bot/issues/650)) ([1b9389d](https://github.com/caelis-labs/caelis-bot/commit/1b9389dcf9660f21c0dc240ae119a473decc2d00))
* **telegram:** clean up question and approval card presentation ([#634](https://github.com/caelis-labs/caelis-bot/issues/634)) ([5fccda4](https://github.com/caelis-labs/caelis-bot/commit/5fccda4ffac0863406210f7e1c2b00c9891f0dc4))
* **worker:** create selected workspace before dispatch ([#639](https://github.com/caelis-labs/caelis-bot/issues/639)) ([2428310](https://github.com/caelis-labs/caelis-bot/commit/2428310c96812ed0ac0b72977fcd490e80068cf8))
* **worker:** reconcile cross-version peer starts and validate workspaces before creation ([#648](https://github.com/caelis-labs/caelis-bot/issues/648)) ([7365db4](https://github.com/caelis-labs/caelis-bot/commit/7365db42d4aa2a7358b7a473c97b99163631a913))

## [0.38.3](https://github.com/caelis-labs/caelis-bot/compare/v0.38.2...v0.38.3) (2026-12-20)


### Bug Fixes

* **caelis:** stop presenting unconfirmed Workers as running ([#629](https://github.com/caelis-labs/caelis-bot/issues/629)) ([8b8943b](https://github.com/caelis-labs/caelis-bot/commit/8b8943b1d7af11f835650f1b4fc10acdae906266))
* **codex:** reconnect resident MCP tools after Bot restarts ([#627](https://github.com/caelis-labs/caelis-bot/issues/627)) ([4cb4705](https://github.com/caelis-labs/caelis-bot/commit/4cb4705bef67ea84338c6ef3c656385da14bbff3))

## [0.38.2](https://github.com/caelis-labs/caelis-bot/compare/v0.38.1...v0.38.2) (2026-12-19)


### Bug Fixes

* **chat:** keep working bubble visible across mid-turn progress updates ([#626](https://github.com/caelis-labs/caelis-bot/issues/626)) ([63c7b55](https://github.com/caelis-labs/caelis-bot/commit/63c7b55698e69b5378b4e6d9c3f8d3000c6fa2f6))
* **managedupdate:** reuse trusted release feed pagination ([#623](https://github.com/caelis-labs/caelis-bot/issues/623)) ([cd205de](https://github.com/caelis-labs/caelis-bot/commit/cd205de8e9ef39bd1a84dea206599a81c81b8f32))
* **workbench:** keep Worker tool groups open until a visible message boundary ([#625](https://github.com/caelis-labs/caelis-bot/issues/625)) ([f732213](https://github.com/caelis-labs/caelis-bot/commit/f7322132529251727b8d33138acae75b68805c61))

## [0.38.1](https://github.com/caelis-labs/caelis-bot/compare/v0.38.0...v0.38.1) (2026-12-19)


### Bug Fixes

* allow ACP v1 Worker mid-turn prompts without version or harness gating ([#617](https://github.com/caelis-labs/caelis-bot/issues/617)) ([09d14ed](https://github.com/caelis-labs/caelis-bot/commit/09d14ed3b69c4597f33252e9e009695dfde5d832))
* **bot:** lead with results and skip routine manual announcements ([#622](https://github.com/caelis-labs/caelis-bot/issues/622)) ([14f8276](https://github.com/caelis-labs/caelis-bot/commit/14f8276f5330595192d52693c6cad9836054ce09))
* bundle Caelis v0.97.1 ([#621](https://github.com/caelis-labs/caelis-bot/issues/621)) ([0eb24c8](https://github.com/caelis-labs/caelis-bot/commit/0eb24c8a54150398dd9e34ace1bd855755556afd))
* isolate macOS runtimeenv tests from global zsh startup files ([#618](https://github.com/caelis-labs/caelis-bot/issues/618)) ([39d08e0](https://github.com/caelis-labs/caelis-bot/commit/39d08e02fe43132c378970f172c37672895873de))

## [0.38.0](https://github.com/caelis-labs/caelis-bot/compare/v0.37.1...v0.38.0) (2026-12-18)


### Features

* **acp:** steer active Antigravity v1 Workers on the original session ([#606](https://github.com/caelis-labs/caelis-bot/issues/606)) ([0bbd7e1](https://github.com/caelis-labs/caelis-bot/commit/0bbd7e1742831293ac530b243ecf47d6c6e795f2))
* bundle Caelis v0.97.0 with native files and unified resident and Worker Sessions ([#614](https://github.com/caelis-labs/caelis-bot/issues/614)) ([1257365](https://github.com/caelis-labs/caelis-bot/commit/1257365b1863256454467b2e29ae8c6f5a8e7107))
* **models:** display Codex and Antigravity quotas and expose them in models list ([#604](https://github.com/caelis-labs/caelis-bot/issues/604)) ([3786a0b](https://github.com/caelis-labs/caelis-bot/commit/3786a0b36cb0dd88b70f5be08f1ad6d28cd0b35f))
* 统一聊天抽屉与桌宠气泡的审批和提问交互 ([#611](https://github.com/caelis-labs/caelis-bot/issues/611)) ([65ca1a9](https://github.com/caelis-labs/caelis-bot/commit/65ca1a947b32afdac71e54d9539bd5509f8588ec))


### Bug Fixes

* **acp:** coordinate retired session shutdown and publish fixture markers atomically ([#612](https://github.com/caelis-labs/caelis-bot/issues/612)) ([498e18f](https://github.com/caelis-labs/caelis-bot/commit/498e18fad64c8619ae1a9c86e056846af4324c82))
* **bot:** preserve first-prompt renewal across startup and Telegram redelivery ([#615](https://github.com/caelis-labs/caelis-bot/issues/615)) ([1390f12](https://github.com/caelis-labs/caelis-bot/commit/1390f12622944d3ec8528ed0412366756e8570f1))
* open desktop HTML files in the default browser ([#610](https://github.com/caelis-labs/caelis-bot/issues/610)) ([8c7e82b](https://github.com/caelis-labs/caelis-bot/commit/8c7e82b505bc2ef18b38111c51d24dd8f99a6a3c))
* **windows:** isolate portable startup and require explicit Worker reception ([#607](https://github.com/caelis-labs/caelis-bot/issues/607)) ([b305beb](https://github.com/caelis-labs/caelis-bot/commit/b305beb3ffe3de2a22422aaea98b9b9bd569c25a))
* **workbench:** auto-expand executing Worker tool groups and collapse when settled ([#603](https://github.com/caelis-labs/caelis-bot/issues/603)) ([2fc8eaf](https://github.com/caelis-labs/caelis-bot/commit/2fc8eaf6eaf8a46ec181f6c518be5813095c618c))
* **worker:** route approvals and questions to the owning Bot ([#608](https://github.com/caelis-labs/caelis-bot/issues/608)) ([3097171](https://github.com/caelis-labs/caelis-bot/commit/30971716a75483c696a8e1b4f174e6a9ac9bbb3e))
* **worker:** separate prompt receipts from execution progress ([#609](https://github.com/caelis-labs/caelis-bot/issues/609)) ([17e255f](https://github.com/caelis-labs/caelis-bot/commit/17e255ff4135dfd1f6e1a3984000dd46fe129b18))

## [0.37.1](https://github.com/caelis-labs/caelis-bot/compare/v0.37.0...v0.37.1) (2026-12-17)


### Bug Fixes

* **deps:** bundle Caelis v0.96.1 ([#601](https://github.com/caelis-labs/caelis-bot/issues/601)) ([9293b70](https://github.com/caelis-labs/caelis-bot/commit/9293b708182c55c2bf6b5d7910aa0120326bfc9b))

## [0.37.0](https://github.com/caelis-labs/caelis-bot/compare/v0.36.0...v0.37.0) (2026-12-17)


### Features

* **character:** add Caelis Star Witch and local nighttime rest ([#599](https://github.com/caelis-labs/caelis-bot/issues/599)) ([ac3f2dd](https://github.com/caelis-labs/caelis-bot/commit/ac3f2dd4b09f62198a836c490906a0fc8fa4f7f6))


### Bug Fixes

* **deps:** bundle Caelis v0.96.0 and update acp-go-sdk to v1.13.0 ([#598](https://github.com/caelis-labs/caelis-bot/issues/598)) ([39ecb6d](https://github.com/caelis-labs/caelis-bot/commit/39ecb6df100acf282048bc20271161f7211c6aae))
* **reader:** render interactive offline HTML in the built-in reader ([#597](https://github.com/caelis-labs/caelis-bot/issues/597)) ([c371e60](https://github.com/caelis-labs/caelis-bot/commit/c371e60439822cf1d5a2482b9ef0ce8badf48afa))
* **telegram:** keep pending Worker approvals actionable after resident notice ([#600](https://github.com/caelis-labs/caelis-bot/issues/600)) ([9145ebd](https://github.com/caelis-labs/caelis-bot/commit/9145ebdf2090e0027d8ab788531a3715413db77f))
* **workers:** allow caption-free delegation and honor Codex dispatch deadlines ([#593](https://github.com/caelis-labs/caelis-bot/issues/593)) ([513518d](https://github.com/caelis-labs/caelis-bot/commit/513518d2b6e006e00376d2d157261810afb311f9))

## [0.36.0](https://github.com/caelis-labs/caelis-bot/compare/v0.35.2...v0.36.0) (2026-12-16)


### Features

* **chat:** render fenced Mermaid diagrams on demand ([#586](https://github.com/caelis-labs/caelis-bot/issues/586)) ([53b22a5](https://github.com/caelis-labs/caelis-bot/commit/53b22a5dc9807f7bd840047ad807fc401664a1e4))
* clarify model preferences and expose target delegation defaults ([#582](https://github.com/caelis-labs/caelis-bot/issues/582)) ([cf461b4](https://github.com/caelis-labs/caelis-bot/commit/cf461b42436a85e194aa57c7f8dfb882489f31fc))
* **notebook:** 登记独立交付制品并按本地自然日安全回收 ([#578](https://github.com/caelis-labs/caelis-bot/issues/578)) ([342b975](https://github.com/caelis-labs/caelis-bot/commit/342b975726beb526e6aedcb559a02aa2fc845f72))
* **workbench:** focus completed Worker turns on results and group commands ([#580](https://github.com/caelis-labs/caelis-bot/issues/580)) ([862a761](https://github.com/caelis-labs/caelis-bot/commit/862a7615b8aa930fe75808fdedfff53efc188fb3))


### Bug Fixes

* assemble quoted uploads once and trim resident context ([#589](https://github.com/caelis-labs/caelis-bot/issues/589)) ([dc567ab](https://github.com/caelis-labs/caelis-bot/commit/dc567ab828dfb5e5be01618bfbe3518c37c67840))
* **chat:** hide ordinary placeholders with attachments or a quote ([#579](https://github.com/caelis-labs/caelis-bot/issues/579)) ([a88fb6e](https://github.com/caelis-labs/caelis-bot/commit/a88fb6e84bc93192b55cc76352dae3785559b247))
* **chat:** recover readable A2UI content and omit failed cards ([#577](https://github.com/caelis-labs/caelis-bot/issues/577)) ([a7d3eb9](https://github.com/caelis-labs/caelis-bot/commit/a7d3eb999bfd4e85f63ec2850f839ff46037e645))

## [0.35.2](https://github.com/caelis-labs/caelis-bot/compare/v0.35.1...v0.35.2) (2026-12-15)


### Bug Fixes

* bundle Caelis v0.95.1 and verify Host prompt receipts ([#575](https://github.com/caelis-labs/caelis-bot/issues/575)) ([78efa92](https://github.com/caelis-labs/caelis-bot/commit/78efa92b330a1edb88f31b4bcd64ce644256685f))
* **codex:** reconcile delivered Worker results with late unread revisions ([#572](https://github.com/caelis-labs/caelis-bot/issues/572)) ([f696539](https://github.com/caelis-labs/caelis-bot/commit/f696539c9672ceb837ffb6eb4dc33be480d58d0b))
* retire idle stopped Workers and show delivery check results ([#570](https://github.com/caelis-labs/caelis-bot/issues/570)) ([434a689](https://github.com/caelis-labs/caelis-bot/commit/434a6890ba47837a5148363d4daa55d12a465a2c))
* **worker:** steer the active Codex turn from the workbench ([#571](https://github.com/caelis-labs/caelis-bot/issues/571)) ([87dd488](https://github.com/caelis-labs/caelis-bot/commit/87dd4883a2f571db3eb676e511beabf5e68db6bd))

## [0.35.1](https://github.com/caelis-labs/caelis-bot/compare/v0.35.0...v0.35.1) (2026-12-15)


### Bug Fixes

* bundle Caelis v0.95.0 and keep MCP consent scoped to its resident session ([#568](https://github.com/caelis-labs/caelis-bot/issues/568)) ([e965eb0](https://github.com/caelis-labs/caelis-bot/commit/e965eb0bb6243503e83a3939321e559fc5c70cb4))
* **caelis:** keep resident prompts moving during Windows worker activity ([#561](https://github.com/caelis-labs/caelis-bot/issues/561)) ([629340d](https://github.com/caelis-labs/caelis-bot/commit/629340d43d88c25e0b34d41a3767b9fc3fbd960f))
* **codex:** keep the bound Bot conversation read across turns and resume ([#564](https://github.com/caelis-labs/caelis-bot/issues/564)) ([d018599](https://github.com/caelis-labs/caelis-bot/commit/d0185996877bc12d1b3115fa9b5e414470f124e7))
* **windows:** paginate large release feeds and keep update checks retryable ([#566](https://github.com/caelis-labs/caelis-bot/issues/566)) ([7ee6c47](https://github.com/caelis-labs/caelis-bot/commit/7ee6c4709f6523140639458115a60abfc8a35d13)), closes [#558](https://github.com/caelis-labs/caelis-bot/issues/558)

## [0.35.0](https://github.com/caelis-labs/caelis-bot/compare/v0.34.0...v0.35.0) (2026-12-14)


### Features

* **chat:** render A2UI cards on demand and support Markdown math and code highlighting ([#520](https://github.com/caelis-labs/caelis-bot/issues/520)) ([b1f43fb](https://github.com/caelis-labs/caelis-bot/commit/b1f43fbdbd63de436589e3864a850d8856994800))


### Bug Fixes

* **bot:** fetch Worker finish tokens in a single summary observation ([#529](https://github.com/caelis-labs/caelis-bot/issues/529)) ([e87c00b](https://github.com/caelis-labs/caelis-bot/commit/e87c00bc58ce7d2390051148c3b522f1db090a82))
* **bot:** renew idle sessions using conversation activity ([#530](https://github.com/caelis-labs/caelis-bot/issues/530)) ([efe5402](https://github.com/caelis-labs/caelis-bot/commit/efe54027e0996508ce40ae4d9eefe1fa74ac488e))
* **bot:** 按实际输出预算分块并校验 Worker 续读版本 ([#549](https://github.com/caelis-labs/caelis-bot/issues/549)) ([339cd8e](https://github.com/caelis-labs/caelis-bot/commit/339cd8ef99c0741202de7879ba0151b9888a6227))
* bundle Caelis v0.94.1 and verify offline Worker failures ([#557](https://github.com/caelis-labs/caelis-bot/issues/557)) ([a2a47dc](https://github.com/caelis-labs/caelis-bot/commit/a2a47dcbe8a01f2c8cbc11466778d21b1f785c27))
* **caelis:** queue follow-ups on the original active turn ([#533](https://github.com/caelis-labs/caelis-bot/issues/533)) ([1b342e0](https://github.com/caelis-labs/caelis-bot/commit/1b342e0e61e1a1f0fb72313920f62943371e4c42))
* **caelis:** 原执行观察未变时避免重复写入绑定文件 ([#548](https://github.com/caelis-labs/caelis-bot/issues/548)) ([3b9f6ab](https://github.com/caelis-labs/caelis-bot/commit/3b9f6ab2fc1c19e715ac47e7652da0596e7ff0bb))
* **chat:** show file action failures beside the original link ([#531](https://github.com/caelis-labs/caelis-bot/issues/531)) ([60477da](https://github.com/caelis-labs/caelis-bot/commit/60477da6dc32b7e2937f2de6c7dab95ab8e8819a))
* **chat:** 保持 WebKit 百卡跨屏跳转落点和缩放阅读位置 ([#555](https://github.com/caelis-labs/caelis-bot/issues/555)) ([3d864af](https://github.com/caelis-labs/caelis-bot/commit/3d864afff855702396bff89563b5dac60faf3a99))
* clarify Worker waiting and result verification ([#519](https://github.com/caelis-labs/caelis-bot/issues/519)) ([0eb14eb](https://github.com/caelis-labs/caelis-bot/commit/0eb14eb58586bfa26e3da53e609db9d116cee7a0))
* distinguish inline math from dollar amounts before autolinks ([#539](https://github.com/caelis-labs/caelis-bot/issues/539)) ([b074e00](https://github.com/caelis-labs/caelis-bot/commit/b074e00f316c21f060f3452be564d5b856140f4d))
* isolate task history reads and recover Worker results by execution ([#537](https://github.com/caelis-labs/caelis-bot/issues/537)) ([e80fe87](https://github.com/caelis-labs/caelis-bot/commit/e80fe87d7bdf5f3cc6a88a3a9460269de714c184))
* stage local attachments and render linked A2UI cards (Refs [#523](https://github.com/caelis-labs/caelis-bot/issues/523)) ([#532](https://github.com/caelis-labs/caelis-bot/issues/532)) ([e07c95a](https://github.com/caelis-labs/caelis-bot/commit/e07c95a3a17843a64dcb3765445eafef5e859b38))
* steer the running Caelis Worker turn from desktop and Web ([#536](https://github.com/caelis-labs/caelis-bot/issues/536)) ([623127a](https://github.com/caelis-labs/caelis-bot/commit/623127ae49edc3fe3f89974ee32d715a947c2816))
* surface ACP user approval waits and reconcile interrupted Worker turns ([#543](https://github.com/caelis-labs/caelis-bot/issues/543)) ([5e5dcc8](https://github.com/caelis-labs/caelis-bot/commit/5e5dcc87f3f7b7360f8ca18cb0ebdb592a654504))
* **tasks:** 合并同一接收方的 Worker 完成通知并逐项对账 ([#550](https://github.com/caelis-labs/caelis-bot/issues/550)) ([c263445](https://github.com/caelis-labs/caelis-bot/commit/c2634453181b75b5953533d18d80738fe80fa580))
* **tasks:** 避免完整读取因其他 Worker 的账本写入而失败 ([#547](https://github.com/caelis-labs/caelis-bot/issues/547)) ([13516b9](https://github.com/caelis-labs/caelis-bot/commit/13516b9ca643dec51fecdb1b5c9ee7f74b6a0c81))
* 保留 Caelis 观察与系统通知账本的脱敏超时诊断 ([#554](https://github.com/caelis-labs/caelis-bot/issues/554)) ([4382206](https://github.com/caelis-labs/caelis-bot/commit/4382206e602296d6e765845c17a4e54c1d412a07))
* 保留金额后中英文冒号紧接的 GFM 链接 ([#546](https://github.com/caelis-labs/caelis-bot/issues/546)) ([837aab0](https://github.com/caelis-labs/caelis-bot/commit/837aab0735d1939c95067ff17421eec2f04a4e20))
* 精简桌面 ACP 审批卡并区分任务来源与授权范围 ([#542](https://github.com/caelis-labs/caelis-bot/issues/542)) ([69d838b](https://github.com/caelis-labs/caelis-bot/commit/69d838bd948655f938928a8a226790878ea7499a))

## [0.34.0](https://github.com/caelis-labs/caelis-bot/compare/v0.33.0...v0.34.0) (2026-12-12)


### Features

* **character:** animate Whale Girl's idle, nap, rice meal and fluke glance ([#518](https://github.com/caelis-labs/caelis-bot/issues/518)) ([a5dcde5](https://github.com/caelis-labs/caelis-bot/commit/a5dcde58b13235796e8a8c0615f82be3dec9784d))


### Bug Fixes

* preserve Codex worker file approvals and Telegram question titles ([#515](https://github.com/caelis-labs/caelis-bot/issues/515)) ([5861735](https://github.com/caelis-labs/caelis-bot/commit/5861735725e991654e5f306fb9a46536b6f427de))
* **runtime:** commit the first Codex selection before admitting chat ([#516](https://github.com/caelis-labs/caelis-bot/issues/516)) ([81db3b7](https://github.com/caelis-labs/caelis-bot/commit/81db3b72b84e723ad27a4407d04765f4a887d69d))
* **ui:** show the saved model name and keep preview controls off images ([#514](https://github.com/caelis-labs/caelis-bot/issues/514)) ([02af8e9](https://github.com/caelis-labs/caelis-bot/commit/02af8e9251e3ec23c4d9231320fe949a70121ea4))

## [0.33.0](https://github.com/caelis-labs/caelis-bot/compare/v0.32.2...v0.33.0) (2026-12-12)


### Features

* **bot:** renew resident sessions at the local day boundary ([#511](https://github.com/caelis-labs/caelis-bot/issues/511)) ([35762a4](https://github.com/caelis-labs/caelis-bot/commit/35762a49eaf109f65cb319a123a5e34321a2a3b2))
* **channels:** improve Telegram and Weixin controls for the main Bot ([#512](https://github.com/caelis-labs/caelis-bot/issues/512)) ([5d1c26c](https://github.com/caelis-labs/caelis-bot/commit/5d1c26c2ea41ee4319aea7f644e190f3aeff8208))
* **chat:** add context actions for files, links and images ([#503](https://github.com/caelis-labs/caelis-bot/issues/503)) ([085951f](https://github.com/caelis-labs/caelis-bot/commit/085951f2723bfb005d0404132b524590f07aebca))
* **pet:** add Whale Girl and character-driven desktop animations ([#500](https://github.com/caelis-labs/caelis-bot/issues/500)) ([c1d35b2](https://github.com/caelis-labs/caelis-bot/commit/c1d35b2a5bbe23ad5fd44f963b5b10925e93479e))
* **worker:** expose model reasoning levels and support per-task effort ([#501](https://github.com/caelis-labs/caelis-bot/issues/501)) ([5d5ef50](https://github.com/caelis-labs/caelis-bot/commit/5d5ef508e599f9ad430d08d8dc39b50bd8cf5ba6))


### Bug Fixes

* bundle Caelis v0.94.0 and refresh native acceptance tests ([#513](https://github.com/caelis-labs/caelis-bot/issues/513)) ([b6a6e83](https://github.com/caelis-labs/caelis-bot/commit/b6a6e83354a33488f0cb472c994b1cae0f177ca2))
* retire new external event callbacks and drain legacy tickets ([#509](https://github.com/caelis-labs/caelis-bot/issues/509)) ([25929d1](https://github.com/caelis-labs/caelis-bot/commit/25929d1894005789e8ffbbf4843d04c7d40688b1))
* **settings:** simplify and rebalance the model picker ([#504](https://github.com/caelis-labs/caelis-bot/issues/504)) ([294d35b](https://github.com/caelis-labs/caelis-bot/commit/294d35b84a0ea789fa6e72d297251167fce2ce03))
* **ui:** align onboarding providers and restore settings after setup ([#505](https://github.com/caelis-labs/caelis-bot/issues/505)) ([0260d63](https://github.com/caelis-labs/caelis-bot/commit/0260d63c6b7252bd78a2fa2b5c2f62a80d304ccf))
* 展开 Worker 进行中 Turn 的全部过程段并保留最终回复 ([#508](https://github.com/caelis-labs/caelis-bot/issues/508)) ([f8a6fa5](https://github.com/caelis-labs/caelis-bot/commit/f8a6fa54fe7ada5d50f6245a1a52d7bc15119171))

## [0.32.2](https://github.com/caelis-labs/caelis-bot/compare/v0.32.1...v0.32.2) (2026-12-12)

### Desktop and runtime

* Keep Worker tabs and controls aligned, and show the full tab label after keyboard navigation ([#449](https://github.com/caelis-labs/caelis-bot/pull/449), [#460](https://github.com/caelis-labs/caelis-bot/pull/460)).
* Offer Worker copy actions on user messages and final replies, and preserve completed or interrupted Codex turn outcomes in Worker history ([#451](https://github.com/caelis-labs/caelis-bot/pull/451), [#462](https://github.com/caelis-labs/caelis-bot/pull/462)).
* Refine the model picker and keep conversation model confirmation responsive while an unrelated ACP provider is slow. Prevent an older Worker model change from overwriting a newer choice ([#461](https://github.com/caelis-labs/caelis-bot/pull/461), [#481](https://github.com/caelis-labs/caelis-bot/pull/481), [#484](https://github.com/caelis-labs/caelis-bot/pull/484)).
* Preserve original ACP decision and prompt receipts across disconnect and shutdown. Prevent timed-out admissions from publishing undispatched Worker routes ([#473](https://github.com/caelis-labs/caelis-bot/pull/473), [#485](https://github.com/caelis-labs/caelis-bot/pull/485), [#497](https://github.com/caelis-labs/caelis-bot/pull/497)).

### Message channels

* Keep Telegram pairing and confirmation and Weixin QR setup visually continuous. Bind confirmation to the account shown on screen ([#450](https://github.com/caelis-labs/caelis-bot/pull/450), [#465](https://github.com/caelis-labs/caelis-bot/pull/465)).
* Keep Weixin status recovery separate from operation feedback. Persist pause and both channels’ removal state before stopping delivery or deleting credentials ([#464](https://github.com/caelis-labs/caelis-bot/pull/464), [#482](https://github.com/caelis-labs/caelis-bot/pull/482), [#463](https://github.com/caelis-labs/caelis-bot/pull/463)).
* Recover interrupted A2UI file cards before sending and keep already-delivered Telegram cards intact if a later projection fails ([#458](https://github.com/caelis-labs/caelis-bot/pull/458), [#483](https://github.com/caelis-labs/caelis-bot/pull/483)).

### Verification

* Make catalog diagnostics, Windows pin isolation, archive publication, Web epoch checks and Telegram delivery fixtures deterministic ([#457](https://github.com/caelis-labs/caelis-bot/pull/457), [#469](https://github.com/caelis-labs/caelis-bot/pull/469), [#467](https://github.com/caelis-labs/caelis-bot/pull/467), [#471](https://github.com/caelis-labs/caelis-bot/pull/471), [#476](https://github.com/caelis-labs/caelis-bot/pull/476)).
* Close pet fixture services before cleanup, synchronize terminal receipts and Codex continuation fixtures, and isolate hotkey callbacks and Notebook archive startup checks ([#488](https://github.com/caelis-labs/caelis-bot/pull/488), [#486](https://github.com/caelis-labs/caelis-bot/pull/486), [#490](https://github.com/caelis-labs/caelis-bot/pull/490), [#492](https://github.com/caelis-labs/caelis-bot/pull/492), [#496](https://github.com/caelis-labs/caelis-bot/pull/496)).

## [0.32.1](https://github.com/caelis-labs/caelis-bot/compare/v0.32.0...v0.32.1) (2026-12-11)


### Desktop and chat

* Render responsive A2UI cards with chat media and preserve readable projections in text channels ([#437](https://github.com/caelis-labs/caelis-bot/pull/437)).
* Show the native macOS text caret, bring background chat forward when clicking the desktop pet, and match the original-task-prompt viewer to the current appearance ([#439](https://github.com/caelis-labs/caelis-bot/pull/439)).
* Rotate localized empty-composer suggestions using local time, holidays, and confirmed Worker activity ([#441](https://github.com/caelis-labs/caelis-bot/pull/441)).

### Workers and runtime

* Show every visible Worker in the task list, including interrupted and older tasks ([#438](https://github.com/caelis-labs/caelis-bot/pull/438)).
* Place full-message copy actions below Worker messages, with mouse and keyboard access and complete copying from folded messages ([#444](https://github.com/caelis-labs/caelis-bot/pull/444)).
* Restore a saved desktop Worker tab only when it is available in the current profile ([#447](https://github.com/caelis-labs/caelis-bot/pull/447)).
* Bundle [Caelis Core v0.93.4](https://github.com/caelis-labs/caelis/releases/tag/v0.93.4) and verify the compatible Host upgrade ([#445](https://github.com/caelis-labs/caelis-bot/pull/445)).

### Bug Fixes

* decouple Worker admission from runtime model discovery ([#436](https://github.com/caelis-labs/caelis-bot/issues/436)) ([0dd6445](https://github.com/caelis-labs/caelis-bot/commit/0dd64458131854d73e3e7014c8bebe5ac219f625))
* **deps:** update acp-go-sdk to v1.12.0 ([#434](https://github.com/caelis-labs/caelis-bot/issues/434)) ([4b2d678](https://github.com/caelis-labs/caelis-bot/commit/4b2d678e238570720a12b4cf36df763cbb67cc16))
* **ui:** 优化 Telegram 连接表单并修复 Worker 分屏和胶囊状态 ([#432](https://github.com/caelis-labs/caelis-bot/issues/432)) ([db278ae](https://github.com/caelis-labs/caelis-bot/commit/db278ae8c80c3231ed50e469b959ade11aa88a35)), closes [#427](https://github.com/caelis-labs/caelis-bot/issues/427) [#428](https://github.com/caelis-labs/caelis-bot/issues/428) [#431](https://github.com/caelis-labs/caelis-bot/issues/431)
* **weixin:** 修复刷新补发旧回复和待答问题卡漏投 ([#433](https://github.com/caelis-labs/caelis-bot/issues/433)) ([11ff8d3](https://github.com/caelis-labs/caelis-bot/commit/11ff8d32af2a4986684d95d6ccd30bb532789ff7)), closes [#429](https://github.com/caelis-labs/caelis-bot/issues/429) [#430](https://github.com/caelis-labs/caelis-bot/issues/430)

## [0.32.0](https://github.com/caelis-labs/caelis-bot/compare/v0.31.2...v0.32.0) (2026-12-10)


### Features

* add browser-style Worker tabs ([#419](https://github.com/caelis-labs/caelis-bot/issues/419)) ([50f6e94](https://github.com/caelis-labs/caelis-bot/commit/50f6e94cc95e4c48ab8bfc914f2c146a1538186c))
* 统一模型选择器并按来源加载模型目录 ([#415](https://github.com/caelis-labs/caelis-bot/issues/415)) ([389428a](https://github.com/caelis-labs/caelis-bot/commit/389428abc23ec63b6a567b1f4887a65640db3c4b))


### Bug Fixes

* bundle [Caelis Core v0.93.3](https://github.com/caelis-labs/caelis/releases/tag/v0.93.3) and sync the public Control protocol ([#421](https://github.com/caelis-labs/caelis-bot/pull/421)) ([fca40de](https://github.com/caelis-labs/caelis-bot/commit/fca40deedefdb6e2a299e580ab5b6df1ecd4faae))
* **worker:** deliver questions to the original conversation and unify the request drawer above the composer ([#411](https://github.com/caelis-labs/caelis-bot/pull/411))
* **chat:** copy and reveal images from previews and quote the selected image in a follow-up ([#413](https://github.com/caelis-labs/caelis-bot/pull/413))
* show current Worker status and recover history quietly ([#417](https://github.com/caelis-labs/caelis-bot/issues/417)) ([51a3368](https://github.com/caelis-labs/caelis-bot/commit/51a3368ef7f1056df724d9a35b0ebe3e47ae83cf))
* **worker:** show file targets and per-file edit diffs ([#420](https://github.com/caelis-labs/caelis-bot/issues/420)) ([c2cbb3d](https://github.com/caelis-labs/caelis-bot/commit/c2cbb3da8b61e29a85383aa6420c51c54c52d98d))

### Documentation

* prefer one-shot follow-ups for asynchronous work in the managed Notebook and Bot skill ([#418](https://github.com/caelis-labs/caelis-bot/pull/418))

## [0.31.2](https://github.com/caelis-labs/caelis-bot/compare/v0.31.1...v0.31.2) (2026-12-10)


### Bug Fixes

* restore Linux Antigravity delegation to native Codex and Caelis workers ([0d0dcd3](https://github.com/caelis-labs/caelis-bot/commit/0d0dcd326a0c83616fee7a7d4316a9d767871bdf))

## [0.31.1](https://github.com/caelis-labs/caelis-bot/compare/v0.31.0...v0.31.1) (2026-12-09)


### Bug Fixes

* **chat:** restore image history and legacy attachment actions ([#406](https://github.com/caelis-labs/caelis-bot/issues/406)) ([2202dae](https://github.com/caelis-labs/caelis-bot/commit/2202dae2330537d75138dfd9754b7518a9fc9756))

## [0.31.0](https://github.com/caelis-labs/caelis-bot/compare/v0.30.0...v0.31.0) (2026-12-09)


### Features

* **a2ui:** fix .chat-a2ui-file fixed width and add LineChart, BarChart, and PieChart ([#398](https://github.com/caelis-labs/caelis-bot/issues/398)) ([0070173](https://github.com/caelis-labs/caelis-bot/commit/00701732d12c7f76ca55d9bfd7712508a9c87afe))

## [0.30.0](https://github.com/caelis-labs/caelis-bot/compare/v0.29.0...v0.30.0) (2026-12-08)


### Features

* **worker:** collapse completed turns and summarize tools by action ([#386](https://github.com/caelis-labs/caelis-bot/issues/386)) ([#395](https://github.com/caelis-labs/caelis-bot/issues/395)) ([d17e735](https://github.com/caelis-labs/caelis-bot/commit/d17e73590d146fff842a7abfab94ccf8152060db))


### Bug Fixes

* **chat:** keep following streamed replies after send ([#393](https://github.com/caelis-labs/caelis-bot/issues/393)) ([0c543d6](https://github.com/caelis-labs/caelis-bot/commit/0c543d64f4e2c6c5100b005cef4e1421e96da0ed))
* **chat:** preserve callback turn progress order across live merge and replay ([#389](https://github.com/caelis-labs/caelis-bot/issues/389)) ([ca72f61](https://github.com/caelis-labs/caelis-bot/commit/ca72f61a8471f6290c22545c3c0934295faa0135))
* **ui:** transparent scrollbar tracks and idle auto-hide for chat and workbench ([#388](https://github.com/caelis-labs/caelis-bot/issues/388)) ([#396](https://github.com/caelis-labs/caelis-bot/issues/396)) ([25f69a0](https://github.com/caelis-labs/caelis-bot/commit/25f69a0096fbffca4a1b186eb95ef16f87afa93a))

## [0.29.0](https://github.com/caelis-labs/caelis-bot/compare/v0.28.3...v0.29.0) (2026-12-08)


### Features

* add local loopback HTTP event callbacks and retire shell observation ([#375](https://github.com/caelis-labs/caelis-bot/issues/375)) ([364f9ff](https://github.com/caelis-labs/caelis-bot/commit/364f9ffd1154721295a8b9a54c6cbd70bfbf1f80))
* **ui:** transparent chat top bar, merged plugin menu, and F1 capture brush/pointer tools ([#383](https://github.com/caelis-labs/caelis-bot/issues/383)) ([87499ca](https://github.com/caelis-labs/caelis-bot/commit/87499caa72b3cea3a79b9f935fce2f21fe74d543))


### Bug Fixes

* **chat:** keep main chat auto-scrolling through streaming and completion ([#371](https://github.com/caelis-labs/caelis-bot/issues/371)) ([d62a7ab](https://github.com/caelis-labs/caelis-bot/commit/d62a7ab9c8bd0024a098b04027e4e8e33aa402a7))
* **media:** sharpen Retina thumbnails, wire trusted Worker image previews, and remove passive unavailable noise ([#384](https://github.com/caelis-labs/caelis-bot/issues/384)) ([44041f8](https://github.com/caelis-labs/caelis-bot/commit/44041f8841e4a276eeeb93259288cb6ccd6ed4fe))
* receive Weixin images and files in private chats ([#368](https://github.com/caelis-labs/caelis-bot/issues/368)) ([5a13168](https://github.com/caelis-labs/caelis-bot/commit/5a13168b75cef99a3a46f92e7f103433909c9235))

## [0.28.3](https://github.com/caelis-labs/caelis-bot/compare/v0.28.2...v0.28.3) (2026-12-03)


### Bug Fixes

* improve Worker dispatch, workbench, chat and settings ([#365](https://github.com/caelis-labs/caelis-bot/issues/365)) ([5ecd058](https://github.com/caelis-labs/caelis-bot/commit/5ecd05838243a0840c37ee1585035baf38e9234d))

## [0.28.2](https://github.com/caelis-labs/caelis-bot/compare/v0.28.1...v0.28.2) (2026-12-03)


### Bug Fixes

* clear Codex unread after complete Worker result retrieval ([#352](https://github.com/caelis-labs/caelis-bot/issues/352)) ([ce1ee3f](https://github.com/caelis-labs/caelis-bot/commit/ce1ee3fc3fdf3b0ac399bf173bff356878dba0d2))

## [0.28.1](https://github.com/caelis-labs/caelis-bot/compare/v0.28.0...v0.28.1) (2026-12-02)


### Bug Fixes

* stabilize chat replay, streaming, and runtime status ([#340](https://github.com/caelis-labs/caelis-bot/issues/340)) ([4f7df97](https://github.com/caelis-labs/caelis-bot/commit/4f7df9733caefe4716d4173e3fc44161c59a1304))

## [0.28.0](https://github.com/caelis-labs/caelis-bot/compare/v0.27.0...v0.28.0) (2026-12-01)


### Features

* **caelis:** negotiate the resident computer-use tool set ([#332](https://github.com/caelis-labs/caelis-bot/issues/332)) ([a8d838d](https://github.com/caelis-labs/caelis-bot/commit/a8d838d853b0f94bc8965f2b41acb099600facb1))
* support ACP runtimes and per-Worker model profiles ([#336](https://github.com/caelis-labs/caelis-bot/issues/336)) ([bb16723](https://github.com/caelis-labs/caelis-bot/commit/bb167231e95189cbccfab68e97356e01fb2b4413))


### Bug Fixes

* bundle Caelis v0.91.0 ([#334](https://github.com/caelis-labs/caelis-bot/issues/334)) ([ead3034](https://github.com/caelis-labs/caelis-bot/commit/ead30347d3267523babaeec5929ff6e5633b7fb7))
* bundle Caelis v0.91.1 ([#337](https://github.com/caelis-labs/caelis-bot/issues/337)) ([7caca51](https://github.com/caelis-labs/caelis-bot/commit/7caca51c276d00b3a963e30a18199def5fbb7e40))
* mark retrieved Codex Worker results as read ([#335](https://github.com/caelis-labs/caelis-bot/issues/335)) ([93fbf7f](https://github.com/caelis-labs/caelis-bot/commit/93fbf7f25b931886fb733aec731a792efbb7941c))

## [0.27.0](https://github.com/caelis-labs/caelis-bot/compare/v0.26.0...v0.27.0) (2026-11-29)


### Features

* **bot:** persist identity and scope resident Caelis tools ([#330](https://github.com/caelis-labs/caelis-bot/issues/330)) ([c0e4095](https://github.com/caelis-labs/caelis-bot/commit/c0e4095144d5807ff808a76e585bdcabb43fffc7))
* **chat:** author, preview and deliver A2UI cards from files ([#328](https://github.com/caelis-labs/caelis-bot/issues/328)) ([2e4e36f](https://github.com/caelis-labs/caelis-bot/commit/2e4e36f774e3465b0a29d0673d662fe68c83daf1))


### Bug Fixes

* **chat:** preserve original Sessions across Runtime switches ([#331](https://github.com/caelis-labs/caelis-bot/issues/331)) ([87675b8](https://github.com/caelis-labs/caelis-bot/commit/87675b818031842b5f3990e4e8ca292402389909))

## [0.26.0](https://github.com/caelis-labs/caelis-bot/compare/v0.25.0...v0.26.0) (2026-11-28)


### Features

* **chat:** add interactive A2UI cards and responsive chat layout ([#321](https://github.com/caelis-labs/caelis-bot/issues/321)) ([0d86e5c](https://github.com/caelis-labs/caelis-bot/commit/0d86e5cdda1e3d26f1af4badcb4e80f946caabd8))


### Bug Fixes

* bundle Caelis v0.88.0 ([#323](https://github.com/caelis-labs/caelis-bot/issues/323)) ([fe34072](https://github.com/caelis-labs/caelis-bot/commit/fe340729c9c8ff52371192ff6f535ca4deb15fa8))
* bundle Caelis v0.89.0 ([#325](https://github.com/caelis-labs/caelis-bot/issues/325)) ([c18b645](https://github.com/caelis-labs/caelis-bot/commit/c18b6453863c603de383520d62de3d77ae8eb663))
* bundle Caelis v0.89.1 ([#327](https://github.com/caelis-labs/caelis-bot/issues/327)) ([5f0ebc5](https://github.com/caelis-labs/caelis-bot/commit/5f0ebc5a36167c8d49151547e00e9ea8f10be92b))

## [0.25.0](https://github.com/caelis-labs/caelis-bot/compare/v0.24.0...v0.25.0) (2026-11-26)


### Features

* **chat:** submit A2UI forms and preview inline media on desktop ([#314](https://github.com/caelis-labs/caelis-bot/issues/314)) ([9471c15](https://github.com/caelis-labs/caelis-bot/commit/9471c1507f5b63c7f8d4f89a1fdd6724333a034b))
* **ui:** modernize desktop and web UI surfaces and retire legacy CSS ([#317](https://github.com/caelis-labs/caelis-bot/issues/317)) ([ec869d8](https://github.com/caelis-labs/caelis-bot/commit/ec869d8869ac4b717aa2bb4f193fdf772072adb7))


### Bug Fixes

* bundle Caelis v0.87.0 ([#318](https://github.com/caelis-labs/caelis-bot/issues/318)) ([444289e](https://github.com/caelis-labs/caelis-bot/commit/444289ebb099ad0b2a7be313b0f5869411467817))
* make reminder persistence tests deterministic on Windows ([#316](https://github.com/caelis-labs/caelis-bot/issues/316)) ([bde3ae2](https://github.com/caelis-labs/caelis-bot/commit/bde3ae281af345870235d06e2c738e2b5de43a56))

## [0.24.0](https://github.com/caelis-labs/caelis-bot/compare/v0.23.0...v0.24.0) (2026-11-25)


### Features

* **chatlog:** archive conversation text by local day ([#311](https://github.com/caelis-labs/caelis-bot/issues/311)) ([7196274](https://github.com/caelis-labs/caelis-bot/commit/71962741514f7cebc5f3878198ee45c2a99fab83))
* render interactive A2UI replies in desktop chat ([#310](https://github.com/caelis-labs/caelis-bot/issues/310)) ([884a796](https://github.com/caelis-labs/caelis-bot/commit/884a796e327deec6b2af2541dcb1c003fa48ab92))


### Bug Fixes

* bundle Caelis v0.86.2 ([#312](https://github.com/caelis-labs/caelis-bot/issues/312)) ([955a601](https://github.com/caelis-labs/caelis-bot/commit/955a6017b55bd997c620c85638a321b1a845f227))
* drive pet interactions from character profiles and hide Whale Girl ([#308](https://github.com/caelis-labs/caelis-bot/issues/308)) ([de0e038](https://github.com/caelis-labs/caelis-bot/commit/de0e0389b59f6c7d75cbb35a63934846eedfb32f))

## [0.23.0](https://github.com/caelis-labs/caelis-bot/compare/v0.22.6...v0.23.0) (2026-11-24)


### Features

* **bot:** renew idle sessions and delegate workers through private MCP ([#298](https://github.com/caelis-labs/caelis-bot/issues/298)) ([c672545](https://github.com/caelis-labs/caelis-bot/commit/c6725453f3cf568c5d43ed61511bce5e435b63f3))
* bundle switchable Caelis and Whale Girl appearances ([#304](https://github.com/caelis-labs/caelis-bot/issues/304)) ([d23a437](https://github.com/caelis-labs/caelis-bot/commit/d23a437ff20a4af4e203588af63b7cdb2edca95e))


### Bug Fixes

* **bot:** deliver worker reports when scheduling fails ([#302](https://github.com/caelis-labs/caelis-bot/issues/302)) ([b9c65a0](https://github.com/caelis-labs/caelis-bot/commit/b9c65a010f2bb4e5637b58b89cac10104173b989))
* bundle Caelis v0.86.1 ([#307](https://github.com/caelis-labs/caelis-bot/issues/307)) ([3f8ed0e](https://github.com/caelis-labs/caelis-bot/commit/3f8ed0e58024e7e5842db156862eaed07f4548df))
* reap test Hosts and reduce fixture disk writes ([#305](https://github.com/caelis-labs/caelis-bot/issues/305)) ([22eb54e](https://github.com/caelis-labs/caelis-bot/commit/22eb54e7396ee49661a232cfa5926117bc32c219)), closes [#303](https://github.com/caelis-labs/caelis-bot/issues/303)

## [0.22.6](https://github.com/caelis-labs/caelis-bot/compare/v0.22.5...v0.22.6) (2026-11-22)


### Bug Fixes

* **bot-core:** correct extension guidance and stabilize Windows CI ([#295](https://github.com/caelis-labs/caelis-bot/issues/295)) ([3db38da](https://github.com/caelis-labs/caelis-bot/commit/3db38da588d21802a2d8bb98b13810ecfecf28c2))
* preserve Bot chat and Core handoffs ([#297](https://github.com/caelis-labs/caelis-bot/issues/297)) ([6cb245e](https://github.com/caelis-labs/caelis-bot/commit/6cb245e8fe153cfbc4778c1d10d301f373f71b6c))

## [0.22.5](https://github.com/caelis-labs/caelis-bot/compare/v0.22.4...v0.22.5) (2026-11-19)


### Bug Fixes

* **codex:** keep shared reconnection running unattended ([#292](https://github.com/caelis-labs/caelis-bot/issues/292)) ([5f564ba](https://github.com/caelis-labs/caelis-bot/commit/5f564ba6c47f63533c5ca0781f73ced4784ccbb4))
* **codex:** start the shared daemon on reconnect ([#290](https://github.com/caelis-labs/caelis-bot/issues/290)) ([21c21db](https://github.com/caelis-labs/caelis-bot/commit/21c21db1b8c530f51a6cfdaa2151b682ee1ef2c6))

## [0.22.4](https://github.com/caelis-labs/caelis-bot/compare/v0.22.3...v0.22.4) (2026-11-17)


### Bug Fixes

* reject Worker launch and continuation without workspace ([#286](https://github.com/caelis-labs/caelis-bot/issues/286)) ([528ab42](https://github.com/caelis-labs/caelis-bot/commit/528ab4240311a14032ca48b594a53aa0a44f8eb2))
* **runtime:** pin bundled Caelis v0.81.2 ([#288](https://github.com/caelis-labs/caelis-bot/issues/288)) ([16c8bab](https://github.com/caelis-labs/caelis-bot/commit/16c8bab7ce484bce8e5855601799ad2486f3b49e))

## [0.22.3](https://github.com/caelis-labs/caelis-bot/compare/v0.22.2...v0.22.3) (2026-11-14)


### Bug Fixes

* **runtime:** pin Core v0.80.0 and use current DTW identities ([#284](https://github.com/caelis-labs/caelis-bot/issues/284)) ([042122d](https://github.com/caelis-labs/caelis-bot/commit/042122d00b7cc16bdf42812560925b8772301d50))

## [0.22.2](https://github.com/caelis-labs/caelis-bot/compare/v0.22.1...v0.22.2) (2026-11-13)


### Bug Fixes

* **desktop:** open chat on tray left click ([#277](https://github.com/caelis-labs/caelis-bot/issues/277)) ([0d71e3c](https://github.com/caelis-labs/caelis-bot/commit/0d71e3c2ba0ac11e59c1cdda53086fb2a4164371))
* **ui:** align composer caret and distinguish task notices ([#273](https://github.com/caelis-labs/caelis-bot/issues/273)) ([69f92c0](https://github.com/caelis-labs/caelis-bot/commit/69f92c075348c547dcb131be0907e2054c3e4747))
* **windows:** bound trusted release feed pagination ([#283](https://github.com/caelis-labs/caelis-bot/issues/283)) ([73e8a70](https://github.com/caelis-labs/caelis-bot/commit/73e8a700080d48e2619a8e4888a084bdbdee4fb6))
* **windows:** recover capture preparation without replaying effects ([#282](https://github.com/caelis-labs/caelis-bot/issues/282)) ([a970ff4](https://github.com/caelis-labs/caelis-bot/commit/a970ff4aef23d779c984030d7b9526776b8766bd))


### Performance Improvements

* reduce pet projection, mask and plugin decode work ([#276](https://github.com/caelis-labs/caelis-bot/issues/276)) ([eebadce](https://github.com/caelis-labs/caelis-bot/commit/eebadcedabd18cad7bb1a116af0abda78a6ade3b))

### Dependencies

* **runtime:** update bundled Caelis from v0.77.1 to v0.79.1, including Desktop World v0.4.2 and matching native plugin guidance ([#281](https://github.com/caelis-labs/caelis-bot/pull/281)).

## [0.22.1](https://github.com/caelis-labs/caelis-bot/compare/v0.22.0...v0.22.1) (2026-11-03)


### Bug Fixes

* Bundle official Caelis Core **v0.77.1** (`888079abf96269c67770792e5c0b46a7a58568c5`) and the public protocol from the same source. Core owns the complete built-in **Desktop World 0.3.4** capability for the resident Bot and managed Workers; Codex receives no DTW from Bot. ([#271](https://github.com/caelis-labs/caelis-bot/pull/271))
* Update desktop guidance and adapter acceptance for the current `apps` / `exec({app, source})` contract and direct results. Rediscover after upgrades and retain native approval targets, original options and uncertain-operation receipts; do not replay effects to recover output. ([#271](https://github.com/caelis-labs/caelis-bot/pull/271))
* Include Core's Windows stdio process-hiding fix and Runtime dependency updates, without adding a Bot plugin package, switch, proxy or permission owner. ([#271](https://github.com/caelis-labs/caelis-bot/pull/271))

### Verification

* Verify the actual Core 0.76→0.77.1 compatible busy-Host/idle upgrade and original resident/Worker/receipt recovery. Preserved MCP and OS reads are real; provider and Guardian decisions are synthetic, not a live-model or user GUI claim.
* Bind app-discovery acceptance to the actual tool name, original call ID and returned `apps[].app`; reject query-only evidence. Synchronize the unavailable-Runtime fixture's pending→failed observation without weakening assertions or changing production timing. The original Windows CI failure remains preserved; the final exact-source native platform gates pass.

## [0.22.0](https://github.com/caelis-labs/caelis-bot/compare/v0.21.0...v0.22.0) (2026-11-01)


### Features

* **runtime:** use fixed Desktop World from Core 0.76 ([#269](https://github.com/caelis-labs/caelis-bot/issues/269)) ([199a54c](https://github.com/caelis-labs/caelis-bot/commit/199a54c6f41dca4a2bfe5e12615c2f5619bbe842))


### Bug Fixes

* show replies across in-process Runtime replacement ([#268](https://github.com/caelis-labs/caelis-bot/issues/268)) ([5a2af2d](https://github.com/caelis-labs/caelis-bot/commit/5a2af2d4ae16cdc2c8a298cd1a8fc2518a5d0f78))
* **web:** show replies after service restart ([#265](https://github.com/caelis-labs/caelis-bot/issues/265)) ([1997e79](https://github.com/caelis-labs/caelis-bot/commit/1997e7908adc10c7e76b9017d311d146399b7dbb))

## [0.21.0](https://github.com/caelis-labs/caelis-bot/compare/v0.20.0...v0.21.0) (2026-10-30)

### ⚠ BREAKING CHANGES

* Bundle official Caelis Core **v0.75.0** (`fe8fdbd056ace719d7b3f302d8e78151c3764e97`) with protocol files from the same source. Bot requires `runtime-agent-team-v1` and rejects an incompatible Host, including a busy older Host awaiting idle replacement. Upgrade compatible Bot and Runtime together: older Bots can reject the new Runtime's reviewer state. Historical reviewer records remain evidence, not configuration authority. ([#263](https://github.com/caelis-labs/caelis-bot/pull/263))

### Features

* Use the Runtime's global Agent Team for Guardian and internal helpers while keeping the primary Bot and Worker models independently selectable. Preserve existing sessions, work and receipts. ([#263](https://github.com/caelis-labs/caelis-bot/pull/263))
* Offer low-frequency, optional memory-review invitations after accumulated work and recent repeated compaction. The Bot may defer; an invitation does not force Dream, delete context or diagnose an unhealthy session. Missing metrics remain unavailable. ([#261](https://github.com/caelis-labs/caelis-bot/pull/261))

### Bug fixes

* Unify Worker reports, approvals, questions, reminders and callback delivery through the resident system-input path. Preserve original event identities and accepted/rejected/unknown receipts; internal events do not appear as user messages or grant new user authorization. ([#258](https://github.com/caelis-labs/caelis-bot/pull/258))
* Make Dream handoff available before the new session accepts its first input. Preserve user corrections and Stop priority, reconcile original renewal receipts before another Dream, and retain terminal-result fences across reconnects without replaying accepted inputs. Workers can continue running during handoff. ([#262](https://github.com/caelis-labs/caelis-bot/pull/262))
* Keep the capture selection panel at the lower right and send only the selected screenshot, without an additional full-screen image. ([#257](https://github.com/caelis-labs/caelis-bot/pull/257))

### Maintenance and verification

* Refine the personal-assistant skill and its task-specific references. Distinguish Notebook core memory and notes from Runtime memory, and retain original business records as task and approval authority. ([#254](https://github.com/caelis-labs/caelis-bot/pull/254))
* Preserve sanitized storage-error causes and native failure evidence; verify cancellation, original receipts and bounded storage recovery independently. These changes do not establish the root cause of every historical HTTP 500 or Windows storage timeout. ([#260](https://github.com/caelis-labs/caelis-bot/pull/260), [#263](https://github.com/caelis-labs/caelis-bot/pull/263), [#262](https://github.com/caelis-labs/caelis-bot/pull/262))
* Memory review and Dream continuity have deterministic regression and real-runtime synthetic-protocol coverage. Autonomous model decisions and the semantic quality of retained or reorganized memory have not been independently validated.

## [0.20.0](https://github.com/caelis-labs/caelis-bot/compare/v0.19.2...v0.20.0) (2026-10-29)

### Features

* Bundle official Caelis Core **v0.74.0**, with matching public protocol provenance. Add dynamic asynchronous and idle compaction settings, retire the old MCP cache toggle, and preserve cache read/write usage presence and TTL. Background compaction jobs remain separate from foreground turns. ([#252](https://github.com/caelis-labs/caelis-bot/pull/252))

### Bug fixes

* Keep Worker completion feedback and subsequent delegation in the normal Agent Loop. Preserve original user/tool identities, recover stale Worker projections through native reads, and retain accurate pre-dispatch rejection evidence. Completed Workers remain available for explicit continuation. ([#250](https://github.com/caelis-labs/caelis-bot/pull/250), [#249](https://github.com/caelis-labs/caelis-bot/issues/249))
* Preserve Worker questions, approval targets and answer receipts across continued execution generations; reject stale finish callbacks without closing newer work. ([#247](https://github.com/caelis-labs/caelis-bot/pull/247))
* Preserve actual Worker rejection reasons and distinguish authorization failures from retryable admission outcomes. ([#246](https://github.com/caelis-labs/caelis-bot/pull/246), [#248](https://github.com/caelis-labs/caelis-bot/pull/248))
* Align dark backgrounds, keep completed Worker history accessible without crowding current task choices, and smooth split-view output while preserving corrections, final output, task switching and reading position. ([#251](https://github.com/caelis-labs/caelis-bot/pull/251), [#245](https://github.com/caelis-labs/caelis-bot/issues/245))
* Recover macOS shortcuts after conflicts and transient SSH disconnections without losing existing work. ([#243](https://github.com/caelis-labs/caelis-bot/pull/243), [#240](https://github.com/caelis-labs/caelis-bot/pull/240))

### Maintenance

* Update Wails to v3.0.0-beta.34, SQLite to v1.61.0 and Vite to 8.3.5. ([#239](https://github.com/caelis-labs/caelis-bot/pull/239))
* Correct persistence and plugin lifecycle fixtures exposed on Fedora and preserve complete Windows test coverage in bounded partitions. These test changes do not enable native OAuth on Linux. ([#242](https://github.com/caelis-labs/caelis-bot/pull/242))

## [0.19.2](https://github.com/caelis-labs/caelis-bot/compare/v0.19.1...v0.19.2) (2026-10-27)

### Bug fixes

* Batch shared Weixin replies by urgency and refresh delivery windows on incoming messages. Keep previews distinct from full-text delivery, and let `/r` resume retained results under their original task and delivery receipts. ([#235](https://github.com/caelis-labs/caelis-bot/pull/235))
* Permanently delete local connections while offline, including their legacy records, retained connection proofs and connection-only credentials. Migrate previously archived entries through the same cleanup while retaining task history with its environment unavailable; incoming authorization remains independent. ([#236](https://github.com/caelis-labs/caelis-bot/pull/236))

### Bundled runtime

* Update Caelis Core to [v0.73.3](https://github.com/caelis-labs/caelis/releases/tag/v0.73.3), including child-message outcome fixes and the refreshed native model catalog with GPT-6.1 Terra. Keep the public OpenAPI and consumed wire protocol unchanged. ([#238](https://github.com/caelis-labs/caelis-bot/pull/238))

## [0.19.1](https://github.com/caelis-labs/caelis-bot/compare/v0.19.0...v0.19.1) (2026-10-27)

### Remote connections and SSH

* Simplify SSH login with an existing OpenSSH Host or manual host, port and username using a password or local key. Remove SSH file-management entry points and bot-core file-editing guidance while keeping legacy private files compatible internally. ([#233](https://github.com/caelis-labs/caelis-bot/pull/233))
* Restore local editing and removal for legacy connections. Removal archives the list entry while retaining task routes and proofs; editing does not reconnect, and incoming authorization remains separate.
* Recover provably undelivered operations under their original identity and preserve rejection receipts across restart, without replaying late requests.
* Explicitly apply saved candidate addresses for pending or uncertain connections through the original pairing receipt. Consume an accepted candidate atomically while preserving newer saved addresses or names.
* Reclaim idle archived SSH channels while protecting task, shared and active pairing references.
* Reject invalid address and SSH ports before normalization or submission.

## [0.19.0](https://github.com/caelis-labs/caelis-bot/compare/v0.18.3...v0.19.0) (2026-10-26)

### Remote machines and chat

* Simplify remote machines into one connection and authorization list with clear direction, editing and SSH controls. Keep readable machine names consistent across dispatch, task lists and observation windows without changing connection identity or task routing. ([#231](https://github.com/caelis-labs/caelis-bot/pull/231))
* Unify desktop remote and Web Worker chat, preserve reading position and unsent Web drafts, and open local tasks in their original terminal session. Questions and approvals show the selected answer and actual processing result while preserving original requests, receipts and uncertain submissions. ([#231](https://github.com/caelis-labs/caelis-bot/pull/231))

### Worker outcomes

* Distinguish confirmed local or native task-creation refusals from uncertain dispatch, preserving attachment refusal handling and the original request. ([#232](https://github.com/caelis-labs/caelis-bot/pull/232))
* Deliver bounded Worker failure details through task reads, observation, remote transport and the original host report. Use validated native failure facts where available; retain unknown when the runtime cannot establish a cause. ([#232](https://github.com/caelis-labs/caelis-bot/pull/232))
* Suppress a redundant interrupted-task notification only after a confirmed manual stop of that exact native target. Unconfirmed stops, completion or failure races, and later turns still report their outcomes. Preserve original-task continuation guidance for occasional Codex capacity failures without adding model switching or automatic retry loops. ([#232](https://github.com/caelis-labs/caelis-bot/pull/232))

### Task interaction lifecycle

* Let the Bot finish inspected terminal or idle task interactions after validating the original owner and result. Bound temporary questions, approval payloads, drafts and feedback while keeping minimal uncertain receipts tied to their original operations. Finishing does not answer questions, approve actions, stop native work or replay uncertain effects. Preserve existing callbacks and prevent collected history from resurfacing as new questions. ([#229](https://github.com/caelis-labs/caelis-bot/pull/229))

## [0.18.3](https://github.com/caelis-labs/caelis-bot/compare/v0.18.2...v0.18.3) (2026-10-26)

### Remote connections

* Connect to another running Bot by address or SSH Host with asynchronous approval on the target. The initiating Bot keeps task output, history, files, questions and approvals; the target retains its own accounts, models and isolated execution. Each direction requires separate authorization. SSH supplies a network channel only; it does not install or configure the remote Bot. SSH convenience is available on macOS/Linux; Windows supports direct Bot connections. ([#221](https://github.com/caelis-labs/caelis-bot/pull/221))

### Bug Fixes

* Preserve original Worker prompts and deliver host-validated answers to the original Worker even while the main Bot is idle. Bound question and pairing retention and large tool reads while preserving history, callback compatibility, original request identities and uncertain receipts without replay. ([#225](https://github.com/caelis-labs/caelis-bot/pull/225))

### Assistant guidance

* Refine bot-core around a continuing personal assistant: follow the user's goal and latest corrections, arrange future work, track Workers, verify results and finish delivery. Add guidance for reusing and reclaiming workspaces, test data, caches and intermediate artifacts according to ownership and active dependencies. This updates packaged guidance; it does not add automatic garbage collection. ([#227](https://github.com/caelis-labs/caelis-bot/pull/227))

### Bundled dependencies

* Upgrade the bundled Desktop World Plugin to v0.1.3 with CUA 0.38.0. Include browser discovery/`next_call` and idle context-reset guidance while retaining the single `exec` interface, existing authorization and original-receipt recovery. No global Desktop World installation is required. ([#228](https://github.com/caelis-labs/caelis-bot/pull/228))

## [0.18.2](https://github.com/caelis-labs/caelis-bot/compare/v0.18.1...v0.18.2) (2026-10-22)


### Bug Fixes

* **chat:** preserve IME input, model menu layering, and completed reply display ([d4912bd](https://github.com/caelis-labs/caelis-bot/commit/d4912bd3016333f58891b79e7f3a8bf78f0a47a4))
* **telegram:** preserve complete Web pairing links and bound Start guidance ([24266f3](https://github.com/caelis-labs/caelis-bot/commit/24266f305ecd1822891a8d56be5f16a5d77d29f5))

## [0.18.1](https://github.com/caelis-labs/caelis-bot/compare/v0.18.0...v0.18.1) (2026-10-21)


### Bug Fixes

* **install:** identify Linux bootstrap download requests ([#215](https://github.com/caelis-labs/caelis-bot/issues/215)) ([cbd8867](https://github.com/caelis-labs/caelis-bot/commit/cbd8867caad6d6da181a66d32961bfbd8279e821))

## [0.18.0](https://github.com/caelis-labs/caelis-bot/compare/v0.17.1...v0.18.0) (2026-10-21)


### Features

* add shared headless Web surface and managed Linux distribution ([#208](https://github.com/caelis-labs/caelis-bot/issues/208)) ([c2117bd](https://github.com/caelis-labs/caelis-bot/commit/c2117bd8b52e926c52a4d8197227a9b429cfa870))
* expose explicit shared Runtime experiment controls ([#212](https://github.com/caelis-labs/caelis-bot/issues/212)) ([e361726](https://github.com/caelis-labs/caelis-bot/commit/e3617260e76192b1da7b5bb6bd32810d92c1acc6))


### Bug Fixes

* bundle the verified Desktop World v0.1.2 plugin ([#211](https://github.com/caelis-labs/caelis-bot/issues/211)) ([92ea578](https://github.com/caelis-labs/caelis-bot/commit/92ea578686c43fbb43ae302c52e908f485e34237))
* refine shared chat, setup, tasks and Web sessions ([#213](https://github.com/caelis-labs/caelis-bot/issues/213)) ([59db654](https://github.com/caelis-labs/caelis-bot/commit/59db65485119ef1d572232489a9d20c7f2605e40))

## [0.17.1](https://github.com/caelis-labs/caelis-bot/compare/v0.17.0...v0.17.1) (2026-10-19)


### Bug Fixes

* **schedule:** allow user-arranged follow-ups while the desktop is locked or its presence is unknown, and fix macOS presence decoding. Desktop-input tools retain their own permissions. ([#202](https://github.com/caelis-labs/caelis-bot/pull/202))
* **schedule:** retire the separate care tools and dispatcher; migrate existing arrangements into the shared scheduler while preserving original authorizations, pending work and uncertain receipts without replay.
* **schedule:** prevent retained native IDs from corrupting the event ledger after extended app exit, preserve shared grants when removing historical arrangements, and enforce consistent capacity limits for unfinished work.
* **schedule:** restore lookup by original native ID and name, defer busy submissions under their original IDs, and preserve original-channel attribution for scheduled follow-ups.

## [0.17.0](https://github.com/caelis-labs/caelis-bot/compare/v0.16.0...v0.17.0) (2026-10-19)


### Features

* add registered events and proactive Bot wakeups ([#197](https://github.com/caelis-labs/caelis-bot/issues/197)) ([16b96ee](https://github.com/caelis-labs/caelis-bot/commit/16b96ee83596b660555c88f436da005ae804eda1))


### Bug Fixes

* 优化 Windows ZIP 免安装与目录释放 ([#199](https://github.com/caelis-labs/caelis-bot/issues/199)) ([35f111f](https://github.com/caelis-labs/caelis-bot/commit/35f111f690d2255f550a369c49794b114d83e231))
* 减少动画时保留角色、头像和 loading 动态反馈 ([#201](https://github.com/caelis-labs/caelis-bot/issues/201)) ([4386703](https://github.com/caelis-labs/caelis-bot/commit/43867034a3004ce81a59b0137d271cf0818c9655)), closes [#200](https://github.com/caelis-labs/caelis-bot/issues/200)

## [0.16.0](https://github.com/caelis-labs/caelis-bot/compare/v0.15.2...v0.16.0) (2026-10-18)


### Features

* adopt Desktop World stable and streamline product docs and CI ([#196](https://github.com/caelis-labs/caelis-bot/issues/196)) ([1ab6825](https://github.com/caelis-labs/caelis-bot/commit/1ab6825a8d513bd5d0e42b4e9d8175997ba8ddd3))


### Bug Fixes

* **questions:** make async questions dismissible and compact ([#195](https://github.com/caelis-labs/caelis-bot/issues/195)) ([dcb4731](https://github.com/caelis-labs/caelis-bot/commit/dcb4731b4ea766e4dc5cb7dc00e213f1571bf253))
* **weixin:** preserve worker completion origin across snapshots ([#193](https://github.com/caelis-labs/caelis-bot/issues/193)) ([bb00cd4](https://github.com/caelis-labs/caelis-bot/commit/bb00cd465a8a756eb5b4274b6bcb6a7a5abbaf42))

## [0.15.2](https://github.com/caelis-labs/caelis-bot/compare/v0.15.1...v0.15.2) (2026-10-18)


### Bug Fixes

* **recovery:** restore desktop reconnect and refine recovery cards ([#191](https://github.com/caelis-labs/caelis-bot/issues/191)) ([d56f943](https://github.com/caelis-labs/caelis-bot/commit/d56f94332d678014e14b44f9849ae01d17da8d9d))

## [0.15.1](https://github.com/caelis-labs/caelis-bot/compare/v0.15.0...v0.15.1) (2026-10-18)


### Bug Fixes

* **release:** unify Windows channels, network recovery and R2 retention ([#187](https://github.com/caelis-labs/caelis-bot/issues/187)) ([9cb0a08](https://github.com/caelis-labs/caelis-bot/commit/9cb0a08be68f280062d173f7bc6d3a1efeb3e864))
* **windows:** stabilize capture and prepare stable installers ([#190](https://github.com/caelis-labs/caelis-bot/issues/190)) ([7a2c821](https://github.com/caelis-labs/caelis-bot/commit/7a2c8212af1dd8621c6241b89f979299afe37b0a))

## [0.15.0](https://github.com/caelis-labs/caelis-bot/compare/v0.14.0...v0.15.0) (2026-10-18)


### Features

* **windows:** add native preview, runtime integration and update support ([#183](https://github.com/caelis-labs/caelis-bot/issues/183)) ([52a5122](https://github.com/caelis-labs/caelis-bot/commit/52a51229b6bf417876042df2e3f65a5068024e44))


### Bug Fixes

* **release:** retry transient Apple ticket transport failures ([#180](https://github.com/caelis-labs/caelis-bot/issues/180)) ([95882f1](https://github.com/caelis-labs/caelis-bot/commit/95882f1cab67605403d03f8446a128cda8d8eee8))

## [0.14.0](https://github.com/caelis-labs/caelis-bot/compare/v0.13.0...v0.14.0) (2026-10-16)


### Features

* embed Caelis v0.72.2 and simplify model onboarding ([#179](https://github.com/caelis-labs/caelis-bot/issues/179)) ([f9b5d38](https://github.com/caelis-labs/caelis-bot/commit/f9b5d38234268a6224b3b7356aebf0f3b2dedca2))
* migrate Caelis Bot to unified public Control sessions ([#178](https://github.com/caelis-labs/caelis-bot/issues/178)) ([0f5fedf](https://github.com/caelis-labs/caelis-bot/commit/0f5fedff82a3f7d61a91f67320a39777698506ef))


### Bug Fixes

* **codex:** recover stopped private owners without replaying old work ([#168](https://github.com/caelis-labs/caelis-bot/issues/168)) ([ec8bb15](https://github.com/caelis-labs/caelis-bot/commit/ec8bb15b1d5200d2725eb0b9814f7bd8b885e15e))
* **codex:** retry capacity rejections with cancellable original requests ([#166](https://github.com/caelis-labs/caelis-bot/issues/166)) ([8d2d63a](https://github.com/caelis-labs/caelis-bot/commit/8d2d63a2efa222e4b7d99c32568665881d0966a5))

## [0.13.0](https://github.com/caelis-labs/caelis-bot/compare/v0.12.0...v0.13.0) (2026-10-12)


### Features

* batch Weixin progress within reply budget ([#156](https://github.com/caelis-labs/caelis-bot/issues/156)) ([e311c0d](https://github.com/caelis-labs/caelis-bot/commit/e311c0d76d5d88cedc73f2b062595087a0e6def0))
* **plugins:** integrate Desktop World rc.8 Computer Use ([#157](https://github.com/caelis-labs/caelis-bot/issues/157)) ([fb4190a](https://github.com/caelis-labs/caelis-bot/commit/fb4190aa4942043af54e8d40e2992994f35aa04d))
* unify mirrored chat, text approvals and quoted replies ([#154](https://github.com/caelis-labs/caelis-bot/issues/154)) ([f855ca1](https://github.com/caelis-labs/caelis-bot/commit/f855ca16632b6b89250e59c02b1082c503c2dd27))

## [0.12.0](https://github.com/caelis-labs/caelis-bot/compare/v0.11.1...v0.12.0) (2026-10-10)


### Features

* **bot:** add Weixin private text Remote Channel ([#148](https://github.com/caelis-labs/caelis-bot/issues/148)) ([852a60b](https://github.com/caelis-labs/caelis-bot/commit/852a60b9c54443303f84b3e3996a2606157dd8cf))


### Bug Fixes

* recover missing shared runtimes through public startup ([#153](https://github.com/caelis-labs/caelis-bot/issues/153)) ([35ed4fd](https://github.com/caelis-labs/caelis-bot/commit/35ed4fd6bd144aa23c60600be6d839e1002d53c2))

## [0.11.1](https://github.com/caelis-labs/caelis-bot/compare/v0.11.0...v0.11.1) (2026-10-09)


### Improvements and fixes

* Confirm plugin install, update, uninstall, and credentials in Bot-owned state while the Runtime is busy; recover uncertain operations by their original receipt ([#134](https://github.com/caelis-labs/caelis-bot/pull/134)).
* Restore Telegram replies, preserve literal text in rich formatting, and retry plain text only after a definite format rejection. An uncertain send is not replayed ([#136](https://github.com/caelis-labs/caelis-bot/pull/136)).
* Make ordinary chat typing more responsive while retaining draft, selection, and IME handoff behavior. Very long Chinese input can still lag ([#137](https://github.com/caelis-labs/caelis-bot/pull/137), [#132](https://github.com/caelis-labs/caelis-bot/issues/132)).
* Keep an accepted Ghostty window request attachable when its immediate foreground activation fails ([#139](https://github.com/caelis-labs/caelis-bot/pull/139)).
* Use one Stable update feed and restore automatic signed publication after a version PR merges. The temporary installable Dev channel and manual candidate gate were removed; the local Dev app remains isolated with updates disabled ([#135](https://github.com/caelis-labs/caelis-bot/pull/135), [#146](https://github.com/caelis-labs/caelis-bot/pull/146)).

### Development

* Move the full portability matrix to weekly or on-demand checks while retaining native, cross-platform, and receipt/race PR gates; clarify Worker workspace guidance ([#145](https://github.com/caelis-labs/caelis-bot/pull/145)).

Known follow-ups include very long Chinese IME input ([#132](https://github.com/caelis-labs/caelis-bot/issues/132)), Telegram long replies and approval buttons ([#141](https://github.com/caelis-labs/caelis-bot/issues/141)), steer behavior ([#142](https://github.com/caelis-labs/caelis-bot/issues/142)), plugin GitHub OAuth and Obsidian certificate setup ([#143](https://github.com/caelis-labs/caelis-bot/issues/143), [#144](https://github.com/caelis-labs/caelis-bot/issues/144)), Notion OAuth ([#115](https://github.com/caelis-labs/caelis-bot/issues/115)), Desktop World integration ([#129](https://github.com/caelis-labs/caelis-bot/issues/129)), and Windows support ([#88](https://github.com/caelis-labs/caelis-bot/issues/88)).

## [0.11.0](https://github.com/caelis-labs/caelis-bot/compare/v0.10.0...v0.11.0) (2026-10-09)


### Features

* add a reviewed plugin catalog with Bot-owned Skill and MCP installation ([1b46fb5](https://github.com/caelis-labs/caelis-bot/commit/1b46fb5208ade6ef1ba2f69adba999f346b7f72e))
* add reviewed MCP connections with private Bot credentials ([6134e06](https://github.com/caelis-labs/caelis-bot/commit/6134e069fb05e3bcfeaa7108ddf206fdabb6bb83))
* index connected MCP tools and add Notion OAuth ([c68e3bb](https://github.com/caelis-labs/caelis-bot/commit/c68e3bbf43eaaf430b18a78713ee1709dedf476e))
* model-driven bot_dream with native Turn termination ([#123](https://github.com/caelis-labs/caelis-bot/issues/123)) ([#125](https://github.com/caelis-labs/caelis-bot/issues/125)) ([d3e324e](https://github.com/caelis-labs/caelis-bot/commit/d3e324e11454574a4cc918c4c87a2cf52f5da43c))
* render Telegram Markdown and retire stale tool history after idle Dream handoff ([c68e3bb](https://github.com/caelis-labs/caelis-bot/commit/c68e3bbf43eaaf430b18a78713ee1709dedf476e))


### Bug Fixes

* **bot:** keep MCP discovery index tied to resident Runtime status ([#122](https://github.com/caelis-labs/caelis-bot/issues/122)) ([7f5bc67](https://github.com/caelis-labs/caelis-bot/commit/7f5bc6793073c3c99897cca0ee4c6c8e5abb8f72))
* keep the task dock entry visible while chat is open ([56596b8](https://github.com/caelis-labs/caelis-bot/commit/56596b824b1feea33f443bb05c686032b096f611))
* preserve composer drafts and Ghostty launch scripts through handoff ([6134e06](https://github.com/caelis-labs/caelis-bot/commit/6134e069fb05e3bcfeaa7108ddf206fdabb6bb83))
* retain incomplete assistant output across steered turns ([7e09ec3](https://github.com/caelis-labs/caelis-bot/commit/7e09ec3b265fcd0f2d0b23c07569fc4a4182e307))
* retire idle unknown tasks without replaying unresolved work ([88ea98e](https://github.com/caelis-labs/caelis-bot/commit/88ea98ed756de340b2e352f7c22a7695844a56d5))
* show actionable task and recovery outcomes without automatic review noise ([86e611d](https://github.com/caelis-labs/caelis-bot/commit/86e611d32be2fae1a6bcdb6f2e5b771cd316fa2c))

## [0.10.0](https://github.com/caelis-labs/caelis-bot/compare/v0.9.1...v0.10.0) (2026-10-07)


### Features

* add macOS start at login ([20ea35f](https://github.com/caelis-labs/caelis-bot/commit/20ea35f7192832ac650e8d5de729162f0369ff22))
* polish onboarding, chat, and settings with the Caelis theme ([9225b67](https://github.com/caelis-labs/caelis-bot/commit/9225b67d31b4b6d5d92cbf276c5111c3536bd859))


### Bug Fixes

* clear unsaved Telegram token drafts when settings closes ([9225b67](https://github.com/caelis-labs/caelis-bot/commit/9225b67d31b4b6d5d92cbf276c5111c3536bd859))
* keep Runtime choice and connection states authoritative ([9225b67](https://github.com/caelis-labs/caelis-bot/commit/9225b67d31b4b6d5d92cbf276c5111c3536bd859))
* preserve approval cards and settle accepted attachments ([#106](https://github.com/caelis-labs/caelis-bot/issues/106)) ([51ed983](https://github.com/caelis-labs/caelis-bot/commit/51ed983c829ea9c165f541d149de17443e4d1453))
* restore Telegram typing after approvals without blocking on independent Worker approvals ([20ea35f](https://github.com/caelis-labs/caelis-bot/commit/20ea35f7192832ac650e8d5de729162f0369ff22))

### Dependencies

* update Wails v3 from beta.26 to beta.27 ([#101](https://github.com/caelis-labs/caelis-bot/pull/101), [00a91bd](https://github.com/caelis-labs/caelis-bot/commit/00a91bd83adfe13b3612ce60b1dac01c7fcf7556))
* update Vite to 8.3.2 and Node types to 24.19.1 ([#102](https://github.com/caelis-labs/caelis-bot/pull/102), [7342b50](https://github.com/caelis-labs/caelis-bot/commit/7342b50b439375f2e936da13d08d0b092a50c374))

## [0.9.1](https://github.com/caelis-labs/caelis-bot/compare/v0.9.0...v0.9.1) (2026-10-06)


### Bug Fixes

* keep Bot online with local IM and recover isolated failures (v0.9.1) ([4384ba8](https://github.com/caelis-labs/caelis-bot/commit/4384ba85e0aa2adf8067141049acbce58a01337f)), closes [#96](https://github.com/caelis-labs/caelis-bot/issues/96) [#97](https://github.com/caelis-labs/caelis-bot/issues/97) [#98](https://github.com/caelis-labs/caelis-bot/issues/98) [#100](https://github.com/caelis-labs/caelis-bot/issues/100)

## [0.9.0](https://github.com/caelis-labs/caelis-bot/compare/v0.8.0...v0.9.0) (2026-10-06)

### Release highlights / 发布要点

* Telegram now offers a time-limited reconnect button to the paired owner when automatic recovery has stopped. It checks the original Runtime owner before reconnecting and never resends an uncertain request. Telegram also shows typing while the connected main conversation is working, then stops for approvals, completion, uncertainty or disconnect. / 自动恢复停止后，已配对用户可通过限时按钮核对并重连原 Runtime；结果未知的请求不会重发。主对话工作时 Telegram 显示输入状态，并在审批、结束、结果未知或断线时停止。 ([#91](https://github.com/caelis-labs/caelis-bot/issues/91), [#92](https://github.com/caelis-labs/caelis-bot/issues/92))
* This release also retires idle worker subscriptions, bounds and orders Codex events, limits automatic recovery to the original owner, and renders native approval choices as Telegram buttons. / 本版还回收空闲 Worker 订阅、限定并保序处理 Codex 事件、在原连接上有限自动恢复，并将原生审批选项显示为 Telegram 按钮。 ([#85](https://github.com/caelis-labs/caelis-bot/issues/85), [#86](https://github.com/caelis-labs/caelis-bot/issues/86), [#87](https://github.com/caelis-labs/caelis-bot/issues/87))
* The published desktop build remains macOS arm64. Windows groundwork does not imply a qualified Windows GUI release. Caelis Core #98 is a separate repository change and is not bundled here. / 正式桌面包仍为 macOS arm64；Windows 基础代码不代表已验收的 Windows GUI 发行版。Caelis Core #98 属于独立仓库，不随此版发行。


### Features

* prepare cross-platform desktop foundation and independent releases ([#84](https://github.com/caelis-labs/caelis-bot/issues/84)) ([c02f4f1](https://github.com/caelis-labs/caelis-bot/commit/c02f4f1b65bb1e4b8ae0391dcdd391b9bf938051))


### Bug Fixes

* recover Codex event bursts and render native Telegram approvals ([#93](https://github.com/caelis-labs/caelis-bot/issues/93)) ([4ac48c2](https://github.com/caelis-labs/caelis-bot/commit/4ac48c2199ae32c865bf287d4e7c5e44610f9e7b))
* retire idle worker subscriptions ([#86](https://github.com/caelis-labs/caelis-bot/issues/86)) ([#89](https://github.com/caelis-labs/caelis-bot/issues/89)) ([ab00843](https://github.com/caelis-labs/caelis-bot/commit/ab00843028e14bcb4e71ebb90fec3bea2b6c497c))

## [0.8.0](https://github.com/caelis-labs/caelis-bot/compare/v0.7.0...v0.8.0) (2026-10-06)


### Features

* show Runtime-native approval choices on the desktop and as actionable Telegram buttons; retain original receipts through competing decisions and reconnects ([#83](https://github.com/caelis-labs/caelis-bot/pull/83)) ([8fb5cdb](https://github.com/caelis-labs/caelis-bot/commit/8fb5cdbecf670da0d4c92fd41cbb5c467cad0aa1))


### Other Changes

* simplify messaging setup, make screen capture optional, and keep internal task notices out of chat ([#81](https://github.com/caelis-labs/caelis-bot/pull/81))
* pin the macOS Desktop World SDK and bundled helper to public v0.1.0-rc.3, with dynamic app authorization and cooperative desktop input ([#82](https://github.com/caelis-labs/caelis-bot/pull/82))


### Bug Fixes

* chat lifecycle, clipboard attachments and Telegram user identity ([#80](https://github.com/caelis-labs/caelis-bot/issues/80)) ([5a43015](https://github.com/caelis-labs/caelis-bot/commit/5a43015d5694b08a2d46d331164bb2a7a9a21768))
* sticker input, chat image previews and disconnect diagnostics ([#78](https://github.com/caelis-labs/caelis-bot/issues/78)) ([9fb2448](https://github.com/caelis-labs/caelis-bot/commit/9fb244837b598f33fcd2bb638702e6a06d1ac980))

## [0.7.0](https://github.com/caelis-labs/caelis-bot/compare/v0.6.0...v0.7.0) (2026-10-05)


### Features

* add Telegram companion chat ([#71](https://github.com/caelis-labs/caelis-bot/issues/71)) ([69a35fe](https://github.com/caelis-labs/caelis-bot/commit/69a35fe67e696dfb38edfa95baa7bc58be16b25a))

## [0.6.0](https://github.com/caelis-labs/caelis-bot/compare/v0.5.0...v0.6.0) (2026-10-03)


### Features

* add activity-linked chat portraits and polish desktop interactions ([#42](https://github.com/caelis-labs/caelis-bot/issues/42)) ([c96a774](https://github.com/caelis-labs/caelis-bot/commit/c96a774e0e18b2434b545bc893f09ebf82453d07))
* connect remote runtimes and refine chat and settings ([#67](https://github.com/caelis-labs/caelis-bot/issues/67)) ([0d2752e](https://github.com/caelis-labs/caelis-bot/commit/0d2752e848c571f45c7d767911bb05cb12e18cea))
* coordinate SSH Workers and Notebook backup from a local Mac Bot ([#63](https://github.com/caelis-labs/caelis-bot/issues/63)) ([5789b32](https://github.com/caelis-labs/caelis-bot/commit/5789b328f4923ffc7e3cfb957fd3994bb208c33b))
* **desktop:** migrate Bot to Desktop World and retire legacy Computer Use ([#46](https://github.com/caelis-labs/caelis-bot/issues/46)) ([a64202f](https://github.com/caelis-labs/caelis-bot/commit/a64202f3ad157284c233b07b375d8998a29bcb63))
* smooth chat streaming and make idle Dream context-aware ([#41](https://github.com/caelis-labs/caelis-bot/issues/41)) ([b028136](https://github.com/caelis-labs/caelis-bot/commit/b028136e18a3d5f1e876626dcf71710c2d5c2ff6))


### Bug Fixes

* allow the first authenticated SSH Codex Worker connection ([#64](https://github.com/caelis-labs/caelis-bot/issues/64)) ([d35a2f8](https://github.com/caelis-labs/caelis-bot/commit/d35a2f81605226889816315e65f7b89423f924d7))
* **codex:** preserve cleanup during reference cancellation ([#48](https://github.com/caelis-labs/caelis-bot/issues/48)) ([08e94c3](https://github.com/caelis-labs/caelis-bot/commit/08e94c37507552328910ebf877671e14355f4f6f))
* restore actionable Computer Use across macOS apps ([#39](https://github.com/caelis-labs/caelis-bot/issues/39)) ([a894aa9](https://github.com/caelis-labs/caelis-bot/commit/a894aa9846181e9f9b58c0eb934c03469e1b0c7a))


### Reverts

* pause multi-node work and restore 08e94c3 ([#66](https://github.com/caelis-labs/caelis-bot/issues/66)) ([fc4d6c4](https://github.com/caelis-labs/caelis-bot/commit/fc4d6c423fb3745289d1200bc9da867a44f53dc7))

## [0.5.0](https://github.com/caelis-labs/caelis-bot/compare/v0.4.0...v0.5.0) (2026-09-28)


### Features

* add idle Dream and deferred context handoff ([#32](https://github.com/caelis-labs/caelis-bot/issues/32)) ([28119db](https://github.com/caelis-labs/caelis-bot/commit/28119db68ffb429054930a1ba88e441a4dd480cf))
* add runtime-aware Computer Use and isolated Dev packaging ([#37](https://github.com/caelis-labs/caelis-bot/issues/37)) ([0274933](https://github.com/caelis-labs/caelis-bot/commit/0274933347d2ff452847f94ac03bfeceff2e7740))
* simplify settings and first-run onboarding ([#34](https://github.com/caelis-labs/caelis-bot/issues/34)) ([a95e031](https://github.com/caelis-labs/caelis-bot/commit/a95e0312ca61a9afa680b028983d053233c04f6d))


### Bug Fixes

* improve care, runtime setup and Guardian approvals ([#38](https://github.com/caelis-labs/caelis-bot/issues/38)) ([81d89ad](https://github.com/caelis-labs/caelis-bot/commit/81d89adde07670835cb2913d70050e651e37d7cd))

## [0.4.0](https://github.com/caelis-labs/caelis-bot/compare/v0.3.0...v0.4.0) (2026-09-27)


### Features

* add adaptive task cards and reusable terminal management ([#28](https://github.com/caelis-labs/caelis-bot/issues/28)) ([3674b95](https://github.com/caelis-labs/caelis-bot/commit/3674b9547620a006d7d3787faa2a9d54c174d025))
* add screen capture, annotations and contextual Ask Bot ([#30](https://github.com/caelis-labs/caelis-bot/issues/30)) ([ed06443](https://github.com/caelis-labs/caelis-bot/commit/ed06443d7474f24d6d0166380a56fd1b2cbf6c6d))
* refine screen input and retain screenshot previews ([#31](https://github.com/caelis-labs/caelis-bot/issues/31)) ([7141336](https://github.com/caelis-labs/caelis-bot/commit/7141336ec337360300d7d3273bce5f6e1fa30339))
* show live tool activity and expandable Markdown bubbles ([#29](https://github.com/caelis-labs/caelis-bot/issues/29)) ([f46d65a](https://github.com/caelis-labs/caelis-bot/commit/f46d65aaf0c741ffc4e582ea88b61f44513ec290))


### Bug Fixes

* deliver approvals and support task workspaces with automatic pins ([#25](https://github.com/caelis-labs/caelis-bot/issues/25)) ([4cf1c1a](https://github.com/caelis-labs/caelis-bot/commit/4cf1c1a136f9981258820dd5836663e67abd4e0d))

## [0.3.0](https://github.com/caelis-labs/caelis-bot/compare/v0.2.0...v0.3.0) (2026-09-25)


### Features

* add proactive care, task watchlists, and terminal preferences ([#23](https://github.com/caelis-labs/caelis-bot/issues/23)) ([c4de5cd](https://github.com/caelis-labs/caelis-bot/commit/c4de5cd614aa43e31e98c5794745d496f568c335))

## [0.2.0](https://github.com/caelis-labs/caelis-bot/compare/v0.1.0...v0.2.0) (2026-09-24)


### Features

* add bilingual UI and complete Caelis Runtime workflows ([#22](https://github.com/caelis-labs/caelis-bot/issues/22)) ([2121b2c](https://github.com/caelis-labs/caelis-bot/commit/2121b2cf628f8ebf22d9c4679499f0662d126655))
* add Sparkle updates and notarized R2 releases ([#17](https://github.com/caelis-labs/caelis-bot/issues/17)) ([360cf9c](https://github.com/caelis-labs/caelis-bot/commit/360cf9c1f7c0acf6570ee40d4547225b93fd5fb9))
* integrate shared Runtime settings and authored character props ([#20](https://github.com/caelis-labs/caelis-bot/issues/20)) ([5ac2c04](https://github.com/caelis-labs/caelis-bot/commit/5ac2c04a6cfa3938914383ed6cffe6fa920ec2fe))


### Bug Fixes

* **assets:** update character pack to 0.1.5 ([#21](https://github.com/caelis-labs/caelis-bot/issues/21)) ([69d1756](https://github.com/caelis-labs/caelis-bot/commit/69d17561fa3cd657f4771f23b2f7153962a6e655))
* improve backend reliability and macOS desktop usability ([#19](https://github.com/caelis-labs/caelis-bot/issues/19)) ([4e2c751](https://github.com/caelis-labs/caelis-bot/commit/4e2c7514cf4e42ab8961f37f7b9cf40357f2925f))

## [0.1.0](https://github.com/caelis-labs/caelis-bot/compare/v0.1.0-preview.2...v0.1.0) (2026-09-23)


### Features

* prepare Caelis Bot v0.1.0 with signed and notarized releases ([#10](https://github.com/caelis-labs/caelis-bot/issues/10)) ([7b769a8](https://github.com/caelis-labs/caelis-bot/commit/7b769a8ce464dcf826602becc6613c8b25f20625))

## [0.1.0-preview.2](https://github.com/caelis-labs/caelis-bot/compare/v0.1.0-preview.1...v0.1.0-preview.2) (2026-09-23)


### Features

* add persistent Bot memory, runtime setup and content packs ([#8](https://github.com/caelis-labs/caelis-bot/issues/8)) ([a816110](https://github.com/caelis-labs/caelis-bot/commit/a81611006c48ad2ee086b49d3e747aad199bdea9))

## [0.1.0-preview.1](https://github.com/caelis-labs/caelis-bot/compare/55e6178053938aebb484717a929efb337f3cedfe...v0.1.0-preview.1) (2026-09-22)


### Features

* Initial macOS Apple Silicon preview: a menu-bar assistant with a 3D character, local Codex conversations, attachments and approvals.

* automate protected macOS preview releases ([#2](https://github.com/caelis-labs/caelis-bot/issues/2)) ([b6c6915](https://github.com/caelis-labs/caelis-bot/commit/b6c6915af934ac23f3a55fd5d9dc168a4191ee93))
