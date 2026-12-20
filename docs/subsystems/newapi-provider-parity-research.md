# New API 厂家与协议对齐调研

**审议稿 · 2026-12-20 · 实施需人工批准。** 建议先复用 RelayMux 已有四协议，补齐多个供应商共同依赖的路径、Embedding、视觉和用量契约，再按采购优先级选择专用云鉴权与异步媒体插件。

- [证据范围与判定规则](#evidence) · 阅读各表前先区分内置、插件、兼容和历史记录。
- [厂家盘点](#providers) · 按类别查协议、认证、模态、采购用量和接入动作。
- [端点与机制](#endpoints) · 查看客户端入口、下游协议、生命周期与兼容差异。
- [三方差距与 Goja 边界](#gaps) · 查 RelayMux 现有实现与 Wanflux 12 个第一方适配器。
- [P0–P2 实施与验收](#delivery) · 查层级、迁移、测试和工作量。
- [分支合并](#merge) · 查当前拓扑、前置审查和人工命令。
- [待确认的五项决策](#decisions)。

<a id="evidence"></a>
## 1. 证据范围与判定规则

基线为 New API `v1.0.0-rc.53`（官方更新日志日期 2026-12-18），RelayMux `f6b49ef`，Wanflux `c6591bd` 的本地多模态适配器目录。以 New API 用户、管理员、插件、API 和发布文档为行为证据。官方公开市场元数据 `GET /api/v1/plugins` 的快照时间为 `2026-12-20T08:20:54.832Z`，返回 19 个官方市场条目。其中 11 个内置任务插件由管理员手册逐一确认。市场条目与安装实例可用渠道分别验证，渠道类型编号、厂商品牌、模型作者和零售模型名也分别记录。公开文档没有同一版本下完整可导出的历史渠道运行清单。对只留下旧标签或缺少可复核合约的条目保留证据缺口，采购前以获授权实例导出的渠道能力作确认。 [发布日志][new-release] [渠道手册][new-channel] [官方市场索引][new-market-api] [插件手册][new-plugins]

**Clean-Room** 采用公开协议、厂商官方文档、公开产品行为及第一方代码。仅使用插件市场的公开元数据与描述，未下载插件源码，未打开 New API 或 One-API 的源码文件，也未引入第三方依赖。文档描述独立的请求、响应、状态、用量和验收契约。历史示例中的 URL、协议字段和 ID 是对外接口事实。后续夹具从公开 API 规范或经授权并脱敏的请求采样独立构造。此次仅查证文档与本地实现，云资源消耗 `$0.00`，所有厂商运行时结论均待受控联调。 [工程规范](../code-standards.md)

| 证据 | 判定 |
| --- | --- |
| **内** | 官方手册、API 或版本记录确认的专用渠道或协议。涵盖已记载的经典类型，高级自定义和网关单列。 |
| **内置插件** | 手册明确列为随包提供的任务插件，存在旧渠道绑定时以官方元数据为准。 |
| **市场** | 公开市场有对应扩展，能力随扩展及宿主版本变化。独立扩展的鉴权、版本和授权逐个审查。 |
| **兼容** | 厂商官方协议可作为通用渠道候选。厂商自己的能力不自动成为 New API 的客户端入口。 |
| **历史／待证** | 历史名录、代理标签或当前证据不足。记录迁移处置，保留可用性、合约及定价未知项。 |

下表最后一列同时是逐厂家差距索引。**①** RelayMux 在限定能力上已对齐，**②** 在已注册入口上经配置和契约测试即可复用，**③** 需 Go 公共契约或宿主能力，**④** 适合独立 Goja 插件，**⑤** 建议排除或延后。一个厂家按能力可以分属几类。表中 Wanflux 引用对应第 4 节适配器，空白能力视为未在本次检查的 Wanflux 目录中找到专用适配。Chat 包含普通 JSON 与启用时的 SSE。计费列是用量来源和量纲，价格按区域、合同和模型版本另行建立快照。

<a id="providers"></a>
## 2. 厂家与渠道盘点

### 2.1 国际通用模型与检索

| 厂家与 New API 证据 | 南向协议、认证 | 模态与端点概要 | Usage 和采购计量 | RelayMux 归类与 Wanflux |
| --- | --- | --- | --- | --- |
| OpenAI（内） | OpenAI 原生，Bearer API Key | Chat、Responses、Embedding、Images、Audio、Realtime、Moderation、Batch/Files。Sora 视频见 `2.5` | 输入、输出、缓存读取、推理及音频 token 分列。图像、音频、工具请求按模型有不同单位 | ①四协议中的 Chat、Responses 基础，图/音已有部分插件。③视觉、向量、编辑和资产。⑤长期状态、Realtime 或 Batch 单独审批。Wanflux `openai-compatible`。[Responses][openai-responses] [Batch][openai-batch] |
| Anthropic（内） | Messages，`x-api-key` 与 `anthropic-version`，可选 beta 头 | `/v1/messages`，SSE，视觉与文档、工具。厂商另有 token count 与批量 | SSE 开头及后续帧分布用量。`cache_read_input_tokens`、缓存写入和 5 分钟/1 小时分开 | ①文本、思考、工具基础。③视觉、文档和扩展事件。Wanflux 无专用。[Messages][anthropic] |
| Google Gemini Developer API（内、内置插件 `google`、市场） | Gemini REST，`x-goog-api-key`。另有 OpenAI 兼容命名空间 | `:generateContent`、`:streamGenerateContent`、Embedding、Imagen、Veo LRO。市场扩展另公开 Lyria 等 | `usageMetadata` 区分 prompt、candidate、cached、thoughts。图张、视频秒、音频按模型 | ①原生文本。③视觉、向量。④Imagen/Gemini Image/Veo。Wanflux `gemini`。[生成契约][gemini] [市场][new-market] |
| xAI / Grok（内、内置插件 `xai`、市场） | OpenAI Chat/Responses、兼容 Messages、图/视频私有任务，Bearer | 文本、视觉、图像生成/编辑、视频生成/编辑、部分语音 | 文本和缓存 token，搜索/工具另计，视频按输出秒及规格并考虑输入媒体 | ②文本 Chat/Responses，③视觉，④视频、图像专用。Wanflux 无专用。[xAI API](https://api.x.ai/docs/) |
| Mistral（内、市场） | OpenAI 风格 Chat，Bearer；专用向量、OCR/Audio | Chat、`/v1/embeddings`，原生 OCR、语音依模型 | 语言 token，OCR 页，音频秒，服务端工具额外计量看合同 | ②文本，③向量，④OCR/语音候选。Wanflux 无专用。[Mistral API](https://docs.mistral.ai/api/) [社区索引][new-community-index] |
| Cohere（内） | 私有 `/v2/chat`、`/v2/embed`、`/v2/rerank`，Bearer | Command 对话与工具、Embed、Rerank | 同时有实际 token 与 `billed_units`，Rerank 可能按搜索单位；禁用 token 与查询次数的隐式折算 | ③Cohere Chat、Embed、Rerank 契约；P0 先选有合同的最小组合。Wanflux 无专用。[Cohere Rerank][cohere] |
| Perplexity（内） | Sonar OpenAI 风格 Chat、私有 Search，Bearer | `/chat/completions` 或产品明确支持的版本化路径，引用、搜索结果、`/search` | 输入/输出 token 之外有搜索上下文、请求或搜索成本，引用字段需白标审查 | ③先确认当前版本实际路径可用性、检索和高级用量，②仅 `/v1` 契约通过的文本。Wanflux 无专用。[Perplexity API](https://docs.perplexity.ai/) |
| AI21（兼容候选） | Jamba OpenAI 风格 Chat，Bearer；路径版本按账号合同 | 多轮、工具与结构化输出。未见专用 New API 类型证据 | 输入/输出 token；SSE 尾帧照实测试 | ②时仅接受标准路径和字段；非 `/v1` 路径归③。Wanflux 无专用。[AI21](https://docs.ai21.com/) |

### 2.2 云厂商托管

| 厂家与 New API 证据 | 南向协议、认证 | 模态与端点概要 | Usage 和采购计量 | RelayMux 归类与 Wanflux |
| --- | --- | --- | --- | --- |
| AWS Bedrock（内） | 官方 New API 选项含 InvokeModel 和 Mantle Messages、AK/SK SigV4 或 Bedrock API Key。AWS 另公开 Converse、Runtime 和 Mantle 的兼容接口 | 区域、模型 ID/推理 Profile、`InvokeModelWithResponseStream` AWS event stream，Mantle compatible SSE，模型决定文本、视觉、Embedding/媒体 | 原生 usage、Converse 元数据或特定模型计数。请求、预留吞吐及区域费率分别建价 | ③签名凭据、会话凭证、区域、帧解码和重签重试须 Go。兼容 API Key 路径合约可作为先行试点。Wanflux 无专用。[AWS 端点][bedrock] [New API 渠道][new-channel] |
| Google Vertex AI（内、内置插件 `vertex-ai`） | ADC/服务账号 OAuth2 access token；服务账号 RS256 断言交给官方库。New API 另有 API Key 模式 | 项目、地区、publisher、模型和 `v1/v1beta1`，Gemini、Imagen、Veo/Omni，Claude publisher Messages 走不同契约 | Token、缓存、候选、图张、视频/音频秒。按区域、模型和产品模式分别记账 | ③令牌刷新、区域/版本与 publisher 请求模板。④Veo/Omni 在宿主授予绑定凭证后推进。Wanflux `gemini` 仅 Developer API。[Google ADC][vertex] [New API 渠道][new-channel] |
| Azure OpenAI / AI Foundry（内） | 旧式 `/openai/deployments/{deployment}/…?api-version=…` 与 `api-key` 或 Entra Bearer；新式 `/openai/v1` 的请求体 model 为部署名，GA 无必填 `api-version` | Chat、Responses、Embedding、Images/Audio、Realtime 按部署和版本分别验证 | 通常沿 OpenAI usage 形状。区域、部署类型、预留与流式计量单独测试 | ②`/openai/v1` 的确定路径可候选，Key 须通过受控凭证注入；③旧路径、Entra、Realtime。Wanflux 无专用。[Microsoft Foundry][azure] |
| Cloudflare Workers AI（内） | 账号路径 `/client/v4/accounts/{account}/ai`，Bearer。原生 `/run/{model}` 与 `/v1` 兼容路径 | 兼容 Chat/Embedding，部分模型有 Responses；原生模型有图像、录音和其他格式 | Token 仅在对应接口返回；按产品的 Neurons/模型计量核账 | ②标准 Chat 路径，③向量或非标准输出，④原生媒体择需。Wanflux 无专用。[Cloudflare][cf] |
| Replicate（历史类型、市场） | Bearer，私有 Predictions REST | `/v1/predictions` 与模型或部署专用路径；轮询、Webhook、取消。可用模型含图像、视频、音频 | `predict_time` 等代理指标或按输出、token，官方与自托管模型计价不同 | ④高价值媒体可先选 1–2 个模型与固定 schema。Wanflux 无专用。[Replicate][replicate] [市场][new-market] |
| Hugging Face Inference Providers / Endpoints（兼容） | Bearer HF Token，路由 `/v1` 或专用 endpoint | Chat、部分 embeddings、图像/音频任务按下游服务商 | 按所选推理供应商或自有部署时长，同名模型的缓存/usage 能力不一致 | ②路由文本，③向量，④非标准媒体需求另定。模型仓库及文件 CDN 本身不是推理渠道。Wanflux 无专用。[HF Inference][hf] |

### 2.3 国内模型与云上多模态

| 厂家与 New API 证据 | 南向协议、认证 | 模态与端点概要 | Usage 和采购计量 | RelayMux 归类与 Wanflux |
| --- | --- | --- | --- | --- |
| 阿里百炼 / DashScope / Qwen / Wanx（内、内置插件 `alibaba`、市场） | Bearer，`/compatible-mode/v1` 或官方兼容 Messages，原生 `/api/v1` 和异步控制头 | Chat、向量、Rerank，万相/千问图像生成和编辑、Wan 视频、TTS、ASR | 文本/向量 token、查询量、图张/档位、视频及语音秒、TTS 字符；区分区域与工作空间 | ②兼容 Chat。③向量/Rerank。④官方异步图/视频、语音。Wanflux `dashscope`。[百炼地址][ali] |
| 火山引擎方舟 / Volcengine / 豆包（内、内置插件 `doubao`、市场） | Ark Bearer，`/api/v3`。豆包语音服务的路径与认证单独核对 | Chat、Responses、Embedding；Seedream 图/编辑、Seedance `/contents/generations/tasks` 提交、查询和删除；语音另行采购 | 语言 token 与缓存，图按张，视频部分模型按输出 token/分辨率/输入视频，用量与时长不可互换 | ③方舟路径、向量、视觉。④Seedream/Seedance；先用官方 Ark 路线。Wanflux `volcengine`。[方舟协议][ark] [插件手册][new-plugins] |
| 火山视觉 / 即梦 Jimeng（内置插件、市场） | 独立视觉 OpenAPI，AK/SK 请求签名，操作/版本绑定 | CV 图像或即梦视频提交与查询；厂商原生路径与通用入口不同 | 模型档位、像素或视频时长；保留具体操作标识和版本 | ③受控签名宿主通过后④即梦。Wanflux `volcengine` 的 Ark Bearer 经验仅复用任务形态。[即梦入口手册][new-plugins] [火山视觉](https://www.volcengine.com/docs/86081/) |
| 智谱 / Z.ai GLM、CogView、CogVideoX（内含旧 GLM、GLM-4；市场） | 公开 API Key Bearer；旧合约可能含 JWT；Coding 有不同入口 | `/api/paas/v4` Chat、Embedding、Images、Video async；Coding 的 Claude 兼容是独立 profile | Token 与缓存，图/视频按次数或秒，搜索工具独立；核对编码套餐限额 | ③`/v4`、向量、视觉；④图/视频择需。Wanflux 无专用。[智谱](https://docs.bigmodel.cn/) [市场][new-market] |
| Moonshot / Kimi（内） | Bearer，公开 Chat `/v1`，Coding 有单独路径与协议 | Chat/SSE、视觉、工具、文件能力及 Coding 分支按厂商产品确认 | Token、缓存信息和长上下文；文件处理、联网工具等另算 | ②常规文本，③视觉/文件、特定 Coding 路径。Wanflux 无专用。[Moonshot](https://platform.moonshot.cn/docs/) |
| DeepSeek（内） | Bearer，OpenAI Chat 和明确版本的其它兼容 API | Chat/SSE、思考与工具，部分模型/产品支持视觉和文件；New API 另文档化 `/v1/tools/search`、`/v1/tools/fetch` | `prompt_cache_hit_tokens`、miss、completion；搜索与抓取入口按次。检查思考内容工具回传 | ②常规 Chat；③缓存别名、视觉与新工具调用协议。Wanflux 无专用。[DeepSeek](https://api-docs.deepseek.com/) [New API 入口][new-play] |
| MiniMax / 海螺 Hailuo（内、内置插件 `hailuo`、市场） | 文本 OpenAI/Anthropic 兼容；媒体私有 REST，Bearer，旧服务可附 GroupId | Chat、`/v1/t2a_v2`、`/v1/music_generation`、图像、视频任务和文件提取 | Token、字符、可计费媒体秒、规格、参考素材长度；HTTP 200 也需检查业务状态 | ②标准文本；④海螺、TTS、音乐、图片；认证下载超界时③。Wanflux `minimax`。[MiniMax](https://platform.minimax.io/docs/api-reference/text-openai-api) [官方插件][new-plugins] |
| 百度千帆（内，v1 与 v2；市场） | v2 `/v2` Bearer API Key；历史 v1 OAuth AK/SK 换 token，原生 RPC 地址。个人 Token Plan 单列 | ERNIE Chat、Embeddings、Rerank、部分图像/OCR；v1 模型路径与新版不同 | Token 及模型维度，按服务区分 OCR 页、图张、检索请求；旧额度仅供对账 | ③v2 首批补路径和向量，⑤v1 仅有存量合同再考虑。Wanflux 无专用。[千帆](https://cloud.baidu.com/doc/WENXINWORKSHOP/) [市场][new-market] |
| 腾讯混元 / TokenHub（内、市场） | 混元兼容 `/v1` Bearer 与 Tencent Cloud 原生 TC3-HMAC-SHA256 分别建档 | Chat、Embedding，以及受支持的 TokenHub 视频、图像与 3D | 文本 token；媒体按任务、输出规格或时长，产品价格不可混用 | ②标准 Chat，③TC3 和向量，④有合同的原生媒体。Wanflux 无专用。[混元](https://cloud.tencent.com/document/product/1729) [TokenHub](https://indonesia.tencentcloud.com/pt/document/product/1300/83712) |
| 讯飞星火 iFlytek（内，传统渠道） | HTTP OpenAI 风格 API Password Bearer；旧 WS 使用 App ID/API Key/Secret 签名，独立端点 | 即时 Chat、部分向量。HTTP 标准与 WS 帧、鉴权、会话规则分别维护 | Token 或套餐资源；WS 用量按事件与会话终结规则校对 | ②HTTP 仅路径与 stream_options 验过时。③路径差异；⑤旧 WS 暂缓。Wanflux 无专用。[星火 HTTP](https://www.xfyun.cn/doc/spark/HTTP%E8%B0%83%E7%94%A8%E6%96%87%E6%A1%A3.html) |
| 01.AI / 零一万物 Yi（内、需核现行区域） | OpenAI Chat 风格 Bearer | 对话、视觉按模型；自托管权重归普通推理后端 | Token，旧域名的合同可用性和用量尾帧需确认 | ②授权有效的文本合同，③视觉，⑤历史接入不单独开发。Wanflux 无专用。[官方渠道资料][new-dev] |
| Baichuan / 百川（兼容候选） | 官方 Bearer 兼容配置；历史私有接口可能含签名 | 标准 Chat/SSE 优先；核模型和域名 | Token，历史套餐及缺失 usage 用量需单测 | ②通过标准路径才接，⑤私有旧协议按采购需求再评。 [百川](https://platform.baichuan-ai.com/) |
| StepFun / 阶跃星辰（兼容候选） | Bearer，OpenAI 风格 `/v1`，语音/图像按专用 schema | Chat、视觉、音频、图像 | token、字符、音频时长、图张分别管理 | ②文本，③视觉，④媒体按合同。 [阶跃星辰](https://platform.stepfun.com/docs/) |
| SenseNova / 商汤日日新（兼容候选） | 兼容或原生地址，Bearer；历史 AK/SK JWT 仅在合同确认时使用 | `/v1` 兼容面与原生 `/v1/llm` 系列，文本/视觉/图像依版本 | 输入输出 token，图张；实际响应字段待合同确认 | ②标准文本，③已选非标准路径或认证，⑤旧私有面延后。 [商汤开放平台](https://platform.sensenova.cn/) |
| 360 智脑（经典材料） | 旧文本兼容入口，认证与可用性取决于现行合同 | Chat，缺少当前专用功能实机证据 | token 或套餐，缺失字段按未知记录 | ⑤历史 profile；若有稳定 Bearer 兼容合同可按②处理。 [官方渠道资料][new-dev] |
| InternLM / 书生（兼容候选） | 自托管 vLLM/SGLang 或获授权兼容端点；认证由托管方配置 | Chat、视觉与工具视部署模型 | 本地抓 token，GPU 成本另算 | ②标准 Chat。③跨协议视觉。模型来源独立于渠道。 [InternLM](https://internlm.intern-ai.org.cn/) |
| Xiaomi MiMo（市场） | Bearer，兼容文本、厂商语音 | 市场公开文本、语音合成和 ASR | token 与语音用量分离。市场说明不足时以官方价目和回包确定 | ②标准文本，④语音择需。 [MiMo](https://platform.xiaomimimo.com/) [市场][new-market] |

### 2.4 聚合、推理云、自托管和网关

| 厂家或类型与 New API 证据 | 南向协议、认证 | 模态与端点概要 | Usage 和采购计量 | RelayMux 归类与 Wanflux |
| --- | --- | --- | --- | --- |
| OpenRouter（内） | Bearer，`/api/v1`。可选供应商/路由参数独立 allowlist | Chat、Responses、Embeddings，更多模态取决于实际选定的模型和接口 | usage 可含成本、缓存、推理；SSE 末尾与账单同一 generation ID 对账。多路由采购成本不同 | ②文本，③向量和特殊计量，④媒体择需。Wanflux `openai-compatible` 只有通用路径能力。[OpenRouter][openrouter] |
| SiliconFlow 硅基流动（内） | Bearer，`/v1`，中国和国际站分开 | Chat、Embeddings、Rerank、Images、Audio 与视频按产品 | token、文档、音频和图/视频任务分开。返回 usage 的字段随模型变化 | ②Chat，③向量/重排，④其私有媒体任务。Wanflux `openai-compatible`。[SiliconFlow][siliconflow] |
| Together AI（兼容、市场） | Bearer，OpenAI `/v1` | Chat、Embedding，图像、语音、视频按产品 | token，媒体单位和专属实例时长独立 | ②Chat，③向量，④非标准媒体。 [Together][together] [社区索引][new-community-index] |
| Groq（兼容） | Bearer，`/openai/v1` | Chat、Responses、Audio、部分视觉、Moderation，需模型资格 | Token、缓存和音频秒，性能统计字段不能充当 usage | ②Chat/兼容 Responses，③视觉或音频需要补协议时。 [Groq][groq] |
| Fireworks AI（兼容） | Bearer，`/inference/v1` | Chat、Embedding，图像/语音于各产品面 | Token、缓存，专属部署/媒体按独立单位 | ②Chat，③向量，④非标准媒体。 [Fireworks][fireworks] |
| DeepInfra（兼容） | Bearer，`/v1/openai` | Chat、Embedding、原生图/语音等推理 | token、缓存及模型账单，其他推理按任务或运行时间 | ③需保留 `/v1/openai` 路径，之后 Chat 用预设复用，④择需。 [DeepInfra][deepinfra] |
| Cerebras Inference（兼容） | Bearer，OpenAI `/v1` | Chat/SSE、结构化输出、工具，字段支持有限 | 输入/输出 token，时间字段非计费 token；验证 SSE 参数集 | ②文本，以官方兼容矩阵为门禁。 [Cerebras][cerebras] |
| SambaNova Cloud（兼容） | Bearer，OpenAI `/v1` | Chat、部分视觉和模型扩展 | token；性能指标另外记录 | ②文本，③视觉。 [SambaNova](https://docs.sambanova.ai/) |
| Novita AI（兼容） | Bearer，OpenAI 兼容路径，私有媒体 REST | Chat、图像/视频任务，向量按产品 | token 与媒体任务费用分别核对，流尾 usage 可能仅发一次 | ③按实际前缀确认端点，④私有媒体。 [Novita](https://novita.ai/docs/) |
| Nebius Token Factory（兼容） | Bearer，OpenAI `/v1` | Chat、向量及选定生成模型 | token、缓存；托管推理与自建算力分开 | ②文本，③向量。 [Nebius](https://docs.nebius.com/token-factory/) |
| Jina AI（内） | Bearer，`/v1/embeddings`、`/v1/rerank` 及其他私有端点 | 文本/多模态向量，Rerank；Reader 属独立产品 | 报回计费 token 或此次用量，以模型、包装器和批量阈值核对 | ③Embedding/Rerank，⑤Reader 独立产品。 [Jina](https://jina.ai/embeddings/) [New API 特性][new-features] |
| Voyage AI（兼容） | Bearer，`/v1/embeddings`、`/v1/rerank` | 文本/多模态向量、重排 | token，重排一条 query 与多文档的量纲按文档；先验证 `total_tokens` | ③向量和重排。 [Voyage](https://docs.voyageai.com/) |
| Ollama（内） | OpenAI 兼容 `/v1`，原生 `/api/chat` 用 NDJSON。自托管认证由部署决定 | 对话、Embedding、视觉按模型；市场另有 Rerank | OpenAI usage 或原生 eval/prompt 计数，机器成本单列 | ②兼容文本；③向量、NDJSON 若必需。 [Ollama](https://docs.ollama.com/openai) [更新日志][new-release] |
| vLLM（内，路由预设） | OpenAI `/v1`，部署可要求 Bearer | Chat、Responses/Embedding 视版本和模型，兼有不同 rank API | 本地 token/SSE 尾帧与算力账单分开 | ②文本，③向量与重排；禁止为公开 API 开放任意私网目标。 [vLLM](https://docs.vllm.ai/en/latest/serving/openai_compatible_server.html) [更新日志][new-release] |
| SGLang（内，路由预设） | OpenAI `/v1`，可配置 Bearer，原生 generate 独立 | Chat、部分 Embedding/视觉 | token、缓存与自建计算租用 | ②文本，③向量或特有原生模式。 [SGLang](https://docs.sglang.ai/) [更新日志][new-release] |
| Xinference（历史，公开产品兼容） | 可配置 Bearer，`/v1` 与原生 API | Chat、Embeddings、Rerank、部分图像/音频 | 模型输出的 usage 可能缺失，实际 GPU 成本单列 | ②文本，③向量/重排，④媒体依目标。 [Xinference](https://inference.readthedocs.io/) |
| New API #60 / One-API（网关／兼容） | 各实例合法 API Key，Bearer 或上游明确协议头 | 只启用实例公开的 Chat、Responses、Messages、Gemini 和经批准的多模态。New API 任务扩展可双端绑定 | 聚合后 usage、渠道定价与采购账单分离，不将交易余额当实时成本 | ②普通网关协议；③拓展入口；⑤不移植专用的两端插件绑定。Wanflux `openai-compatible` 的 `newapi` profile。[渠道文档][new-channel] [插件配置][new-config] |
| 旧自定义 #8 / 高级自定义 #58 / 插件 #61（内） | 旧版完整 URL、按路径和转换器的高阶路由、按插件声明认证 | 通用组合足以覆盖符合合约的模型，保留路径、方法和绑定权限 | 依匹配的计费规则/Schema。配置层只导入可核验价格及量纲 | ②受限协议预设、③受限路径 profile、④具体厂商插件。⑤任意 URL/头部透传、运行时代码上传。Wanflux `generic-http` 可借鉴字段映射。[渠道手册][new-channel] |
| Dify、FastGPT、Coze（内或历史／应用型） | Dify `/chat-messages` 等应用 API，FastGPT 对话可用兼容入口，Coze Chat/Workflow 和会话。授权应用 Key 或 OAuth 视产品 | 本质是工作流/应用会话，涉及运行、工具、流式事件和用户作用域 | 上游可能返回 token、应用积分、步骤成本或仅总价；不可按基础 LLM 推断 | ⑤应用平台特约再评估；标准无状态 Chat 可走②。 [Dify](https://docs.dify.ai/) [FastGPT](https://doc.fastgpt.io/) [Coze](https://www.coze.com/open/docs/) [官方渠道资料][new-dev] |
| MokaAI、Submodel（经典或历史路由） | 旧文本转接，通常为渠道 API Key。现行精确调用约束待证 | 旧文档列 MokaAI 文本；Submodel 作为历史名录保留，按实际端点确认 | 历史配额/转接费用缺少可核验账单字段 | ⑤无当前合同不开发；真正标准兼容的文本可走②。 [官方渠道资料][new-dev] |
| OpenAIMax、OhMyGPT、AILS、AIProxy/AIProxyLibrary、API2GPT、AIGC2D、旧 OpenAI 代理与保留编号（历史标签） | 旧 OpenAI 风格或私有代理凭据。公开当前材料不足以逐一确认地址、维护状态或合同 | 历史文本或媒体转接，未知项目保留待证。编号能搜到不代表可执行 | 未核验 token／额度、结算与授权，绝不拿上游历史倍率代替合同 | ⑤拒绝专用遗留层，核实授权与公开标准端点后才可用②。 [当前渠道手册][new-channel] |
| Google PaLM（历史） | 旧 Generative Language API，API Key | 历史文本/向量；新业务以 Gemini 为准 | 历史模型计量，仅留迁移映射 | ⑤退役旧接口。 [官方渠道资料][new-dev] |
| Sub2API #59、ChatGPT Subscription/Codex（内／网关） | 网关执行 Key 或订阅用户 OAuth，账户与授权边界有别于正规采购 API | 上游部署或订阅授予的 Responses 等能力 | 订阅口径、访问控制、用户配额与商业账本不同 | ⑤Sub2API 按永久 Non-Goal #2 排除。Codex 仅评估公开 API Key 的模型合同，排除订阅、账号池和模拟客户端。Wanflux `sub2api` 不迁移。 [渠道手册][new-channel] |

### 2.5 多模态专项

本表中的独立厂商能力与 `2.1–2.3` 的文本入口独立验收。特别是 Sora、Midjourney 与 Suno，市场条目描述的是网关插件能力，交付前仍需厂商公开 API 和采购授权同时成立。

| 厂家与 New API 证据 | 南向协议、认证 | 模态与端点概要 | Usage 和采购计量 | RelayMux 归类与 Wanflux |
| --- | --- | --- | --- | --- |
| Kling 可灵（内置插件、旧类型） | 私有 REST，AK/SK 签 HS256 JWT，送 Bearer，厂商服务令牌按合同 | `/v1/videos/text2video`、`image2video`、Omni 与任务查询，厂商另有 Images | 授权模型、档位、实际/估算资源单位、视频秒、输入素材特性 | ①现有 `kling-video` 基础，④扩大端点；Wanflux `kling` 覆盖图像和 Omni。[Kling 鉴权](https://klingai.com/document-api/api/get-started/authentication) [官方插件][new-plugins] |
| Vidu 生数（内置插件、旧类型） | REST，`Authorization: Token` | `/ent/v2/text2video`、图生/首尾帧/参考与任务查询 | 分辨率、视频时长、画质和优先级影响 credits，验收预估与实际回包 | ④P1 候选。Wanflux 无专用。[Vidu API](https://platform.vidu.com/docs/text-to-video) [Vidu Pricing](https://platform.vidu.com/docs/pricing) |
| Runway（市场） | Bearer 和 API 版本头，异步任务 REST | 图转/文转视频、图像、音效和语音，任务 GET | credits 按模型、秒或图张，需对照时长/规格 | ④P2 或采购优先；Wanflux 无专用，Fal 可能托管模型是另一个采购口。 [Runway][runway] [市场][new-market] |
| Luma（市场） | Bearer，Dream Machine generations REST | 图、视频生成和编辑；GET generation/callback | 按模型与资源单位、秒或图张；低价档不能当统一价 | ④P2。Wanflux 无专用。 [Luma][luma] [市场][new-market] |
| PixVerse（市场） | 私有任务 REST，API Key 与请求关联头按官方合约 | 视频生成、参考、延长、状态查询 | 模型、秒、分辨率与积分。确认 API 合同适用的档位 | ④P2，核实厂商、托管商两套采购路径。 [PixVerse](https://docs.platform.pixverse.ai/) [社区索引][new-community-index] |
| Black Forest Labs / FLUX（市场、亦有托管模型） | 官方 `x-key`、异步任务，带轮询地址。托管商协议由各自合同确定 | FLUX 生成、编辑与结果查询，市场另声明视频入口 | 单任务/像素或模型单价。URL 由宿主回收并限制来源 | ④P2，优先已采购的 Fal/Runware 通道，避免重复。 [BFL](https://docs.bfl.ai/) [社区索引][new-community-index] |
| Ideogram（兼容候选） | REST `Api-Key`，部分请求 multipart | 图片生成、重混、编辑、掩膜 | 按生成次数/质量档，上传与重复提交限制 | ④P2，宿主安全 multipart 打通后再评。 [Ideogram](https://developer.ideogram.ai/) |
| Recraft（兼容候选） | Bearer，OpenAI 风格 images 与私有端点 | 生成、编辑、矢量、升级分辨率/移除背景 | 按张/动作，不把 SVG 当安全二进制直出 | ④P2，共享编辑入口先③。 [Recraft](https://www.recraft.ai/docs) |
| Stability AI（兼容候选） | Bearer，原生 REST/上传 | Stable Image 生成、编辑、upscale，接口版本和媒体类型按模型 | credits/操作，区分失败与审核结果 | ④P2，需 multipart 策略。 [Stability](https://platform.stability.ai/docs/api-reference) |
| Fal（市场） | `Authorization: Key …`，queue REST 受限 origin，submit/status/result/cancel | 图、视频、语音/ASR、音乐随模型 schema；同步和流式是独立能力 | 每项输出、秒、百万像素、工作时间或模型定价；`request_id` 做对账 | ①RelayMux `fal-video` 基础，④扩张图/音与可取消队列。Wanflux `fal`。[Fal Queue][fal] [市场][new-market] |
| Runware（兼容候选） | Bearer，`POST /v1` JSON 数组，`taskUUID` 相关；官方另有 WS | 图像、视频、upscale，按 task type 区分。首批只用 HTTP | 每任务可选成本与结果数据，金额解析为精确微单位或对账凭据 | ④P1，⑤WS 初期延后。Wanflux `runware`。[Runware][runware] |
| ElevenLabs（市场） | `xi-api-key`，REST，另有 WS | TTS/音效、音乐、Scribe ASR，声音管理与上传各自鉴权范围 | 字符或 credits、音频秒/分钟，结果头与历史记录可以对账 | ④P1 TTS、ASR；③文件与受限大二进制；⑤克隆需独立同意及能力审批。Wanflux `elevenlabs`。[ElevenLabs][eleven] |
| Fish Audio（兼容候选） | Bearer，REST 音频端点，模型选择按合同 | TTS、部分 ASR/声线，输出二进制 | 字符/token 或语音分钟，核模型档位 | ④P2 仅批准的语音能力，⑤克隆单列。 [Fish Audio](https://docs.fish.audio/) |
| Cartesia（兼容候选） | API Key 或官方 Bearer 方式，版本头，HTTP SSE/bytes 或 WS | TTS 与转写按产品，流式音频单独验收 | 字符、credits 与时长，连接和生成费用区分 | ④P2 短 HTTP；③真正流式语音；⑤实时后置。 [Cartesia](https://docs.cartesia.ai/) |
| Deepgram（兼容候选） | `Authorization: Token` 或短期官方授权 | `/v1/listen`、`/v1/speak`，异步或 WS | ASR 按音频时长与模型，TTS 字符，异步回调需认证 | ④P2 短 HTTP，③WS/流式媒体，⑤未签合同延后。 [Deepgram](https://developers.deepgram.com/) |
| Incho 音潮（官方市场） | 音乐任务 API，南向认证以厂商合约为准 | 提示词生成歌曲，市场声明 Responses 三种模式及独立提交/查询入口 | 索引声明片段数及动作，费率待采购核验 | ④候选，⑤首批延后。 [官方索引][new-official-index] |
| TypeSafe Jev（官方市场） | 结构化决策任务，南向认证以厂商合约为准 | 市场声明 `/v1/systemone`，同步结构化输出 | 市场定价说明以输入 token 为依据，实收待合同核验 | ⑤与通用模型任务分开审批。 [TypeSafe](https://typesafe.ai) [官方索引][new-official-index] |
| Sora（内置插件 `sora`、旧类型） | 历史 OpenAI 视频 REST、Bearer | 视频创建、查询、内容、remix；插件目录保留契约 | 历史时长/尺寸计量 | ⑤OpenAI 公告的 API 停止日期为 2026-09-24；保留视图兼容证据，首批上游选仍合规可采购的厂商。Wanflux `openai-compatible` 视频路径可作客户端兼容参考。[OpenAI 停止通知](https://help.openai.com/es-es/articles/20001152-what-to-know-about-the-sora-discontinuation) [官方插件][new-plugins] |
| Midjourney / Midjourney Plus（内历史、市场） | 第三方 proxy 私有协议，认证与任务动作属代理合同 | 图像生成、变体、放大、部分代理的后续操作和视频 | 代理配额或按动作，缺少统一官方可核验用量 | ⑤排除依赖逆向或账号代理，等待厂商授权公共 API。 [历史任务说明][new-tasks] [市场][new-market] |
| Suno / SunoAPI（内置插件、市场） | 著录的是第三方项目与其 API 凭证 | 音乐、歌词、任务查询，由插件映射 Responses | 按首/片段、动作或代理点数，固定价须有明确供应合同 | ⑤未取得直接授权时排除。P1 音乐可独立评估 MiniMax，第一方托管通道另计。 [官方插件][new-plugins] [特性说明][new-features] |

### 2.6 市场和历史名录的复查口径

- **官方市场 19 项。** 主站和 GitHub 公开索引同为 13 个任务与 6 个请求处理，任务为手册 11 个内置插件加 Incho、TypeSafe。内置插件支持的旧绑定按索引为百炼 #17、Doubao #45/#54、Google #24、海螺 #35、即梦 #51、Kling #50、Sora #1/#55、SunoAPI #36、Vertex #41、Vidu #52、xAI #48。处理能力为自动推理强度、内容审核、图片压缩、参数覆盖、请求过滤、请求脱敏。列表 API 的 `kind=task` 也出现在处理条目上，分类使用索引的 task/provider/transform 标记。 [官方索引][new-official-index] [GitHub 公开索引][new-github-index] [插件管理][new-plugins]
- **社区市场 62 项。** 下表列此次 Community 默认索引的所有显示名，按索引能力字段分组。表中已单列的厂商仍按对应媒体/文本切片验收。新增标准文本渠道候选归②，有正式媒体合同的扩展归④。证据只到社区市场、未见足够厂商合约的条目归⑤。管理员自定义市场需单独冻结目录。
- **证据缺口**。主流已知类型和产品都在上表逐项归类。旧标签、保留编号、仅客户端预设、区域下线型号与社区扩展的全集无法从同一份公开版本清单证明。建议审议时以目标 New API 实例的版本、插件名称/版本和不含凭据的渠道类型、端点、启用状态清单冻结目标。按编号检查时先做公开契约和小样验证，避免把空编号当适配器。 [渠道手册][new-channel] [配置文档][new-config]

| 社区索引能力 | 全量快照与 RelayMux 处置 |
| --- | --- |
| 仅渠道 · 10 | OpenCode Go、Upstream Balance、Muse (Meta Model API)、Ollama Rerank、MiMo、Bionic、GLM Coding Plan、Qianfan Token Plan Personal、bf16.ai、MMSP。文本验证过可走②，重排和非标准路径走③，代理订阅与余额专属插件⑤。 |
| 仅任务 · 32 | Web Search、ComfyUI、Muse、Tencent TokenHub、Grok Image、Volcengine Visual、EchoStack Seedance Video Generations T1、Ollama Cloud Tools、EchoStack Seedance Assets T1、Tripo、ePhone AI Async Tasks、Veo 3.1 & Gemini Omni (Vertex AI)、Zhipu Web Search (deprecated)、EchoStack File OSS、HeyGen、fal.ai、Search1API、EchoStack Image Generations、FLUX、PixVerse、TokenHub Kling、EchoStack Video Generations、Replicate、Beeuni、HaryAI、Tavily Search、Runway、Luma、ArtDance Video、Midjourney、Suno Tasks、EchoStack Wan Video Generations T1。ComfyUI 归托管工作流①，已核合同的原生媒体④，其余延后或排除⑤。 |
| 渠道和任务 · 12 | MiniMax、Gemini (Gemini API)、Volcengine Ark、Alibaba Cloud Bailian、xAI Grok、Tencent Cloud TokenHub: Hunyuan & Kling、Baidu Qianfan、ElevenLabs、Mistral AI、Together AI、APIMaster、DeepL。按已有文本/媒体行分配②③④，APIMaster 和 DeepL 业务超出首批⑤。 |
| 仅处理 · 8 | Secret Guard、DeepSeek reasoning_content fix、Content Guard、Error Webhook、Endpoint Restriction、Kimi Request Guard、OpenCode Session Injector、Promote dynamic tools。优先用既有路由能力与 guardrails，必要的差异通过受限字段规则③或延期⑤。 |

这些名字是插件市场快照，含重复品牌、工具、工作流和专有中转，需按部署实际能力逐个确认。 [社区公开索引][new-community-index] [来源说明][new-plugins]

<a id="endpoints"></a>
## 3. 客户端端点与 New API 公开机制

### 3.1 端点矩阵

以下路径为北向客户端入口。上表的厂商实际调用路径是南向契约，一条北向路由不保证每个渠道都可路由。除单独注明的插件、未实现、延后项目外，New API 端点以 API 参考、游乐场清单与发布日志交叉确认。 [API 参考][new-api] [游乐场][new-play] [插件调用][new-call] [发布日志][new-release]

| 能力与入口 | New API 当前公开范围 | RelayMux / Wanflux | 归类与验收 |
| --- | --- | --- | --- |
| `GET /v1/models` 及模型详情 | 模型列表随认证头切换形状，Gemini 另有列表与兼容命名空间；路径与可见模型由配置决定 | RelayMux 有统一目录 `/v1/models`。Wanflux 有适配器探测 | ①列表，③仅有业务需求才加协议化列表形状 |
| `POST /v1/chat/completions`；`POST /v1/completions` | Chat JSON/SSE；也文档化旧文本补全 | RelayMux Chat 已有 JSON/SSE，传统 completions 未注册 | ①Chat；⑤旧补全优先级低 |
| `POST /v1/responses`；查询后台结果 | 文本 Responses JSON/SSE；绑定插件可声明 sync、stream 和 background。插件任务查询公开 `GET /v1/responses/{id}`。完整官方状态语义逐项验证 | RelayMux POST 同/跨协议部分能力，Wanflux 是多模态适配器。无对应公共任务式 Responses 获取入口 | ①已有基础，③持久响应/文件与工具事件，⑤后台框架按需 |
| `POST /v1/messages` | 原生 Messages 或转码。游乐场说明 `count_tokens` 未启用 | RelayMux 支持文本、工具和 SSE，未注册 count_tokens，Wanflux 无专用 | ①基础；③视觉和文档；⑤无采购依赖的 count_tokens |
| Gemini `/v1beta/models/{model}:generateContent` / `:streamGenerateContent` | 官方文档含 `/v1` 兼容入口与向量动作。`:countTokens` 未启用 | RelayMux 只在 `/v1beta/models/` 处理生成与流，Wanflux `gemini` 有原生图和 Veo 长任务 | ①文本；③视觉、嵌入动作与额外路径；④长任务 |
| `POST /v1/embeddings` | 向量入口，OpenAI 形状与部分厂商适配；Gemini 有专用动作 | RelayMux 存在 `ModalityEmbedding`，服务入口缺失。Wanflux 审计目录无向量适配 | ③先做 text/list 形状、顺序与维数校验、严格用量 |
| `POST /v1/rerank` | 公共 Rerank，Cohere/Jina 为明确适配举例；不同厂商 score 与文档格式不同 | RelayMux 无公共入口，Wanflux 审计目录无重排 | ③L4 独立 scorer 编解码，保留 index/top_n 和计费单位 |
| `POST /v1/images/generations` / `/edits` / `/variations` | generations 公共；插件规范明确 generations、edits，JSON 或 multipart 视契约。公开资料未证实 variations 是稳定通用入口；Midjourney 的变体动作另计 | RelayMux 有 generations 和私有 upscale/layer-split/CV，未注册 edits/variations。Wanflux 有原生 multipart 和兼容 JSON 编辑 | ①基础、③edits、⑤variations 按明确旧模型合同 |
| `POST /v1/audio/speech` / `transcriptions` / `translations` | 三个 OpenAI 形状均已文档化，另有 Gemini 原生 Audio 路线 | RelayMux 有 speech/transcriptions；当前 OpenAI 音频插件的 ASR 上行是 `file_base64` JSON，不能直接视为原生 Whisper multipart。Wanflux 有原生 multipart 及 translations | ①现有任务契约基础；③官方 ASR、translations、二进制响应适配 |
| `POST /v1/videos`、`GET /v1/videos/{id}` 与 `GET/HEAD …/content` | 插件规范确认；旧部署还有 `/v1/video/generations` 路径，原生路径可能由插件声明。取消、remix 按插件 | RelayMux POST + 独立 `/v1/tasks/{id}`、`/v1/media/{id}`。Wanflux 有三种路径 profile 与认证内容获取 | ①任务核心，③需要兼容查询/内容投影的入口，④厂商同步映射 |
| 音乐/歌词 | SunoAPI 任务与 Responses 插件；不同扩展开放不同原生端点，未见整个产品统一 `/v1/audio/music` 合约 | RelayMux 有 `/v1/audio/music` 和自建音乐插件。Wanflux `minimax`、`serverless` 有音乐 | ①已有接口，④首批正规厂商，⑤非官方代理 |
| `GET /v1/realtime` WebSocket；Responses WebSocket | Realtime 双工入口，官方提及 Azure 支持。Responses WS 是另一个能力，需渠道及上游配置，不能以 SSE 成功代替 | RelayMux 无此握手与会话，Goja 无 WS。Wanflux 多模态 REST 不等价 | ⑤P2 按需求，批准后③会话流控、限流、计费和断线 |
| `/v1/batches`、`/v1/files`、Fine-tuning | Files/Fine-tuning 公共参考标为未实现；未查到 OpenAI 通用 Batches 网关已实现的证据。插件专用文件/异步任务属独立契约 | RelayMux 无公共文件/批次登记，对象媒体托管不等价。Wanflux 有媒体文件处理 | ⑤延后，若批准则③文件租户归属、任务存储和逐行结算 [Files 未实现](https://docs.newapi.ai/zh/docs/api/ai-model/unimplemented/files/listfiles) |
| `POST /v1/moderations` | 文档化兼容入口，厂商和模型选择仍需验证 | RelayMux 有独立 guardrails 上游审核能力，未注册公开 moderation。Wanflux 目录无此入口 | ③仅审批后公开入口，保留 guardrails 内部模型及费用边界 |
| DeepSeek Search/Fetch、OCR、工具/3D 扩展 | Search/Fetch 在游乐场文档可见，私有端点和市场工具各有合同 | RelayMux 现有文本工具调用是转换契约，非代执行此类检索；Wanflux 有部分图像工具 | ⑤按需求选择，③原生结构与费用，再评插件可行 |

### 3.2 可复用的行为和应舍弃的耦合

| New API 可观察行为 | RelayMux 独立设计 |
| --- | --- |
| 渠道类型、模型能力与路由配置共同选择南向转换器，支持路径、鉴权、区域、版本和参数覆写。 [渠道手册][new-channel] | Model-First 先选 `models → model_routes → providers`，再按操作能力选择编解码器和有类型的出站 profile。URL 仅可用固定 origin、版本路径与有限占位变量，Query 和 header allowlist 后合成。拒绝低信任输入提供任意绝对地址、客户认证头透传、主机替换和核心 `switch (vendor)`。 |
| JSON、SSE、原生透传和插件可观察到独立模式。请求处理、状态码映射及事件用量随渠道与配置生效。 [游乐场][new-play] [请求处理][new-processing] | Go 管理统一请求/流/结算。跨协议只转换有定义的 IR 字段，未知或无等价语义按能力返回稳定错误。原生保留允许的扩展字段，输出仍经白标过滤。SSE 中用终态 usage 合并增量/累计值，逐字段记 presence、reported/observed/estimate 和来源。 |
| 会话保持、优先级、权重、短路重试、自动禁用/恢复和决策日志可配置。流式无输出失败的退款/换渠道有显式开关。 [请求策略][new-policy] [发布日志][new-release] | 复用 `internal/router` 的健康、429/`Retry-After`、断路器和使用日志。只对允许重放且尚未向客户交付内容的请求换路；提交成功、结果不明、对外首帧后严禁盲目重放。客户端错误保持稳定分类，上游出错文本与内部主机改写或删除。 |
| 任务插件描述提交、查询、终态产物与 usage，宿主做选择、持久化、轮询、计费及产物获取；插件附原生路径。 [调用指南][new-call] [计费字段][new-usage] | 复用租约 Poller、幂等请求和固定点账本。南向任务 ID 与轮询 origin 隔离在任务记录。需兼容的客户端路径由 L5 投影，供应商下载只在宿主完成。白标只发布站内签名媒体 ID/路径；结果、日志、Webhooks、SSE、重定向响应都扫域名、凭据和签名参数。 |
| 价格可从 pricing、ratio_config、OpenRouter 等来源导入，支持分组倍率和表达式，用户/渠道路由受 group 影响。 [价格同步][new-billing] | 保留 RelayMux `pricingsync` 显式采购合同、`big.Rat` 解析、双倍率校验、涨幅检查和审核。采购与零售独立，拒绝 New API 用户/密钥/渠道分组与倍率成为访问控制。表达式、倍率和浮点第三方价格不可直接进入 `int64` 钱包，统一为显式精度与单位，保留 CAS Hold/Settle/Release。 |
| 官方云与订阅、转接代理共存，插件可声明额外网络能力。 [渠道手册][new-channel] | 按正式合同选择出站 profile，凭据隔离在加密提供商配置。云签名、OAuth token 和文件仅由宿主通过 `internal/egress` 发出；配置代理失效就 fail-closed。排除账号池、未授权代理和后台隐式复用用户凭据。 |

<a id="gaps"></a>
## 4. RelayMux × Wanflux 差距与 Goja 边界

### 4.1 RelayMux 证据与现有效果

- **北向路由与协议。** `server.go` 注册 Chat、Responses、Messages、Gemini、Images、Audio、Video、Tasks 和 Media。Gemini handler 只接受 `generateContent` 与 `streamGenerateContent`，没有 `embedContent`。`ModalityEmbedding` 已存在于域枚举，目录录入不能使缺失的 HTTP 入口自动可用。 [server.go](../../internal/api/server.go#L257) [dataplane.go](../../internal/api/dataplane.go#L103) [m1_entities.go](../../internal/domain/m1_entities.go#L8)
- **路径和认证。** Chat、Responses、Messages 对已有 `/v1` 后缀只追加操作名，否则固定插入 `/v1`。Gemini 固定 `/v1beta/models/{model}:{action}`，流式加 `alt=sse`。先复制 `ExtraHeaders`，再用配置的 API Key 写 Bearer、`x-api-key` 或 `x-goog-api-key`，Anthropic 可由配置覆盖版本头。现有结构适合兼容 Namespace + 固定 Key。`/compatible-mode/v1`、`/api/v1`、`/openai/v1` 可保留，Ark `/api/v3`、千帆 `/v2`、DeepInfra `/v1/openai`、Azure 旧 deployment 路径会被错误加段。若 API Key 为空，静态头可透传，但不以 `ExtraHeaders` 作为长期秘密存储、OAuth 替代或通用绕路。 [request_encode.go](../../internal/protocol/request_encode.go#L14) [m1_entities.go](../../internal/domain/m1_entities.go#L159)
- **流式与内容。** 跨协议编码到 OpenAI Chat SSE 固定注入 `stream_options.include_usage=true`。同协议对缺失值也补 true，已显式写 false 会保留，但没有提供商级策略可以省略整个字段。OpenAI 兼容服务如果拒绝该字段，需要显式 preset 策略或选择已通过其他协议的端点。`CanonicalPart` 只有 text、thinking、tool_call、tool_result；同协议重编码可保留厂商 JSON 字段，不代表跨协议能够保留视觉块、文件、音频、引用、托管工具状态或安全地透传其媒体链接。流/非流用量有抽取、恢复公开模型名、用量缺失的字段级估算和账本落地。 [ir.go](../../internal/protocol/ir.go) [request_decode.go](../../internal/protocol/request_decode.go) [request_encode.go](../../internal/protocol/request_encode.go#L75) [response_codec.go](../../internal/protocol/response_codec.go) [sse.go](../../internal/protocol/sse.go) [usage.go](../../internal/protocol/usage.go) [dataplane_relay.go](../../internal/api/dataplane_relay.go)
- **9 个生产插件按职责分布。** 第三方有 `openai-images`、`openai-audio`、`kling-video`、`fal-video`。自建算力有 `ace-step-music`、`workflow-image`、`managed-image`、`managed-music`、`managed-video`。`openai-images` 走生成与媒体暂存，`openai-audio` 包含 TTS 与当前 ASR 形状，`kling-video`/`fal-video` 是窄视频契约。五个算力插件和 M9 已有工作负载留在统一目录，它们不对应五个新外部厂商。 [插件规约](../../plugins/README.md) [插件目录](../../plugins/) [入口处理](../../internal/api/multimodal_handlers.go)
- **用量与出站预算。** `pricingsync` 读取 New API 公布的 `/api/pricing` 和可选 `/api/ratio_config` 进行有理数转换，检查倍率一致性与价格异常。网关双方的组倍率无需并入权限。Goja 请求统一通过 `egress.Pool.Do`，代理绑定、SSRF 检查和凭证清理仍由宿主管理。控制面采购凭证与推理凭证各自只用于指定用途。 [parser.go](../../internal/pricingsync/parser.go) [service.go](../../internal/pricingsync/service.go) [egress](../../internal/egress/) [compute 边界](../ARCHITECTURE.md)

### 4.2 Wanflux 第一方适配器事实

基线 `c6591bd`。逐个检查 `hub/plugins/multimodal/server/adapters/index.mjs` 注册的 12 个实际模块，文件注释的旧数量不计。下表记录契约、状态与计量经验，Node 运行时功能和采购账号独立于 RelayMux。

| Wanflux 模块 | 协议、认证、模态与实现范围 | 可复用经验与去向 |
| --- | --- | --- |
| `dashscope` | Bearer，`X-DashScope-Async`；Wan 视频和图像 synthesis、TTS 多 profile、ASR transcription；`/api/v1/tasks/{id}` 查询与取消 | 固定区域、同步/异步分开，字符和任务结果指标并行。④ |
| `elevenlabs` | `xi-api-key`；`text-to-speech/{voice}`、`voices/add`、`sound-generation`、`speech-to-text`；克隆与 ASR 用 multipart | 按字/秒与 API 账单校验，出入站文件留在宿主；④短音频，③文件，⑤克隆审批。 |
| `fal` | `Key …`；队列 submit/status/result/cancel，图像、upscale/layer split、视频、lip-sync、TTS、ASR、音效/音乐按模型 | 完整路径与队列路径区分，结构化产物拣选，再构造站内媒体引用。④扩展现有视频插件产品线。 |
| `gemini` | `x-goog-api-key`；Imagen `:predict`，Gemini 图像生成/编辑 `:generateContent`，Veo `:predictLongRunning` 和 operations | 对同域/授权下载的 URI 做受控解析，LRO/图片分开。无 Vertex SA 复用事实。④，长二进制依赖③。 |
| `generic-http` | 可选 Bearer/静态头，字段模板及路径提取。图、视频、语音、转写、音乐、音效与通用任务可配置 submit/poll/cancel | 复用小型声明式字段投影思路，只接受已批准 origin、相对路径与白名单，拒绝任意模板创造通道。③受限配置、④特定任务。 |
| `kling` | AK/SK HS256 JWT，支持预置 token；画像 task、文生/图生/Omni 视频及任务轮询 | 选择端点按输入契约和模型映射，保留资源单位，SDK 和账号与 RelayMux 隔离。①基础、④扩展。 |
| `minimax` | Bearer，可选旧 GroupId；图、`t2a_v2`、音色/克隆、音乐、视频 submit/query 和文件二段提取 | 业务码与 HTTP 分开，音频 hex、字符和毫秒单位独立处理，任务完成后还有文件验证。④；网络层大文件③。 |
| `openai-compatible` | Bearer 或固定自定义认证头；`openai`/`vapi`/`newapi` 及实现内的图像兼容分支。图像与 multipart 编辑、音频语音/音色/ASR/翻译/音乐/音效、多套视频路径、任务和内容 GET | 分开客户端格式和南向版本，推理结果解析后统一托管，获取限权媒体。①已有窄插件，③原生上传/内容及受限 profile，④非标准任务。 |
| `runware` | Bearer，HTTP POST `/v1`，JSON 数组与 `taskUUID`；图像、upscale/layer split、异步视频和结果获取 | 逐项返回分隔错误和金额，按任务 UUID 绑定响应；取消端点能力按实现及厂商确认。④ |
| `serverless` | 配置 inference header/secret，Modal HTTP 和 RunPod `/runsync`、异步 `/run`/status；图像、视频、TTS、音乐、音效、任务 | 预签上传、流式/大文件转送、GPU 秒。由现有 compute/managed 链和 L0 egress 负责，保留控制面隔离。①托管能力、③仅共享安全文件原语。 |
| `sub2api` | 本机执行 Key Bearer，OpenAI 风格图片/编辑、TTS、ASR/翻译、Sora 视频创建、查询、获取、remix | ⑤明确排除。可验收的通用 OpenAI multipart/视频内容契约来自官方规范和 `openai-compatible`，不复用 Sub2API 账户、组、状态或认证。 |
| `volcengine` | Ark Bearer，`/api/v3/images/generations`，`/contents/generations` 及 `/contents/generations/tasks`。图像、视频与部分音效素材/生成模式 | 明确 Seedream 图像同步与 Seedance 多参考任务，保留 Seedance 模型、用量和删除语义。④；Jimeng 独立签名③。 |

### 4.3 五类决策与插件能力

| 分组 | New API | RelayMux | Wanflux | 下一步 |
| --- | --- | --- | --- | --- |
| ① 已对齐 | 四类主要文本入口、模型映射、流式、用量和异步任务为公开能力 | 四协议已注册，原生文本和受支持 IR 有 Golden，四个窄第三方插件与五个托管算力插件具备合同 | 12 个模块提供媒体任务实践 | 文本与现有插件先复跑 fixture，明确缺失参数不算已支持 |
| ② 配置复用 | 兼容协议与自定义渠道可覆盖许多品牌 | 模型别名、BaseURL 与认证组合匹配时，OpenAI/Anthropic/Gemini preset 复用实际既有 codec。代表为 OpenRouter、SiliconFlow、Qwen Chat、DeepSeek Chat、Kimi、部分自托管后端 | `openai-compatible`、`generic-http` 的 profile 证据 | 对样本模型检查最后的 request URL、认证头、SSE 可选字段和 usage，单个上游仅标实际通过的操作 |
| ③ Go 扩展 | 有更广的北向入口、厂商签名和可选请求转换器 | Embeddings、Rerank、编辑、跨协议视觉/文件、路径版本与 stream 策略、AWS/Vertex/Azure 租户认证，以及将来 WebSocket/批次需要 host | 只有 Node 环境的特定商业契约，欠缺通用 Go 宿主和账本集成 | 在 L0/L4/L5 写公共能力与 Golden，用已有目录和 ledger，避免一厂一协议层 |
| ④ 独立 Goja | 自带任务插件、独立市场插件、网关双端绑定 | 现有独立适配空间。P1 优先阿里、Ark、海螺、Kling 与 Fal 扩展、Vidu。Runware、ElevenLabs 和 Gemini 媒体按采购与宿主支持入列 | 多数具备参数与状态经验，可独立由正式 API 复写 | 使用 `cmd/adapter-cli` 契约 fixture，声明模型能力、URL 约束、鉴权所需原语、取消和用量 |
| ⑤ 排除/延后 | 同时有第三方代理、旧兼容层，以及仅文档占位与长尾生态 | Sub2API、订阅渠道、未授权 Midjourney/Suno 代理、Sora 历史入口排除；用户组、任意透传、核心 vendor switch 不采用。Realtime/Batch、长尾专项默认 P2 | 排除账号池和旧私有路径。暂不把 Wanflux 运行时接为依赖 | 只在明确业务需求、公开合约和正式授权时重开延期项 |

**Goja 执行契约。** 五个钩子为 `manifest`、`submit`、`poll`、`cancel`、`normalizeUsage`。当前真正纯的钩子是 manifest 和 normalizeUsage，另外三个可走受控宿主调用。三类原语是 `host.http.request`、`host.crypto`（SHA-256、HMAC、Base64、HS256 JWT 等）与 `host.media.stage`。默认每钩子 5 秒中断，HTTP 宿主单次缓冲响应上限 20 MiB，请求支持字符串或 Base64 字节，二进制响应可编码为 Base64。现有接口无 SSE 迭代、WS 双工、Node streams、FormData 或通用凭证刷新能力。手动把媒体转成 Base64 不能消除内存放大和时限。 [types.go](../../internal/pluginrt/types.go) [runtime.go](../../internal/pluginrt/runtime.go) [host.go](../../internal/pluginrt/host.go) [适配器工具](../../cmd/adapter-cli/)

- **现有宿主即可完成。** 短请求/响应、确定的 API Key 或已有 HS256 原语、可轮询 JSON 任务、体积受限的媒体输出。插件只回报整数可核使用量、状态和受限结果，财务价格在宿主。二进制结果可以由媒体托管服务在任务上下文内获取。为避免泄露，插件不应将私有下载地址包装成客户可访问结果。
- **受信宿主先行。** AWS SigV4、Vertex OAuth2 ADC/SA（含 RS256 断言，使用 Google 官方库）、Azure Entra/旧版本路径、腾讯 TC3 和即梦签名需要在请求路径最终确定后由宿主按公开标准和现成库处理，凭证不进入 JS。令牌缓存按身份、scope、项目与区域隔离，明确过期、轮换与时钟偏差。运行时支持 authenticated download 之前，只有经过 egress 的受信主机能读取带授权的产物并流入媒体托管。先引入类型化 multipart/上传和下载句柄，再开放大媒体与 ASR/edit；句柄只在对应租户和任务有效。HTTP 喜好/开关配置小型 profile 即可，通用密码学签名和任意 multipart 手拼接口不先补。
- **Go 数据面独立处理。** SSE 的 backpressure、长流取消、首帧后的失败、音频流和 WS 会话均属持久连接与计费状态机。文件与 Batch 需要可回收生命周期、范围化对象访问和逐项账本对账，和 Goja 短钩子独立。运行时统一经过 `internal/egress`，显式拒绝私网/DNS 重绑定、跨允许域重定向、非允许端口及带凭据的 URL，给正式批准的私有目标单独策略。

<a id="delivery"></a>
## 5. P0–P2 实施和验收

### 已确认的双轨协议

- 轨道 A 保持 Chat Completions、Responses、Messages、Gemini、Embeddings、Rerank、图像生成/编辑、语音/转录/翻译与视频创建/查询/内容的行业标准契约。出站 Profile 只影响供应商调用。`/v1/audio/speech` 仅服务 TTS，默认返回标准音频流。客户端显式发送 `Accept: application/json` 时返回白标 URL 元信息。
- 轨道 B 通过 `POST /v1/audio/generations` 无损承载 Doubao Seed Audio 1.5 等无通用标准的音频生成、配音、分轨和视频翻译。复用六态 `GET /v1/tasks/{id}`、白标 `/v1/media/{id}` 与 SSRF/白名单校验，按实际 `duration_ms` 精确结算微单位。`/v1/audio/music` 专用于音乐生成。禁止把这些任务塞进 Speech 或增设厂商/子任务私有路径。

T1 方舟配置使用 OpenAI Chat 或 Responses 协议，设置 `outbound_profile: {"path_mode":"prefix","version_prefix":"/api/v3"}`。在统一目录中配置公开模型名与方舟上游模型或 endpoint ID 的路由，向量模型使用 `embedding` 模态。用 `go test -count=1 -run 'TestP0A' ./internal/api` 离线验证方舟 Chat、Responses 和 Embeddings。真实环境应按方舟控制台开通的模型能力配置路由。T1 验收使用 loopback、Golden 夹具及虚构密钥。

按工程师周估算，含实现、Golden、回归和本地文档，不含采购、授权、云测、并行协调与人工审批。每个批次各自保持生产文件 `<= 600 LOC`。10 个模块的 L0 ← L1 与 L2 ← L3 ← L4 ← L5 按现有依赖矩阵执行，L1 与 L2 同级、不互依。本里程碑与本分支都保持 `providers / models / model_routes` 作为统一配置与路由入口。 [架构](../ARCHITECTURE.md) [代码规范](../code-standards.md)

| 批次 | 切片与层 | SQLite/PG 迁移判断 | 最小验收与估算 |
| --- | --- | --- | --- |
| **P0-A · 公共兼容基础** | L0 domain/egress 定义受限路径、鉴权引用和能力类型。L2 routes/presets 按能力筛路由。L3 用量、价格单位与授权沿用。L4 编解码与 usage 加策略，L5 加 `/v1/embeddings`；首批 OpenAI、Anthropic、Gemini、DeepSeek、Kimi、OpenRouter、SiliconFlow、百炼及一个本地后端 | 通用预设能用现有字段或插件配置时先不加表。若 provider 持久化缺少有类型的出站 profile，提交镜像 SQLite/PG migration，保留老记录的路径和流式缺省 | 四协议文本/工具回归矩阵，带 `/v1` 和非 `/v1` 的路径、宽松/拒绝 `stream_options` 的模拟上游，向量列表顺序/维数/模型还原与缺失用量。约 **2–3 人周** |
| **P0-B · 视觉、国内及首个云合约** | L0 运送受控媒体引用和 credential bindings。L4 有类型的视觉块/能力拒绝，L5 客户端入口。方舟 `/api/v3`、千帆 `/v2`、智谱 `/v4` 复用同一出站 profile。按批准优先顺序选 Azure v1、Bedrock、Vertex 中一套有采购合同的云工作流。Rerank 可随首个检索客户进入 P0，否则 P1 | 媒体可沿用既有资产表；凭证引用缺字段时按双引擎做迁移，避免序列化明文。`Rerank` 若现有 modality 允许受约束扩展则用现表，否则补双引擎约束枚举 | 视觉 URL、inline、重复引用、无授权媒体应返回稳定错误。云按区域、签名、时钟、临时凭证、刷新并发及流帧验证。Embedding 与 Rerank 使用各自的挂账单位。约 **2–4 人周**，额外云 profile 各 **1–2 人周** |
| **P1 · 多模态与检索** | L4 `multimodal/pluginrt/media` 与 `plugins/*`，L5 edits、真正 multipart ASR/翻译、需要时 Videos 内容视图。优先 Seedream/Seedance、百炼、海螺、Kling/Fal 扩展、Vidu，按决策增 Runware、ElevenLabs、Gemini 媒体或第二个检索渠道 | 现任务、资产与采购表优先复用，时长/字符/积分沿现有计费 JSON 见验证情况。只有确有需要持久化 supplier receipt 字段时补两套迁移和回填 | 每家覆盖 auth/header/参数、短同步、可恢复异步、cancel 不支持、429/超时、重复任务、失败退款、媒体白标和实际/估算用量差异，回归 M8 pins 和 M9 托管。约 **4–7 人周**（6 个首选插件或扩展加公共宿主工作） |
| **P2 · 高级协议与长尾** | 客户明确请求时再上 L0/L4/L5 的 Realtime 或 Responses WS、Batch/Files 生命周期、Moderations 公开接口、长尾厂商。L1/L2 会话与配额边界，L3 增量 Hold、实际成本和关停账本。新增厂商仍优先配置/插件 | Batch/Files 需要独立租户对象索引和批次执行元数据，双引擎建表、清理与审计。保持模型目录统一。短会话 WS 能无持久记录则先无迁移 | WS 背压、客户端终止、中途失败、挂账收敛，批次部分失败、重复提交、保留期清除、权限/逐项账本。长尾插件各跑合同 fixture。约 **4–8 人周**，长尾插件另估。 |

**发布门禁。** 每项能力先对照厂商 API 合约制作标准输入、Golden SSE/JSON 和错误样本，以整数微单位验证钱款。缓存、推理、搜索、音频和图张明确不可互换。对显式零、缺失字段、累计/增量、断连后已有有效输出、403/429/5xx、提交幂等、轮询租约重试、重复结算、取消/成功竞态做回归。测试 HTTP 以 loopback 或内存 transport 构造，媒体走临时 bucket 模拟；扫描日志、响应、重定向、SSE 和回调无泄漏。执行双系统 vet、全量 Go、架构 ratchet、`cmd/adapter-cli`/Goja 合同、两个 DB 的升级与回退检查。用真实采购凭据的联调须另行批准并确认预算。

<a id="merge"></a>
## 6. work/m9-multicloud 合并前置

审计代码收口点 `f6b49efd7e59ebf3b36459cd3873e329c99a358d`。`main` 仍在 `b9aeb438ef44587ccd322b96958a2f54f5a4947f`。祖先链是 `main b9aeb43 → work/m6-polish 161c41d → work/m7-arco 9adfce5 → work/m8-compute ca5fdb4 → work/m9-multicloud f6b49ef`；各段分别 10/5/6/22 个提交，0 个 merge commit。收口点相对 main 为 43 个独有提交，净差 524 文件（+87,204 / −7,973），其中历史 Web 差异 248 文件。本调研提交仅修改两份 subsystem 文档，落在该代码点之后，最终待合并 SHA 以人工选择后的审计为准。

- **M7 视觉。** 用 Docker Desktop 现有 Mock 数据和 Arco dev preview 对照 Admin、Portal、Docs 桌面/移动和浅色/深色，复核 SSR 品牌、请求日志钻取、表格及一次性 key 流程。取得人工视觉确认后跑生产 build、Playwright、locale/白标和 SSR 检查。前次收口没有 Web 变化，本轮也仅编辑文档。 [M7 验收](m7-arco.md#docker-desktop-visual-review)
- **M8 / M9 与数据库。** 收口离线测通过，13 个 M8 pinned 制品一致。历史分支差包含 SQLite/PG 的 0007–0010，涉及 Key 密文、算力/工作负载与执行记录；在隔离的两种数据库用真实形状备份复核迁移、重启、回退或从备份恢复。M9 验收 A 已有历史 CTO 收官记录，M9.3 验收 B 为 39/39 离线矩阵，历史实机 4/39，余 35 组合另行评审和授权。本轮未复用云资源。 [M8 控制面](m8-managed-compute.md) [M9 历史验收](m9-multi-cloud-compute.md) [路线图](../ROADMAP.md)
- **审批和策略。** 保护项含 auth、router、架构和迁移。先对准确的合并 SHA 跑 GitHub CI 与人审，确认代码变更、部署配置、算力开关、快照/FlashBoot 默认及失败回退。建议 `--ff-only` 保留可审计的 43 个历史提交和独立调研提交，分支前进后重新审查；生产发布与本地 fast-forward 分开批准。 [CODEOWNERS](../../.github/CODEOWNERS)

仅在人工授权后执行以下本地命令。第一步得到候选 SHA。若只批准代码收口，使用上面的完整 `f6b49ef…`；若批准包含本稿，使用审阅确认的调研提交 SHA。执行前确认两次工作树检查均为空，`main` 与已批准基线一致，且所有祖先检查成功。PowerShell 示例里的候选变量须由人工填入已审 SHA。

```powershell
git -C relaymux rev-parse work/m9-multicloud
$reviewedRelayMuxSha = '<人工批准的完整提交 SHA>'
$relayMuxPending = git -C relaymux status --short
$payMuxPending = git -C paymux status --short
if ($relayMuxPending -or $payMuxPending) { throw 'Working tree is dirty' }
if ((git -C relaymux rev-parse main) -ne 'b9aeb438ef44587ccd322b96958a2f54f5a4947f') {
    throw 'main has moved since the branch audit'
}
git -C relaymux log --oneline --decorate "main..$reviewedRelayMuxSha"
git -C relaymux diff --stat "main..$reviewedRelayMuxSha"
git -C relaymux merge-base --is-ancestor main $reviewedRelayMuxSha
if ($LASTEXITCODE -ne 0) { throw 'main is no longer an ancestor of the reviewed commit' }
git -C relaymux switch main
if ($LASTEXITCODE -ne 0) { throw 'Failed to switch to main' }
git -C relaymux merge --ff-only $reviewedRelayMuxSha
if ($LASTEXITCODE -ne 0) { throw 'Fast-forward merge failed' }
git -C relaymux status --short
```

<a id="decisions"></a>
## 7. 待确认的五项决策

1. **首批采购名单。** 是否以 OpenAI、Anthropic、Gemini、DeepSeek、Kimi、OpenRouter、SiliconFlow、百炼、方舟为首批，外加一个有合同的自托管后端？千帆、智谱按采购优先级加入首批路径验证。
2. **云认证优先级。** Azure `/openai/v1`、Bedrock（API Key 或 IAM/SigV4）与 Vertex（API Key 或 OAuth2/SA）先选哪一个、哪些区域和模型？默认先验证一个生产合同，第二、第三云按资金与覆盖价值顺排。
3. **北向协议优先级。** 是否将 Embeddings 和跨协议视觉定为 P0，Rerank 随首个客户、multipart edits/ASR 在 P1？Realtime、Responses WS、Batch/Files、传统 Completions 和 variations 默认延期。
4. **多模态的供货与边界。** 是否优先百炼、Ark、海螺、Kling/Fal 扩展和 Vidu？Runware、ElevenLabs、Gemini 媒体按采购和文件宿主准备度递补。Midjourney/Suno 的未授权代理、Sub2API、订阅账号、Sora 历史路线建议排除。
5. **是否合并 main。** 在 M7 人工视觉、M8/M9 和双库迁移审查通过后，选择合并收口 SHA、包含本调研的获批 SHA，或继续保留工作分支。任何推送、打包、上线和实机费用另行确认。

[new-release]: https://docs.newapi.ai/zh/docs/guide/wiki/changelog
[new-channel]: https://docs.newapi.ai/zh/docs/guide/feature-guide/admin/channel
[new-dev]: https://docs.newapi.ai/zh/docs/installation/deployment-methods/local-development
[new-plugins]: https://docs.newapi.ai/zh/docs/guide/feature-guide/admin/task-plugins
[new-market-api]: https://www.newapi.ai/api/v1/plugins
[new-market]: https://www.newapi.ai/en/plugins
[new-official-index]: https://www.newapi.ai/api/v1/plugins/index.json
[new-github-index]: https://raw.githubusercontent.com/QuantumNous/new-api-plugins/main/index.json
[new-community-index]: https://www.newapi.ai/api/v1/community/index.json
[new-config]: https://docs.newapi.ai/en/docs/plugins/configuration
[new-api]: https://docs.newapi.ai/en/docs/api
[new-play]: https://docs.newapi.ai/zh/docs/guide/feature-guide/user/playground
[new-call]: https://docs.newapi.ai/en/docs/plugins/usage
[new-usage]: https://docs.newapi.ai/zh/docs/plugins/billing
[new-tasks]: https://docs.newapi.ai/zh/docs/guide/feature-guide/user/task
[new-features]: https://docs.newapi.ai/en/docs/guide/wiki/basic-concepts/features-introduction
[new-processing]: https://docs.newapi.ai/zh/docs/guide/feature-guide/admin/request-processing
[new-policy]: https://docs.newapi.ai/zh/docs/guide/feature-guide/system-settings/settings-request-policies
[new-billing]: https://docs.newapi.ai/zh/docs/guide/feature-guide/system-settings/settings-billing
[openai-responses]: https://developers.openai.com/api/docs/guides/migrate-to-responses
[openai-batch]: https://developers.openai.com/api/docs/guides/batch
[anthropic]: https://platform.claude.com/docs/en/api/messages
[gemini]: https://aistudio.google.com/api-reference/generate-content
[cohere]: https://docs.cohere.com/reference/rerank
[bedrock]: https://docs.aws.amazon.com/bedrock/latest/userguide/endpoints.html
[vertex]: https://cloud.google.com/vertex-ai/generative-ai/docs/start/gcp-auth
[azure]: https://learn.microsoft.com/en-us/azure/ai-foundry/openai/api-version-lifecycle
[cf]: https://developers.cloudflare.com/workers-ai/configuration/open-ai-compatibility/
[replicate]: https://replicate.com/docs/reference/http
[hf]: https://huggingface.co/docs/inference-providers/tasks/chat-completion
[ali]: https://www.alibabacloud.com/help/en/model-studio/base-url
[ark]: https://docs.volcengine.com/docs/agentkit/managing-model-gateway-usage
[openrouter]: https://openrouter.ai/docs/cookbook/administration/usage-accounting
[siliconflow]: https://docs.siliconflow.com/en/api-reference/chat-completions/chat-completions
[together]: https://docs.together.ai/docs/inference/openai-compatibility
[groq]: https://console.groq.com/docs/openai
[fireworks]: https://docs.fireworks.ai/api-reference/post-chatcompletions
[deepinfra]: https://docs.deepinfra.com/chat/overview
[cerebras]: https://inference-docs.cerebras.ai/resources/openai
[runway]: https://docs.dev.runwayml.com/api/
[luma]: https://docs.lumalabs.ai/docs/welcome
[fal]: https://fal.ai/docs/documentation/model-apis/inference/queue
[runware]: https://runware.ai/docs/models-api/introduction
[eleven]: https://elevenlabs.io/docs/api-reference/introduction

## 8. 火山方舟本地手动验收

以下步骤由操作者自行运行。实验使用自己的区域、模型和账单，真实方舟调用可能收费。仓库的自动验收只运行 loopback 模拟服务与合成凭据。请从最小输入和单产物开始，确认结果后再试多参考素材。

### 启动与建路由

1. 在工作区根目录运行 `pnpm --dir relaymux/web run build`。然后用现有的本地配置启动服务，例如 `go -C relaymux run ./cmd/server serve --addr 127.0.0.1:8080 --db-driver sqlite --db-dsn ./relaymux.local.db`。通过本地 Admin 登录。配置由网关可达的私有 S3/R2 媒体存储，确认上传、读取和签名路径可用。
2. 在方舟控制台开通所需模型，并记录当前区域可调用的模型 ID 或推理接入点 ID。在 Admin 的 Providers & Egress 中选择 **Volcengine Ark**，填写本区基础地址，例如 `https://ark.cn-beijing.volces.com/api/v3`。确认出站配置为 `{"path_mode":"prefix","version_prefix":"/api/v3"}`。方舟 Key 仅填入 Provider 的 API Key 字段。按环境配置直连或独立出站代理。
3. Chat 和 Embeddings 可以共用协议为 `openai_chat` 的 Provider。Responses 使用协议为 `openai_responses` 的 Provider，基础地址和出站配置相同。将公开模型别名映射到相应的上游 ID，按下表选择模态和插件。为每个模型配置明确的零售计量项与可用路由。
4. 创建带所需模型访问范围的 RelayMux 虚拟 API Key。下面的命令只向本地网关发送这把虚拟 Key。媒体样本需要是方舟可访问的已授权公网 HTTPS 直链，或使用示例中标明的 multipart 本地文件。

| 示例模型别名 | 模态 | Provider 协议或插件 | 计量项示例 |
| --- | --- | --- | --- |
| `ark-chat` | `llm` | `openai_chat` | `input_tokens`、`output_tokens` |
| `ark-responses` | `llm` | `openai_responses` | `input_tokens`、`output_tokens` |
| `ark-embedding` | `embedding` | `openai_chat` | `input_tokens` |
| `ark-image` | `image` | `volcengine-image` | `images` |
| `ark-video` | `video` | `volcengine-video` | `output_tokens`、`output_video_ms`，按报价选择 |
| `ark-audio` | `audio` | `volcengine-audio` | `audio_ms` |

### 文本与向量

以下命令适用于 Bash 或 Windows Git Bash，需要 `curl` 和 `jq`。将别名替换为上表中实际创建的模型。输入的虚拟 Key 只在当前终端会话中保留。

```bash
export GATEWAY_URL=http://127.0.0.1:8080
read -r -s -p 'RelayMux virtual API key: ' GATEWAY_API_KEY
printf '\n'
export GATEWAY_API_KEY

gateway() {
  curl --fail-with-body --silent --show-error \
    -H "Authorization: Bearer $GATEWAY_API_KEY" "$@"
}
gateway_json() {
  gateway -H 'Content-Type: application/json' "$@"
}

gateway_json "$GATEWAY_URL/v1/chat/completions" \
  -d '{"model":"ark-chat","messages":[{"role":"user","content":"Reply with OK."}]}'
gateway_json "$GATEWAY_URL/v1/responses" \
  -d '{"model":"ark-responses","input":"Reply with OK."}'
gateway_json "$GATEWAY_URL/v1/embeddings" \
  -d '{"model":"ark-embedding","input":["reset password","update email"]}'
```

已安装 OpenAI Python SDK 的环境可用同一份网关配置进行检查。向量响应应返回两个按输入顺序排列的向量。输出模型名应为 RelayMux 别名。 [方舟 Responses API](https://console.volcengine.com/ark/region%3Acn-beijing/docs/create-model-responses-api)

```python
import os
from openai import OpenAI

client = OpenAI(
    base_url=os.environ["GATEWAY_URL"] + "/v1",
    api_key=os.environ["GATEWAY_API_KEY"],
)
print(client.chat.completions.create(
    model="ark-chat", messages=[{"role": "user", "content": "Reply with OK."}],
).choices[0].message.content)
print(client.responses.create(model="ark-responses", input="Reply with OK.").output_text)
print([len(item.embedding) for item in client.embeddings.create(
    model="ark-embedding", input=["reset password", "update email"],
).data])
```

### Seedream 生图与改图

先提交一张 2K 图像。改图使用当前目录下的 `reference-1.png` 与 `reference-2.png`，也可只保留一个参考文件。选择模型支持的分辨率。 [方舟图片生成 API](https://docs.volcengine.com/docs/ark/image-generation-api)

```bash
gateway_json "$GATEWAY_URL/v1/images/generations" \
  -d '{"model":"ark-image","prompt":"A paper lantern on a clean desk","size":"2K"}' > ark-image.json
gateway "$GATEWAY_URL/v1/images/edits" \
  --form-string model=ark-image --form-string 'prompt=Blend both references into one illustration' \
  --form-string size=2K \
  -F 'image[]=@reference-1.png;type=image/png' \
  -F 'image[]=@reference-2.png;type=image/png' > ark-edit.json

download_hosted() {
  case "$1" in
    /v1/media/*) gateway "$GATEWAY_URL$1" -o "$2" ;;
    *) printf 'Expected a hosted media path\n' >&2; return 1 ;;
  esac
}
download_hosted "$(jq -er '.data[0].url' ark-image.json)" ark-image.png
download_hosted "$(jq -er '.data[0].url' ark-edit.json)" ark-edit.png
```

### Seedance 多参考视频

先将环境变量 `REF_IMAGE`、`REF_VIDEO`、`REF_AUDIO` 设置为本次验收的公网 HTTPS 素材。以下组合需要启用支持多模态参考的 Seedance 模型。验证首尾帧时另发一单，使用 `first_frame_url` 和 `last_frame_url` 代替 `reference_*`。 [方舟 Seedance 视频生成](https://docs.volcengine.com/docs/ark/video-generation-tutorial)

```bash
video_json=$(gateway_json "$GATEWAY_URL/v1/videos" -d "$(jq -n \
  --arg image "$REF_IMAGE" --arg video "$REF_VIDEO" --arg audio "$REF_AUDIO" \
  '{model:"ark-video",prompt:"A short camera movement",seconds:"5",size:"1280x720",
    reference_images:[$image],reference_videos:[$video],reference_audios:[$audio]}')")
video_id=$(jq -er '.id' <<<"$video_json")
gateway "$GATEWAY_URL/v1/videos/$video_id"
```

轮询上面的状态地址至 `completed`。如状态为 `failed`，检查网关任务详情与方舟区域、模型或素材权限。完成后执行以下命令。另建一条可取消的排队视频时，可以用 `DELETE /v1/videos/{id}` 验证上游确认取消与预扣释放。

```bash
gateway --head "$GATEWAY_URL/v1/videos/$video_id/content"
gateway "$GATEWAY_URL/v1/videos/$video_id/content" -o ark-video.mp4
```

### Seed Audio 1.5 原生异步音频

先验证文生音频。再按方舟能力选择单个任务类型，比如参考视频配音用 `reference_video`，分轨用 `separate_audio`，视频翻配用 `dubbing_video` 加 `dubbing_config.target_language`。每次请求按官方约束选择素材角色与附加输出。 [Seed Audio 1.5 文档](https://console.volcengine.com/ark/region%3Acn-beijing/docs/seed-audio-1-5)

```bash
audio_task=$(gateway_json "$GATEWAY_URL/v1/audio/generations" \
  -d '{"model":"ark-audio","content":[{"type":"text","text":"Gentle rain on a window"}],"output_format":"wav","audio_config":{"sample_rate":44100}}')
audio_id=$(jq -er '.id' <<<"$audio_task")
gateway "$GATEWAY_URL/v1/tasks/$audio_id" > ark-audio-task.json
jq '.status' ark-audio-task.json
```

每隔几秒重复查询，直到进入 `completed`、`failed` 或 `cancelled`。完成后下载所需产物，多个音轨可按数组索引逐一保存。比对任务用量返回的 `final_duration_ms` 或 `duration_ms` 与本地账单的毫秒计量。验收结束后执行 `unset GATEWAY_API_KEY`。

```bash
jq '.result.content | {audios, videos}' ark-audio-task.json
download_hosted "$(jq -er '.result.content.audios[0].url' ark-audio-task.json)" ark-audio.wav
```
