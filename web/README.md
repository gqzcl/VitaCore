# VitaCore 个人管理台

打开 [本机管理台](http://127.0.0.1:8080/admin/)。在桌面上从左侧切换页面，窄屏点左上角菜单。顶栏可以搜索、切换深浅主题或打开待审核通知。按 `Ctrl + K` 或 `⌘ K` 可直接查记忆、档案、对话和功能入口。

## 从哪里开始

| 想做的事 | 入口 |
| --- | --- |
| 保存链接、整理摘要或上传 Skill 文件 | [收藏室](../docs/LIBRARY.md) |
| 查看源码索引、追踪函数调用 | [代码图谱](../docs/CODEGRAPH.md) |
| 看近期变化、写入新记忆 | **总览** 展示近 14 天每天的新增量、最近五条记忆和各情境的占比。点数字或情境进入对应列表。点「记忆星图」可按情境和时间翻阅记忆。 |
| 集中处理待审事项 | **待我审核** 汇总记忆与事实、知识档案、梦境和假面课业，梦境按批次计数。 |
| 找回或纠正一条记录 | **记忆库** 可查记忆、事实、修订记录和自动整理的去向。先打开详情核对来源，再决定修改、提议修订或遗忘。 |
| 按发生时间追溯经历 | **时间线** 支持按日期、情境和关键词查找，打开事件可看相关记录。 |
| 阅读当时的对话 | **对话记录** 先按会话查找，再在会话内翻页或搜索消息。仅展示可见的用户和助手对话。遗忘整段对话前请核对影响范围。 |
| 凭一句原话查出处 | **对话记录 → 原文检索** 可以在记忆、经验、档案、心智模型和对话之间查找匹配片段。按来源和情境缩小范围，点结果打开相应内容。 |
| 维护长期资料 | **知识档案** 可查正文、分类、关联和历史版本，也可处理提案、导入导出、恢复或清理回收站。 |
| 查看夜间整理结果 | **梦境** 可按状态、日记或变更内容查找批次，也能指定时间段发起一次新的整理。 |
| 调整对人物或主题的长期理解 | **认知与成长 → 心智模型** 可查正文和来源、置顶、修改、比较版本及恢复旧版。 |
| 查看近期记忆 | **总览 → 记忆简报** 展示当前可参考的重点，点「最近写入」按记录时间查看。 |
| 回看哪些做法有用 | **认知与成长** 的经验库可读实践经验、行动规则、判断依据和失败经验。日常习惯管理提醒，情境试用记录实际效果。 |
| 预览不同模型收到的人格正文 | **人格设定** 可分章节阅读和编辑核心人格、规则、表达方式及示例。预览不带动态记忆。 |
| 管理不同场合的身份 | **假面管理** 可维护假面、审阅课业和查看客户端设置。 |
| 确认后台工作是否完成 | **运行记录** 可查后台任务、梦境任务和遗忘记录。遗忘记录只保留操作信息。 |
| 修改配置 | **系统设置** 包括运行概况、称呼与人物、记忆提炼、工具说明和应用授权。密匣保留独立页面。 |

筛选项以按钮直接展开。同组可多选，命中任一选项即可。不同组要同时满足。例如选「工作」再选「经验」和「印象」，会看到工作情境下这两类记忆。再次点击取消，点「全部」清空该组。列表先筛选再翻页，对话列表和对话内的消息会显示匹配总条数和总页数。按页查询的内容包括记忆、对话、时间线、梦境、经验和运行记录。心智模型和部分设置使用已有的完整目录接口，在浏览器内筛选和分页。详情会将 Markdown 排成段落、列表和表格，忽略原始 HTML，外部图片仅显示说明文字。

## 星图与随手记

总览的星系实时绘制，可暂停，也会跟随系统减少动态效果。点「记忆分布」的色带可直接查看对应情境。打开总览右上角的「记忆星图」，星点按时间顺序亮起。每页最多十颗星，颜色代表情境，连线按收录时间从新到旧排列。点星星或用键盘聚焦可以预览内容，点「阅读记忆」查看完整正文。总览的「写入记忆」和「回忆查询」可就地打开，其他业务页的顶栏也提供「随手记」或写入入口。

已确认的记忆详情里，留存曲线从上次访问开始估算。右上角标记显示当前生效的状态。置顶可以防止因时间推移归档，仍可能降低优先级。时间线按天分组，同一页有完整且无分叉的修正关系时，可展开「修正轨迹」逐条核对。跨页关联可从各条详情继续阅读。

## 查找原文

记得原话时，点「对话记录」或全局搜索中的「原文检索」按钮，在侧栏中查找。搜索按字面匹配，每页八条。若页面提示只检索了部分内容，可指定来源和情境重查。查不到原句时，可以切换到「按意思回忆」。档案正文和日志里的 `[[档案编号]]` 引用可直接打开对应档案，代码示例中的相同写法保持原样。

## 回忆与复盘

从「记忆库 → 回忆查询」选「回忆」查询话题，或用「关系图谱」查已经确认的事实。「失败经验」支持按做法查找。「综合分析」会对照多段记录中的说法和证据。需要保存时勾选「证据充分时提交心智模型修订」，再到「记忆库 → 待审核」核对。采纳时服务会重新校验证据，成功后生成独立且未置顶的心智模型。

## 审阅梦境

「梦境记录」只显示整理中与已处理的批次。「待审核」单列暂存批次。打开批次，先读日记，再核对每条提案的原文、依据和采纳后的内容。日记供人阅读。默认勾选本批全部待审项，**取消勾选会驳回该项**。搜索和翻页保留选择，确认时显示整批的采纳和驳回数。已生效的批次可尝试撤回，若关联记录已经变化，服务会阻止覆盖。

在「待审核」顶部点 **一键全部审核**，Codex 会处理点击时所有待审的普通梦境，覆盖全部分页和搜索范围。**结果直接生效，无需再次确认。** 后续新增的梦境及独立的假面课业队列不在本次范围内。

- 在网关所在机器上，用运行网关的账户安装 Codex CLI 并完成 `codex login`，确保服务能找到 `codex` 并访问模型。已验证版本为 0.170.0。审核使用该账户的 Codex 额度。
- 网关按提案读取关联的用户原话、助手执行报告、经历记录、可主动提及的记忆摘要与已有心智模型，清洗后交给 Codex。上下文不足时，Codex 可以针对该项补查一次。补查限于同情境的相关来源。如果引文只关联了提问，可以一并核对同会话、同一时刻保存的紧邻助手回复。梦境日记和网关凭据不发送。请确认这些信息适合交给 Codex。
- 心智模型审核区分请求和执行结果。记忆降权会核对当前状态、置顶和保留值，实体共现按同一会话的出现情况核对。
- 在「梦境记录」查看每批采纳和驳回数量，打开批次查看每项的 Codex 理由。两处均可搜索理由。标记为「Codex 复审」的提案另显示首次驳回时间。旧版本未记录的理由不会补写。
- 可以关闭页面，返回后查看进度，展开「批次结果」查看每批的采纳和驳回数。调用失败、结果不完整或提案已变动时，该批不提交，其他批次继续。排除故障后可再次点击，已处理的批次不会重复执行。
- 网关重启会中止任务并清除进度。已提交的结果保留在梦境记录里，剩余批次可以重新发起审核。

如果希望自己决定，在「待审核」中打开批次，点击「让模型审核」，确认后由「系统设置 → 记忆提炼」中配置的模型逐项提出建议。发送内容包括变更前后的文字摘要、风险和部分脱敏引文，不包含梦境日记。请使用可信的模型服务。每次最多发送六项，整批完成后显示理由并按建议勾选。服务不可用、提案变动或结果不完整时保留原选择。可以修改勾选，最后确认才会生效。关闭详情会丢弃未提交的建议。

## 登录与权限

- 浏览器先尝试当前身份。需要密钥时输入管理员密钥。默认只在页面内存中使用，刷新后需重新输入。
- 仅在本机回环地址提供「在这台电脑上记住我」。勾选后密钥会存入当前来源的浏览器本地存储。只在可信的个人设备使用，退出时清除。远程管理域名通过 [Access 验证](../docs/INTEGRATION_PITFALLS.md#独立管理域名与-cloudflare-access)，不使用本机保存的密钥。出现远程登录过期提示时刷新页面重新验证。「离开管理台」只退出当前页面，Access 会话由身份服务管理。
- 核心人格和工具说明沿用人类管理员专用接口。普通记忆凭据不能登录管理台。应用授权的所有者设置仅在本机开放。
- 密匣独立解锁，详情见[密匣指南](../docs/VAULT.md)。网关接口和分页约定见[架构说明](../docs/ARCHITECTURE.md#管理台数据接口)。

## 本地开发与构建

在仓库根目录运行 `make build-with-web`，生成包含前端的 `bin/pavo`。网关提供 `/admin/`，字体和插图都随构建产物发布。启动或重启实际使用的网关后刷新页面。

前端开发需要 Node.js、npm 和运行中的网关。在 `web/` 执行以下命令。

```sh
npm ci
npm run typecheck
npm test
VITACORE_BACKEND_URL=http://127.0.0.1:8080 npm run dev
```

开发地址为 `http://127.0.0.1:5173/`。代理保留浏览器来源，请在网关允许的来源中配置该地址。修改后手动刷新。仅构建前端时运行 `npm run build -- --base=/admin/`。生产环境反代路径参见[管理域名示例](../deploy/admin-relay.nginx.example)。

## 星空封面

使用内置 `image_gen` 文生图模式生成原创横幅，发布文件为 [sky.webp](src/atlas/sky.webp)。标题、日期、数字和按钮均由页面实时绘制。

<details>
<summary>生成提示词</summary>

```text
Original artwork, an ultra-wide panoramic cinematic environment concept illustration 3.8:1 aspect, full bleed wide banner for a premium personal memory app. No text or UI. An awe-inspiring majestic luminous lavender spiral galaxy seen from the shore of a mirror-still indigo alpine lake in a high jagged mountain valley at midnight, stars reflecting in the water, a distant pale lilac horizon. IMPORTANT composition: leave entire LEFT third as extremely dark midnight navy negative space, very subtle tiny stars and shadowy dark mountains, seamless transition. Galaxy is huge, elongated elliptical and slightly tilted, its bright pearly-white hot heart at 70 percent of canvas width and 42 percent height, multiple very distinct intertwined swirling ribbons of lavender, periwinkle, electric violet and lilac cosmic dust and thousands of tiny individual starlight motes are swept outward in beautiful long curves, a few delicate diamond-like flare stars. Curving galaxy fills entire right two thirds of sky. Dark alpine mountain silhouettes with delicate violet rim light frame the lake. One single VERY TINY lone cloaked traveler seen from behind stands on a jutting dark rocky outcrop by the shore in the RIGHT third, gazing up, silhouetted against a glowing purple mist. Beautiful deep contrast, highly detailed fine intentional digital brush painting with luminous fine detail. Wondrous, tranquil. No planets, no text, no graphics, no frame, no logos. Very wide landscape.
```

</details>


## 从认识追溯到做法

打开「认知与成长」中的模型、经验、日常习惯或已有试用，找到「成长关联」。点「添加关联」按类型查找另一项，点「关联」保存。点已关联条目的标题可从另一端回看，解除关联会同时移除两端的连接，不改原文、信任状态或提醒强度。例子是从部署经验连接到「核对经验」，再从该习惯查看适用的经验。

同一情境下有共同来源会话时，页面会显示「同源线索」。这只表示两者有共同出处，不能据此推断因果。点「确认关联」才会保存。实践经验可回到原始记忆，已被纠正或不再允许主动提及的实践经验不再展示。

总览的简报按读取时间重新选择近期内容，打开、重新切回可见页、管理台发出数据变更通知及每 5 分钟刷新。隐藏页面或阅读详情时暂停定时刷新。可手动刷新或按主题、情境、内容筛选。时间表示上次成功读取，并非上次写入。纠正内容应修改来源记忆，长期认识可在模型页置顶或取消置顶。
