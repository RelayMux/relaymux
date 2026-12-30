# Modal & 开源模型生产实战知识库（Problem → OSS Recombination Playbook）

> **定位**：面向 RelayMux 实际生产环境的**问题驱动型**知识库。专门记录我们在部署和调优 Modal Serverless GPU 与开源多模态模型时遇到的真实故障、根因定位、**如何组合多个开源资产（官方基座 + 社区 LoRA / 工具脚本 / 运行时补丁）构建可上线方案**、真实 A/B 数据以及固化进代码的防回归守卫。
>
> **使用方式**：遇到生产异常或准备接入新开源模型 / LoRA 前，先用关键词（模型名、报错信息、`#tag`）检索下方索引表；每解决一个新问题，按文末模板追加一条 `KB-NNN`。

---

## 一、 快速检索索引（按症状 / 标签查找）

| ID | 生产现象 / 核心问题 | 涉及模型 / 平台 | 开源重组解法（一句话） | 检索标签 |
| :--- | :--- | :--- | :--- | :--- |
| [KB-001](#kb-001) | `YuE2-3B` 传 `instrumental=true` 仍大段唱歌或夹杂“HEY!”人声喊叫 | `m-a-p/YuE2-3B` + Modal L4 | 官方 Apache-2.0 `Vocal→Ins` ABC 转谱 + 社区 `stevensu` KTO LoRA（66.5 MiB）语义单阶段零 PEFT 原地注入 | `#yue2` `#instrumental` `#lora` `#abc` `#kto` `#vocal-leak` |
| [KB-002](#kb-002) | LoRA / 推理加速破坏 `GraphAR` CUDA Graph 或 Modal GPU Snapshot 恢复异常 | Modal GPU Snapshot + PyTorch `GraphAR` | 禁止 PEFT Wrapper，改用 CPU 备份 + 原地 FP32→BF16 注入 + 位级还原；`expandable_segments:False`；`_RUNTIME_ENV` 全量透传 | `#modal` `#gpu-snapshot` `#cuda-graph` `#peft` `#vram` `#decode-cpu` |
| [KB-003](#kb-003) | GPU 容器拉权重烧钱、中途失败删 Volume 重下、短超时误杀延迟计费 API、Volume 符号链接坑 | Modal CPU/GPU 双层架构 + Shared Volume | 纯 CPU 下载器（无 `torch` 用 `struct` 验 safetensors）+ GPU `HF_HUB_OFFLINE=1` + 两级清理 + `>=120s` 计费宽容窗口 + `SIGALRM` 熔断 | `#modal` `#billing` `#volume` `#symlink` `#offline` `#watchdog` |
| [KB-004](#kb-004) | 多开源模型依赖冲突（Torch / Transformers 版本打架）与 MP3 时长/削波失真 | `YuE2-3B` + `SheetSage2` + `MERT-v2` | 同 App 内拆独立 Modal Image 与 Worker 类；锁定上游 `revision` + `SHA-256`；PCM 解码帧数算 `duration_ms` + `ebur128` 测峰值 | `#sheetsage2` `#mert2` `#dependency-isolation` `#duration-ms` `#clipping` |
| [KB-005](#kb-005) | 网关 / Playground / 插件 / Worker 同义参数名撕裂导致传参静默失效 | RelayMux Gateway + Plugins + Workers | 网关同步 400 校验（拒冲突/非布尔）+ 插件双向别名规范化 + Worker 兜底兼容 + 契约测试锁死 | `#api-contract` `#instrumental` `#silent-drop` `#plugin` |

---

## 二、 实战案例库

<a id="kb-001"></a>
### KB-001：`YuE2-3B` 传 `instrumental=true` 仍生成唱词或人声喊叫

- **日期 / 状态**：2026-12-30 · 已验证并合入 `internal/compute/artifacts/modal/yue2_music/`（`art-modal-yue2-v1`）
- **标签**：`#yue2` `#instrumental` `#lora` `#abc` `#kto` `#vocal-leak`

#### 1. 生产症状
用户调用 `/v1/audio/music` 请求纯器乐音游 BGM（如国风木作、江南丝竹放克、Synthwave），即使在 Prompt 里反复强调 `"Purely instrumental, zero vocals, no singing"` 并传入 `instrumental: true`，`m-a-p/YuE2-3B` 仍在中后段大段开唱伪中文或英文男女声（基线实测 **3/3，100% 翻车**）。

#### 2. 根因拆解（双层叠加）
1. **模型与推理包层（主因）**：拆包审查 `yue2_infer==0.1.5` 后确认，`SongRequest` 没有任何原生 `instrumental` 开关，只把参数拼为 `[Tags]\n{style}\n[Lyrics]\n{lyrics}\n`。在默认 `cot="full"` 下，规划阶段（`plan()`）只要进入 `% verse` / `% chorus`，仍会在 `V: Vocal` 声部写出 66–144 个主旋律音符；随后的语义阶段（`generate_semantic()`）见 `V: Vocal` 有音符就强行开唱。
2. **底模声学惯性（次因）**：即使把 ABC 乐谱里 `V: Vocal` 全部清空，原版 `YuE2-3B` 在重节拍或过渡段仍习惯性蹦出人声喊叫（`"HEY!"`）或类人声滑音怪叫（实测 2/3 仍有非唱词人声泄漏）。
3. **网关参数层（放大因）**：详见 [KB-005](#kb-005)，Web 示例曾传 `is_instrumental` 而插件只读 `instrumental`。

#### 3. 开源方案重组（最终胜出：Arm 2）
不重训底模、不引入重型微调框架，而是把 **2 个轻量级开源组件 + 1 段运行时热切补丁** 组合成纯器乐专用管线（仅在 `instrumental=true` 时触发，普通人声歌曲零改动）：
1. **结构层治本（Apache-2.0 语义）**：复用官方 `multimodal-art-projection/YuE` instrumental skill 的确定性 `Vocal -> Ins` ABC 转换思路（自研零依赖标准库版 `convert_abc_vocal_to_ins()`，见 [06_instrumental_pipeline.py](../internal/compute/artifacts/modal/yue2_music/06_instrumental_pipeline.py)）：
   - 规划阶段改用按时长自适应的纯段落标签（`<=35s`: `[Intro]/[Chorus]/[Outro]`，`<=75s`: 四段，`>75s`: 六段），避免 `lyrics="[Instrumental]"` 引发 ABC 失控截断；
   - `plan()` 完成后，将 `V: Vocal` 所有音符无损迁移合并进 `V: Ins`（重叠区间以原主旋律优先），保留 `V: Vocal` 中的和弦标注、拍号、调号与 BPM，并回读验证 `vocal_notes == 0`。
2. **声学层兜底（社区 KTO LoRA）**：叠加社区口碑最佳的 `stevensu/YuE2-3B-instrumental-kto-lora`（`adapter.safetensors`，`66.5 MiB`，Rank 16 / `alpha=32` / `scale=2.0`，FP32，SHA-256 锁定 `27643e2bc397a84eb6549eeddea3e704632b10ad02b248e951d0510ad39a829e`），**仅在 `generate_semantic()` 阶段生效**。
3. **运行时零开销挂载**：采用 CPU 备份 + 原地 `nn.Linear` FP32→BF16 权重叠加 + `finally` 位级还原（见 [KB-002](#kb-002)），NAR Flow Matching 与 48kHz VAE 解码全程跑在未污染的原版权重上。

#### 4. 真实 Modal L4 4×3 A/B 实测证据（12 首 × 60s，总成本 ~$0.265）

| 对照组 | 人声 / 喊叫泄漏 | 单首均值耗时（含 Plan） | 峰值 / 响度（dBTP / LUFS） | 听测结论与淘汰理由 |
| :--- | :---: | :---: | :---: | :--- |
| **Arm 0：线上基线** | **3/3 唱词翻车** | `72.9s` | `-0.2 ~ +0.7` / `-14.1 ~ -12.7` | 3 题全部 `abc_v=66~144`，中后段大段男女声开唱 |
| **Arm 1：仅官方 `Vocal→Ins` 转谱** | **2/3 残留喊叫/怪叫** | `~65.0s` | `-0.4 ~ +0.6` / `-14.6 ~ -12.3` | 消除唱词，但 P1 连续 4 次人声“HEY!”，P3 `0:07.5` 类人声滑音尖叫 |
| **Arm 2：官方转谱 + `stevensu` KTO LoRA（采纳）** | **0/3（彻底纯净）** | `~68.5s`（切权 `0.73–1.35s`） | **`-0.5 ~ +0.5`** / `-14.0 ~ -13.4` | 与 Arm 1 同谱同种子对照，彻底消除所有喊叫与怪叫，音色饱满、风格保真、无削波 |
| **Arm 3：`Mothersuperior` CoT-full LoRA（淘汰）** | 0/3 | `83.4s`（`+15s`） | **`+0.8 ~ +0.9` 全员削波** / `-13.0 ~ -10.8` | Rank 64（133 MiB）需双阶段挂载；**ABC 严重失控**（P2 膨胀至 68 小节/156.9s 且前奏空拖 17s，P3 撞 2048 token 截断退化为重复 EDM 循环） |

#### 5. 合规与防坑备忘
- **授权边界**：`multimodal-art-projection/YuE` 推理与工具代码为 **Apache 2.0**；`stevensu/YuE2-3B-instrumental-kto-lora` 继承基座 `m-a-p/YuE2-3B` 的 **CC BY-NC 4.0** 体系（企业商用需确认对应授权，切勿在白标客户响应体中暴露社区作者名或上游仓库名）。
- **优雅降级**：若旧部署先升级 Worker 代码尚未重跑 `download_weights`，`load_instrumental_lora_cpu()` 缺失权重时只打告警不阻断启动，自动降级为 `score_transfer`（仍保留 ABC 转谱能力）。
- **回归测试锁定**：`internal/compute/m8_pins_test.go::TestYuE2InstrumentalArm2Artifact` + `scripts/compute/check-modal-artifacts.py`（验证同谱转换、纯 Python safetensors 计数及 `plan → lora_enter → semantic → lora_exit → nar → vae` 调用顺序）。

---

<a id="kb-002"></a>
### KB-002：LoRA 热挂载与 `GraphAR` CUDA Graph / Modal GPU Snapshot 兼容性

- **日期 / 状态**：2026-12-30 · 已验证并封装为通用模式
- **标签**：`#modal` `#gpu-snapshot` `#cuda-graph` `#peft` `#vram` `#decode-cpu`

#### 1. 生产踩坑现象
1. **PEFT 直接崩溃**：使用 `peft.LoraModel` 包装 `YuE2ForCausalLM` 后，`GraphAR`（`yue2/cuda_graph.py`）启动即报 `ValueError: GraphAR only supports unquantized standard AR Linear layers`。
2. **`pipe.decode()` 静默把模型搬回 CPU**：连续处理多首任务时，上一首结尾 `pipe.decode(latents)` 会执行 `self._model.to("cpu")` 腾显存给 VAE；若下一首在 `pipe._load_model()` 之前就读 `model.model.layers[i]` 注入 LoRA，权重还在 CPU 上导致矩阵乘极慢甚至设备不匹配报错。
3. **在 GPU 上保留原权重副本存在 OOM 风险**：3B 模型 196 个 AR Linear 的 BF16 原权重约占 `~5.0 GiB`；若 GPU 上同时留一份原权重 + 一份合并后权重，24 GiB 卡（扣除 PyTorch 2 GiB Reserve）容易触顶。
4. **GPU Snapshot（`cuCheckpoint`）约束**：开启 `enable_memory_snapshot=True` + `experimental_options={"enable_gpu_snapshot": True}` 时，若 `PYTORCH_CUDA_ALLOC_CONF` 设为 `expandable_segments:True` 会导致快照失败；此外远端容器重新导入模块时，未写入 `_RUNTIME_ENV` 的环境变量会回退默认值，导致快照或隔离 Volume 静默失效。

#### 2. 标准解法（可复用于任意支持 CUDA Graph 的 BF16 LLM/音频 AR 模型）
1. **零 PEFT 原地注入 + CPU 备份**：
   - 容器 `@modal.enter(snap=True)` 阶段仅把 LoRA `A/B` 权重加载进 **CPU RAM**（66 MiB，**0 额外 VRAM**，随内存快照一起保存，冷启动零重读）；
   - 推理前先 `model = self.pipe._load_model()` 确保权重在 CUDA；
   - 逐层拷贝原权重到 CPU 备份 → 在 GPU 上按 FP32 计算 `delta = (B @ A) * scale` → 原地 `linear.weight.data.copy_((w.float() + delta).to(dtype))` → `finally` 逐层 `copy_` 回原权重（**位级完全一致**，0 额外显存，每次 `GraphAR` 独立捕获/关闭，50 tok/s 速度零损耗）。
2. **显存分配器固定**：开启 GPU Snapshot 时强制 `PYTORCH_CUDA_ALLOC_CONF="expandable_segments:False"`。
3. **远端环境变量显式透传**：`_RUNTIME_ENV` 必须显式透传 `RELAYMUX_APP_NAME`、`RELAYMUX_SHARED_VOLUME`、`RELAYMUX_GPU_SNAPSHOT` 及功能开关，避免远端重导入漂移（参考 `sheetsage2` 提交 `dfd6424`）。

---

<a id="kb-003"></a>
### KB-003：Modal 双层容器（CPU/GPU 隔离）、计费防爆与 Volume 路径陷阱

- **日期 / 状态**：2026-12-30 · 已固化为工作区常驻规则（`.agents/rules/cloud-compute-testing.md`）
- **标签**：`#modal` `#billing` `#volume` `#symlink` `#offline` `#watchdog`

#### 1. 生产踩坑现象
1. **CPU 镜像缺少 `torch` 导致 `safetensors.safe_open(..., framework="pt")` 报错**：纯 CPU 下载容器为求轻快（镜像构建 2.6s）不装 2.5 GiB 的 `torch`，调用 `safe_open(framework="pt")` 直接抛出 `ModuleNotFoundError: No module named 'torch'`。
2. **Modal Volume 挂载点是符号链接**：容器内 `/models/xxx` 执行 `Path(...).resolve()` 后会解析成 `/__modal/volumes/vo-xxxx/xxx`，严格前缀校验 `startswith("/models/...")` 会误报拒绝；且删除 Volume 临时目录其实无需起容器，可直接走 CLI。
3. **容器只读挂载 / UID 权限差异**：`modal volume get` 在非 root 容器里落盘文件归属 `65532:65532`，宿主机普通用户 `rm -rf` 报 `Permission denied`。
4. **误设短超时砍死延迟计费 API**：非 Team Modal 账号没有按秒实时费率 API（`billing summary` 为延迟汇总），若给远程计费轮询硬编码 18s–25s 超时，一次网络抖动就会误杀正在运行的昂贵 GPU 任务。

#### 2. 标准解法
1. **纯 CPU 下载 + GPU 严格离线**：
   - 下载器固定 `gpu=None`，启用 `HF_HUB_ENABLE_HF_TRANSFER=1`，校验 safetensors 用 5 行标准库 `struct.unpack("<Q", f.read(8))` + `json.loads(...)` 解析头部键数，**绝不为校验引入 `torch`**；
   - GPU 容器强制 `HF_HUB_OFFLINE=1`、`TRANSFORMERS_OFFLINE=1`，启动前 `assert_weights_prepopulated()`。
2. **精准加成计费与本地熔断**：
   - Modal 容器真实每秒成本 = `gpu_rate + cpu_cores * 0.0000131 + memory_gib * 0.00000222`（L4 4c/24G = `$0.00031168/s`）；
   - 按本地单调时钟 + 动态 `SIGALRM` 熔断（如 `ceil(dur * 1.8 + 90)`）+ 15s `flush=True` 心跳兜底；远程延迟计费查询允许 `>=120s` 退避重试。
3. **两级清理原则（严防烧钱与重复拉几 GB 权重）**：
   - **中途失败 / 重试**：第一时间停删所有按秒计费算力（确认 `active_tasks == 0` / `$0/hr`），**保留**已下好权重的 Volume 与已推镜像直接复用；
   - **全部结束**：用 `modal volume rm -r <vol> /<tmp-prefix>` 零容器清理临时目录，并独立执行 `modal app list --json` 与 `modal volume ls` 核验零残留。

---

<a id="kb-004"></a>
### KB-004：多开源模型依赖冲突隔离与音频真实时长 / 削波治理

- **日期 / 状态**：2026-12-28 · 已落盘 `yue2_music` 与 `sheetsage2`
- **标签**：`#sheetsage2` `#mert2` `#dependency-isolation` `#duration-ms` `#clipping`

#### 1. 生产踩坑现象
1. **依赖版本互斥**：`YuE2-3B` 强锁 `torch==2.10.0` + `transformers==4.57.6`，而配套转谱模型 `SheetSage2` / `MERT-v2-FullSong` 依赖 `torch==2.8.0` + `transformers==4.45.2` + `numpy==1.24.3`，无法装进同一个 Python 环境。
2. **上游 `main` 漂移**：`SheetSage2` 动态加载 `MERT-v2-FullSong`，不锁 commit revision 与 SHA-256 时上游更新会导致离线加载失败或数值漂移。
3. **MP3 容器头 `duration` 不准 & 响度削波**：VBR/编码器延迟会导致 `ffprobe format.duration` 与实际可播放时长偏差，直接按容器头结算按秒费用会产生账单争议；部分 LoRA（如实测的 Arm 3）容易输出 `+0.8 ~ +0.9 dBTP` 全曲削波音频。

#### 2. 标准解法
1. **镜像与 Worker 物理隔离**：在同一 Modal App（或独立 App `art-modal-sheetsage2-v1`）中分别定义 `gpu_image` 与 `score_gpu_image`，通过 Modal RPC 串行编排（先 `SheetSage2Worker.transcribe_reference` 出 ABC，再 `YuE2MusicWorker.generate_music_job` 生成音频），绝不在单个 GPU 容器里嵌套两套 Torch 环境。
2. **版本与哈希双锁定**：对所有外部权重（`MERT-v2-FullSong`、`stevensu` LoRA 等）固定 `revision` + `SHA-256` 校验，下载写入 `.tmp` 后 `os.replace()` 原子替换再 `weights_vol.commit()`。
3. **解码级真实时长与响度审计**：
   - 使用 `ffmpeg -f s16le pipe:1` 完整解码统计 `decoded_frames / sample_rate` 计算真实 `duration_ms`；
   - 使用 `ffmpeg -af ebur128=peak=true` 记录 `true_peak_dbtp` 与 `integrated_lufs`，A/B 选型时把 `> 0.5 dBTP` 持续削波作为一票降权项。

---

<a id="kb-005"></a>
### KB-005：多模态网关 ↔ 插件 ↔ Worker 同义参数名漂移（静默吞参）

- **日期 / 状态**：2026-12-30 · 已修复（提交 `1d9df25` + Worker 侧同步兼容）
- **标签**：`#api-contract` `#instrumental` `#silent-drop` `#plugin`

#### 1. 生产踩坑现象
前端 Playground 与文档示例发送 `is_instrumental: true`（部分客户端传 `duration_seconds` / `response_format`），但 `managed-music`、`ace-step-music` 与 Modal Worker 仅读取 `instrumental` / `duration` / `audio_format`，导致参数被静默丢弃、请求返回 200/202 却产出了带人声或错误时长的音频。

#### 2. 标准解法（三层契约防御）
1. **网关入口同步强校验**：`internal/api/multimodal_handlers.go` 对 `instrumental` / `is_instrumental` 做类型校验（拒非布尔）与冲突校验（两者同时传且值相反直接同步返回 `400`），避免把脏请求送进异步队列白烧 GPU。
2. **插件层双向规范化**：所有音乐插件（`managed.js`、`managed-music`、`ace-step-music`、`minimax-audio`）统一透传并兼容 `instrumental`/`is_instrumental`、`duration`/`seconds`/`duration_seconds`、`audio_format`/`response_format`。
3. **Worker 与契约测试兜底**：Worker 的 `normalize_music_spec` 同样兼容别名并拒冲突；通过 Go 单元测试 + `web/scripts/test-model-examples.mjs` + `scripts/compute/check-modal-artifacts.py` 锁死端到端契约。

---

## 三、 开源模型能力缺陷处理 SOP（下次遇坑照此执行）

当生产开源模型出现能力短板（如控制失效、画质/音质缺陷、风格跑偏）时，按以下 5 步走，**避免盲目重训或靠玄学改 Prompt 硬扛**：

1. **四层定责（10 分钟内）**：按「调用方入参 → 网关/插件转发 → Worker 预处理 → 上游推理包源码（直接拆 wheel/源码看真实 prompt 拼装）」逐层排除，确认根因到底在哪一层。
2. **扫描社区生态资产**：同时检索 ① 官方仓库 `skills/` / `scripts/` / `issues` 里的确定性前后处理工具；② HuggingFace 近 6 个月内按 `likes / downloads / lastModified` 排序的轻量 Adapter（LoRA / ControlNet / 偏好对齐 KTO/DPO 权重），**优先通过 HTTP Range 读 safetensors 头部确认 rank、dtype、key 命名与基础模型兼容性**，避免盲目全量下载。
3. **设计隔离可控的同条件 A/B 实验**：
   - 控制变量（同一组真实生产 Prompt + 同一批种子 + 基线 vs 单组件 vs 组合方案）；
   - 先验硬件/运行时约束（CUDA Graph、GPU Snapshot、VRAM 峰值、CPU 下载器依赖）；
   - 在隔离临时 Modal App + 临时 Volume 前缀下跑完，遵循两级清理规则（成本压到 `< $0.5`）。
4. **全量实测验收（不只看指标，必须亲听 / 亲看）**：除了延迟、显存、截断率、True Peak/LUFS 等硬指标，**每一条样本必须人工实听/实看**（本次 Arm 1 虽无唱词但漏出 4 次“HEY!”、Arm 3 虽无人声但旋律退化为重复循环，都是纯指标看不出来的）。
5. **最小侵入集成 + 固化本知识库**：
   - 优先单阶段原地注入、零新增重依赖、不影响原有镜像缓存与非目标路径；
   - 补齐离线单测 + SHA-256 锁，并把新案例按下方模板追加到本文件。

---

## 四、 新增案例模板（复制追加即可）

```markdown
<a id="kb-NNN"></a>
### KB-NNN：<一句话描述生产问题>

- **日期 / 状态**：YYYY-MM-DD · 调研中 / 已验证 / 已上线（附代码路径或提交号）
- **标签**：`#model` `#modal` `#symptom`

#### 1. 生产症状
...

#### 2. 根因拆解
...

#### 3. 开源方案重组
- **组件 1**（来源 / 协议 / 作用）：...
- **组件 2**（来源 / 协议 / 哈希）：...
- **运行时粘合方式**：...

#### 4. 实测 A/B 对比与淘汰原因
| 方案 | 核心质量指标 | 耗时 / 显存 | 结论 / 淘汰原因 |
| :--- | :--- | :--- | :--- |

#### 5. 防坑备忘与回归守卫
...
```
