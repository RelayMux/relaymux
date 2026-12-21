# M10.1 · 多模态按秒/按张零售定价、规格分档与跨计量毛利守卫

**状态：实施验收中 · 基线：`main@7c71190` · 零 DDL 迁移（Zero-Migration）**

本增量里程碑补齐 M10 实测中暴露的两类多模态商业定价缺口，全程遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) L0–L5 DAG、`<= 600 LOC` 棘轮、Clean-Room 版权红线、Arco Design Pro 视觉规范与双轨协议宪法。

---

## 1. 背景与原则

1. **同单位原生计费保持一等公民**：当上游供应商按秒（视频/音频）、按张（图像）、按千字符（TTS）或按次结算时，零售与采购均原生同单位直算，绝不强制转换为 Token。
2. **跨单位桥接按需共存**：当部分供应商（如火山 Seedance、Gemini 原生生图）按 `output_tokens` 结算，而对外希望按秒或按张（并按分辨率/尺寸分档）销售时，允许在同一模型下并存原生按秒/按张路由与按 Token 跨单位路由，并互为故障转移或加权分流。
3. **保守上限仅用于毛利守卫，不截断真实成本**：新增 `Item.MaxPerUnit`（`max_per_unit`）作为“每 1 零售基准单位的供应商保守用量上限”，仅参与 `Guard` 与毛利摘要估算；真实结算 `Cost()` 始终按上游实际返回 Token 精确记账。

---

## 2. 后端改动（`L3 pricing` / `L4 multimodal` / `L5 api` / `plugins`）

- **`internal/pricing/book.go` & `specs.go`**：
  - `Item` 新增可选非负字段 `MaxPerUnit int64`（`json:"max_per_unit,omitempty"`）。
  - `ExtractRequestOptions` 新增 `"image_size"`，支持 `1K / 2K / 4K` 图像规格分档匹配。
  - 导出 `GuardSpecs(retail, cost Book)` 统一枚举规格分支。
- **`internal/pricing/procurement.go`**：
  - 新增 `(p Purchase) CrossMeterBound(retail Book)` 并将 `guardFlat` 从仅支持 `calls` 扩展至 `calls` / `output_video_ms` / `input_video_ms` / `images` / `audio_ms` / `characters`。
  - 同计量路由直接走原 `guardTiers` 路径；跨计量路由按 1 零售基准单位（不受零售 `min`/`step` 虚增）结合 `max_per_unit`（兼容旧 `calls` 的 `max`）校验毛利下限。
- **`internal/api/admin_model_margin.go`**：
  - `summarizeModelMargin` 遍历 `GuardSpecs` 的全部规格档位并使用 `CrossMeterBound`，使 `min_margin_bps` / `max_margin_bps` 精确反映最差档位毛利。
  - `primaryRouteCost` 支持规格范围摘要（如 `¥0.15–¥0.65 / s`）与等单价跨计量摘要（如 `¥15.00 / 1M out`）。
- **`internal/multimodal/service.go`**：`estimateMultimodalHold` 读取 `duration` 时兼容 OpenAI 标准的 `seconds` 参数。
- **`plugins/gemini-image/plugin.js`**：在 `:generateContent` 路径提取 `usageMetadata` 中的 `promptTokenCount` / `candidatesTokenCount`（回退 `totalTokenCount`）与 `images` 一并回传；`:predict`（Imagen）保持完全向后兼容。

---

## 3. 前端改动（`web/src/apps/admin/` + `web/src/lib/retail-spec.ts`）

- **模型零售表单纯表单化（`retailSpecForm.ts` + `ModelFormPanel.tsx`）**：
  - 按模态自适应计费模式：视频提供「按秒计费 / 按次 / 高级 JSON」，图像提供「按张计费 / 按次 / 高级 JSON」，音频提供「按秒 / 按千字符 / 按次 / 高级 JSON」，向量自动隐藏无效输出/缓存输入。
  - 支持一键开启「按分辨率 / 画质分档定价」（`480p/720p/1080p`、`1K/2K/4K`、`standard/hd` 预设与自由增删行），底层生成标准 `Book.Specs` + `When` JSON，高级原始 JSON 默认折叠且保护自定义结构。
- **路由采购成本跨单位与分档支持（`costSpecForm.ts` + `RouteFormPanel.tsx`）**：
  - 视频/图像/音频路由同时支持「按量计费（原生按秒/按张/按次）」与「按 Token 计费（跨单位换算）」，后者提供 `max_per_unit` 输入与可选参考上限预设按钮。
  - 当零售模型含单维度规格分档时，路由表单自动呈现逐档单价（原生）或逐档保守上限（跨单位 Token），底部实时毛利预览展示最差档位毛利率。
- **三端可读展示与模拟器（`modelCatalogColumns.tsx`、`web/src/lib/retail-spec.ts`、`PriceSimulatorPanel.tsx`）**：
  - 模型主列表直接显示 `¥0.50 / 秒`、`¥0.30 / 张`、`¥0.25–¥0.95 / 秒（3 档）`（悬停查看逐档明细）；门户与文档站 `parseRetailSpec` 同样输出带规格前缀的可读单位；价格模拟器按模态提供视频秒数、图片张数、音频秒数与字符数输入。
