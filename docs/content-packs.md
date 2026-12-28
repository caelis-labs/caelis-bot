# 内容包与角色成品合同

角色、完整服装变体和头像是独立的数据内容，不携带执行代码，不改变 Bot 的长期身份、
对话、任务、Runtime 或权限。默认角色身份与对话身份分离；切换角色或服装不创建新助手。

当前有两份独立合同：用户导入的 `.caelispack` v1，以及随应用交付的内置成品合同 v1/v2/v3/v4/v5/v6/v7/v8。
内置增强表现不等于社区能力；不能把内置 metadata、SVG 或头像图集直接加入社区包。

## 仓库、授权与成品边界

应用代码与角色制作统一由本仓库维护。[角色制作目录](../art/README.md) 包含可编辑模型、通用骨架、独立道具和各自的来源。应用构建只消费成品，无需 Blender 或额外仓库。

Caelis Bot 自有代码、角色资产（含 Caelis、纸飞机和回退模型）、头像、品牌图标和制作脚本统一使用 [MITNC-1.0](../LICENSE)（`LicenseRef-MITNC-1.0`），不再对自有角色资产单独授权；至 `v0.38.3` 的历史版本维持原发布时的授权。鲸鱼娘作为例外沿用参考图的 CC BY-NC-SA 4.0 及署名，详见制作目录与 [ASSET-LICENSE.md](../ASSET-LICENSE.md)。
GLB 可被提取；交付包不能包含私钥、制作备注、参考材料或源工程。

## 本地导入合同 v1

支持完整 GLB 角色/服装变体（`basic-3d-v1`）和静态 PNG 头像（`png-v1`），包括仅头像包。
在「设置 → 常规 → 内容包」导入并管理多个版本，在「外观 → 套装」试穿并确认。导入只安装内容。
应用图标和状态栏品牌图标不属于社区替换范围。独立蒙皮衣服、挂点配件、桌面装饰、
第三方 SVG 和动态图集没有导入合同。

`.caelispack` 是受限 ZIP；根目录必须有 `manifest.json`，不带外层文件夹。
源目录仅包含清单、列明的成品及其目录。下面的源清单允许 `files` 暂留空哈希和零大小，
`pack` 会重新计算；发行包中每个文件必须具有正确的 SHA-256 和字节数。

```json
{
  "format": "caelis-content",
  "formatVersion": 1,
  "id": "yourname.mascot",
  "version": "1.0.0",
  "name": "My Mascot",
  "author": "Your name",
  "license": "Your-License-Identifier",
  "licenseFile": "LICENSE.txt",
  "characters": [{
    "id": "mascot",
    "name": "Mascot",
    "variants": [{
      "id": "summer", "name": "Summer", "model": "summer.glb",
      "avatar": "portrait", "capability": "basic-3d-v1"
    }]
  }],
  "avatars": [{"id": "portrait", "name": "Portrait", "image": "portrait.png", "capability": "png-v1"}],
  "files": [
    {"path": "LICENSE.txt", "sha256": "", "size": 0},
    {"path": "portrait.png", "sha256": "", "size": 0},
    {"path": "summer.glb", "sha256": "", "size": 0}
  ]
}
```

- 包 ID 为 `发布者命名空间.包名`，两段均以小写字母开头，只允许小写字母、数字和短横线，
  每段最多 48 字符。角色、变体和头像 ID 使用同样的单段规则；ID 是稳定引用，不随显示名改变。
- 命名空间不构成作者认证；导入内容显示为本地导入。版本为三段非负整数，每段最多六位，
  除零外不带前导零。同一 ID/版本不可覆盖不同字节；修改成品必须提升版本。
- `formatVersion`、表现 `capability` 与包自身版本独立。未知字段、重复 JSON 键、未知格式或能力
  均拒绝，不通过忽略字段降级为不完整外观。
- 路径为大小写精确匹配的 ASCII 相对路径，最多 160 字符，仅含字母、数字、`_`、`-`、`.`、`/`。
  禁止绝对路径、`.`/`..` 路径段、反斜杠、大小写重复、Windows 保留名、软链接和特殊文件。
- 资源扩展名仅为小写 `.glb`、`.png`、`.txt`；文件必须被引用，不能夹带脚本或额外素材。
  `licenseFile` 必须引用包内 TXT。授权标识不等于授权证明，文本应保留署名及使用、修改、分发条件。
  v1 使用整包授权字段；混合来源须在许可证中明确各项条款，或拆包交付。

### `basic-3d-v1` 与 `png-v1`

| 项目 | 合同与预算 |
| --- | --- |
| 模型 | 自包含 glTF 2.0 GLB，三角面，几何、材质、纹理、骨架、动画嵌入；无需默认人物骨架或 metadata |
| 显示 | 按静止姿态包围盒等比适配，脚底落在固定锚点，保持模型材质，不套用默认人物材质修正 |
| 服装 | 每个变体是独立可运行的完整 GLB，应用不做蒙皮拼装或跨文件骨骼重定向 |
| 动作 | 可选 `idle`、`working`、`attention`、`nod`、`celebrate`；无 idle 时静止，其他片段缺失时回到 idle |
| 播放 | idle/working 循环，其余三个为单次反馈后回到当前状态；减少动态效果时停止连续播放 |
| 文件 | 每文件 ≤16 MiB，解压总量和归档各 ≤64 MiB，最多 128 个资源文件，清单 ≤64 KiB |
| 内容数量 | 最多 16 个角色、每角色 16 个变体、32 个头像；至少有角色或头像之一 |
| 图像 | 静态 PNG 头像；GLB 内 PNG/JPEG 纹理；单张 ≤2048×2048，GLB 总纹理预算 16 Mi 像素 |
| 几何 | 由作者按造型和目标设备选择网格密度。导入不设 mesh、primitive、顶点、索引、实例顶点或形变目标的数量配额 |
| 骨架 | 最多 512 个节点、16 个 skin、每 skin 128 个关节；节点图不得循环或重复归属 |
| 动画 | 最多 32 个片段，时间递增且在 0–60 秒内，总输入关键帧 ≤100,000 |
| 访问器 | 按实际嵌入缓冲区校验每个 accessor 的类型、偏移、步长和完整范围。支持共用 buffer view，要求使用非稀疏数据 |
| 扩展 | 仅允许 `KHR_materials_unlit`；无外部 URI、Draco/Meshopt 解码器或自定义 shader |

导出以 +Y 向上、正面朝 +Z，使用原地动作，循环首尾衔接，单次动作在中性姿态附近起止。
约束和必要物理效果须烘焙为关键帧，不能依赖作者工具或脚本。所有坐标和关键帧必须有限，
范围与引用也会验证。文件、纹理与动画仍适用表列预算。模型应避免过大的位移和轮廓变化，以免超出桌宠窗口。
基础合同不启用内置面部、手指和视角修正 metadata，可将需要的表现烘焙到动画。

PNG 头像推荐透明背景、正方形，并按 32px 显示尺寸检查。头像可跟随变体或在聊天中独立选择，
不接受 APNG、SVG、HTML 或外链；内置 SVG 动画不会应用到社区 PNG。

### 创建与验证

在公开仓库根目录使用 `go.mod` 指定的 Go 版本。CLI 是离线开发工具，用户只需 App 和成品包。

```sh
mkdir -p .cache/content-demo
GOWORK=off go build -o .cache/content-pack ./cmd/content-pack
.cache/content-pack init \
  --dir .cache/content-demo/orbit \
  --id example.orbit --name Orbit --author 'Caelis Bot contributors' \
  --license LicenseRef-MITNC-1.0 --license-file LICENSE \
  --model frontend/public/models/stick.glb
.cache/content-pack pack \
  --out .cache/content-demo/orbit-1.0.0.caelispack .cache/content-demo/orbit
.cache/content-pack verify .cache/content-demo/orbit-1.0.0.caelispack
```

`init` 的输出目录必须不存在。示例中的 `stick.glb` 随项目自有内容统一适用 `MITNC-1.0`（`LICENSE`）。替换 `--model` 可使用自己的 GLB；加 `--avatar portrait.png`
指定头像，只做头像时省略 `--model`。多个角色或变体通过编辑清单增加。`pack` 和 `verify`
使用与 App 相同的 Go 校验器；相同源目录和清单确定性地产生相同包，失败时退出码非零。
可用 `unpack --out <新目录> <文件.caelispack>` 安全还原有权修改的包，工具不授予二创权利。

导入后主动选择，检查比例、常用动作、透明区域点击、头像、小尺寸可读性和减少动态效果。
格式检查不等于 Three.js/GPU 加载成功或原生视觉验收；加载失败可回退内置外观。
验证器不会修复穿模、错误权重、法线或动画位移。发布前应完成实际 App 预览。

迭代时提升版本并输出新文件；旧版并存，可主动切回。移除正在使用的版本前先切换外观。
二创须保留原授权与署名、说明修改并使用自己的包 ID；不要冒充原作者更新。
发行时附版本、作者、许可证和预览；创作者 CI 应锁定已验收的应用提交来构建验证工具。

## 内置成品合同 v1 / v2 / v3 / v4 / v5 / v6 / v7 / v8

[resources/character-pack.json](../resources/character-pack.json) 记录成品版本、默认角色/变体、
逐文件 SHA-256 和许可证。`character.id` 与 `variant.id` 分离，每个变体交付完整 GLB。
当前模型与品牌成品由清单决定，不依赖独立纹理下载。发布后的包版本及变体版本标识不可用
不同字节覆盖；修订需新版本，回滚使用已审核的旧成品与清单。

构建时 [Vite 插件](../frontend/wardrobe.ts) 取四套 Caelis 成品中逐字节相同的
bufferView 交集，只打包一份 `models/caelis.base` 和每套的 `.glb.delta`。
CW01 记录原始长度、共享数据 SHA-256 和按原序排列的引用或字面数据。
[资源处理器](../internal/contentpack/wardrobe.go) 按原 GLB 地址还原，最多同时处理两个响应，
仅保留共享数据摘要，按请求建立分段索引，校验后从只读资源发送。版本、范围或哈希不符时按模型不可用处理，沿用现有换装保留和冷启回退。
成品预算、清单哈希和外部导入仍针对完整文件。开发预览使用仓库中的完整成品。
修改格式时同步升级两端版本，并在构建后运行 `go test -count=1 ./internal/contentpack`。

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

只有四套经验证的 Caelis 共用骨架，允许两两交换衣装和头饰。整套仍使用原键，
混搭将衣装键和头饰键用 `+` 连接，保存在原有 `selection.character` 字段。
注册表和渲染器分别明确列出可组合的键，不能把键拼成文件路径。
加载衣装时跳过原头饰，仅从另一份已校验模型解析 `Caelis_accessories` 和骨架，
按骨骼名顺序与逆绑定矩阵核对后换绑。冷加载混搭需读取两份模型，不分发组合 GLB。
鲸鱼娘和第三方只支持整套。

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
`run.yaw` 和 `run.strideHz`，无需额外的跑步片段。纸飞机是独立可选道具。社区包继续使用
v1 片段约定和静态回退。导入模型的自定义属性不能开启内置适配器或指针能力。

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
参考[运行与验证](model-portrait-probe.md)。外部包的 PNG 约定保持不变。

历史内置合同 v3–v7 的 `portrait.sourceSHA256` 必须匹配变体 GLB，头像资源的许可证也必须与模型一致。
`poster` 为中性头肩 PNG，`clips` 将动作名映射到静态 WebP 图集，路径位于
`frontend/public/portraits/<versioned-variant>/`。图集按行排列，以 `frameSize / columns / frameCount / fps`
描述：帧边长 64–256、列数 1–16、帧数 1–240、fps 1–30，帧数须整除列数，
每张解码预算 ≤8 MiB，最多 32 个动作；图像尺寸必须与清单一致。
具体图集参数由成品清单确定；播放器圆形裁切，起止使用相同中性姿态。
`companion` 是必需回退，当前状态还映射 `think / scan / focus / listen / waiting / delight / dreaming`；
缺失动作回退 `companion`。新增工作语义需同步修改公开状态映射，社区导入仍仅支持 PNG。

### 交付验证与宿主责任

[script/asset-pack.mjs](../script/asset-pack.mjs) 接收清单和列明的成品，拒绝未知合同、任意目标路径、
软链接、遗漏文件、错误哈希、外部 GLB 引用和不允许的制作 metadata。内置清单最多 64 项，
每份原始成品及还原后的单件上限均为 16 MiB。完整 GLB 的路径和 SHA-256 仍是交付合同。
SVG 和头像另有上述限制。公开交付目录不能包含整个制作仓库。

内置角色包的**分发预算为 64 件、64 MiB**。按同一个构建编码器输出的未压缩字节计量。
共享文件只计一次，每份增量连同 CW01 头、摘要及分段索引计一件。新增服装可能改变共享部分，
须重新计量全组。未共享的模型、头像、声明和清单内的品牌资源按完整文件计入。
未启用共享时每份模型按完整 GLB 计。预算仅覆盖角色包，不含应用代码等清单外资源。
原始成品合计可以超过 64 MiB，运行时仅按请求还原，最多同时处理两份。外部
`.caelispack` 的归档、解压总量、数量及单件限制仍按上方 v1 合同独立执行。

`npm run build`（含桌面及 headless 前端）在输出时校验清单、路径、单件大小、哈希和分发预算。
`node script/asset-pack.mjs verify` 和 smoke 使用相同编码器，并验证 GLB、头像等内容。
`node script/asset-pack.mjs verify-dist` 逐件比对已有输出，拒绝多余的模型或画像；
managed headless 复用前端时也执行此检查。

```sh
node script/asset-pack.mjs verify /absolute/path/to/finished-release --strict
node script/asset-pack.mjs import /absolute/path/to/finished-release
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
负责；[cmd/content-pack](../cmd/content-pack/main.go) 与 App 共用这一边界。
[原生外观入口](../internal/desktop/content.go) 使用原生文件选择，
[外观状态](../frontend/src/appearance.ts) 与后端对话和审批分离。
新增格式或表现能力必须同时实现合同、原生验证、渲染、安全回退和正反例，才能开放给作者。
