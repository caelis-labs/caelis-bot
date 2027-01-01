# 内容包与角色成品合同

角色、完整服装变体和头像是独立的数据内容，不携带执行代码，不改变 Bot 的长期身份、
对话、任务、Runtime 或权限。默认角色身份与对话身份分离；切换角色或服装不创建新助手。

## 仓库、授权与成品边界

应用代码与角色制作统一由本仓库维护。[角色制作目录](../art/README.md) 包含可编辑模型、通用骨架、独立道具和各自的来源。应用构建只消费成品，无需 Blender 或额外仓库。

Caelis Bot 自有代码、角色资产（含 Caelis、纸飞机和回退模型）、头像、品牌图标和制作脚本统一使用 [MITNC-1.0](../LICENSE)（`LicenseRef-MITNC-1.0`），不再对自有角色资产单独授权；至 `v0.38.3` 的历史版本维持原发布时的授权。鲸鱼娘作为例外沿用参考图的 CC BY-NC-SA 4.0 及署名，详见制作目录与 [ASSET-LICENSE.md](../ASSET-LICENSE.md)。
GLB 可被提取；交付包不能包含私钥、制作备注、参考材料或源工程。

内置清单的角色可声明正数 `petScale`（默认 1），同一角色的服装共用。桌宠窗口按全局大小乘以该系数，在当前屏幕可用区域内等比显示。设置值、头像和试穿预览不随系数改变。

## 内容扩展 schema 1

在「设置 → 内容扩展」导入单件 GLB 或普通 ZIP。Web 将文件上传至当前 Bot 主机。
安装后在「外观」试穿、确认或取消。扩展管理页列出作者、版本、许可与物品，
停用穿戴中的扩展会先保存替代选择，保留不受影响的槽位。移除前先停用正在使用的扩展。
同 ID 和版本的相同字节可重复导入，不同字节必须升版。多版本并存，升级后主动选择。
用户原有内置选择继续按原键读取。旧社区格式与单独头像不再提供导入或迁移。

### 单件 GLB

在 glTF 2.0 **文档根对象**的 `extras.caelis` 写入唯一物品声明。不要放在节点、场景或 asset 上。
[可直接导入的示例](../internal/contentpack/testdata/party-hat.glb) 使用以下声明。

```json
{
  "extras": {
    "caelis": {
      "schema": 1,
      "id": "demo.party-hat",
      "name": "Party hat",
      "version": "1.0.0",
      "author": "Caelis Bot contributors",
      "license": "LicenseRef-MITNC-1.0",
      "type": "rigid",
      "slot": "headwear",
      "anchor": "head",
      "base": "caelis-v1"
    }
  }
}
```

| type | slot | anchor | base | 制作约束 |
| --- | --- | --- | --- | --- |
| rigid | headwear | head | caelis-v1 | 无 skin，头骨局部坐标，尺寸对角线 0.001–2，中心距原点 ≤1 |
| skinned | clothing 或 headwear | root | caelis-v1 | 单 skin，绑定到共享身体，包含 JOINTS_0 和 WEIGHTS_0 |
| character | set | root | self | 自包含完整角色，按包围盒适配，不能混搭 |

+Y 朝上，+Z 朝前。部件不含动画和形变。蒙皮使用基模的关节顺序、名称和相同的逆绑定矩阵，
导入时对每个关节名的 UTF-8 字节追加零字节，依次连接，再追加顺序排列的 float32 LE 逆绑定矩阵，
计算 SHA-256，与 [生成目录](../resources/wardrobe.json) 的 rig 比对。加载时再次检查并换绑。
不进行跨体型适配。完整角色可提供 idle、working、attention、nod、celebrate，缺少 idle 时静止。
材质和动画需自行检查。格式验证无法保证不穿模、实际 GPU 可用或小尺寸清晰。

### 组合 ZIP

根目录 manifest.json 只声明发布身份和 GLB 文件收据，不得重复定义槽位、类型、基模或物品清单。
每件物品仍以 GLB 自身声明为准，包内物品 ID 唯一，选择引用为 `发布ID@版本/物品ID`。
单件 GLB 自动以自己的声明作为发布身份。以下清单可与示例 GLB 一起直接压缩。

```json
{
  "schema": 1,
  "id": "demo.party",
  "name": "Party",
  "version": "1.0.0",
  "author": "Caelis Bot contributors",
  "license": "LicenseRef-MITNC-1.0",
  "files": [
    {"path":"party-hat.glb","size":1304,"sha256":"cd626403c75b64d597efaea7e3440d7eb651b167f1ca3ba2046a7294d47d18b2"}
  ]
}
```

- ID 为两段小写字母开头的字母、数字或短横线，各最多 48 字符。版本三段十进制数字，各最多六位，无多余前导零。ID 不认证作者，发布时须保留来源与授权。
- 清单 ≤64 KiB，最多 128 件，每件 ≤16 MiB，ZIP 与展开总量分别 ≤64 MiB。本地最多 32 个版本、256 MiB。
- 文件路径为不超过 160 字符的 ASCII 相对路径，只允许字母、数字、点、短横线、下划线和斜杠。拒绝目录条目、特殊文件、路径穿越、大小写冲突、未列出的文件、重复键和未知声明字段。
- GLB 只接受自包含三角面和非稀疏访问器，扩展仅 KHR_materials_unlit。禁止外链和脚本。PNG/JPEG 纹理单张 ≤2048²，总计 ≤16 Mi 像素。最多 512 节点、16 个 skin、每 skin 128 关节、32 个动画、100,000 个输入关键帧。完整约束见 [验证器](../internal/contentpack/glb.go)。


## 内置成品合同 v1 / v2 / v3 / v4 / v5 / v6 / v7 / v8

[resources/character-pack.json](../resources/character-pack.json) 记录成品版本、默认角色/变体、
逐文件 SHA-256 和许可证。`character.id` 与 `variant.id` 分离，每个变体交付完整 GLB。
当前模型与品牌成品由清单决定，不依赖独立纹理下载。发布后的包版本及变体版本标识不可用
不同字节覆盖；修订需新版本，回滚使用已审核的旧成品与清单。

美术工具仍输出完整源 GLB。Caelis 与 Ne10 参与拆分的变体声明 `"wardrobe": {"label":"settings.caelisSage","frame":[0,1.445,0.665]}`，分别指定本地化键及头像取景中心 x、y 和半径。未声明的变体按完整角色交付。更新源清单和哈希后运行 `node script/asset-pack.mjs catalog`，
提交生成的 resources/wardrobe.json。构建时 [拆分器](../script/split-wardrobe.mjs)
保留一份动作、身体、脸和头发，分别打包衣装和头饰，裁剪无关几何、纹理与空形变。
每个独立蒙皮 GLB 带绑定参考，运行时只使用基模骨架。构建校验目录一致性。
鲸鱼娘作为完整角色交付。内置成品允许经审核的材质与表现数据，不能直接当作社区输入。

内置 Ne10 沿用 v8 的 `basic-3d-v1`、本地 PNG 头像与两栏换装。目录顶层的
`base` 和 `rig` 仍指向 Caelis。Ne10 在 `actors["ne10-v1"]` 下登记自己的基模和绑定摘要，
`sets` 中的衣装、头饰必须属于同一基模。Ne10 的可选 `accessories` 是随衣装一起替换的
独立 GLB。可换领饰、徽章等配件，用户仍按衣装和头饰两栏选择。社区分件仍只接受
`caelis-v1`。跨基模选择会被拒绝。

Ne10 每个变体经过拆分应得出同一份身体、头脸表情、头发、耳尾、骨架和动画。
棱彩裙和水手服共用星夹。拆分器按同一个头饰 ID 比较完整分件，字节相同才复用文件。
衣柜只显示一次星夹。换衣时，棱彩裙的挂牌和水手服的蝴蝶结、星徽随衣装更换，
静态头像跟随衣装。两套的原始制作图均不随包分发。
换衣期间复用正在播放的角色。仅内置 Ne10 启用相应的按压、转向与落地响应。
见[制作和重导说明](../art/ne10/README.md)。

| 合同 | 内置交付能力 |
| --- | --- |
| v1 | 完整角色 GLB、回退模型、道具与 PNG/应用品牌成品；模型能力为 `body-v1`、`face-v1`、`hands-v1`、`view-v1`、`drag-run-v1` |
| v2 | 在 v1 上增加 `branding.animatedAvatar`，固定路径 `frontend/assets/caelis-avatar-v1.svg` |
| v3 | 在相同基础上为变体增加可选 `portrait`（`version: 1`），交付 PNG 中性头像及静态 WebP 帧图集 |
| v4 | 从同一清单列出内置角色与服装，支持带版本、静态 PNG 头像和署名文件的 `basic-3d-v1` 变体 |
| v5 | 变体声明 `presentation` 动作映射，角色可用 `hidden: true` 暂停生产选择 |
| v6 | 可选的原地跑步或悬挂、停留问候、局部关节与追视响应参数 |
| v7 | 可选的间歇待机和工作动作，支持按片段指定安静时长 |
| v8 | 内置 Caelis 使用模型头像和中性 PNG，取消内置帧图集 |

首次启动和原有 `builtin:caelis` 选择都使用鼠尾草裙。在「设置 → 外观 → 套装」
可以手动选择[星空小魔女](../art/caelis/star-witch/README.md)、[莓果冬日](../art/caelis/berry-winter/README.md)、[樱粉茶会](../art/caelis/sakura-tea/README.md)或鲸鱼娘并持久保存，不会随时间自动换装。
旧配置中的 `builtin:caelis/local-time` 会在读取时解析为固定默认服装，已有手选保持不变。

四套内置 Caelis 与已启用的兼容部件可混搭。原有整套键保持不变，
混搭仍用 `衣装键+头饰键` 保存。只从目录解析资源，按需读取基模和两个部件。
热换装保留原动作、表情和骨架。完整角色只支持整套。

更新模型时在原头像目录一并更新 `set.png`、Caelis 的 `clothing.png` 与
`headwear.png`（分别仅显示对应网格）。混搭静态头像在衣装目录，以
`with-<头饰头像目录名>.png` 命名，用 `openPortrait` 的 companion 第 60 帧输出 128×128。
按源模型许可证和各 PNG 的 SHA-256 更新内置清单，运行 `npm run smoke:assets`
和 `node --test script/content-pack.test.mjs`。动态帧缓存键包含两份模型的摘要。

鲸鱼娘的模型、头像、动作与 [CC BY-NC-SA 4.0 署名](../frontend/public/models/whale-girl-SOURCES.md) 随包交付。
请求隐藏角色或读取包含该角色的旧选择时，桌宠和头像一起回退默认形象。旧选择文件在启动时
保留原样。开发时可运行 `make dev`，
打开 `/character-preview-test.html` 检查内置角色和静态回退模型的实际 WebGL 预览与释放。

### 给内置角色接入动作

在变体的 `presentation` 里填写 GLB 中的实际片段名和节点名。以下示例使用一套自定义骨架。
它用一段原地跑步动画响应拖动，头和上身会跟随指针。没有眼球、尾巴、发束或手臂骨骼也可以使用。

```json
{
  "idle": ["rest", "stretch"],
  "activities": {"working": "read", "waiting": "listen", "dreaming": "sleep"},
  "feedback": {"greet": "hello", "waiting": "ask", "touch": "bow"},
  "run": {"clip": "skip", "yaw": 1.05, "strideHz": [1.1, 2.0]},
  "turn": 0.35,
  "pointer": {"head": "cap", "chest": "stem", "origin": [0.5, 0.64], "inertia": 0.6}
}
```

1. 至少配置一个 `idle`。首个片段的起始帧供静态预览使用。多段待机只在循环边界随机切换，
   并排除当前片段。缺少活动循环时使用待机。没有相应反馈时跳过这次动作。
   v7 的基础角色可声明 `"intervals": {"stretch": [45, 90], "read": [12, 20]}`。
   键必须恰好覆盖首段以外的所有待机片段和已映射的工作片段，且这些片段不能复用。
   每段按给定范围随机等待若干秒，只在对应状态的安静时间计时，播放一次后回到首段。
   进入工作时先播放一次工作动作。多个动作同时到期时至少再留 5 秒间隔。
   交互时暂停计时并让出动作，进入其他状态后重新计时。
2. 未指定间隔时 `activities` 持续循环，`feedback` 播放一次。例如进入等待先播 `ask`，再循环 `listen`。
   `attention`、`nod` 和 `celebrate` 仍可单独映射。空闲且无按压、拖动、菜单和输入时，
   指针命中角色并停留 0.38 秒触发 `greet`。每次停留最多一次，冷却 24 秒。
3. `run.clip` 指向独立的原地双步循环。将步态、脚掌滚动、裙摆以及需要的脸部轨道烘焙进同一片段。
   窗口位移由宿主负责。`yaw` 是最大朝向角，单位为弧度，范围为 (0, π/2]。
   `strideHz` 为慢速、快速时每秒完整循环数，按升序取 0.5 至 4。反向保留相位，松开或样本过期后回到最新活动。
   `basic-3d-v1` 也可将整个 `run` 字段替换为 `"lift": "hang"`，指定独立的正面悬挂片段。
   按住不动时仍按片段时长循环，速度样本过期只消退惯性。松开后平滑落回最新活动。
   两种拖动模式互斥，拖动期间都跳过入场反馈。
4. `turn` 限制指针转向。可选的 `pointer` 使用同一蒙皮的胸部和下级头部关节，
   `origin` 是相对窗口左下角的眼位，`inertia` 控制局部拖动惯性，两者各分量范围均为 0 到 1。
   可独立增加头下的 `hair` 关节列表、由根到梢的三段 `tail` 链和 `eyes` 网格。
   眼部网格要提供 `LookLeft`、`LookRight`、`LookUp`、`LookDown`、`Blink`、`Joy`，
   闭眼时收回注视。未绑定这些节点时仍可使用原地跑步。休眠和减少动态效果会清空交互叠加。
5. 将 GLB、头像及署名文件的 SHA-256 写入清单，执行下方交付验证，再到预览和桌宠窗口确认
   脚底、视口边缘、正侧面、转向、急停和切换角色。校验会拒绝缺失的片段、重复的节点名、
   跨蒙皮关节及断开的追视链。

Caelis 由 `desktop-pet-v1` 适配器提供手脸、挥手、视角修正和程序化跑姿。该适配器使用
`run.yaw` 和 `run.strideHz`，无需额外的跑步片段。纸飞机是独立可选道具。社区完整角色使用上文的基本动作约定。导入模型的自定义属性不能开启内置适配器或指针能力。

v2 SVG 使用 `layered-2d-v1` 的 128×128 画布：`head` 绕 (64,90) 转动，
`eye-left` / `eye-right` 绕 (43,83) / (86,83) 闭眼，`look-left` / `look-right` 接收局部视线偏移。
五个分组标记必须唯一。仅允许受限的路径、椭圆、分组和渐变；禁止脚本、样式、事件、链接、
外部资源、实体和内置动画，大小 ≤32 KiB。仅校验后的本地成品可内联到聊天 DOM，动画由宿主调度。
v1 仍使用 PNG；Dock 和应用图标保持各自品牌成品。

v8 的内置 Caelis 每个变体必须包含 `portrait`，字段为 `version`（2）、`frameSize`（128）、
`poster` 和 `sourceSHA256`。PNG 必须为 128 × 128，路径为
`frontend/public/portraits/<versioned-variant>/poster.png`，许可证随模型，来源摘要必须匹配对应 GLB。
发布文件清单不再允许 WebP。换装时一起更新模型、海报与哈希。八种状态由聊天端复用
原模型按需绘制，修改镜头、表情或光照时更新 `portrait-cache.ts` 的配方版本。
参考[运行与验证](model-portrait-probe.md)。

历史内置合同 v3–v7 的 `portrait.sourceSHA256` 必须匹配变体 GLB，头像资源的许可证也必须与模型一致。
`poster` 为中性头肩 PNG，`clips` 将动作名映射到静态 WebP 图集，路径位于
`frontend/public/portraits/<versioned-variant>/`。图集按行排列，以 `frameSize / columns / frameCount / fps`
描述：帧边长 64–256、列数 1–16、帧数 1–240、fps 1–30，帧数须整除列数，
每张解码预算 ≤8 MiB，最多 32 个动作；图像尺寸必须与清单一致。
具体图集参数由成品清单确定；播放器圆形裁切，起止使用相同中性姿态。
`companion` 是必需回退，当前状态还映射 `think / scan / focus / listen / waiting / delight / dreaming`；
缺失动作回退 `companion`。新增工作语义需同步修改公开状态映射，社区导入不提供独立头像。

### 交付验证与宿主责任

[script/asset-pack.mjs](../script/asset-pack.mjs) 接收清单和列明的成品，拒绝未知合同、任意目标路径、
软链接、遗漏文件、错误哈希、外部 GLB 引用和不允许的制作 metadata。内置清单最多 64 项，
每份原始成品及拆分后的单件上限均为 16 MiB。完整 GLB 的路径和 SHA-256 仍是交付合同。
SVG 和头像另有上述限制。公开交付目录不能包含整个制作仓库。

内置角色包的**分发预算为 64 件、64 MiB**。按同一个构建编码器输出的未压缩字节计量。
基模只计一次，每件独立衣装、头饰及其绑定数据按实际文件计量。头像和品牌资源也计入。
应用代码和清单外资源不计入角色预算。

`npm run build`（含桌面及 headless 前端）在输出时校验清单、路径、单件大小、哈希和分发预算。
`node script/asset-pack.mjs verify` 和 smoke 使用相同编码器，并验证 GLB、头像等内容。
`node script/asset-pack.mjs verify-dist` 逐件比对已有输出，拒绝多余的模型或画像；
managed headless 复用前端时也执行此检查。

```sh
node script/asset-pack.mjs verify /absolute/path/to/finished-release --strict
node script/asset-pack.mjs import /absolute/path/to/finished-release
node script/asset-pack.mjs catalog
make check
make smoke
make build
```

制作源在 art/ 更新，成品及清单经验证和人工外观审查后纳入应用。来源、署名和授权随成品保留。
上述检查不证明原生 GUI 或平台发行验收，相关边界见 [development.md](development.md) 和 [release.md](release.md)。

宿主负责状态到动作的映射、AnimationMixer、动作中断/恢复、隐藏与减少动态效果、动态点击范围、
窗口边界、气泡位置和 GPU 资源释放。idle/working 来自宿主事实，不运行空闲 LLM 循环。
审批提醒保持克制；成功、失败和授权以消息及原生事件为准，动画不授予权限、不改任务状态或触发重试。
内置姿态层的持物校准只调整道具挂点和呈现，不提供任意物体抓取或碰撞求解，也不改变道具生命周期。

本地包的解析、验证、安装、目录和资源读取由 [internal/contentpack](../internal/contentpack/manifest.go)
负责。
[原生外观入口](../internal/desktop/content.go) 使用原生文件选择，
[外观状态](../frontend/src/appearance.ts) 与后端对话和审批分离。
新增格式或表现能力必须同时实现合同、原生验证、渲染、安全回退和正反例，才能开放给作者。
