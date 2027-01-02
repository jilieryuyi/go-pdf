### Resolver caller-owned parser-allocation leases

`ObjectResolver.ResolveWithLease` and
`ObjectResolver.ResolveContextWithLease` return an idempotent release
function alongside each successful object. The handle owns an independent
reference to parser-allocation accounting; it is not a cache pin and does not
extend the cache entry's byte-budget reservation.

A cache entry owns one parser-allocation reference while retained. A cache hit
acquires the caller reference while holding the resolver state mutex. An
in-flight waiter registers an individual claim before publication; publication
creates that waiter's reference only if the claim has not been abandoned.
The producer receives its own reference at publication. Cancellation and
failed publication relinquish outstanding claims, while eviction and
`Close` release only cache ownership. Therefore a caller lease remains valid
after eviction or resolver shutdown and releases the final parser allocation
only after the last owner is done.

Uncached results transfer parser-allocation ownership directly to the caller
when a leased API is used. The legacy `Resolve` and `ResolveContext`
methods retain their existing signatures and do not expose a caller release
handle; callers that need parser-allocation accounting to remain active after
cache eviction or `Close` must use the leased variants. Successful leased
calls return a non-nil release function even when no parser-allocation
reservation was configured.

The external `ReserveCachedBytes` reservation has a separate lifetime: it
belongs only to a retained cache entry and is released on eviction or
`Close`, regardless of outstanding caller parser leases. Parser-allocation
release callbacks and cache reservation callbacks run outside resolver locks.
Release handles are safe to invoke more than once.

### Inline-image scan budget accounting

The mandatory whitespace separator immediately following the inline-image `ID` operator is consumed before scanning begins and is not charged against the bounded payload/`EI` search allowance. Optional leading whitespace accepted for ASCIIHex/ASCII85 encoded payloads is scanned within that allowance. This keeps exact `MaxInlineImageBytes` payloads valid with LF, CR, or CRLF after `ID` and before `EI` while retaining a finite bound on skipped encoded-payload whitespace.

### Inline-image token range validation

The Lexer validates caller-supplied inline-image ID tokens using ordered range
checks and subtraction before slicing source bytes. The complete token range
must match the current lexer position and the original source bytes; reversed,
out-of-range, stale, or mismatched tokens are rejected without consuming image
data. This avoids signed integer overflow in offset-plus-length validation.

### Inline-image ID token budget

The inline-image dictionary fast path recognizes the `ID` operator directly from the source, but it must enforce the same `MaxTokenBytes` limit as ordinary lexical tokens before returning the token. Specialized scanning paths do not bypass lexical resource ceilings.

### Lexer token-byte budget

Every lexical token, including the two-byte dictionary delimiters `<<` and `>>`, is checked against the configured `MaxTokenBytes` ceiling. Exact-boundary tokens are accepted; a token whose source representation exceeds the ceiling is rejected before it is returned to the parser.

### Nested image-mask decoded-buffer budget and cancellation leases

Parent image samples remain leased while `/SMask` or explicit `/Mask` samples are decoded and composited. The mask sample reservation must fit in the remaining document-wide `decoded_bytes` budget; both leases are released on success, budget rejection, malformed metadata, and cancellation. A cancellation that races with successful mask decoding must release the newly acquired lease before returning.


### Soft-mask unsupported-feature error classification

A valid but unimplemented `/SMask` filter and a `/SMask /Matte` color space without a supported restoration path are reported as `ErrUnsupported`. The parent image decoder preserves that classification through the soft-mask application boundary. Invalid soft-mask structure and malformed sample data remain `ErrMalformedPDF`, while decoded-byte budget exhaustion remains `ErrResourceLimit`.


### Indexed image palette error classification

Indexed image lookup streams classify recognized-but-unimplemented base color spaces and lookup filters as `ErrUnsupported`. Invalid Indexed metadata and malformed lookup data remain `ErrMalformedPDF`, while decoded-byte budget exhaustion remains `ErrResourceLimit`. The image color-space wrapper preserves these specific classifications and context cancellation rather than flattening every lookup failure into malformed input.


### Render tile coordinate preflight

The `RenderTiles` API validates every supplied tile's positive dimensions, nonnegative
target-space origin, representable X/Y end coordinates, and bounded pixel-buffer
size before starting worker goroutines. This keeps the generic worker API aligned
with `Tile`'s documented zero-based target offsets and ensures malformed external
tile plans cannot reach callbacks or overflow downstream coordinate arithmetic.


### Randomized scan-bound regression

A deterministic fixed-seed regression exercises 500 finite invertible affine transforms with varied image dimensions, tile positions, and tile sizes. For every tile pixel whose inverse-transformed center falls inside the source image, the test asserts that the conservative target-space scan rectangle includes that pixel. This supplements named rotation, shear, reflection, and scaling cases with repeatable combinations of affine parameters.

### Conservative scan-bound verification

The image scan envelope is regression-checked against direct inverse sampling for fractional scaling and translation, rotation, shear, reflection, negative scaling, and combined affine transforms. The test asserts that every tile pixel whose inverse sample lies inside the image is included in the bounded scan range. Non-finite transformed corners are rejected before raster writes. A benchmark covers a small image placed inside a larger tile to make the avoided full-tile scan cost observable.

### Image raster scan bounds

Before scanning a tile, the image rasterizer transforms the four image-edge corners and computes a conservative target-space axis-aligned envelope. It intersects that envelope with the tile's pixel-center domain and scans only the resulting tile-local range, expanded by one pixel to avoid excluding boundary samples due to floating-point rounding. The inverse image transform remains the authoritative per-sample coverage test, so the envelope is safe for rotated and sheared images. A disjoint envelope returns without modifying the destination tile.

### Incremental affine image sampling

The image rasterizer initializes inverse image and inverse clip coordinates at the first target pixel center. Within a row it advances each coordinate by the inverse matrix's x-column; between rows it advances the row origin by the y-column. This removes per-pixel target-point construction and repeated affine matrix transforms while retaining pixel-center nearest-neighbor sampling and the independent intersection test for each active clip. A transformed-clip regression covers both horizontal and vertical stepping.

### Clipped image rasterization working set

Image rasterization converts each command's immutable clip contours into polygon views and resolves the corresponding fill rule once before scanning the tile. The per-pixel loop reuses those prepared views for every sample, avoiding temporary contour-slice allocations proportional to tile pixel count. Each clip region is still tested independently, preserving intersection semantics and each region's even-odd or nonzero fill rule.

### Explicit image-mask lease and cancellation safety

The decoded stencil-mask sample buffer holds a `decoded_bytes` lease only for the duration of the mask application. The lease is released on successful application and on later validation failures (including invalid `/Decode` arrays). Wrapped context cancellation/deadline errors are preserved rather than being reclassified as malformed PDF input.

### Explicit image-mask error classification

Referenced stencil-mask validation failures (including mismatched dimensions and invalid `/Decode` arrays) are surfaced as `ErrMalformedPDF`. Resource exhaustion remains `ErrResourceLimit`, unsupported codecs remain `ErrUnsupported`, and context cancellation is propagated without being reclassified. The helper enforces this contract itself so alternate call paths cannot leak untyped validation errors.

### Explicit stencil-mask stream filters and budgets

Referenced one-bit `/Mask` image streams use the same supported content-filter pipeline as ordinary image streams. Encoded mask bytes are checked against `ImageXObjectOptions.MaxEncodedBytes`, and decoded sample storage is held under the document's `decoded_bytes` budget lease until alpha compositing completes. A mask that exceeds either bound must fail with a resource-limit error rather than bypassing the parent image's limits.

### Explicit image-mask /Decode validation

A referenced stencil image mask accepts only the PDF-defined `/Decode [0 1]` and `/Decode [1 0]` polarity arrays. Other finite ranges, repeated endpoints, and arrays of the wrong length are malformed rather than being silently clamped into partial coverage.

### Explicit image-mask streams

An image XObject /Mask may reference a one-bit image mask (/ImageMask true). The decoder validates its dimensions against the parent image, decodes it through the bounded image-filter pipeline, and multiplies its paint coverage into the parent's alpha channel. With default /Decode [0 1], sample 0 paints (opaque) and sample 1 does not paint (transparent); an inverted decode array reverses that polarity. An indirect /SMask retains precedence and prevents traversal of the lower-priority /Mask.

# go-pdf 工程架构与实现状态

路径解释器对路径段中间缓冲区及 Dash 状态副本执行预算检查；未绘制路径、曲线、矩形展开和隐式闭合段均受同一几何上限约束。


路径解释器对初始裁剪副本、绘制结果路径副本、累计裁剪快照和活动裁剪副本统一执行保留几何预算检查，避免仅限制裁剪快照而遗漏绘制路径的累计内存。


路径解释器在生成每个 `PathPaint` 前，先检查已保留绘制结果的裁剪快照几何总量；累计快照超过统一几何预算时，在深拷贝之前返回资源限制错误。


图形状态 q/Q 保存与恢复只复制裁剪区域描述切片，不深拷贝不可变的路径段缓冲区；新增裁剪区域使用 append 追加，恢复时直接接管保存的切片，避免重复几何分配。\n\n
本文记录当前架构约束及已落地实现。完整能力路线见
[DEVELOPMENT_PLAN.md](DEVELOPMENT_PLAN.md)。

> **状态说明：** 本文中按批次记录的早期 Phase 1 小节是实现历史，部分段落中的
> “尚未实现”描述仅反映当时状态。判断当前能力时，以文末较新的实现边界说明和
> README.md 为准；不要将历史里程碑误读为当前状态。

## 目标分层

```
Public API (package pdf)
        |
Operations / Document Services
        |
Document Model ---- Geometry ---- DisplayList
        |                            |
Syntax / Object Model          Render Backends
        |
Foundation: IO, Limits, Errors, Diagnostics
```

依赖只能由上层指向下层。Syntax 不得依赖渲染；渲染后端不得直接修改 PDF 对象；编辑通过对象模型和事务提交变更。

## 当前已落地的能力
- Image XObject 支持 PDF 色键 `/Mask` 数组：按原始打包样本值（应用 `/Decode` 变换前）逐像素匹配所有分量区间，并原位将匹配像素 Alpha 设为 0；支持 1/2/4/8/16 位样本及间接数组引用，验证范围长度、整数边界和顺序。`/Mask` 也可引用一位 `/ImageMask true` stencil 图像流：验证子类型、位深、尺寸、过滤器、样本长度及 `/Decode [0 1]` / `[1 0]` 极性，并在父图像 Alpha 通道中合成遮罩覆盖率。编码输入受 `MaxEncodedBytes` 限制，解码样本持有文档 `decoded_bytes` lease 直至合成完成；取消和后续校验失败均释放 lease。有效 `/SMask` 优先于 `/Mask`，不会遍历低优先级遮罩。畸形维度或极性返回 `ErrMalformedPDF`，预算超限返回 `ErrResourceLimit`，不支持的过滤器返回 `ErrUnsupported`。
- Image XObject 支持受限的 `/SMask` 灰度 Alpha 遮罩：解析间接图像流引用，要求遮罩与主图尺寸一致、色彩空间为 DeviceGray、位深为 8 或 16；应用遮罩 `/Decode` 映射后写入目标 RGBA Alpha 通道。遮罩解码复用解码字节预算、编码输入限制、引用深度/节点限制和取消检查。对于父图像为 DeviceGray、DeviceRGB 或 DeviceCMYK 的非空 `/Matte`，使用父图像原始打包样本和 `/Decode` 映射，在色彩转换与 8 位量化前按 `C = M + (C' - M) / α` 恢复颜色分量；Alpha 为零时将不可见 RGB 确定为黑色并避免除零。父图像同时存在 `/Mask` 色键与有效 `/SMask` 时，按规范由 `/SMask` 覆盖 `/Mask`，不先应用色键 Alpha。仍拒绝嵌套 `/Mask` 或 `/SMask`、`/ImageMask true` 及非灰度/不同尺寸软遮罩；Indexed 等非设备色彩空间的 Matte 暂不支持。
- Image XObject 的 Indexed 色彩空间支持间接 Lookup Stream：先由有界引用解析器解析流对象，再按 `/hival` 与基础色彩空间计算精确调色板长度，使用过滤器解码预算限制输出并拒绝长度不匹配；调色板规范化后复用统一像素转换路径。
- Combined DisplayList 的活动裁剪几何与保留快照分别受段数上限约束：活动几何限制当前裁剪栈大小；`q` 栈快照和命令快照按实际深拷贝生命周期共用保留副本预算，`Q` 恢复后释放对应栈快照额度。所有预算增量均在复制前使用减法边界检查，避免整数溢出。
- Form 路径裁剪状态追踪器将活动裁剪几何、q/Q 保存快照和已返回的命令快照分开计费，但在每次克隆前统一检查峰值同时存活量。 重放时，偏移严格早于 q/Q 操作的裁剪路径会先更新活动状态；快照边界前已完成的裁剪路径即使后面没有图形状态操作也会纳入快照；相同偏移仍按操作边界在 q/Q 之后处理。 构造追踪器时也会在深拷贝初始裁剪区域前校验其聚合段数不超过 65,536；超限输入直接返回资源限制错误。 递归构造初始裁剪集合时只组合区域描述，不提前复制段缓冲区；追踪器先校验聚合预算，再执行唯一的受控深拷贝。 Form 路径解释器同样在克隆基线图形状态前校验继承裁剪段与当前 BBox 的总量，避免超限输入先触发大规模复制。
- 递归 Form 路径 DisplayList 按路径逐个展平，并在分配下一条路径前检查跨 Form 的剩余几何额度；命令转移到最终列表后立即清空临时列表槽位，避免临时列表继续持有第二份引用。
- Form 图像、路径和文本递归遍历统一使用减法式 decoded-byte 预算累加；每个构建器传入自身操作名，负计数、超限和 int64 加法溢出均在更新累计值前拒绝。初始活动几何不再误计为保留副本；Q 将保存快照转移回活动状态时释放其保留额度，并丢弃旧活动副本；弹出的栈槽位会清零，避免底层切片继续引用已恢复的快照。

- DisplayList 的扁平路径、显示轮廓和裁剪区域段数统一使用饱和整数累加；任何负计数或整数溢出都饱和为最大 int，使后续预算校验必然拒绝，而不会因回绕低估保留几何量。

- Combined DisplayList 的用户空间与显示空间入口在页面访问和内容追踪前验证 flatten tolerance 与 segment budget；无效参数不会触发 PDF 解析或资源访问。
- Combined DisplayList 将零值 segment budget 统一解析为 65,536，并将同一有效上限传递给路径、文本、Form 路径、Form 图像裁剪状态和 Form 文本构建器，避免子构建器默认值不一致造成最终合并前的超额分配。
- 递归 Form 文本构建按页面树当前剩余预算限制每个临时子列表；命令级继承裁剪快照在深拷贝前预检，并与已发射 Glyph、Form BBox、文本裁剪及活动祖先工作快照共同计入峰值预算。 独立 Form 文本构建器也会在逐命令复制 BBox clip 前，预检全部副本的累计段数，并保留复制后的最终聚合校验。

- 根包 `pdf`：文档生命周期、随机访问、`OpenPDF`/`OpenPDFFile`、Catalog 与 Page Tree 解析、页面继承属性和内容流访问。
- `internal/syntax`：字节级 Lexer、有界对象 Parser、间接对象与 Stream、传统 XRef/XRef Stream、`/Prev` 修订链、Hybrid XRef、Object Stream、渐进式 ReaderAt 对象解析和有界引用解引用。
- `internal/content`：有界 Flate/ASCIIHex/ASCII85 过滤器链、Predictor、内容操作符解析及未知操作符保留。
- 页面语义：图形状态、路径构造与绘制语义、累计裁剪状态、路径几何展平、填充规则和 DisplayList 路径桥接。
- 资源控制：对象/引用/递归/解码/缓存/页面遍历/路径段等多层预算；超出当前支持边界时明确报错。
- CI：以 `.github/workflows/ci.yml` 中实际配置为准；不能将尚未配置的操作系统矩阵视为已验证。

## 当前能力边界

### TrueType composite metric selector validation

The composite-glyph parser rejects a second `USE_MY_METRICS` component immediately. This is a glyph-structure invariant and is enforced for every consumer, not only the metric-aware expansion path.

### Tile worker admission

`display.RenderTiles` bounds worker-local pixel scratch buffers by the
aggregate byte budget and additionally caps worker creation at the number of
available tiles. A caller-supplied worker ceiling therefore cannot create
idle goroutines and unused scratch allocations when the tile batch is smaller.

### Stroke join geometry predicates

`display.pointInStrokeJoin` evaluates joins from the two finite, non-zero segment direction vectors and the join vertex. Cached segment endpoints and lengths are not prerequisites for this geometric predicate; this keeps direction-only queries valid while rasterized segments still obtain normalized directions from the segment constructor. Round joins test the bounded outer circular sector, and miter joins retain the bounded bevel fallback when the miter limit is exceeded.


`Open`/`OpenFile` 保留仅建立随机访问源句柄的既有语义；`OpenPDF`/`OpenPDFFile`
才执行 PDF 结构解析。内容操作符解析和部分图形语义追踪已经落地，但这不等于完整
PDF 内容解释器或可用渲染器。当前 DisplayList 可承载部分路径语义，尚不代表 PNG、
JPEG、SVG、HTML 输出已经实现。完整字体/图像资源解析、完整过滤器集、透明度与色彩
管理、栅格/矢量后端、文本提取、创建、编辑和保存仍属于后续阶段。未实现或不支持的
输入必须返回明确错误，不能静默伪装为成功。

## 包边界约定

- 根包只暴露稳定生命周期和配置入口。
- 语法解析、对象模型、XRef、Filter 等实现放入 internal 子包。
- Geometry 与 DisplayList 不依赖具体输出格式。
- 可选 OCR、HTML、GPU、格式转换和密钥能力通过 Provider 接口接入。
- 所有递归、解码、缓存、并发和临时存储遵守统一 Limits/Budget。
- 所有长操作接收 context.Context；错误保留底层原因和阶段信息。

## 开发命令

```sh
go test ./...
go test -race ./...
go vet ./...
make check
```

## Phase 1 基础阶段回顾

最初的 Lexer、Parser、间接对象、Stream、XRef 和对象读取里程碑已在本文后续
历史记录中逐步实现并扩展。当前开发重点已从最小语法闭环转向文档结构、内容语义
与后续资源/渲染能力。跨平台 CI 覆盖范围应以工作流文件为准，不以早期目标清单
推断已经完成。

## Phase 1：Syntax Lexer（第一批实现）

- `internal/syntax` 提供字节级 Lexer，不假定 PDF 字符串或 Name 是 UTF-8。
- Token 保留原始字节范围（Offset/End）和原始切片；Name、Literal String、Hex String 同时提供解码后的字节。
- 已覆盖 PDF 空白/注释、数字、Name 的 `#xx` 转义、嵌套字面字符串、反斜杠转义/八进制转义/行续接、十六进制字符串、数组与字典定界符及普通关键字。
- 单个 Token 默认限制为 16 MiB，可通过 LexerOptions 调整。
- 当前 Lexer 输入是调用方提供的字节切片；尚未接入 Document.ReaderAt 的分块扫描，也尚未完成 Parser、间接对象、Stream 边界和 XRef。
- 词法错误包含字节偏移；严格/兼容模式的差异策略将在 Parser 层统一实现。

## Phase 1：PDF 原生对象与有界 Parser（第二批实现）

- `internal/syntax` 增加 PDF 原生对象类型：Null、Boolean、Number、Name、String、Array、Dictionary、Reference。
- `ParseObject` 解析单个对象，并拒绝尾随非注释内容。
- 递归深度、数组元素数、字典条目数和单 Token 大小均可配置；默认深度 128、集合元素/条目各 1,048,576、Token 16 MiB。
- 识别整数对象号、整数 generation 与关键字 `R` 组成的间接引用；对象号与 generation 越界时报错。
- 字典键必须是 Name，重复键当前明确报错；Name/String 保留字节语义，不假设 UTF-8。
- 当前仍不解析间接对象外层的 `obj/endobj`、Stream 原始数据、XRef、Trailer 或对象流；引用只建立值对象，不做解析/解引用。

### Phase 1：间接对象封装（第三批实现）

- `ParseIndirectObject` 识别对象号、generation、`obj`、一个原生对象体和 `endobj`。
- 返回 `IndirectObject`，包含对象身份与原始输入切片中的起止偏移。
- 对象号必须大于零；generation 必须位于 uint16 范围。
- 遇到 `stream` 会显式返回“需要原始 Stream Parser”，不会错误地把二进制数据当普通 Token。
- 尚未接入 XRef，也不从文件偏移随机读取对象。
- Parser 额外限制整棵对象树的总节点数，默认 2,000,000，避免嵌套集合分别达到局部上限后造成总量失控。

## Phase 1：有界 PDF Stream 读取（第四批实现）

- `Stream` 对象保留字典、原始编码数据切片和数据起始偏移；数据切片引用输入缓冲区，调用方必须只读。
- 间接对象解析器在字典后识别 `stream`，要求其后紧跟 CR、LF 或 CRLF。
- 当前仅接受直接、非负整数 `/Length`，按声明长度精确取得 Stream 数据；Stream 内出现 `endstream` 字样不会截断数据。
- 数据后允许一个语法 EOL，再验证独立的 `endstream` token 和 `endobj`。
- 默认 Stream 长度上限 512 MiB，可通过 `ParserOptions.MaxStreamBytes` 调整。
- 间接 `/Length`、Filter 解码、解密、ReaderAt 零拷贝窗口、Spool 和增量流式消费仍未实现。

## Phase 1：传统 XRef 表（第五批实现）

- `ParseXRefTable` 解析传统 `xref` 关键字、一个或多个 subsection、free/in-use entries 和 `trailer` 字典。
- XRef entry 保留对象号、类型、字节偏移和 generation；对象号区间、generation、重复条目和总 entry 数受检查/预算限制。
- Trailer 使用同一套 PDF 对象 Parser，因此 `/Root` 等间接引用按 Reference 保存。
- 当前只解析传入切片中起始的传统 XRef section；尚未从文件尾部定位 `startxref`、处理 `/Prev` 修订链、合并多版本条目或解析 XRef Stream。

## Phase 1：文件级 startxref 与传统修订链（第六批实现）

- `LocateStartXRef` 只读取文件尾部有界窗口（默认 1 MiB），定位最后一个 `startxref`，解析十进制偏移并验证其后存在 `%%EOF`。
- `ParseXRefAt` 通过 `io.ReaderAt` 从绝对偏移读取有界 XRef section（默认最多 16 MiB），不会将文件剩余部分无界读入内存。
- `ParseXRefChain` 沿 Trailer `/Prev` 从新到旧遍历，使用新 revision 的 entry 和 trailer key 覆盖旧 revision；缺失项从旧 revision 继承。
- `ParseXRefFile` 提供文件级组合入口，并限制合并后的总 entry 数（默认 2,000,000）。
- 默认最多 64 个 revision，检测 /Prev 循环；混合引用文件的 `/XRefStm` 明确报不支持。
- 目前仅支持传统 XRef table；偏移到对象的 ReaderAt 读取、对象身份校验、XRef Stream 仍待实现。

## Phase 1：XRef 驱动的间接对象读取（第七批实现）

- `ParseIndirectObjectPrefix` 可从一个有界输入窗口解析单个间接对象，允许窗口中存在后续对象字节；原有 `ParseIndirectObject` 继续保持严格的尾随 token 检查。
- `ObjectResolver` 根据合并后的传统 XRef 表，经 `io.ReaderAt` 读取对象，校验对象号和 generation 与 XRef entry 一致。
- 单对象读取默认最多 16 MiB，缓存默认最多 4096 个对象；XRef entry map 在构造时复制，避免调用方随后修改索引影响解析器。
- 当前缓存对象按只读约定返回；Resolver 在释放读取窗口预算前，将 Stream.Data 复制到长度精确的独立切片，避免缓存对象引用临时读取窗口。
- 对象读取尚未连接 `Document.Open`；间接 /Length、超大 Stream 分块读取、对象流和 XRef Stream 仍待实现。


## Phase 1：对象解析缓存的聚合内存预算（第八批实现）

- `ObjectResolver` 缓存同时受 `MaxCachedObjects` 和 `MaxCachedBytes` 限制；默认分别为 4096 个对象和 64 MiB。
- 缓存采用 LRU 淘汰，命中时提升为最近使用；新对象导致任一预算超限时，按最近最少使用顺序淘汰。
- 单个对象估算保留大小超过整个缓存预算时，仍返回解析结果，但不写入缓存，避免一次大对象清空缓存。
- `CachedBytes` 暴露当前估算缓存占用。该数值是按对象内容和容器开销估算的预算值，不等同于 Go runtime heap 精确值。
- 缓存估算覆盖间接对象、字典键、Name/String、数组、嵌套对象和 Stream 原始数据；采用饱和算术避免预算计算溢出。


## Phase 1：ObjectResolver 渐进式 ReaderAt 窗口（第九批实现）

- `ResolverOptions.InitialReadBytes` 默认 4 KiB；解析窗口不足时按倍数增长，最大不超过 `MaxObjectBytes`（默认 16 MiB）及文件剩余长度。
- 小对象在首次窗口内完成解析，不再为每个对象固定分配 16 MiB。
- 每次扩容重新从对象绝对偏移调用 ReaderAt，成功后才缓存结果；失败窗口不会进入缓存。
- Stream 的解析仍由声明的直接 `/Length` 决定边界；解析成功后将完整原始 Stream.Data 复制到长度精确的独立切片，再释放临时读取窗口，并将对象和 Stream 偏移转换为文件绝对偏移。
- 窗口是有界缓冲策略，不等同于大型 Stream 的分块消费或零拷贝；复制期间读取窗口与 Stream payload 会短暂同时驻留，前者由并发读取预算约束，后者由对象缓存预算约束。


## Phase 1：Stream 数据绝对偏移一致性修复

ObjectResolver 将解析窗口内的 Stream.DataOffset 与 IndirectObject.Offset/End 一并转换为文件绝对偏移。直接调用语法解析器时 DataOffset 仍相对于传入切片；通过 Resolver 返回时则相对于原 PDF 文件。两种语义在类型注释中明确区分。


## Current XRef and object-stream implementation boundary

The internal syntax layer now parses classic XRef tables and bounded XRef
streams, merges the classic revision chain, and resolves normal indirect
objects through bounded ReaderAt windows. XRef type-2 entries can resolve
members from unfiltered or single-FlateDecode /ObjStm containers. Object
stream parsing validates /N, /First, member offsets, object identities and
xref indices, and caps decoded bytes. This is not yet a complete PDF document
open path: additional stream filters,
predictors, Catalog/Page Tree construction and page inheritance remain
separate implementation tasks.


## Hybrid XRef supplement recursion boundary

A classic trailer's `/XRefStm` target is read as a bounded byte window and parsed directly with the XRef Stream parser. It is not dispatched recursively through the general XRef section reader. This prevents nested classic sections from extending a recursive hybrid-reference chain. Classic table entries retain precedence when the supplemental stream repeats an object number.

File-level XRef offsets are exact structural locations: `startxref` and trailer `/Prev` must point to the first byte of the classic `xref` keyword or XRef-stream indirect-object header, and `/XRefStm` must point to the first byte of its stream object's header. `ParseXRefAt` rejects leading whitespace or comments at these file-level locations. The standalone `ParseXRefTable` and `ParseXRefStream` parsers remain permissive when parsing caller-supplied slices, preserving their lower-level compatibility.


## Parsed document entry point

The public package exposes explicit OpenPDF and OpenPDFFile constructors.
They retain the existing Open/OpenFile source-only behavior while adding a
parsed path: locate and merge XRef revisions, resolve trailer `/Root`, validate
the Catalog, then traverse the Pages tree. Page traversal is bounded by
context cancellation, maximum depth, and node/page budgets, and rejects
repeated or cyclic indirect page-tree references. `/MediaBox`, `/CropBox`, and
`/Rotate` are inherited from ancestor Pages nodes. `PageInfo` currently exposes
only page index, boxes, and rotation; Resources and Contents are subsequent work.


## Page resources and encoded content streams

Page-tree traversal now carries the nearest inherited `/Resources` dictionary
and reports deterministic resource-name inventories for Font, XObject,
ColorSpace, ExtGState, Shading, Pattern, and Properties. `/Contents` may be a
single indirect stream or an array of indirect stream references; an indirectly
referenced array is also accepted. `PageContentStreamInfo` exposes encoded
length and filter names, while `PageContentStream` returns a defensive copy of
one stream's encoded bytes. Bounded Flate, ASCIIHex, and ASCII85 decoding is
available through `DecodePageContentStream` and `DecodePageContents`; operator
interpretation remains a separate future stage.


## Content operator parsing boundary

The `internal/content` package converts decoded content bytes into ordered
operator records with parsed operands and source offsets. It uses the syntax
lexer and enforces token, nesting, per-operation operand, and operation-count
limits. Unknown operators are retained. Inline image sections are rejected
explicitly rather than allowing arbitrary binary payload to be mis-tokenized.
The public `Document.ParsePageContents` API composes filter decoding,
Contents-array concatenation, and operator parsing; semantic operator
interpretation remains a separate stage.

## Stream filter decoding

The content layer applies FlateDecode, ASCIIHexDecode, and ASCII85Decode in
declared filter order, with a strict output budget at every stage. Flate
predictor handling includes TIFF horizontal differencing and PNG row filters.
The document API resolves Filter/DecodeParms and exposes bounded per-stream
decoding. Unsupported filters are explicit errors; no fallback silently
passes encoded bytes to the content parser.

Document.DecodePageContents decodes each stream in a page's Contents array in
order and inserts a newline between streams. The total concatenated output is
bounded by the caller's byte budget; each stream is decoded independently.

## Public page content operation API

Document.ParsePageContents composes bounded Contents-array decoding with the
content operator parser and converts internal syntax objects into public
ContentValue records. The public representation preserves raw Name/String bytes
and supports nested arrays and dictionaries without exposing internal package
types. ContentParseOptions controls decoded bytes, token size, nesting, operand,
object, and operation limits.


## Graphics-state interpreter

The initial page-scoped interpreter applies `q` (save), `Q` (restore), and `cm`
(matrix concatenation). Each event records the post-operation CTM and stack depth.
The stack is bounded independently through `MaxGraphicsStateDepth`. Path construction,
clipping, text state, and painting operators remain later stages.


The graphics-state interpreter tracks line width, cap/join styles, miter limit, dash
pattern and phase, rendering intent, flatness, and stroke adjustment in addition to CTM.
The full state (including a defensive copy of the dash array) is saved/restored by q/Q.


## Path semantic trace boundary

The public `Document.TracePagePaths` API converts path construction and
painting operators into page-scoped `PathPaint` records. Segment coordinates
are transformed at construction time using the active CTM; q/Q/cm are tracked
with a bounded stack. Fill rule, stroke/fill intent, and deferred W/W* clipping
requests are preserved. This layer does not flatten curves, expand strokes,
compute clip intersections, or rasterize paths. Those operations belong to the
future graphics/display backend and must consume the semantic trace without
reinterpreting PDF content bytes.


## DisplayList option validation boundary

DisplayList conversion validates the flattening tolerance and segment limit
before inspecting or filtering individual paths. Invalid caller options
therefore return `ErrInvalidInput` consistently for empty inputs, clip-only
paths, and ordinary paint paths; path filtering cannot accidentally suppress
an option error. Per-path flattening and aggregate path/clip segment budgets
remain enforced after this upfront validation.

## Adaptive path geometry and display-list bridge

The geometry package provides bounded adaptive cubic Bézier flattening using
De Casteljau subdivision. The root path layer preserves contour boundaries and
closure, applies PDF's implicit closure for fill/clip operations, and enforces
a total per-path segment budget. `BuildPageDisplayList` emits backend-neutral
path commands containing page-space contours, paint semantics, fill rule,
clip request, and conservative centerline bounds derived from Bézier control hulls. Stroke expansion, clip boolean operations,
and raster/vector backend execution remain future work.


## Polygon fill-rule evaluation

Flattened contours can be evaluated using `geometry.ContainsPath`, which
implements PDF nonzero-winding and even-odd rules with implicit contour closure.
Boundary points are classified as inside. The display path exposes separate
fill and pending-clip containment helpers. This evaluates a single path only;
intersecting successive clip regions remains a renderer/state-stack operation.


## Clip stack

`display.ClipStack` stores immutable snapshots of pending clip paths and
evaluates their intersection by requiring a point to be contained by every
active path. It supports bounded `Save`/`Restore` nesting to model the clip
portion of PDF `q`/`Q` state. This is a query-time intersection model; it does
not construct a merged polygon or raster clip mask.


## CI scheduling

The CI workflow avoids a concurrency group because GitHub concurrency retains
only one pending run per group; newer pushes can replace earlier pending runs.
Workspace validation is performed in the checked-out repository root before
Go setup and test execution.


## Cumulative clipping state

`TracePagePaths` now retains the cumulative `W`/`W*` clipping regions on each subsequent path. These regions are saved and restored with `q`/`Q` and copied into the page display list as bounded flattened contours. Display paths provide `WithinActiveClip` and `ContainsVisibleFillPoint` point-query helpers. This is not polygon Boolean clipping or a raster mask.


## Stroke graphics state and display bounds

The path interpreter now handles PDF `w`, `J`, `j`, `M`, and `d` operators. Raw line state is saved/restored with `q`/`Q`; dash arrays are copied and validated. At paint time the line width, dash lengths, and dash phase are conservatively mapped to page space using the current CTM's largest singular value. DisplayList retains the resolved stroke style and expands bounds conservatively for half-width and miter joins. This is not a complete stroke-outline tessellator or rasterizer.


## Document random-access boundary validation

The public `Document.ReadAt` method validates negative and beyond-source offsets
before delegating to the underlying `io.ReaderAt`. A zero-length read at the
exact end of the source is valid and returns `(0, nil)`; a non-empty read that
extends beyond EOF returns the available bytes with `io.EOF`. The document
lifecycle and read path are formatted and kept explicit for review.


## XRef, decoded-content budgets, and nested clipping regressions

The XRef stream fixture encodes each entry according to its declared `/W [1 4 2]`
field widths: type, four-byte field, and two-byte field. Tests must use bytes
that match this layout rather than relying on accidental field shifts.

Page content parsing applies one aggregate decoded-byte budget across the
page's content streams. A test that traces all streams must set a budget large
enough for their combined decoded payload; the decoder's per-stage limit is
not weakened to accommodate an undersized test option.

For cumulative clipping traces, the first clip establishes the initial clip
snapshot. A later clip path is recorded against the previously active clip,
then joins the cumulative intersection for subsequent paths. Graphics-state
`q`/`Q` snapshots continue to save and restore the active clip stack.


## ReaderAt and clipping trace edge cases

A zero-length `Document.ReadAt` call succeeds with `(0, nil)` for any
validated offset, including exactly EOF; it does not delegate to the backing
reader. For clipping traces, a clip becomes active only after its path is
completed. The first clip is included in its own baseline trace snapshot,
while each subsequent clip path is recorded against the prior active clip
intersection before extending that intersection. Graphics-state restore
continues to restore the saved clip set.


## Concurrent source-read allocation ceiling

`ResolverOptions.MaxConcurrentReads` defaults to 64 and bounds simultaneous
`ReaderAt` calls across ordinary objects and indirect stream-length lookups.
Values above 1,024 are rejected during resolver construction. The ceiling keeps
a caller-supplied option from causing an unexpectedly large semaphore
allocation; it does not limit independent parsing work after each read returns.


## Aggregate concurrent source-read memory budget

ResolverOptions.MaxConcurrentReadBytes defaults to 64 MiB and caps the aggregate
size of buffers allocated for simultaneous source ReaderAt calls. The resolver
reserves the requested window before allocating its buffer and releases the
reservation only after parsing and detaching any retained Stream.Data. The option is capped at 1 GiB;
a configured initial read window larger than the budget is rejected during
construction, and a later progressive window that cannot fit the budget fails
explicitly. This budget covers active source-I/O buffers. It does not currently reserve
the additional in-flight allocations made when parser values are detached
from the source window; see "Detached-object copy peak memory" below. Cache
budgets apply only after the object has been parsed and detached.


### Source-read budget lease lifetime

The aggregate source-read reservation remains held through parsing of the bytes
returned by ReaderAt, rather than being released as soon as the I/O call ends.
This matters because parsed Stream.Data can alias the read buffer. The resolver
must finish parsing (and establish any retained payload ownership) before the
temporary read-window reservation is released.


Parsed stream payloads are copied into an exact-length owned slice before the
temporary read-window lease is released. This prevents a small cached stream
from pinning the entire progressive read-window backing array and keeps cache
byte accounting aligned with the retained payload length.


### Parser object-graph allocation lease

Resolver-backed parsing now admits weighted parser allocation units (PAU) before
retained object-graph allocations. Each parsed object node is charged; Name and
String payload copies and dictionary-key strings reserve their byte lengths;
Dictionary maps reserve a header and each inserted entry; Array backing stores
reserve geometric capacity before allocating replacements. During Array growth,
both old and new capacities remain charged until the replacement is installed.
These are deterministic weighted units, not exact Go heap-byte measurements.

Normal indirect-object parsing and compressed object-stream member parsing
transfer the parser lease to ObjectResolver after successful parsing and
source-window token detachment. The lease is held while the resolver performs
retained-cache admission and publication, then follows the cached object's
eviction and Close lifecycle. Parse failures, cancellation, progressive-window
retries, cache rejection, oversized uncached objects, and publication cleanup
release reservations. The PAU callback must remain non-blocking because parsing
can occur while source-window or decoded-object-stream leases are held.

The cache handoff bounds parser-owned allocations only while an object is
retained by ObjectResolver. If an object is returned uncached (including an
object larger than MaxCachedBytes), its parser lease is released when the cache
decision completes. A value returned by Resolve may also be shallow-copied and
held by the caller after cache eviction or Close; the current API has no
caller-owned lease/Close handle to track those references. Public Parser entry
points without an internal lease also remain unbudgeted. These limitations are
intentional and must not be described as a complete heap cap.

### Detached-object copy peak memory

The source-read lease remains held while `readObject` copies `ValueToken.Raw`,
`Stream.Data`, and retained Stream token metadata into independent storage.
These copies prevent returned objects from retaining the entire ReaderAt
window, but their copy allocations are not yet separately charged to the
parser PAU or source-read budget. The parser object-graph lease is kept alive
through cache reservation/publication, but its current allocation-site charges
do not include these detachment copies. Thus a Stream payload copy can coexist
with its complete source window during detachment without a corresponding
incremental copy reservation.

The cache-size estimate and optional `ReserveCachedBytes` callback run after
`readObject` has finished detaching and released the source window. They cover
retained cache accounting, not the transient overlap of source-window and
detachment-copy allocations. Treat the source-read budget as a bound on
ReaderAt windows, not as a complete peak-memory bound for object resolution.
A future fix must reserve detachment-copy capacity before copying, keep the
source-window and copy reservations overlapping until ownership is transferred,
and preserve non-blocking admission to avoid self-deadlock.


Indirect stream-length lookups occur while the containing object's read-window
lease is held. These nested reads use a non-blocking budget reservation: if the
combined parent and nested windows cannot fit, resolution returns a clear
budget error instead of waiting forever for memory held by its own parent parse.


The concurrent-read slot is held for the same lease lifetime as the aggregate
buffer budget: through parsing and stream-payload detachment, not merely through
the synchronous ReaderAt call. This also bounds the number of simultaneous
parser windows. Nested indirect /Length reads acquire both slot and byte budget
non-blockingly; inability to acquire either returns an explicit error instead
of self-deadlocking when the parent parse owns the available capacity.

### Fair aggregate budget admission

Blocking aggregate-budget requests are admitted in FIFO order. This prevents a
large earlier reservation from being perpetually bypassed by a stream of
smaller later requests. Non-blocking nested reservations never jump ahead of
queued requests; if they cannot be admitted immediately, they fail explicitly
rather than waiting while the parent parse holds resources. Canceling a queued
request removes it and immediately reevaluates the remaining queue. FIFO
admission deliberately permits head-of-line blocking when the oldest request
does not yet fit; this trades some opportunistic utilization for bounded
starvation under sustained contention.

The FIFO waiter queue is independently bounded to 1,024 pending requests per
aggregate budget. Requests beyond that cap fail immediately instead of
allocating additional waiter records and notification channels. This queue cap
is separate from the reserved-byte ceiling and applies to source-read,
decoded-object-stream, and object-stream-header budgets.


## Aggregate decoded object-stream memory budget

ResolverOptions.MaxConcurrentDecodedObjectStreamBytes defaults to at least MaxDecodedObjectStreamBytes (and otherwise 64 MiB)
and caps the aggregate memory reserved for decoded /ObjStm payloads across
concurrent compressed-object resolutions. Each decode reserves its configured
MaxDecodedObjectStreamBytes ceiling before decompression and releases it on
all return paths. The aggregate limit must be at least the per-stream limit;
this conservative reservation avoids trusting compressed input size as a
predictor of decoded memory. It bounds decoded payload buffers, not all
header/member bookkeeping allocations.


### Shared in-flight object-stream decompression

Concurrent resolutions of compressed members belonging to the same /ObjStm share one decoded payload and one aggregate-memory reservation. Each user holds a reference until its member parse finishes; the decoded payload and reservation are released after the last user exits. This coalesces concurrent decompression without retaining a long-lived decoded-stream cache.


OpenPDF passes its normalized document MaxDecodedBytes limit to both the per-stream and aggregate decoded object-stream budgets. The low-level resolver still rejects an explicitly configured aggregate budget smaller than its per-stream ceiling.


### Page-content concatenation capacity

DecodePageContents enforces its caller-supplied decoded-byte ceiling on both
the concatenated output length and the backing slice capacity. It grows the
result buffer explicitly rather than relying on bytes.Buffer's geometric
growth, which may reserve capacity beyond the configured output ceiling. This
bounds the retained concatenation buffer; per-filter temporary decode buffers
remain separate allocations governed by the filter decoder's per-stage limit.

## Bounded object-stream decode capacity

Flate-decoded /ObjStm payloads are accumulated in bounded chunks. The output slice grows geometrically only up to the configured decoded-byte ceiling; unlike io.ReadAll over a limited reader, it cannot retain a backing array whose capacity exceeds that ceiling. The decoder rejects the first chunk that would cross the limit and preserves empty-stream behavior. This bounds the decoded payload buffer itself; zlib's internal state and the separately budgeted member-header bookkeeping are not included in that slice-capacity guarantee.

## Object-stream header metadata budgeting

Resolver-backed object-stream lookup builds and caches a complete immutable header index containing the `/N` member numbers and offsets. The index is shared by concurrent member lookups for the same decoded object stream, and duplicate object numbers and invalid or non-increasing offsets are rejected before the index is published. Before allocating the index arrays and duplicate-number set, the resolver reserves a conservative 32-byte-per-member allowance from an aggregate header-index budget that is independent of the decoded-payload budget. The reservation remains live for as long as any decoded-stream lease can use the cached index, including across `ObjectResolver.Close`, and is returned with the final lease release. Failed or canceled builds return their temporary reservation and do not publish a partial index. The `/N` count is also bounded by parser limits and checked against the minimum encoded header size implied by `/First`.

## Cancellation-aware object-stream decompression

Resolver-driven Flate `/ObjStm` decoding now checks its request context before decoding and between bounded 32 KiB output reads. Cancellation is returned as the decode error, allowing the existing single-flight cleanup path to release the aggregate decoded-stream reservation when the decode owner exits. A synchronous read already in progress cannot be interrupted; cancellation is observed immediately after that read returns. Standalone parsing retains its context-free API through a background-context wrapper.

## Resolver cache backing-allocation accounting

The resolver's cache budget estimates retained Go slice allocations using slice capacity rather than only logical length for PDF names, strings, arrays, and stream payloads. This better accounts for backing arrays kept alive when a short parsed value references a larger allocation. Map and object overhead remain estimates; `CachedBytes` is not an exact heap measurement.

## Hidden references in retained array capacity

Resolver cache estimates traverse PDF Array backing storage through `cap`, not only the visible `len`. A shortened slice can retain interface values in its backing-array tail; those values may themselves retain large Name/String buffers or nested objects. The estimator includes these tail references conservatively so cache admission does not ignore allocations kept alive by the retained array.


### Compressed object member ownership

- Object-stream member parsing creates independent Array/Dictionary containers and copies PDF Name/String token bytes into owned slices; returned compressed members therefore do not retain the shared decoded /ObjStm payload through byte-value aliases.
- The shared decoded payload reservation remains held while concurrent member parses use it, and is released when the final in-flight consumer exits.
- This ownership property is covered by a regression test that mutates the decoded source bytes after parsing and verifies returned Name/String values remain unchanged.
- This does not bound the total memory of all parsed members retained in the object cache; those values are accounted separately by the cache estimate.


## ReaderAt partial-result semantics

The resolver parses the n bytes returned by io.ReaderAt before acting on a non-EOF error. The ReaderAt contract permits useful data to accompany an error when the requested window extends beyond the available range. If the returned prefix contains a complete indirect object (including an indirect stream-length scalar), the object is accepted; the unread tail is irrelevant. If parsing is incomplete, the non-EOF source error is propagated rather than repeatedly enlarging the window. Read-window leases are released on both paths.


## Document task admission budget

Each Document-owned Budget also provides a bounded concurrent-task semaphore sized by the normalized MaxConcurrentTasks limit. Modules can call `AcquireTask(ctx)` before scheduling or performing expensive work and defer the returned release function. Waiting is context-cancelable, and release is idempotent. `ActiveTasks` exposes the current number of acquired slots for diagnostics. This is concurrency admission control, not a memory reservation: callers must still reserve decoded bytes, cache bytes, temporary storage, or other applicable resources through the corresponding byte/count budget. The semaphore bounds active work only when participating modules use it; it does not create goroutines or impose scheduling policy.


## Scoped resource-budget leases

Budget.ReserveLease(kind, n) atomically reserves a resource and returns an idempotent release function. Callers should acquire the lease before allocating or retaining the corresponding resource and defer the release when its lifetime ends. Each lease releases exactly its own reservation once, so duplicate cleanup paths cannot decrement another operation's accounting. Reserve remains available for cumulative counters and explicit manual accounting. Leases only account for resources whose owners participate in this API; they do not intercept Go allocations or include runtime and allocator overhead.


## Document-wide resolver allocation budgets

OpenPDF connects ObjectResolver's temporary source read windows to the owning Document Budget's `read_bytes` resource and decoded `/ObjStm` payloads to `decoded_bytes`. The resolver retains its own local concurrent byte budgets as a second, subsystem-specific guard. A parent lease is acquired before the corresponding allocation; read-window leases end after parsing releases the temporary buffer, while a shared decoded object-stream lease remains held until the final single-flight consumer releases the decoded payload. If the parent budget rejects an allocation, the resolver unwinds its local reservation and read slot. `MaxReadBytes` defaults to 64 MiB and bounds aggregate read-window allocations accounted through the Document Budget. These limits cover participating resolver buffers, not all Go heap allocations or parser/runtime overhead.


## Document-wide object-cache accounting

Resolver cache entries can acquire a `cache_bytes` lease from the owning Document Budget using their estimated retained size. The resolver's own LRU byte and entry-count limits remain in force as local safeguards. If the parent budget rejects an entry, caching is skipped without failing the underlying object resolution. Eviction releases the entry's own lease; `ObjectResolver.Close` releases all remaining cache leases, and `Document.Close` invokes it after excluding concurrent document operations. `CachedBytes` remains an estimate rather than an exact heap measurement, and the accounting applies only to resolver entries admitted through this callback.


## Document-wide page-content decode intermediates

Page content decoding uses the owning Document Budget's `decoded_bytes` leases for buffers produced by individual filter stages. During a multi-filter chain, the prior stage remains accounted while the next stage is produced; its lease is released once that buffer is replaced. PNG/TIFF Predictor output is separately accounted while the predictor input is still live. This lets simultaneous page decodes share the same document-wide transient decoded-buffer ceiling, and resource-limit failures remain classified as `ErrResourceLimit`.

The final `[]byte` returned by `DecodePageContentStream` or `DecodePageContents` is caller-owned. Its size is bounded by the method's `maxDecodedBytes` argument, but its retained lifetime is outside the Document Budget after return. The transient leases cover participating decoder pipeline buffers, not all Go allocations, parser overhead, or caller-retained output. This is an explicit ownership boundary rather than a process-wide heap ceiling.


## Pre-allocation reservations for content filters

Document-wide content decoding reservations are acquired before allocating each filter's output buffer. Flate decoding grows its output incrementally in bounded chunks. Before each backing-array allocation, the decoder reserves the new capacity while retaining the old capacity lease during the copy; the old lease is released only after the replacement buffer is ready. This accounts for transient growth overlap without reserving the entire per-call ceiling for small streams. ASCIIHex and ASCII85 reserve bounded capacities derived from encoded input. Predictor output is separately reserved before its allocation.


## Document task admission for page-content decoding

DecodePageContentStream and DecodePageContents acquire a document-scoped task slot governed by MaxConcurrentTasks. The slot is acquired before the Document read lock, so operations waiting for admission do not block Document.Close; once admitted, the read lock protects the resolver and source lifecycle until decoding finishes. The legacy methods use a background context for compatibility. Their Context variants propagate cancellation through page stream resolution, filter decoding, Contents-array aggregation, and decoded-buffer lease cleanup; cancellation during an admitted decode releases task and temporary decoded-byte leases before returning. `ParsePageContentsContext` additionally passes the context into the content parser and recursive public operand conversion, and `TracePageImageXObjectInvocationsContext` checks cancellation during the page-root operation walk. `TracePageXObjectTree` uses this context-aware root path.


## Page-tree resource-limit error semantics

Page-tree depth, node-count, and leaf-page-count ceilings are operational resource limits, not malformed-document diagnostics. OpenPDF preserves ErrResourceLimit when traversal exceeds these configured ceilings, including when the error is wrapped by a parent /Kids traversal. Structural violations remain classified as ErrMalformedPDF. This distinction lets callers decide whether to retry with a larger budget or reject the input as invalid without parsing error strings.


## Strict page-tree structural validation

OpenPDF uses OpenOptions.Mode when validating page-tree relationships. In StrictMode (the zero-value default), the root page-tree node must not declare /Parent; every child must be an indirect reference with a /Parent reference matching the containing /Kids node; and every /Pages node must declare a non-negative integer /Count equal to the number of leaf /Page nodes in its subtree. Structural violations are reported as ErrMalformedPDF. CompatibilityMode and RepairMode retain tolerant traversal for files with these common structural defects. Resource ceilings remain enforced in every mode.


## Parser resource-limit classification

The syntax parser exposes `syntax.ErrResourceLimit` for configured parser budgets (nesting depth, object count, array elements, dictionary entries, and stream bytes). Wrapping layers preserve this sentinel. `OpenPDF` maps it to the public `ErrResourceLimit` code instead of reporting malformed input; syntax errors remain `ErrMalformedPDF`.


## Object-stream resource-limit classification

Object-stream member-count ceilings and decoded-byte ceilings are reported with `syntax.ErrResourceLimit`. The sentinel is preserved through bounded decompression and compressed-object parsing so callers can distinguish configured resource exhaustion from malformed object-stream metadata or unsupported filters.


## Cross-reference resource-limit classification

Classic xref entry ceilings, xref-stream entry and decoded-data ceilings, aggregate revision-chain entry ceilings, and revision-count ceilings report `syntax.ErrResourceLimit`. The sentinel remains discoverable through xref section and revision-chain wrapping; malformed offsets, cycles, invalid records, and unsupported filters remain syntax errors.


## Page geometry and visible dimensions

OpenPDF resolves inherited /MediaBox, /CropBox, and /Rotate values through the page tree. The effective CropBox is clipped to the MediaBox intersection; an empty intersection is invalid. /Rotate is normalized to the range 0–359 and must be a multiple of 90 degrees. /UserUnit is page-local (not inherited), defaults to 1, and must be finite and within the PDF-defined range (greater than 0 and at most 75000). PageInfo.DisplaySize reports visible dimensions in points after CropBox, UserUnit, and rotation are applied.


## Page coordinate transforms

`PageInfo.UserToDisplayMatrix` maps PDF user-space coordinates into top-left-origin display points, applying the effective CropBox origin, page-local UserUnit, and clockwise page rotation. `DisplayToUserMatrix` provides the inverse when the transform is invertible. `UserToDeviceMatrix(dpi)` composes the page transform with a points-to-pixels scale (`dpi / 72`) and rejects non-finite or non-positive DPI. Device coordinates use a top-left origin with positive Y downward.


## Affine matrix inversion and numeric limits

`geometry.Matrix.Inverse` rejects non-finite input coefficients, zero or
relatively ill-conditioned linear parts, and inverses whose coefficients
overflow to NaN or infinity. Its singularity threshold is applied to the
determinant after normalizing by the largest absolute linear coefficient;
therefore uniformly small or large but well-conditioned transforms are not
rejected merely because their unscaled determinant underflows or overflows.
The inverse is returned only when all six resulting affine coefficients are
finite. This is a conservative numerical validity check, not an arbitrary-
precision guarantee.


## Page geometry validation

`PageInfo.Validate` is the explicit boundary check for geometry supplied to
layout or rendering code. It requires finite, positive MediaBox and CropBox
dimensions, a CropBox contained by the MediaBox, a multiple-of-90 rotation,
and a finite PDF UserUnit in (0, 75000]. It also rejects dimensions that
overflow when scaled by UserUnit. `UserToDeviceMatrix` invokes this validation
and verifies the final DPI-composed affine coefficients are finite before
returning them. `DisplaySize` retains its compatibility-preserving signature;
callers handling externally constructed PageInfo values should call
`Validate` first.


## Checked page coordinate transforms

Use `PageInfo.UserToDisplayMatrixChecked` when page metadata may be
caller-constructed or otherwise untrusted. It validates the page boxes,
normalized rotation (0, 90, 180, or 270), UserUnit, and all resulting affine
coefficients before returning a transform. `DisplayToUserMatrixChecked` applies the
same validation and reports invalid geometry or inversion failure explicitly.
The original `UserToDisplayMatrix` remains for source compatibility; callers
that need an error boundary should use the checked method. Device-matrix
composition uses the checked transform.


## DisplayList coordinate-space contract

Path construction operators are interpreted using the CTM active at the time
each point is created. The resulting path contours and captured clipping
regions are stored in PDF default user space; they are not pre-transformed by
the page CropBox, /Rotate, or /UserUnit. DisplayList command bounds use that
same source space. `Command.Transform` is the single subsequent mapping from
default user space to a backend target space. The compatibility
`BuildPageDisplayList` API leaves this transform as identity, while
`BuildPageDisplayListForDisplay` attaches the checked page transform. A
backend must apply the command transform once, not rewrite the stored geometry
and then apply it again.

`DisplayToUserMatrix` preserves the legacy direct-inverse behavior; untrusted page geometry should use `DisplayToUserMatrixChecked`, which validates the page and reports inversion errors explicitly.


## Conservative path stroke bounds

DisplayList path bounds include the flattened path and its Bezier control hull.
Stroke bounds expand that rectangle by half the effective stroke width; miter
joins additionally use the configured miter limit as a conservative multiplier.
The builder rejects non-finite or inverted bounds after expansion rather than
publishing an unusable spatial bound to renderers or future culling indexes.

Flattening also uses one aggregate per-painted-path segment budget across the
painted contours and every captured active clipping region. Implicit fill/clip
closure edges count toward that budget, preventing many individually small
clip paths from multiplying the configured memory/work allowance.


## ClipStack retained-geometry budget

The standalone `display.ClipStack` bounds both active nesting depth and the
geometry it snapshots. `NewClipStack` retains its original signature and
uses the default point/contour budget; `NewClipStackWithLimits` allows both
ceilings to be configured independently. Each contour is charged for its
points plus one descriptor, so empty contours cannot bypass the allocation
limit. Save/Restore snapshots and restores the accounting state, and Restore
clears discarded path pointers so truncated backing arrays do not retain
large point buffers. Resource-ceiling failures are discoverable through
`display.ErrClipResourceLimit`.


### Stable PDF error classification

`ErrorCode` values are classifications, not Go errors. Use `IsCode(err,
ErrResourceLimit)` to inspect a wrapped PDF error tree; use `errors.Is` only
with an `error` sentinel. DisplayList path flattening and aggregate path/clip
budget checks follow this distinction so resource-limit causes remain
discoverable through contextual `*Error` wrappers.


### ErrorCode interoperability with errors.Is

`ErrorCode` is a stable classification and also implements `error`, allowing
callers to use standard `errors.Is(err, ErrResourceLimit)`. The contextual
`*Error` type implements `Is(error) bool` to match its own code while
preserving normal unwrapping to causes. `IsCode` remains available when callers
need to search every branch of joined error trees, including nested causes
behind differently classified wrappers.


### ClipStack geometry-budget restore semantics

The ClipStack geometry budget is cumulative across active snapshots. A save
records both active depth and retained geometry cost; restoring discards clips
added after that save and releases their point/contour-descriptor cost. A
budget regression test must first successfully push a post-save clip before
restoring it; a rejected push consumes no budget and therefore cannot
demonstrate budget release.


## DisplayList spatial query index

display.SpatialIndex is an optional immutable snapshot of page command bounds.
It builds a balanced bounding-volume hierarchy, enforces a node-count ceiling
before allocation, rejects non-finite or inverted command bounds, and returns
intersecting command indices in original list order. Query rectangles use the
same coordinate space as Command.Bounds (PDF default user space); consumers
must account for Command.Transform when mapping a viewport into that space.
Rebuild the index after mutating the list or command bounds. Edge-touching
rectangles count as intersections. The index does not retain command geometry.


### Target-space viewport queries

SpatialIndex.QueryTransformed accepts a viewport in the backend target space
and the forward command-to-target affine transform (normally Command.Transform).
It inverse-transforms all four viewport corners and queries their enclosing
axis-aligned rectangle in command-bounds space. This is conservative for
rotated and sheared viewports: it may return additional candidates, which the
renderer must still clip precisely, but it will not omit candidates solely due
to the viewport orientation. Singular transforms, non-finite transforms, and
invalid viewports are rejected. For pages whose commands use different
transforms, query each transform group independently or transform bounds into
a shared index space before indexing.


### Bounded spatial query results

Use SpatialIndex.QueryWithLimit or QueryTransformedWithLimit when a caller needs
a hard cap on candidate command indices. The limit is checked before appending
the first result beyond the cap; overflow returns ErrSpatialQueryLimit and no
partial slice. The bounded methods require a positive result limit. Existing
Query and QueryTransformed remain available for compatibility and do not
impose a result-count ceiling. Callers rendering untrusted or very dense pages
should prefer the bounded variants and process smaller viewports when capped.


## Bounded raster tile planning

display.PlanTiles partitions a positive raster target into deterministic
row-major pixel rectangles without allocating pixel buffers. TileOptions caps
the number of planned tiles and the maximum pixels in any individual tile;
the defaults are 512 by 512 pixels, 65,536 tiles, and 4 Mi pixels per tile.
The planner checks tile-count multiplication before allocating its result
slice and rejects plans that exceed either ceiling. The returned descriptors
are scheduling metadata only: renderers remain responsible for bounding
worker concurrency and the aggregate memory of buffers held by active workers.


## Bounded tile rendering scheduler

display.RenderTiles runs tile callbacks in a fixed worker pool. It computes
the largest tile buffer size with checked integer arithmetic, then limits the
worker count to both MaxWorkers and floor(MaxBufferBytes/largestTileBytes).
This conservative ceiling guarantees that the fixed worker scratch
buffers fit the aggregate backing-buffer budget, even when edge tiles are
smaller. Each worker allocates one largest-tile buffer and reuses it for
subsequent callbacks, clearing the active slice before every invocation. The
slice capacity is restricted to its length so callbacks cannot expose unused
scratch storage for smaller edge tiles. The scheduler therefore bounds its
actual scratch backing allocations without depending on garbage-collector
timing. Callbacks must not retain the worker-owned buffer after returning. The first callback error cancels the derived work context and
stops further dispatch. External context cancellation has the same dispatch
behavior, but callbacks must observe their context to stop promptly. The
scheduler waits for already-running callbacks before returning.


## Target-space DisplayList queries for raster tiles

`display.NewTargetSpatialIndex` snapshots each command's conservative source
bounds after applying that command's own affine transform, then builds the
same bounded immutable BVH used by ordinary page-space queries. This avoids
assuming that every DisplayList command shares one transform. The resulting
index is queried by `CommandIndicesForTile` using a tile's target-space pixel
rectangle and a strict candidate limit; returned indices retain original
DisplayList order. The index is a snapshot and must be rebuilt after changing
command bounds, transforms, or list membership. Candidate selection is
conservative: exact path geometry, stroke coverage, and active clipping still
belong to the backend. The helper selects commands only; it does not rasterize
or allocate pixel buffers.


## Bounded path fill coverage rasterization

The DisplayList backend now has a tile-scoped fill-mask primitive. It inverse-maps
a regular N×N sample grid from target pixels into default user space, evaluates
the PDF non-zero or even-odd fill rule, and intersects every captured active
clip region. The output is an 8-bit coverage mask, not a final color image:
stroke rasterization, color spaces, alpha compositing, blend modes, and image
sampling remain separate backend stages. Tile dimensions, destination length,
sample density, total point-in-path evaluations, and transform validity are
checked before raster work. Polygon views are prepared once per tile to avoid
per-sample contour-slice allocations.


## Bounded RGBA fill-mask compositing

`display.CompositeFillMaskRGBA` composites a solid straight-alpha RGBA color
through a tile-sized 8-bit fill coverage mask into a tightly packed RGBA
destination. It uses Porter-Duff source-over math, preserves untouched pixels
for zero coverage/zero source alpha, and validates the exact destination size
before writing. The mask and destination must not overlap. Components are
treated as already-converted output color values: color-space conversion,
blend modes, overprint, soft masks, and image sampling are not implemented by
this primitive. Destination RGB channels use straight (unassociated) alpha.


## Path fill to RGBA tile pipeline

`display.RasterizePathFillRGBA` composes the bounded fill-mask rasterizer
with the solid-color straight-alpha source-over compositor. Callers provide
both the RGBA destination and one-byte-per-pixel mask scratch buffer, so the
pipeline does not allocate another full-tile buffer. It validates tile pixel
arithmetic and exact buffer lengths before rasterizing; a rasterization error
leaves the RGBA destination unchanged. The mask and destination must be
disjoint. This is a path-fill pipeline only; stroke, text, images, general PDF
color spaces, blend modes, and page-level orchestration remain separate.


## Bounded solid path-stroke rasterization

`display.RasterizePathStrokeMask` converts flattened path strokes to an 8-bit
coverage mask using bounded supersampling in target pixels and inverse mapping
to default user space. It currently supports solid strokes, Butt/Round/Square
caps, Miter/Round/Bevel joins, miter limits, and the captured active clipping
intersection. Stroke width and geometry are measured in default user space,
so non-uniform affine transforms are handled by testing in that space.

Dashed strokes are segmented into bounded on-runs before stroke coverage evaluation.
Dash phase is normalized over the finite positive pattern period, and generated
geometry is charged against the aggregate stroke geometry budget. Zero-width PDF
hairlines, exact PDF stroke adjustment, and full conformance edge cases are not
yet implemented. The
sample-work budget accounts for path segment, join, and clip predicates;
this bounds adversarial high-vertex paths as well as large tiles.


## Solid stroke to RGBA tile pipeline

`display.RasterizePathStrokeRGBA` composes bounded stroke-mask rasterization
with the existing straight-alpha source-over RGBA compositor. Callers own the
mask and destination buffers, and exact sizes are validated before rasterizing.
The current solid-stroke subset supports all three PDF cap styles and join
styles; zero-width hairlines remain explicitly unsupported. Dash patterns are segmented into bounded on-runs, with phase carried across vertices and closed-seam runs merged before stroke coverage evaluation.


## Stroke raster numeric safety

The bounded solid-stroke rasterizer validates derived geometry as well as
caller-supplied finite coordinates. Segment deltas and lengths must remain
finite, and the maximum cap/join expansion is checked against every source
point before the destination mask is cleared. This prevents extreme but finite
PDF coordinates or miter settings from silently producing non-finite segment
directions or overflowing stroke outlines. Zero-width hairline
semantics remain explicitly unsupported.


## Stroke coverage test semantics

Stroke coverage is measured by regular-grid supersampling. A stroke centered on
a pixel boundary can correctly produce partial coverage in each adjacent row;
tests that require full coverage place the centerline through the pixel center.
A dedicated regression test preserves the half-coverage boundary case so
antialiasing behavior is not weakened to satisfy a fixture-coordinate mistake.


Full-coverage stroke tests use a stroke width that contains the complete
supersampling footprint of the asserted pixel. Edge coverage remains tested
separately with a one-unit stroke centered on a pixel boundary, where a 2x2
sample grid intentionally produces 50% coverage in each adjacent row.


Round stroke joins fill the outer circular sector between adjacent segment offset
normals. They must not use a full disk around the vertex: the adjacent segment
bodies already cover the inner side, and a full disk introduces coverage outside
the actual stroked outline.


## Aggregate stroke-raster geometry budget

`StrokeRasterOptions.MaxGeometryElements` bounds the aggregate number of path and
active-clip source descriptors and points, plus conservative reservations for
normalized path copies, generated stroke-segment storage, and converted clip
polygon copies. The default is 262,144 elements; callers may raise or lower it
explicitly. Empty contours and empty clip descriptors are charged as well,
preventing descriptor-only inputs from bypassing the budget. Each derived
allocation is reserved before it is created, and budget rejection occurs
before the caller's destination mask is cleared. This budget is independent of
`MaxSampleEvaluations`, which bounds per-sample geometric predicate work. Dash-pattern entries are charged to the same aggregate budget before segmentation; this bounds metadata scanning and zero-entry state transitions as well as generated path geometry.


Closed contours containing exactly two distinct points are a degenerate closed
subpath: their closing edge retraces the only segment. The stroke rasterizer
represents this as one undirected segment, avoiding duplicate reverse segments
and artificial 180-degree endpoint joins. The contour remains closed, so cap
style does not extend either endpoint.


Closed-contour join traversal is bounded by the generated segment count. This
matters for degenerate two-point closed contours, represented by one undirected
segment: they have no corner joins. Non-degenerate closed contours still visit
every vertex, including the last-to-first seam.


Join traversal selects its vertex according to contour topology before indexing:
closed contours use `points[ji]` for each segment-aligned join, while open
contours use the interior vertex `points[ji+1]`. The open-path index is never
evaluated for the final closed seam join.


Stroke join lookup is topology-aware and bounds checked. Closed contours require
one generated segment per retained vertex and resolve the seam with modular
indices; open contours resolve only interior vertices between adjacent segments.
An inconsistent point/segment relationship is reported as an error instead of
causing an index panic during rasterization.


The rasterizer traverses closed and open joins in separate branches. Closed joins
use only cyclic segment indices and are skipped for a single undirected segment;
open joins are limited to interior vertices with an existing successor segment.
This prevents topology-specific indexing from leaking across the two cases.




## Predefined Type 0 identity CMaps

`internal/font.ParsePredefinedCMap` currently resolves `Identity-H` and `Identity-V` without external resources. Both use a two-byte codespace and a compact CID range (source code equals CID); the descriptor exposes vertical mode independently. Unknown predefined names fail explicitly. This is a mapping primitive only: it does not implement vertical metrics, font dictionary assembly, or text positioning.


## Parsed CMap writing mode

Custom CMap programs preserve the optional PostScript `/WMode` declaration.
The parser accepts only integer values 0 (horizontal) and 1 (vertical), and
exposes the normalized mode through `CMap.WritingMode()` and
`CMap.IsVertical()`. The predefined identity CMaps carry the same mode on
their underlying CMap object. This metadata is consumed by later font-layout
work; it does not itself calculate vertical advances or glyph origins.


## CID range destination semantics

For a `begincidrange` record, the final numeric operand is the CID assigned to the first source code in the inclusive source interval. Subsequent source codes map to that CID plus their zero-based offset from the first source code. The parser stores the operand unchanged as the range start; it must not add one. For example, `<8101> <8103> 41` maps to CIDs 41, 42, and 43. Keep test fixtures' destination operand aligned with their asserted first CID.


## CIDFont horizontal width model

`internal/font.ParseCIDFontWidths` parses CIDFont `/W` and `/DW` values after PDF object references have been resolved. It supports both array-form and constant-range `/W` records, retains constant ranges compactly, and applies the PDF default `/DW = 1000` when absent. Explicit ranges are sorted and overlap is rejected to avoid order-dependent lookup. CID bounds and width values are validated, and `MaxEntries` bounds the total number of explicitly described CIDs. The resulting read-only model provides logarithmic range lookup. This layer does not yet resolve font dictionaries, decode streams, or calculate vertical metrics.


## CIDFont vertical metrics

`internal/font.ParseCIDFontVerticalMetrics` parses resolved CIDFont `/W2` and `/DW2` objects. It supports both `/W2` forms: `firstCID [w1y v1x v1y ...]` and `firstCID lastCID w1y v1x v1y`. The `/DW2` pair is interpreted in specification order as default vertical origin Y followed by default vertical displacement Y; when absent the defaults are origin Y 880 and displacement Y -1000. Per-CID metrics expose displacement Y and vertical origin X/Y. Signed finite metric values are retained, constant ranges remain compact, and explicit entries are bounded by `MaxEntries`. This parser consumes already-resolved syntax objects; font dictionary/reference assembly and text-matrix positioning remain integration work.

 
## Type 0 font runtime assembly

`internal/font.Type0Font` is the first unified runtime view over resolved Type 0 font primitives. It joins the Encoding/ToUnicode character map, CIDFont horizontal and vertical metrics, and an optional CIDToGIDMap. Its glyph read operation preserves source code, CID, optional Unicode and optional GID as separate namespaces while returning both horizontal width and vertical origin/displacement. The optional GID map is intentional: CIDFontType0 outlines are not addressed through the TrueType CIDToGIDMap mechanism. `CIDFontMetrics` supplies PDF defaults when either metric table is absent. This is a runtime assembly API, not yet a PDF font-dictionary parser: callers still resolve `/DescendantFonts`, `/Encoding`, `/ToUnicode`, stream filters, and descendant subtype before constructing it.

 
## Type 0 font dictionary assembly

`internal/font.ParseType0FontDictionary` accepts a fully resolved `syntax.Dictionary` and validates the Type 0 font envelope, exactly one descendant CIDFont, descendant subtype, BaseFont names, and CIDSystemInfo. It assembles Encoding/ToUnicode CMaps, horizontal and vertical CID metrics, and the descendant's CIDToGIDMap into `Type0FontResource`. Identity-H/V are supported as names; Encoding and ToUnicode streams require an explicit bounded decode callback because `syntax.Stream.Data` contains encoded bytes. The callback receives the stream dictionary (including Filter/DecodeParms) and a hard output limit. This layer intentionally rejects unresolved indirect references and unresolved Encoding `usecmap` bases rather than silently producing incomplete glyph mappings. CIDFontType2 defaults to Identity CIDToGIDMap; CIDFontType0 does not fabricate GIDs.

 
## Page Font resource integration

The public document API now exposes `Document.PageType0Font` and its context-aware variant. They locate a named `/Font` entry in the page's inherited resource dictionary, recursively resolve the selected font object's indirect references with explicit depth/object/node/copied-byte limits, and pass the resulting graph to the Type 0 dictionary assembler. Encoding, ToUnicode, and CIDToGIDMap streams use the document's existing PDF Filter/DecodeParms parser and bounded content decoder; decoded intermediate buffers are charged to the document-wide decoded-byte budget. The returned `font.Type0FontResource` is independent of resolver cache storage. This is a resource lookup/assembly API; text-showing operators are not yet interpreted against the returned font.


## Type 0 page text interpretation

\`Document.TracePageText\` interprets text objects for Type 0 page fonts and emits glyph records with decoded character identity, Unicode when available, CID/GID, user-space origin, transformed advance, writing mode, font size, and source operator offset. It implements \`BT\`/\`ET\`, \`Tf\`, \`Tc\`, \`Tw\`, \`Tz\`, \`TL\`, \`Ts\`, \`Tr\`, \`Tm\`, \`Td\`, \`TD\`, \`T*\`, \`Tj\`, and \`TJ\`. The interpreter is an extraction/layout primitive; it does not yet load embedded font outlines, apply text rendering modes to painting, or rasterize glyphs.


### Vertical Type 0 glyph placement

The text tracer keeps the text pen origin distinct from the vertical glyph origin derived from the CIDFont \`/W2\` or \`/DW2\` metrics. It applies vertical displacement and character spacing in the vertical direction, preserves the current text rendering mode on each glyph event, and checks transformed glyph coordinates for non-finite overflow. Horizontal spacing and horizontal scaling remain applied in horizontal writing mode.


### Text state and graphics-state stack

Text-state parameters are part of the PDF graphics state. The tracer therefore snapshots and restores the selected Type 0 font, font size, character/word spacing, horizontal scaling, leading, rise, and rendering mode for \`q\`/\`Q\`. The text and text-line matrices are not part of that saved state and remain at their current positions across \`Q\`. The stack is bounded, and underflow or unbalanced saves are rejected.


### CTM and text coordinate spaces

The text tracer tracks the current transformation matrix independently from the text and text-line matrices. The \`cm\` operator concatenates the CTM, while \`q\`/\`Q\` saves and restores it with the other graphics-state text parameters. Each glyph event preserves its text-matrix-derived user-space origin, vertical glyph origin, and advance, and additionally exposes those values after the CTM linear/affine transform. CTM-transformed coordinates are PDF device-space coordinates before any raster backend mapping; they are not pixel positions.


## Bounded SFNT directory access

`internal/font.ParseSFNT` reads an SFNT header and bounded table directory through
`io.ReaderAt`; it does not copy the complete font file. It validates supported
single-face SFNT flavors, table-count and directory-byte budgets, duplicate tags,
directory overlap, and each table's offset/length against the declared source
size. Table payloads are read on demand with a per-font and per-call byte limit.
The parser is a directory/access foundation; TTC collections and checksums remain future work. TrueType `head`, `maxp`, `hhea`, `hmtx`, `loca`, and `glyf` semantic parsing is implemented in bounded layers.


## TrueType horizontal metric tables

`internal/font.ParseTrueTypeMetrics` validates and reads the TrueType `head`,
`maxp`, `hhea`, and `hmtx` tables. It checks the `head` magic number,
units-per-em range, bounding box and `indexToLocFormat`; validates version 1.0
`maxp`/`hhea` records and cross-checks glyph and horizontal-metric counts.
The `hmtx` payload is bounded from those counts, and glyph lookup implements
the format's shared final advance width for glyphs after `numberOfHMetrics`.
This provides validated horizontal metrics for later glyph layout and positioning.


## TrueType loca offset index

`internal/font.ParseTrueTypeLoca` decodes both short (2-byte units) and long
(4-byte) `loca` formats using the validated `head.indexToLocFormat` and
`maxp.numGlyphs` metadata. It requires the companion `glyf` table, reads
exactly the required bounded offset array, and rejects truncated, descending,
or out-of-range offsets. `GlyphRange` returns half-open byte ranges into
`glyf`; equal offsets represent an empty glyph. Simple glyph decoding, composite component parsing, and bounded composite expansion are layered on this index.


## TrueType simple glyph decoding

The font package reads a glyph's exact `glyf` byte range through
`SFNT.ReadTableRange`, avoiding allocation of the complete outline table.
`ParseTrueTypeGlyph` decodes simple glyph headers, bounding boxes, contour
end-point indices, bounded instructions, repeated point flags, and signed or
short-vector X/Y coordinate deltas. It returns design-unit points with their
on-curve state and inclusive contour endpoints. Every decoded point must
fall inside the glyph header's declared bounding box. Empty `loca` ranges
produce empty glyph records. A final alignment byte is accepted only when it is zero;
additional trailing bytes and non-zero padding are rejected. This low-level
decoder returns a typed handoff for composite records; `ExpandTrueTypeGlyph`
resolves those records recursively.


## TrueType quadratic outline paths

`TrueTypeGlyphPath` converts decoded simple-glyph contours into a backend-neutral
path sequence of moves, lines, quadratic Bézier segments, and closes. It
chooses the contour start according to the first/last on-curve rules and inserts
the implied midpoint between consecutive off-curve points, including across
the contour boundary. Coordinates remain in font design units; implied
midpoints use floating-point half units. Composite glyphs can first be
expanded with `ExpandTrueTypeGlyph`, then passed through this same path
converter. `TrueTypePath.Bounds` computes axis-aligned bounds including
interior extrema of quadratic segments, and `TrueTypePath.Transform` applies
a finite affine matrix to a defensive copy while preserving fractional
design-unit coordinates. Conversion to a target renderer's curve
representation remains a separate stage.


## TrueType composite component records

`ParseTrueTypeCompositeGlyph` performs bounded parsing of composite glyph component records. It validates component GIDs, argument encodings (signed XY offsets or unsigned point indices), mutually exclusive transform flags, F2Dot14 scale/matrix values, offset flag conflicts, optional instructions, and component/instruction byte budgets. The result preserves original flags and is consumed by `ExpandTrueTypeGlyph`, which recursively loads child outlines, applies component transforms, supports XY and point-matching placement, concatenates contours, and enforces cycle, depth, component, point, contour, and byte budgets. Offset scaling and grid rounding are applied to XY placement; `USE_MY_METRICS` remains a metrics-selection concern for later font assembly.


## TrueType composite outline expansion

`ExpandTrueTypeGlyph` provides the unified glyph-loading entry point. Simple
glyphs pass through the bounded point decoder; composite glyphs are recursively
expanded into the same `TrueTypeGlyph` representation. Component matrices are
applied in design units, scaled/unscaled XY offset flags are respected (the
platform-dependent unspecified case currently uses unscaled offsets), and
point-matching arguments align a transformed child point with an already
assembled parent point. Expanded child contours are appended with adjusted
end-point indices, so the result can be sent directly to `TrueTypeGlyphPath`.

Expansion tracks the active GID chain to reject cycles and enforces independent
limits for recursion depth, total component instances, total expanded points,
per-glyph points/contours, glyph bytes, and instruction bytes. Transformed
coordinates are rounded to the integer design-unit representation currently
used by `TrueTypeGlyphPoint`; retaining fractional transformed coordinates and
executing TrueType hint instructions are not part of this stage.


## TrueType outline path edge-case validation

TrueTypeGlyphPath has regression coverage for single-point on-curve and off-curve contours, coincident points, empty glyphs, multiple contours, and malformed contour endpoint metadata. FuzzTrueTypeGlyphPath exercises bounded arbitrary point/contour metadata and checks that successful results contain balanced, well-formed contour command sequences with a segment count bounded by the input geometry. Fuzz execution remains part of the validation workflow; adding the target does not imply a fuzz campaign has already been run.


## TrueType composite glyph alignment validation

Composite `glyf` records accept at most one trailing alignment byte, and that byte must be zero. This matches the simple-glyph decoder's padding policy and prevents arbitrary trailing data from being silently accepted. The composite parser continues to bound the complete glyph range before reading or interpreting component records.


## TrueType USE_MY_METRICS resolution

`ExpandTrueTypeGlyphWithMetrics` preserves the existing outline-only expansion API and adds an explicit metric-aware entry point. The returned horizontal metric follows the unique composite component marked `USE_MY_METRICS`, recursively through nested composites. A composite without the flag retains its own `hmtx` metric. Ambiguous multiple flagged components are rejected rather than resolved by component order. The metric resolver traverses only the selected inheritance chain and applies a depth bound; outline expansion retains its independent point, component, glyph-byte, and recursion budgets.


## TrueType fractional composite outlines

`ExpandTrueTypeGlyphPrecise` returns a separate float64 point representation and retains fractional coordinates through nested F2Dot14 transforms, scaled offsets, and point matching. Grid rounding is applied only to component XY offsets when the glyph requests `ROUND_XY_TO_GRID`; transformed outline points are not rounded at each nesting level. `TrueTypePreciseGlyphPath` converts this representation directly into the shared quadratic `TrueTypePath`. The legacy int16 `ExpandTrueTypeGlyph` and `TrueTypeGlyphPath` APIs remain unchanged for compatibility. Precise coordinates are checked for finiteness and bounded to ±2^30 design units; existing expansion depth, point, contour, component, glyph-byte, and instruction budgets are retained.


## TrueType precise expansion with inherited metrics

`ExpandTrueTypeGlyphPreciseWithMetrics` combines the float-coordinate composite outline path with the existing bounded `USE_MY_METRICS` resolver. It returns the high-precision expanded outline and the selected horizontal metric together, including nested metric inheritance. The integer and precise APIs therefore share one metric-selection implementation and retain the same multiple-marker and cycle rejection rules. Composite point concatenation does not double-charge the total-point budget: decoded leaf points are charged once, matching the legacy expansion budget semantics.


## TrueType precise glyphs in PDF user space

`TrueTypePreciseGlyphToPDF` is the coordinate-space boundary for a decoded precise outline and its resolved horizontal metric. It applies one shared scale factor, `fontSize / unitsPerEm`, to outline coordinates, advance width, and left side bearing, then translates the outline to the supplied PDF baseline origin. No Y-axis inversion is applied because TrueType design coordinates and default PDF user space are both y-up. Negative font sizes intentionally mirror the glyph; zero font size yields a zero-sized outline and metrics. Units-per-em, finite scale, baseline, outline coordinates, and converted metrics are validated before returning an independent path copy.


## Type 0 CID-to-TrueType PDF glyph resolution

`Type0Font.ResolveTrueTypeGlyph` joins the source character code, Encoding CMap, CID, CIDToGIDMap, precise composite outline expansion, and PDF user-space conversion. The PDF CIDFont `/W` or `/DW` width remains authoritative for horizontal text displacement; embedded TrueType `hmtx` is used for the outline's left side bearing and the bounded `USE_MY_METRICS` resolution chain, not as a replacement for the PDF width. Vertical advance and origin values from `/W2` and `/DW2` are converted from PDF text-space units using `fontSize / 1000`. The API returns the consumed source-code length on post-decoding outline failures so callers can retain precise stream diagnostics.


## Embedded CIDFontType2 FontFile2 programs

A Type 0 CIDFontType2 resource may retain a bounded embedded TrueType program from its descendant FontDescriptor /FontFile2 stream. The stream is decoded through the document's existing filter/budget callback, copied into owned storage, and validated as a single-face TrueType SFNT. The resource builds the validated head/maxp/hhea/hmtx metrics and loca index lazily over the retained bytes, making precise glyph expansion available through `Type0FontResource.ResolveTrueTypeGlyph`. CIDFontType0, absent FontFile2 programs, unsupported FontFile3/CFF programs, and TTC collections remain explicit boundaries; text decoding and metric tracing continue to work without an embedded outline.


## Type 0 writing-mode-specific displacement

The Type 0 TrueType resolver applies only the metric family selected by the
Encoding CMap writing mode. Horizontal writing uses the CIDFont /W or /DW
width and emits displacement (w0, 0). Vertical writing uses /W2 or /DW2,
emits (0, w1y), and carries the vertical origin separately. Both metric
families remain present on the decoded glyph record for diagnostics, but
inactive metrics do not affect text positioning. The embedded TrueType hmtx
advance is never substituted for PDF text displacement.


## Page text trace font reuse and regression coverage

TracePageText resolves each named Type 0 font resource at most once per trace call and reuses the immutable runtime font for repeated Tf selections. The cache is local to the operation: it does not introduce document-global state or cross-call synchronization requirements. Text layout regression tests cover horizontal and vertical displacement, text-matrix and CTM transformation, glyph origins, event budgets, and truncated character codes. An Identity-H fuzz target exercises malformed and arbitrary source-code byte sequences.


## Type 0 TrueType glyph DisplayList integration

`BuildPageTextDisplayList` composes bounded page text tracing with the selected Type 0 resource's embedded FontFile2 resolver. Each glyph command retains its encoded code, CID/GID, optional Unicode, font resource, font size, writing mode, and text rendering mode. TrueType quadratic segments are preserved as vector commands; composite outlines use the existing bounded precise expansion path. The text matrix, horizontal text scale, and graphics CTM are applied once to glyph geometry, while the optional page display transform remains on the command. An aggregate outline-segment budget prevents unbounded page command growth. Type 3, CIDFontType0/CFF outlines, text clipping semantics, and missing embedded-font fallback remain explicit unsupported boundaries.


The backend-neutral `display.Glyph` command model is covered by focused regression tests that verify glyph identity, paint metadata, and exact quadratic control/end-point preservation. The segment-kind ordering is kept aligned with the normalized TrueType path command sequence.


For glyph outlines, PDF horizontal text scaling acts on the glyph-local X axis before the text matrix and graphics CTM. Consequently, after a rotated text matrix the scaled axis may contribute to either device-space axis (for example, the `B` coefficient under a 90-degree rotation). Transform regression tests assert this composition rather than assuming horizontal scaling always changes only device X.


## Explicit boundary for text clipping rendering modes

The glyph DisplayList bridge supports PDF text rendering modes 0-3 (fill,
stroke, fill-and-stroke, and invisible). Modes 4-7 also intersect the active
clipping path with the glyph outlines. Since the current DisplayList has no
text-clip command or persistent text clipping state, these modes return
ErrUnsupported rather than emitting an incomplete command that silently
drops clipping. Invalid rendering-mode values are rejected defensively.


## Invisible text in glyph DisplayLists

PDF text rendering mode 3 is retained as a metadata-only display.Glyph command. It preserves the source character code, CID/GID, Unicode mapping, font resource, font size, writing mode, device origin, and page transform, but carries no outline segments and requests neither fill nor stroke. This allows searchable/selectable OCR or accessibility text layers to survive DisplayList construction even when the page font has no usable embedded outline. The command's zero-area bounds identify its text origin; it does not claim to represent visible painted geometry.

### Quadratic glyph outline flattening

The backend-neutral `display.Glyph` model retains quadratic Bézier segments so vector-capable consumers can preserve their curves. For raster backends that already consume flattened `display.Path` contours, `Glyph.Flatten` provides a bounded conversion adapter. It preserves fill/stroke intent and contour closure, uses caller-selected user-space tolerance, validates finite coordinates and contour command order, and enforces both a subdivision-depth ceiling and an aggregate emitted-edge budget. The adapter deliberately does not synthesize stroke width, caps, joins, or dash state: those values belong to the PDF graphics state active when the text was traced and must be supplied by the caller before using the path stroke rasterizer. The original quadratic Glyph remains unchanged and should be preferred by vector backends.

### Glyph stroke-state propagation

`Glyph.FlattenWithOptions` accepts the active PDF stroke parameters when converting a stroked glyph into a rasterizer-facing `Path`. The resulting path carries line width, cap, join, miter limit, dash array, and dash phase, matching the fields consumed by ordinary path rasterization. Stroke parameters are validated only for glyphs whose paint mode includes stroking; fill-only and invisible glyph conversion does not require an artificial stroke style. Dash arrays are defensively copied so display-list geometry does not alias mutable caller state. The caller remains responsible for supplying the graphics state captured at the glyph's text-show operation; this adapter does not infer it from font data.

### Text glyph graphics-state capture

Each `TextGlyphEvent` now carries the stroke parameters active at its text-show operator. Rather than duplicating PDF graphics-state parsing, `TracePageText` reuses `TracePageGraphicsState` snapshots and associates the latest preceding snapshot by content-stream offset. This preserves the existing q/Q stack behavior and ExtGState inheritance for line width, caps, joins, miter limit, dash pattern, and phase. The DisplayList producer scales line width and dash metrics by the CTM's maximum scale, matching ordinary path tracing's page-user-space convention, and copies the style onto the emitted `display.Glyph`. Dash slices are copied per event and per emitted glyph so later state changes cannot mutate earlier glyph commands.

`display.Glyph.FlattenCapturedStroke` is the direct consumer path for this captured metadata: it builds `GlyphPathOptions` from the glyph's stored stroke fields and delegates to `FlattenWithOptions`, so raster consumers do not need to reconstruct or separately retain the text-show graphics state.

Legacy `Glyph.Flatten` remains paintable for stroked glyphs by supplying the PDF default line state (width 1, butt cap, miter join, miter limit 10). Callers that have the actual page graphics state should use `FlattenCapturedStroke` or `FlattenWithOptions`; those entry points retain strict validation and do not silently substitute defaults for missing captured state.

### Text clipping and combined page display lists

PDF text rendering modes 4–7 paint glyphs with the same fill/stroke combinations as modes 0–3 and additionally add their glyph outlines to a pending text clipping path. The path becomes active only at the closing ET operator. `TextGlyphEvent` therefore records its BT/ET object identity and ET byte offset. The text display-list builder emits one deferred `display.Path` clip command at that offset, after the glyph commands in the text object.

`BuildPageCombinedDisplayList` and `BuildPageCombinedDisplayListForDisplay` merge path and text commands by their source content-stream offsets. This is necessary because path painting between a text-show operator and ET must occur before the new text clip takes effect. The combined builder replays q/Q and every emitted path-clip command in source order, attaching the active intersection to subsequent glyph and path commands and restoring the stack across Q. `TracePagePaths` remains the source of ordinary W/W* clip geometry; deferred text clip commands are marked with `TextClip` so consumers can distinguish their origin. Glyph flattening preserves the active clip regions and the glyph's own clipping intent for downstream consumers.

### Zero-width PDF hairline strokes

A PDF stroke width of zero is a hairline: it is rendered one target-space unit wide, independent of the current transformation matrix. The stroke rasterizer handles this by transforming the centerline and active clipping geometry into target space, then invoking the ordinary bounded stroke pipeline with a one-unit width. Non-finite transformed geometry and geometry-budget exhaustion are rejected before destination pixels are modified.

Dash lengths and phase remain defined in source user space. For hairlines with a dash pattern, on-runs are therefore split before the centerline is transformed; the resulting target-space path is rasterized as a solid sequence of runs. Negative and non-finite widths remain invalid.


Hairline conversion also has a dedicated Go fuzz target. It varies bounded source contours, affine transforms, optional dash state, and active clips; successful conversions must retain finite target-space geometry, normalize the stroke width to one target unit, consume dash state before transformation, preserve clip metadata, and leave source geometry unchanged. The target uses a fixed geometry budget; adding it does not imply that a fuzz campaign has been executed.


Stroke join triangle classification uses a scale-normalized orientation determinant rather than multiplying raw coordinate differences. This prevents finite large-coordinate geometry from overflowing cross products and being misclassified as inside a join triangle. When coordinate subtraction itself overflows, the predicate scales the original coordinates before computing normalized differences. The result is used only for sign classification, so it remains independent of triangle winding.


Round-join hit testing avoids raw squared-distance arithmetic. It uses `math.Hypot` for the radius check, then scales the point-to-vertex vector before evaluating the two outer-sector cross-product signs. This prevents finite large coordinates from producing `Inf > Inf` false negatives or overflowing sector products while preserving the existing outer-sector-only join semantics.


Miter joins are constructed from the normalized sum of the adjacent unit segment directions. The miter length ratio is `2 / |prev + next|`; this avoids the ill-conditioned division of two line-intersection determinants for near-reversing segments. The miter limit is checked before expanding the vertex, and non-finite or unrepresentable expansion falls back to the bevel wedge. The turn sign uses an FMA determinant.


Round-cap endpoint membership uses `math.Hypot` rather than comparing squared distances. This avoids false-positive cap coverage when both the point distance squared and radius squared overflow to infinity, while retaining the same Euclidean-radius boundary.


Stroke-segment hit testing normalizes the point-to-start delta before longitudinal projection and perpendicular-distance evaluation. If subtracting opposite-sign finite coordinates overflows, it scales the coordinates before subtraction. Segment bounds and square-cap extensions are compared in that normalized scale, preventing unbounded intermediate dot/cross products while preserving Euclidean cap checks.


Stroke-segment hit testing validates finite sample coordinates, endpoints, direction, positive segment length, and a finite non-negative radius before projection. Invalid and zero-length derived segments are rejected explicitly, preventing NaN comparisons from reaching the coincident-point fast path. Valid subnormal-length segments remain supported.


Stroke segment construction is centralized in `newStrokeSegment`. Contour normalization must remove consecutive duplicate vertices and a repeated closing vertex before edge construction; if a zero-length edge reaches the constructor, it is treated as an invariant violation instead of being silently skipped. This keeps the segment list aligned with the normalized contour topology while retaining representable subnormal edges.


Stroke join construction validates its finite source geometry before deriving offsets. Bevel and miter joins reject non-finite offset vertices before triangle-orientation tests; finite input coordinates and a finite radius alone do not guarantee their sum remains representable. This prevents unordered comparisons involving infinities or NaNs from influencing raster coverage.


Miter geometry is derived by `strokeMiterGeometry`, which computes the ratio from the hypot of the sum of adjacent unit directions and returns the normalized outward bisector. An exactly reversing pair has no defined bisector and is rejected; near-reversing pairs retain a finite large ratio so the configured miter limit can select bevel fallback without unstable determinant division.



### Fill-raster geometry budget

The fill rasterizer accounts for aggregate contour and active-clip complexity
before constructing per-tile polygon descriptor slices. Its independent
`MaxGeometryElements` limit charges each contour descriptor, each active-clip
descriptor, and every source point that point-in-path evaluation may traverse.
This budget complements, rather than replaces, the sample-predicate
budget. A separate `MaxPointEvaluations` limit (default 64 Mi) bounds the
product of sample count and aggregate source-point count, preventing two
individually bounded inputs from multiplying into excessive worst-case CPU
work. Budget validation precedes destination clearing, preserving failure
atomicity for rejected geometry.



### Fill-raster finite-coordinate preflight

The aggregate fill-geometry preflight validates every source point in fill
contours and active-clip contours with finite-coordinate checks. This happens
before polygon-view allocation and destination clearing, so NaN/Inf input
cannot flow into point-in-path predicates and invalid-geometry rejection
preserves the caller's prior mask. A bounded fuzz target exercises finite
contour topology, optional active clips, and repeatability of the raster
result.


### Zero-area contour handling

The shared point-in-path predicate skips contours that do not contain a
non-collinear triple. This prevents a degenerate line or repeated-vertex
contour from becoming filled merely because a sample lies on one of its
segments. Non-degenerate contours retain boundary-inclusive semantics. The
area-existence check scales coordinate differences before cross products to
avoid overflow for large finite input coordinates.


### Fill predicate numeric stability

The point-in-path predicate uses one scaled orientation-sign calculation for
winding transitions, even-odd ray crossings, and point-on-edge classification.
The even-odd rule determines whether a crossing lies to the right of the
sample from the orientation sign and edge Y direction; it does not construct
the ray intersection X coordinate. This avoids avoidable determinant and
intersection overflow/underflow while preserving boundary-inclusive behavior.


The fill orientation predicate normalizes all finite input coordinates by their largest magnitude before subtraction, then normalizes the resulting deltas before evaluating the determinant. The zero-area contour predicate uses the same coordinate-first strategy. This avoids overflow for opposite-sign finite extremes and retains scale-relative handling of tiny geometry.


The fill predicate uses half-open Y intervals for scan-ray crossings: horizontal edges contribute no crossing, and a vertex shared by two edges is counted by at most one edge. Self-intersections are evaluated by the selected PDF fill rule (winding number for NonZero, crossing parity for EvenOdd). Boundary points, including self-intersection points, remain inside by the documented boundary-inclusive contract.


Fill rasterization passes fill and active-clip contours through the same boundary-inclusive point-in-path predicate. Repeated consecutive or closing vertices do not alter the represented polygon coverage; zero-area active clips contain no points and therefore exclude all fill samples. Geometry budgets are charged against original source descriptors and points before any polygon views are built.




The fill rasterizer transforms fill and active-clip contours once into target
space before sampling. Samples are tested directly in that same space, avoiding
per-sample inverse-transform rounding and ensuring that fill and clip geometry
use exactly the same transformed vertices as an explicitly transformed path.
Transformed coordinates are validated before the destination mask is cleared,
so affine overflow is rejected atomically. The shared point-in-path predicate
retains its scale-relative boundary roundoff envelope for boundary-inclusive
classification; winding and even-odd crossing predicates remain exact-sign
tests.


### Stroke raster active-clip validation

Before allocating converted clip polygons or clearing the destination mask,
the stroke rasterizer validates every point in every active clipping contour.
NaN and positive/negative infinity are rejected with the clip, contour, and
point indices. This mirrors fill-raster preflight and preserves failure
atomicity: malformed clipping geometry cannot silently influence stroke
coverage or partially overwrite a caller's mask.


### Affine fill-raster metamorphic fuzzing

The fill-raster affine fuzz target compares two independently prepared inputs:
source-space fill and active-clip contours rasterized with an affine transform,
and the same contours explicitly transformed before identity-space rasterizing.
It varies all six affine coefficients, skips singular or numerically unsupported
matrices, and compares every output mask byte. This continuously checks that
fill and clipping geometry share one target-space transform path rather than
drifting through separate coordinate conversions.


### Affine stroke-raster determinism fuzzing

The stroke raster fuzz target generates bounded path vertices, line caps and
joins, optional dash patterns, active clipping contours, and invertible affine
transforms. It rasterizes each generated case twice and compares the complete
coverage masks. This exercises the interaction among user-space stroke
geometry, target-space sampling, dash segmentation, and clipping without
allowing unbounded fuzz inputs or singular transforms into the comparison.


Stroke active clipping converts validated contour slices into polygon views
through a stroke-owned helper. This keeps the stroke rasterizer independent
from fill-raster implementation details and prevents fill-only cleanup from
removing a helper still required by stroke clipping.


The stroke rasterizer now builds active-clip polygon views locally at the
conversion site. This deliberately avoids a package helper dependency for a
small operation and preserves the rule that contours with fewer than three
points enclose no clipping area.


### Stroke dash-segmentation output invariants

A bounded fuzz target varies finite polyline vertices, open/closed topology,
positive dash lengths, and signed dash phases. For every successful
segmentation it verifies matching run topology, finite coordinates, no
zero-length adjacent edges, and output accounting within the geometry budget.
Numerical-precision and resource-budget rejections remain valid outcomes for
adversarial inputs.


### Dash phase periodicity

The stroke dash fuzz target checks that adding two complete dash periods
preserves the exact segmented on-runs, their open/closed topology, and every
generated coordinate. Its bounded binary-fraction inputs keep this
metamorphic comparison exact.


### Zero-length edge invariance

The stroke dash fuzz target duplicates every generated input vertex and
requires the resulting segmentation to remain exactly unchanged. Inserting
zero-length edges must neither consume dash phase nor alter run topology or
coordinates; it must also not turn a successful segmentation into an error.


### Odd-length PDF stroke dash arrays

The stroke pipeline accepts finite non-negative dash arrays of either parity. When
the array has an odd number of entries, its logical sequence repeats the source
array once so dash/gap parity continues alternating across the repetition
boundary, as required by PDF stroke semantics. The effective repeated period
is checked for floating-point overflow. The `d` graphics-state operator and `/D` ExtGState parser accept the same
odd-length semantics and validate the effective period for overflow. Ordinary
stroke rasterization and hairline pre-splitting share equivalent validation
and phase-state behavior; the logical repetition is represented by an
index/count pair, avoiding an expanded duplicate array allocation.


### Defensive dash-state construction

Dash segmentation validates its pattern and phase at the segmentation boundary,
not only at public rasterization entry points. The dash-state constructor
returns validation errors instead of discarding them, so empty/all-zero arrays,
negative or non-finite entries, non-finite phases, and unrepresentable effective
periods cannot reach modulo/index operations or a zero-progress state loop.
The validated initial state is copied by value for each subpath, preserving
PDF's per-subpath phase restart without repeating validation or sharing mutable
phase progress between contours.


### Dash segmentation at closed-path seams and zero-length entries

Zero-length dash/gap elements are retained as legal pattern entries and skipped
by the dash state machine without changing path distance. A zero-length gap
therefore joins adjacent on-intervals into one stroke run, while a zero-length
dash contributes no painted interval. For closed subpaths, on-runs that cross
the closing seam are concatenated in traversal order so the seam remains an
interior join rather than becoming two artificial end caps. A run covering the
entire closed perimeter is emitted as a closed contour with the duplicate
terminal point removed.

### Type 0 quote text-showing operators

`TracePageText` interprets both quote text-showing operators in addition to
`Tj` and `TJ`. The single-quote operator advances the text line by the active
leading before decoding its string. The double-quote operator first updates
word and character spacing, then performs the same line advance and string
show. Operand shape and finite spacing/matrix state are validated before
glyph events are emitted. The interpreter remains a Type 0-only tracing path;
simple-font resource assembly and glyph painting are separate capabilities.

### PDF simple-font Encoding object parsing

The internal font package exposes `ParseSimpleEncoding` for resolved PDF
`/Encoding` values. Predefined names select immutable 256-entry vectors;
dictionary values select an optional `/BaseEncoding` and apply `/Differences`
runs, where integer entries reset the next character code and following names
replace consecutive glyph slots. The caller supplies the subtype-specific
default when `/Encoding` is absent and resolves indirect references before
parsing. Unicode lookup continues to prefer a font's ToUnicode CMap over
glyph-name fallback. ParseSimpleFontDictionary now composes this encoding with
validated simple-font metadata and the /Widths plus /MissingWidth table.
The caller must first resolve all indirect references and supply the correct
subtype-specific default encoding. This remains a document-independent
resource model; page-resource lookup and simple-font text tracing are separate work.

### PDF simple-font width metrics

`ParseSimpleFontWidths` converts the `/FirstChar`, `/LastChar`, and `/Widths`
entries into a fixed 256-code width view. It validates exact range length and
finite non-negative metrics. Unspecified character codes use the font
descriptor's `/MissingWidth`, or zero when absent. The parser deliberately
does not resolve indirect objects; the document resource layer owns reference
resolution and subtype-specific required-field policy.


### Page-level PDF simple-font resource resolution

`Document.PageSimpleFont` and `PageSimpleFontContext` resolve a named simple font from the page's inherited `/Resources /Font` dictionary. The selected font graph is expanded with explicit depth, object, node, and copied-byte limits, so indirect `/Encoding` and `/FontDescriptor` values are resolved before `ParseSimpleFontDictionary` runs. The default encoding is StandardEncoding for Type1/Type3, WinAnsiEncoding for TrueType, and the Symbol or ZapfDingbats vector for those named BaseFonts; callers may override it through `PageSimpleFontOptions`. Resolution participates in the document task budget and supports context cancellation. This API assembles metadata, encoding, and widths; it does not yet trace simple-font text-showing operators or resolve Type3 charprocs.


### Simple-font character-code decoding

`SimpleFontResource.DecodeCodes` converts a simple-font byte string into ordered
glyph records. Each record preserves its source byte and offset, effective
glyph name when defined, optional Unicode mapping, and text-space width.
ToUnicode wins over glyph-name fallback; unknown mappings remain explicitly
unmapped. This is a decoding primitive only: it does not interpret text-showing
operators, apply text matrices/spacing, or resolve Type 3 CharProcs.


### Simple-font page text tracing

`Document.TracePageText` can select page-level simple-font resources as well
as Type 0 fonts. Simple-font events populate `TextGlyphEvent.SimpleGlyph`
and `HasSimpleGlyph`; the legacy `Glyph` field remains reserved for Type 0
events. Horizontal displacement uses the simple-font width table, character
spacing, word spacing, and horizontal scaling. Unicode currently comes from
the effective encoding's glyph-name fallback; per-font ToUnicode integration
is a follow-up. Simple fonts are horizontal in this tracing path.


### Simple-font ToUnicode integration

The page simple-font resolver accepts an optional indirect `/ToUnicode` stream.
It decodes the stream's declared filter chain under a dedicated byte limit and
the document decoded-byte budget, then parses the result with the bounded
CMap parser. The parsed CMap is retained on `SimpleFontResource.ToUnicode`
and is consulted before glyph-name Unicode fallback when tracing simple-font
text. A malformed non-stream value, invalid filter chain, oversized decoded
program, or malformed CMap is reported rather than silently ignored.


## TrueType Unicode cmap validation boundary

TrueType Unicode cmap parsing accepts supported Format 4 and Format 12 subtables
only when their encoding-record offsets lie beyond the cmap record array.
Format 4 validates word-aligned glyph-array offsets and the canonical terminal
segment. Format 12 validates its reserved field, exact group payload length,
bounded group count, ordered scalar-value ranges, and excludes UTF-16 surrogate
code points. These checks reject malformed mappings before glyph lookup and
keep Format 12 allocation bounded independently of the source table size.

## Simple-font ToUnicode decode ownership

A parsed `SimpleFontResource` retains its document-resolved `/ToUnicode` CMap.
`DecodeCodes` uses that retained map whenever the caller does not supply an
explicit CMap, so resource-level parsing and text decoding cannot silently
diverge. An explicit argument remains an intentional per-call override.
Unicode lookup still falls back to the effective glyph-name encoding only when
the selected ToUnicode map has no mapping for the source byte.

## PDF CMap source uniqueness

After parsing and sorting compact `bfrange` and `cidrange` intervals, the CMap
validator also checks individual `bfchar` and `cidchar` sources against those
intervals. A source code cannot be declared both as an individual mapping and
as part of a range in the same mapping domain. The check uses ordered interval
search rather than expanding ranges, preserving bounded memory use for large
CMaps.

## TrueType glyf record padding

The `loca` range for a glyph may include up to three zero-valued alignment
bytes after its logical payload. Both simple- and composite-glyph parsers share
the same bounded padding validator, accepting this suffix while rejecting
non-zero trailing data and suffixes longer than three bytes. This keeps strict
payload validation compatible with padded `glyf` records.


## SFNT table allocation portability

`SFNT.ReadTable` and `SFNT.ReadTableRange` validate both the configured byte
budget and the current platform's maximum `int` before converting lengths for
slice allocation. A caller may raise `MaxTableBytes`, but that cannot make an
allocation length representable on a 32-bit target when it is not. This guard
prevents integer-wrap panics while retaining the existing lazy `ReaderAt`
table access model.


## SFNT physical table range validation

After validating each table against the file and directory bounds, the SFNT
reader sorts a temporary directory copy by physical offset and rejects
overlapping non-empty table ranges. Lookup order remains sorted by tag and
zero-length tables do not create false overlap failures. This prevents two
independent logical tables from aliasing the same bytes and being interpreted
under conflicting formats.


## Embedded TrueType program budget

ParseTrueTypeFontProgram applies a dedicated MaxFontProgramBytes limit before
copying the caller's byte slice into retained program storage. The default is
128 MiB; non-positive values select that default. This whole-program budget is
separate from MaxTableBytes, which continues to bound individual lazy SFNT
table reads. Horizontal metrics are read with ReadTableRange for exactly the
bytes implied by maxp.numGlyphs and hhea.numberOfHMetrics, avoiding an
unnecessary copy of trailing table padding or opaque suffix bytes.


## TrueType glyph and font-wide bounds

When loading an embedded TrueType program, the font loader walks the validated
loca index and reads only the ten-byte header of each non-empty glyph. Each
glyph header must have a non-inverted bounding box fully contained by the
font-wide head bounding box. This also validates composite glyph header
bounds without expanding their component graphs, while empty glyphs require no
header read. The scan is bounded by maxp.numGlyphs and uses range-limited
glyf reads.


## TrueType maxp 1.0 profile

The 32-byte version 1.0 maxp table is decoded into all fourteen profile
limits in addition to numGlyphs. The parser validates maxZones (which must be
one or two) and retains the point, contour, instruction, stack, storage,
function, and composite-component ceilings for downstream glyph and
hinting validation. These fields are not inferred from glyph payloads; later
outline validation must compare actual decoded maxima against the declared
profile.


## TrueType maxp outline profile cross-validation

Embedded TrueType loading now decodes each non-empty simple glyph and checks its
actual point count, contour count, and instruction byte length against the
corresponding maxp 1.0 maxima. Composite glyph records are parsed and their
direct component count and instruction byte length are checked against
maxComponentElements and maxSizeOfInstructions. These checks reject internally
inconsistent resource declarations before a font program is accepted.
Expanded composite point/contour totals and recursive component depth are
validated in a separate memoized component-graph pass described below.


## TrueType composite outline expansion validation

The embedded-font profile validator now resolves composite component references
with memoized depth-first traversal. It rejects component cycles, enforces
maxCompositePoints and maxCompositeContours against recursively expanded
component totals, and verifies maxComponentDepth. Empty glyph references
contribute zero points and contours. Traversal has an independent hard nesting
ceiling of 64 to prevent hostile maxp declarations from causing unbounded
recursion. Component transforms and point-attachment placement do not change
these count totals and are not applied by this validation pass.


## Aggregate TrueType composite graph work budget

Composite outline profile validation also applies a font-wide ceiling of 1,048,576
component references across the memoized graph traversal. This is independent
of maxp's per-glyph `maxComponentElements`: a font cannot multiply a large
per-glyph allowance across many glyphs to force unbounded aggregate traversal.
Each outgoing edge is charged once when its composite glyph is expanded;
memoized glyphs do not incur repeated edge charges. Cycle detection, the hard
nesting ceiling, and the declared expanded point/contour/depth checks remain
in force.


## TrueType expanded outline versus glyph header bounds

Precise glyph expansion validates decoded outline points against each glyph's
own `glyf` header bounding box. For composite glyphs this check runs only after
nested component transforms, scaled/unscaled XY placement, and point-attachment
alignment have been applied, so a declared box cannot conceal transformed
points outside its bounds. Simple glyphs receive the same point-containment
check. This validates point extents; it does not substitute curve-extrema
bounds for the TrueType header's point-based glyph bounds.


## Shared TrueType outline bounds validation

Integer-coordinate and precise-coordinate glyph expansion share the same
point-level validation predicate for glyf header bounding boxes. Both APIs
check simple glyph points and fully assembled composite points after component
transforms and placement. Precise coordinates are checked before conversion or
rounding, and inverted header boxes are rejected. This is a point-containment
check, not a curve-extrema calculation.


## TrueType composite transform numeric behavior

Composite transforms decode signed F2Dot14 coefficients into a 2×2 matrix.
The expansion paths apply the complete matrix to each point, including
negative scale and mixed-axis terms; precise expansion retains fractional
results while integer expansion rounds the final placed point. Precise
placement rejects non-finite or excessive intermediate and final coordinates.
A fuzz target exercises the signed F2Dot14 coefficient and design-unit input
ranges, requiring every successful result to remain finite and bounded.


Composite XY offsets are transformed by the component matrix only when
SCALED_COMPONENT_OFFSET is set. UNSCALED_COMPONENT_OFFSET preserves the
design-unit offset; when neither flag is present, this implementation uses
the unscaled behavior for compatibility. ROUND_XY_TO_GRID rounds the resolved
offset after optional scaling and before it is added to transformed points.
Setting both offset-mode flags is rejected as malformed.


## TrueType metrics and loca cross-validation

Metric-aware integer and precise glyph expansion require the loca glyph count to equal maxp.numGlyphs from the supplied TrueType metrics. This prevents combining an outline index with a metric profile describing a different glyph set; both entry points share the same preflight check.


## TrueType horizontal phantom-point inheritance

Metric-aware expansion carries the selected component's left and right horizontal phantom points through its component matrix and XY placement. The composite advance width is derived from the transformed phantom-point distance, and its left side bearing is derived from the composite xMin and transformed left phantom point. Point-attached USE_MY_METRICS placement is rejected until the resolver can obtain the required assembled parent-point translation.


## TrueType path geometry fuzz coverage

The TrueType path geometry fuzz target generates structurally closed paths with
arbitrary IEEE-754 coordinates and affine coefficients. It checks that a
successful transform preserves segment count, emits only finite coordinates,
and never mutates its input. Successful bounds results must be finite and
ordered. Generated paths are capped at 30 segments per fuzz case so malformed
or adversarial input cannot turn the test itself into an unbounded allocation.


## CIDToGIDMap fuzz coverage

The CIDFontType2 CID-to-GID stream parser has a fuzz target covering arbitrary
big-endian mapping bytes, odd-length rejection, exact and one-byte-short
resource budgets, lookup boundaries, and source-buffer immutability. Successful
maps are checked entry-by-entry against the original big-endian stream.


## Inline images in content streams

The content lexer treats inline-image payloads as opaque binary data rather than
ordinary PDF tokens. After BI, the content parser reads a bounded name/value
dictionary through ID; the lexer then consumes the required single PDF
whitespace separator (treating CRLF as one line-ending separator), scans for an
EI marker preceded by whitespace and followed by a delimiter, and resumes
normal tokenization after the marker. The returned content operation preserves
the decoded inline dictionary and a defensive copy of the original image bytes.
MaxInlineImageBytes defaults to 64 MiB per inline image.

The EI rule is necessarily heuristic: arbitrary image bytes can contain the
same whitespace-EI-delimiter sequence as the terminator. Without codec-specific
length knowledge or successful image decoding, no byte-only scanner can
mathematically distinguish every embedded occurrence from the actual marker.
The parser documents and tests its boundary rule, rejects missing separators,
missing terminators, duplicate dictionary keys, and over-budget payloads, and
does not claim that opaque image bytes have been decoded or rendered.


### Content-stream parser adversarial coverage

`internal/content` now has a second fuzz target that feeds arbitrary bounded byte streams through the complete lexer/parser state machine, rather than only generating a framed inline-image payload. Successful parses are checked against configured operation, operand, inline-image data, and inline-image dictionary budgets; all outcomes must leave caller-owned input unchanged. This is fuzz coverage, not a claim of full content-stream semantic interpretation.


## Inline-image metadata validation

The new internal `image` package provides `InspectInlineImage` for the parsed
BI dictionary. It normalizes the standard W/H/BPC/CS/IM abbreviations, rejects
collisions between abbreviated and full keys, validates positive dimensions,
sample depths and image-mask rules, and recognizes DeviceGray, DeviceRGB,
DeviceCMYK, plus a constrained Indexed color space over those device spaces.
Packed row size and total uncompressed sample bytes are computed with checked
integer arithmetic and bounded by configurable pixel/sample ceilings. This
metadata estimate is not a compressed-stream length and does not bound a
codec's internal peak memory. Indirect color-space resolution, named resource
lookup, filter decoding, ICC/Cal color spaces, codec decoding, and pixel
allocation are deliberately not claimed by this layer.


### Inline-image filter decoding

The image package translates inline-image /Filter and /DecodeParms entries
into the existing bounded content filter chain. It supports Flate, LZW,
RunLength, ASCIIHex, and ASCII85, applies aligned predictor parameters, caps
encoded input and decoded sample bytes, exposes a caller reservation hook for
temporary filter/predictor buffers, and verifies exact packed sample length.
DCT/JPEG, JPX/JPEG2000, and JBIG2 image codecs and indirect/named color-space
resolution remain unsupported.


### Inline-image sample-to-pixel conversion

`ConvertInlineSamples` expands validated packed samples to row-major RGBA8
under an explicit output-byte ceiling. It handles DeviceGray, DeviceRGB,
DeviceCMYK, and Indexed palettes; reads 1/2/4/8/16-bit samples with per-row
padding; and applies the optional Decode array before device-color conversion.
Indexed lookup tables are bounded by their declared high index. Image masks
are rejected at this boundary because their paint color is supplied by the
graphics state, not by the image dictionary. This layer does not resolve
indirect objects or named color spaces and does not decode JPEG-family/JBIG2
image codecs.


The RGBA conversion path has a dedicated fuzz target. It feeds bounded arbitrary
sample buffers and dimensions through validated gray-image layouts and checks
that malformed lengths or sample contents return errors rather than panicking.


`DecodeInlineRGBA` is the end-to-end caller entry point for supported inline
images. It composes the existing encoded-input/filter/sample-byte limits with
the separate final RGBA allocation ceiling and returns caller-owned pixels.
The two budgets remain independent because compressed/filter scratch buffers
and final raster output have different lifetimes and ownership.


### Display-layer RGBA images

`NewRGBAImage` creates an immutable image snapshot by validating tightly packed
RGBA8 dimensions and copying caller-owned bytes. A `KindImage` display command
can retain that snapshot without exposing mutable pixel storage. The tile
rasterizer maps target pixel centers through the inverse image-to-target affine
transform, samples nearest-neighbor, and composites straight-alpha pixels
source-over into a caller-owned RGBA tile. Tile bounds, buffer lengths,
transform invertibility, and transformed sample coordinates are validated
before writes. This is a backend-neutral display primitive; PDF content-stream
operator/resource resolution and automatic image-command emission are still
separate integration work.


RGBA image construction also has an explicit allocation boundary:
`NewRGBAImageWithOptions` enforces a caller-selected maximum byte count for
the defensive pixel copy. `NewRGBAImage` uses the documented 512 MiB default.
The budget is checked before allocating the immutable snapshot.

### Inline-image DecodeParms without a filter

A dictionary-valued inline-image `/DecodeParms` (including the `/DP`
abbreviation) requires a corresponding `/Filter`. The filter parser rejects
this structurally inconsistent combination with an error before indexing the
per-filter parameter slice. A null DecodeParms value remains a no-op when no
filter is present. This keeps malformed input on the normal error path rather
than allowing a runtime panic.

### Page Image XObject decoding

`Document.DecodePageImageXObject` resolves a named page `/XObject`
resource to an indirect stream, verifies `/Subtype /Image`, and decodes the
currently supported Flate, LZW, RunLength, ASCIIHex, and ASCII85 filter chain
using the document's decoded-byte reservation. It resolves only the image
metadata fields needed by the current pixel pipeline; it deliberately does not
expand unrelated entries such as `/SMask` into memory. Reference traversal,
metadata copies, encoded stream bytes, sample bytes, and final RGBA bytes have
separate caller-configurable limits. The returned RGBA slice is caller-owned.

The current XObject path supports DeviceGray, DeviceRGB, DeviceCMYK, and
Indexed sample conversion. It explicitly rejects image masks, color-key or
explicit `/Mask`, soft-mask `/SMask`, named resource color spaces, and
unsupported codecs rather than silently rendering incomplete transparency or
color. It returns decoded pixels but does not yet interpret the content-stream
`Do` operator, image placement matrix, interpolation, or emit a
`KindImage` display command; those remain the next integration boundary.

The shared stream DecodeParms parser now also honors LZW `/EarlyChange`
(only 0 or 1), matching the existing LZW decoder option rather than silently
using the default when a file explicitly selects the alternate value.

PNG predictor row validation uses the DecodeParms geometry (`Colors × Columns × BitsPerComponent`) rather than the image dictionary dimensions. Fixed PNG predictors 10–14 consume rows without per-row filter bytes; predictor 15 consumes one selector byte per row. Regression fixtures must keep the image width and DecodeParms `/Columns` consistent, and malformed partial rows remain rejected.

Inline-image filter parsing validates `/DecodeParms` before returning for an
absent `/Filter`: dictionary and array parameters without a filter are
malformed, while a null value remains a no-op. PNG predictors 10–14 select a
fixed row filter and therefore have no per-row selector byte; predictor 15
carries a selector byte on each row. Sub-filter test fixtures encode byte
deltas from the prior pixel (using `Colors × BitsPerComponent` to determine
bytes per pixel), not already reconstructed sample bytes.

### Image XObject invocation tracing

`TracePageImageXObjectInvocations` records each page-content `Do` operator in
source order together with the active CTM. Its deliberately narrow interpreter
handles `q`, `Q`, and `cm`, validates their operands and stack discipline,
and leaves resource lookup, image decoding, Form XObject recursion, clipping,
and display-list emission to later stages. A trace entry is therefore a
placement candidate, not proof that the named resource is an image.

### Image XObject display-list integration

`BuildPageImageDisplayList` traces page `Do` operators, resolves XObject
subtypes, decodes Image XObjects, and emits `display.KindImage` commands at
the original content offsets. The image transform maps top-to-bottom RGBA
sample coordinates through the PDF image unit square and the active CTM;
the display-space variant additionally applies the checked page transform.
Image commands inherit active path clips in combined page display lists, and
the RGBA command rasterizer evaluates those clips in PDF user space.

Form XObjects are intentionally not expanded by this image pass. Nested Form
content, image masks, soft masks, and unsupported image color/filter features
remain explicit limitations rather than silently being treated as raster
images.

### Form XObject parsing foundation

`ParsePageFormXObject` resolves a named page Form XObject, validates its
required BBox and optional Matrix, decodes and parses its content stream under
the content parser's limits, and reports resource names from its own
`/Resources` dictionary. If that dictionary is absent, page resources are
inherited. This is a parsing primitive only: nested `Do` execution, Form
matrix/CTM composition, BBox clipping, recursion/cycle handling, and merging
Form-generated commands into the page DisplayList remain separate work.


### Form XObject invocation tracing

A parsed Form snapshot can trace its own `q`, `Q`, `cm`, and `Do`
operators with `FormXObject.TraceInvocations`. The trace starts from the
caller's CTM composed with the Form's /Matrix, preserves source offsets and
resource names, and enforces a graphics-state stack budget. Each child
invocation also carries the enclosing Form's local BBox and the fixed
invocation-time transform for that clip; subsequent Form-local `cm` operators
change child placement without moving the enclosing clip. Recursive child
resource resolution, clip-stack composition across nested Forms, and emitting
Form display-list commands remain separate integration work.


### Decoded stream budget error classification

The content decoder exposes a stable `ErrDecodedByteLimit` sentinel when an
unfiltered stream exceeds its decoded-output ceiling. The document layer maps
that condition to `ErrResourceLimit`, rather than classifying a valid but
oversized stream as malformed PDF input. This preserves the distinction
between invalid syntax and caller-imposed resource ceilings.


### Form-local resource scope retention

A parsed Form snapshot retains its resolved resource dictionary privately. The
shared XObject-name resolver reads the /XObject category from the supplied
scope and validates that named entries are indirect references. Page-level
Form parsing uses the same resolver, and tests establish that a Form with its
own /Resources cannot accidentally resolve a sibling that exists only in the
page resource dictionary. This is the resource-scope foundation for recursive
Form expansion; nested decoding and DisplayList emission remain future work.


### Parsing child Forms from caller resource scopes

Form stream parsing is now separated from page-index lookup. The page API resolves
its named reference and delegates to a shared stream parser; an internal child
parser resolves names from the parent Form's retained resource dictionary and
passes that same scope as the inheritance fallback. Child Forms can therefore
be parsed without reacquiring the document lock or accidentally consulting
page-only resources. Recursive traversal, cumulative budgets, cycle detection,
and DisplayList emission are still separate integration steps.


### Form XObject tree clip metadata

Recursive `TracePageXObjectTree` results preserve the enclosing Form's
invocation-time `/BBox` and `ClipTransform` on each child invocation. The
clip transform is captured when the Form is invoked and is not recomputed from
later Form-local `cm` changes. Page-root XObject records have no enclosing
Form clip. This is tracing metadata only; Form painting, clip-stack composition,
and DisplayList emission remain separate work.


### Complete Form ancestor clip stack

Each `FormXObjectTreeInvocation` now carries `Clips`, an outermost-to-innermost
snapshot of every enclosing Form `/BBox` and its invocation-time transform.
The existing `ClipBBox` and `ClipTransform` fields remain as aliases for the
nearest enclosing clip to preserve source compatibility. This avoids losing
an outer Form's clipping constraint when a nested Form is invoked. Consumers
must apply all entries as an intersection; the trace API still does not emit
paint commands or perform clipping itself.


### Form-local vector path DisplayList foundation

The path interpreter can now start from an explicit caller CTM and inherited
clip intersection. The original page path API continues to start from identity.
A parsed Form can use this entry point through `TracePaths`: the initial
transform is caller CTM multiplied by the Form `/Matrix`, and the transformed
Form `/BBox` is installed as an inherited clip before interpreting operators.
Because it is part of the baseline graphics state, balanced `q/Q` saves and
restores retain the BBox constraint.

`FormXObject.BuildPathDisplayList` emits only vector path commands from that
Form stream. It does not recursively expand nested XObjects, emit text, or
merge Form commands into the page's combined DisplayList; those remain explicit
follow-on integration tasks.


### Recursive Form vector path DisplayList

`BuildPageFormPathDisplayList` recursively expands page-invoked Form XObjects
using each Form's resolved resource scope. Path commands and nested Form
invocations are merged in source operator order; the returned slice order is
the authoritative hierarchical paint order, while each command's
`ContentOffset` remains local to its source content stream. Caller CTMs,
Form matrices, and Form-local concatenations are composed at each level.
Ancestor Form `/BBox` clips are copied into descendant path commands.

This API is deliberately path-only. Image XObjects and text are omitted.
Clipping paths created by ordinary path operators in an ancestor Form are not
yet propagated through nested `Do` calls, and the builder does not replace
the page's combined path/text/image DisplayList.


### Form paths in the page Combined DisplayList

The page Combined DisplayList builders now include recursively expanded Form
vector paths alongside the existing page path, text, and image commands.
Commands from a Form subtree carry the root page-level `Do` byte offset for
cross-stream ordering; stable append order preserves the internal order of
parent and nested Form commands because child-stream offsets are not comparable
to page-stream offsets. The display-space builder applies the page's
user-to-display transform to those Form path commands.

When page clipping state is replayed over the combined list, the Form's already
captured BBox and Form-local clip regions are retained and intersected with
the page-level clip stack. This integration remains path-only for Form
contents: nested Form images and text are not yet emitted, and ordinary
ancestor Form path clips are not yet propagated through nested `Do` calls.


The display command exposes `PreserveActiveClips` for producers whose clip
stack has already been captured in a nested graphics context. Combined-list
clip replay uses this marker to add page clips without discarding or duplicating
the Form-local clip stack; ordinary page path commands continue to use the
page replay as their authoritative clip snapshot.

### Recursive Form Image DisplayList

`BuildPageFormImageDisplayList` recursively visits Image XObjects invoked by page-level and nested Form XObjects. Each lookup uses the active Form's resolved `/Resources` scope, and decoding delegates to the shared bounded Image XObject stream decoder. The image pixel transform includes the complete caller/Form/local CTM chain and maps top-to-bottom sample rows into PDF user space.

Every emitted image command captures the enclosing Form `/BBox` clip stack from outermost to innermost in page user space. The display-space variants attach the checked page user-to-display transform to the image command and its clip transform. Form stream decoding, nesting depth, XObject visit count, image sample/output sizes, and cancellation remain bounded by the existing parser and image options.

This is a dedicated image-only recursive builder. Its emitted commands carry hierarchical `PaintOrder` keys, and ordinary Form-local `W`/`W*` clipping is replayed at nested `Do` boundaries (including `q`/`Q` restoration). Form-local text is still not emitted, so the combined list is not yet a complete Form content interpreter. Each builder enforces a configurable aggregate retained RGBA-byte budget through `ImageXObjectOptions.MaxTotalPixelBytes`; the combined builder shares one 512 MiB default budget between page-level and recursive Form images.

### Recursive Form images in the page Combined DisplayList

The combined user-space and display-space builders now also invoke the bounded
recursive Form image builder. Form-local Image XObjects therefore appear in the
page-level combined command list with their decoded RGBA payload, composed
pixel transform, and captured ancestor Form BBox clips.

Form path and image commands now carry hierarchical source-offset keys. Parent
commands before and after nested `Do` invocations therefore sort around child
commands in their actual execution order. Form-local text emission remains
unsupported, and this is not yet a complete Form content interpreter.


### Aggregate image budget regression boundary

The Form image DisplayList regression suite verifies cumulative accounting across
multiple `Do` invocations of the same Image XObject: two retained 1×1 RGBA
commands require eight bytes, a seven-byte budget fails, and an eight-byte
budget succeeds. This checks invocation-level retained payload accounting,
not transient codec memory.


### Form-scoped font resource assembly

Parsed `FormXObject` snapshots retain their effective resource dictionary and
the owning `Document`. The owner association prevents a Form's indirect font
references from being resolved against an unrelated document object table.

`Document.FormType0Font` and `Document.FormSimpleFont` assemble named fonts
from the Form's effective `/Resources /Font` scope. Their cancellable variants
share the same bounded reference expansion, stream decode leases, CMap limits,
and font-program limits as the page font APIs. The page APIs use the same
resource-scope helpers, avoiding divergent font parsing behavior.

This is resource resolution only: Form text operators are not yet interpreted
into glyph events or merged into the recursive Form DisplayList.


### Form XObject text operator tracing

The page text interpreter is shared by page and Form streams through injected
font-resource resolvers. `Document.TraceFormText` uses the parsed Form's
effective font scope and starts its text CTM at the caller transform composed
with the Form `/Matrix`. It interprets the same text object, font selection,
spacing, positioning, text-show, and TJ adjustment operators as page text
tracing. Glyph events preserve Form-local text coordinates while their CTM and
device-space fields include the invocation transform.

Form text glyph events now receive line-graphics-state snapshots from a
Form-stream interpreter. It tracks q/Q restoration, cm, line width, line cap,
line join, miter limit, and dash array/phase, using the PDF initial graphics
state defaults. This makes Form glyph stroke metadata reflect supported local
operators instead of always using defaults. Form-local /ExtGState resource
resolution (gs), recursive nested-Form text expansion, and glyph-outline
emission into the combined path/image/text PaintOrder are not yet implemented.


## Form text in combined DisplayLists

Page-invoked Form XObjects contribute glyph commands to the page combined DisplayList. The emitter reuses the Form-local text interpreter and glyph-outline pipeline, roots each command's hierarchical paint key at the page Do offset, and retains the Form's BBox/text clipping when page-level clip state is replayed. The display-space combined builder attaches the checked page transform after Form glyph geometry has been placed in page user space.

Nested Form text is expanded recursively using each Form's effective resource scope. Local text and child Do events are merged by hierarchical source offsets; ancestor BBox/path clips are carried into child glyph commands, while each child contributes its own BBox and local text clips. Traversal observes cycle, depth, object-count, decoded-byte, and cancellation limits.




### Aggregate geometry budget for combined page DisplayLists

Both combined page DisplayList entry points propagate the remaining segment
allowance through page text, recursive Form paths, Form image clip snapshots,
and recursive Form text before those components allocate retained geometry.
Form image traversal receives only the capacity left after earlier components;
page-level clip replay receives the capacity left after all component lists
have been built. During replay, active page clips, q/Q snapshots, and command
snapshots share one peak-live allowance, while Form image clip flattening and
its command-owned copy are preflighted together. The final merged-list check
remains as a defensive retained-output validation. A zero public limit selects
65,536 segments; internal zero-remaining calls use a one-segment sentinel so
they cannot accidentally select the standalone default.


### Aggregate budget regression for replayed page clips

The aggregate geometry regression suite covers page clipping paths after graphics
state replay. The clipping path's own geometry and its retained active-clip
contour on subsequent image commands both consume the combined segment budget.
This guards the requirement that clip-state replay precede aggregate validation.


### Recursive Form glyph-outline budget

Page-invoked Form text expansion keeps a traversal-wide glyph-outline segment
counter. Each emitted glyph outline, including those produced by nested child
Forms, consumes the same configured limit. Per-Form builders retain their
individual early guards, while the shared traversal counter prevents nested
Forms from multiplying the glyph-outline budget. This counter covers glyph
outline segments; the combined DisplayList aggregate budget separately covers
retained paths and active clipping contours.


### Recursive Form image cancellation boundary

The cancellable recursive Form image DisplayList builder checks the caller context
before page XObject tracing, after tracing completes, throughout recursive
invocation traversal, and before returning a successful list. The underlying
page invocation tracer is not itself context-aware, so cancellation during that
stage is observed immediately after it returns; it is not an interruptible
parser operation.


### Recursive Form decoded-byte accounting

Every parsed Form stream contributes its decoded stream size to one traversal-wide
budget. Accounting validates non-negative values and checks the increment against
remaining capacity before addition, so integer overflow cannot wrap the total
below the configured limit. Child parsing also receives the remaining budget as
an early decode bound.


Image XObject decoding retains a decoded-byte lease for the returned packed
sample buffer until RGBA conversion completes. The filter decoder's internal
leases cover intermediate stages; this caller-side lease accounts for the
final sample slice during the overlapping output allocation.


The DecodeWithBudgetLease API transfers ownership of the final decoded-buffer
lease to its caller. The caller must release it when the returned bytes are no
longer live. Image XObject conversion uses this API so packed samples remain
accounted from before allocation until RGBA conversion completes; the legacy
DecodeWithBudget API retains its original release-before-return behavior.


Predictor-stage decoded buffers follow the same lease ownership rules as filter
outputs. The predictor output reservation is acquired before allocating the
second buffer while the filter output remains live; on success the predictor
lease is transferred with the final slice, and on reservation or decode failure
the still-live filter lease is released during error cleanup.


Page-level and recursive Form image DisplayList builders transfer ownership of
their freshly decoded RGBA pixel slices into immutable display.RGBAImage
values. This avoids a second full-size pixel allocation during command
construction. The general NewRGBAImage constructors continue to make
defensive copies; the explicit NewRGBAImageFromOwnedPixels API requires the
caller to relinquish all access after a successful transfer.


### RGBA image ownership-transfer retention bound

The ownership-transfer constructor preserves zero-copy behavior when the input
slice capacity equals its pixel length. If a caller supplies a short slice view
into a larger backing array, the constructor compacts the visible RGBA payload
before retaining it. This prevents a small image from pinning an arbitrarily
large caller allocation outside the configured pixel-byte budget. Validation
errors leave caller ownership unchanged.


The ownership-transfer RGBA constructor has an additional caller precondition:
its input must be a dedicated allocation, not a subslice of a larger backing
array. This cannot be verified from Go slice metadata because a full-slice
expression can restrict capacity without changing the backing allocation.
Builders may use the transfer path for freshly allocated decoder output;
callers with arbitrary slices should use the defensive-copy constructor.


Page-level image DisplayList construction checks its context before tracing page
content. A pre-canceled request therefore returns the context error without
parsing content streams or allocating the image-invocation list.


Page image DisplayList construction rechecks cancellation after its synchronous,
non-context-aware XObject invocation trace. This prevents cancellation during
that phase from being hidden by a trace error or an empty result.


### Recursive Form image cancellation after local tracing

Within each recursive Form image traversal, cancellation is rechecked after
Form-local path tracing, BBox clip conversion, and invocation tracing. These
operations are synchronous and do not accept a context, so cancellation cannot
interrupt them; the immediate post-phase checks ensure it is observed before
their results are consumed or their errors are returned.


### Recursive Form image cancellation after resource resolution and decoding

After context-aware XObject resolution, image decoding, and Form stream parsing,
the recursive image builder rechecks the caller context before consuming results
or returning operation errors. If cancellation races with malformed input or a
resource failure, the caller receives the context error rather than a misleading
parse/decode classification.


### Image XObject cancellation during decode failures

The shared Image XObject decoder checks cancellation after filter decoding and
after RGBA sample conversion, including their error paths. Cancellation takes
precedence over a simultaneous malformed-stream or pixel-conversion error.
When a decoded-sample lease has already been returned, the cancellation path
releases it before exiting.


### ASCII85 shorthand capacity and budget accounting

ASCII85 output capacity is calculated from encoded tuples and the four-byte
`z` shorthand rather than from encoded input length. Whitespace is ignored,
and each shorthand token closes the current tuple. The same upper bound drives
the decoded-buffer reservation and actual output allocation, so valid shorthand
streams are not rejected by an undersized buffer and their expanded output is
covered by the byte budget.


### ASCII85 partial tuples and bounded scratch decoding

ASCII85 decoding uses a fixed four-byte scratch buffer per tuple because the
standard-library decoder requires four bytes of destination space even for a
partial final tuple. Only produced bytes are appended to the result buffer,
whose capacity is estimated and reserved separately. This preserves exact
decoded-byte limits without allocating or reserving padding solely to satisfy
the decoder's destination-buffer contract.


### ASCII85 whitespace validation

The ASCII85 parser ignores only tab, line feed, form feed, carriage return,
and space, matching the standard decoder's accepted whitespace set. NUL and
other control bytes are invalid both in the encoded payload and after the
required terminator; they must not be silently treated as whitespace.


### PDF predictor parameter validation

Every filter stage validates its Predictor parameter before decoding. The
accepted values are 0 (the API default for Predictor 1), 1, 2, and 10–15.
Reserved and negative values are rejected instead of being silently treated
as an unfiltered stream. Predictor transforms remain restricted to Flate and
LZW stages when a transform above 1 is requested.


### Predictor/filter compatibility validation

Predictor values above 1 are accepted only on FlateDecode/Fl and
LZWDecode/LZW stages. The decoder validates this pairing before reading or
decoding the stage, and before reserving intermediate output buffers. Invalid
combinations therefore fail deterministically without spending decode budget
or allowing malformed stream bytes to mask the parameter error.


### LZW EarlyChange parameter validation

An explicitly supplied /EarlyChange parameter is valid only on LZWDecode/LZW
stages and must be exactly 0 or 1. The filter-chain validator rejects misplaced
or out-of-range values before consuming encoded bytes or reserving decoded
buffers. An omitted parameter retains the PDF default of 1.


### Object-stream DecodeParms/filter pairing

Object streams reject /DecodeParms when no /Filter is present and reject
the LZW-only /EarlyChange key when the supported filter is /FlateDecode.
These dictionary-level compatibility checks run before opening the decompressor,
so malformed or misplaced parameters cannot trigger stream decoding.


### Object-stream header fuzz coverage

A bounded fuzz target exercises attacker-controlled /N, /First, header tokens,
member offsets, and selected member indexes through the object-stream parser.
The target caps both input size and declared object count so fuzzing focuses on
parser robustness without turning the harness into an unbounded allocation test.


### Object-stream decoder fuzz coverage

A second bounded fuzz target exercises the object-stream decode boundary rather
than only the decoded member-header parser. It varies unfiltered payloads,
FlateDecode input, unsupported filters, and invalid DecodeParms/Filter pairings.
Encoded input and decoded output are each capped at 64 KiB; this keeps fuzzing
focused on decoder panic resistance and bounded decompression behavior.


### Exact-capacity RGBA ownership compaction

When the owned-pixel constructor receives a slice whose visible capacity exceeds
its length, it now compacts into a freshly allocated slice with exactly the
visible length as capacity. This avoids retaining an oversized backing array
and avoids relying on append growth behavior, which may itself over-allocate.
Inputs whose capacity already equals their length still transfer ownership
without a copy; as documented on the API, a caller must not pass a restricted-
capacity view into a larger hidden backing allocation.

### Form decoded-byte budget integer width

Recursive page Form text traversal keeps the remaining decoded-byte budget in
int64 from subtraction through child parse options. No narrowing conversion to
int is performed when propagating the budget to nested Form streams.


### Exact-capacity accounting for unfiltered stream copies

The no-filter decode path returns an independent caller-owned copy and reserves
its decoded-buffer lease before allocation. It now allocates with `make` at the
exact input length and copies into that storage, so the retained capacity cannot
exceed the byte count charged to the lease. `DecodeWithBudgetLease` keeps that
lease with the returned slice until the caller invokes its release function.


### Combined DisplayList page clipping replay

The combined page DisplayList replays completed page-level `W`/`W*` clipping
paths from the path trace at their terminating operator offsets, alongside
`q`/`Q` graphics-state saves and restores. This ensures page clips reach Image
XObject commands even though clip-only paths are intentionally omitted from
visible path commands. Clip geometry is flattened under the caller's segment
budget and flattening errors are propagated rather than silently dropping a
clip. Form-local clip stacks remain precomputed by recursive Form traversal and
are not replayed as page-level state.


### Combined DisplayList clipping replay call contract

The page clipping replay helper receives both the page path trace and explicit
limits for graphics-state depth and flattened clip segments. All callers,
including standalone text DisplayList construction and focused unit tests, pass
these arguments explicitly. Tests that model page clipping supply a
`PathPaint` clip event rather than relying on a visible path command to mutate
clip state; clip-only paths are not necessarily emitted as paint commands.


### Form path paint filtering and cancellation checkpoints

Recursive Form path DisplayLists omit paths whose only effect is to establish a
clipping region; the clip remains in the active graphics state inherited by
subsequent nested invocations. Tests therefore count only painted child paths
and separately inspect their inherited clip stacks. Form image traversal
checks cancellation after non-context-aware path and invocation tracing; tests
pin the cancellation result and the current Err-check checkpoint counts so
future traversal changes cannot silently weaken cancellation handling.


TrueType composite expansion preflights each simple glyph's point count from its bounded header and contour-endpoint prefix before decoding point flags, coordinate deltas, or allocating decoded point arrays. The tree-wide MaxTotalPoints allowance is checked against this count in both integer and precise expansion paths; full glyph parsing still performs all structural and coordinate validation after the preflight succeeds.


Composite TrueType expansion transforms child points directly into the parent result slice after checking the child's point count against the remaining per-glyph allowance. Integer and precise paths avoid component-sized transformed and placed scratch slices; point attachment computes its translation from the selected child point before appending. The legacy placement helpers remain available for isolated validation and compatibility tests.


Composite expansion checks both point and contour contributions against the remaining per-glyph limits before transforming or appending a child component. Fresh parser-owned contour-end and instruction buffers are transferred to precise expansion results rather than copied; composite instruction buffers are likewise transferred to the resulting glyph. This avoids redundant metadata allocations while retaining ownership isolation because the parsed buffers are newly allocated for the current expansion.


For the first component of a composite glyph, expansion transfers the freshly allocated child point and contour-end buffers to the parent result and applies its XY transform in place. This avoids allocating and copying a second full-size outline buffer at each recursive level. Later components continue to append because point attachment may depend on points already assembled in the parent. The donated child result is not retained or cached, so in-place mutation does not affect another consumer.


Composite component assembly reserves the complete point and contour-end contribution before writing a component. The integer and precise append paths use slices.Grow once per component, extend to the final length, and fill the reserved range directly. Existing point and contour budget checks still run before reservation.


Regression tests compare donated first-component transforms with compatibility placement for scaled offsets and ROUND_XY_TO_GRID. They also pin rejection of point attachment when no parent points have yet been assembled.


Glyph quadratic flattening reports every segment-budget exhaustion through `display.ErrGlyphSegmentLimit`, including the case where subdivision succeeds geometrically but emitting another leaf would exceed the remaining output budget. Segment-index context is added with `%w` wrapping, so callers can classify resource exhaustion with `errors.Is` without discarding the local outline diagnostic.


The quadratic glyph flattener returns the `ErrGlyphSegmentLimit` sentinel directly when its remaining leaf budget is exhausted. The owning glyph segment adds the segment index with `%w`, preserving both contextual diagnostics and reliable `errors.Is` classification.


Form-image expansion applies a traversal-wide clip-snapshot budget. Before emitting an image command, it bounds the flattened working clip geometry and the command-owned deep copy together; the retained charge is carried across sibling and nested Form invocations. This prevents each image from independently consuming the full clip allowance.


Recursive Form path expansion enforces a traversal-wide retained-geometry segment ceiling. Each emitted path command is charged for both its painted contours and all active clipping contours before it is appended, preventing sibling and nested Forms from multiplying an otherwise per-path limit.


Recursive Form path expansion replays q/Q and W/W* clipping events with a per-Form incremental tracker. Nested Do snapshots are requested in content order, so each operation is consumed once rather than rescanning the Form stream from its beginning for every child invocation. Each snapshot remains a deep copy, preserving ownership and preventing child traversal from mutating its parent's graphics state.


### Recursive Form image clip replay

Recursive Form image expansion uses one incremental path-clip tracker per Form
content stream. Since Form `Do` invocations are visited in source order, each
`q`/`Q` graphics-state transition and completed `W`/`W*` clip event is consumed
once. Image and nested-Form invocations obtain independent deep-copy snapshots
at their offsets; a `Q` restore therefore removes clips introduced inside the
saved graphics state without replaying the preceding Form stream for every
invocation. Snapshot ownership and the existing flattened/command clip budget
remain unchanged.


Form clip-state replay also caps the tracker-owned active and saved `q` snapshots
at 65,536 path segments. The tracker preflights each `q` clone and each newly
activated clipping path before allocation, and releases the discarded active
geometry from its retained charge when `Q` restores a saved state. This bounds
nested graphics-state snapshots independently of the later flattened display
clip budget.


The incremental Form clip tracker also accounts for snapshots handed to callers,
not only its own active and saved graphics states. `SnapshotAt` charges the copied
path segments against the same 65,536-segment ceiling before cloning; recursive
path/image traversal releases that charge after the child walk or image command
has finished consuming the snapshot. This prevents repeated `Do` invocations
from accumulating untracked caller-owned clip copies while preserving independent
snapshot ownership.

Snapshot release accounting is keyed to the returned slice allocation, so releasing
the same snapshot twice is harmless and cannot accidentally debit another live
snapshot's charge.

- Form 图像命令成功接管解码像素后立即清空解码器持有的切片引用；即使后续变换不可绘制或命令构建提前返回，也不会让解码结果继续持有已转移的像素缓冲区。

- Form 图像像素预算必须在像素所有权转移前捕获解码 RGBA 字节数；命令接管后解码切片会清空，累计预算仍按捕获值计费。

- 路径裁剪状态跟踪器在复制初始裁剪区域前必须验证其总线段数不超过几何预算；超限输入以资源限制错误拒绝。

Form clip snapshot budget rejection is non-mutating: when a requested clone would
exceed the peak live-geometry ceiling, the tracker leaves existing snapshot
charges intact and permits a retry at the same content offset after a caller
releases an earlier snapshot.

### Image XObject API nil-receiver validation

The public page-image decode entry points reject a nil *Document with
ErrInvalidInput before attempting to acquire a document task slot. The
non-context API inherits the same behavior through its context-aware
implementation. This keeps invalid caller state on the documented error path
instead of allowing a nil-pointer panic.

### Document nil-receiver behavior

Public lifecycle and source-access methods handle a nil *Document without
panicking. Size returns zero and Budget returns nil because their signatures
cannot return errors; Close and ReadAt return structured ErrInvalidInput errors.
This policy complements operation APIs that already reject nil receivers and
keeps invalid caller state out of document locks and resource accounting.

### Nil-receiver validation for page and content APIs

Public page metadata, encoded content access, decoded content access, and
content parsing methods reject a nil *Document with structured ErrInvalidInput
before touching the document lock or task budget. Context-free decode methods
inherit the same validation through their context-aware implementations.

### Nil-receiver validation for image XObject decoding

Both public image XObject decoding entry points reject a nil *Document with
structured ErrInvalidInput before accessing the document-scoped task budget.
The context-free method inherits the same validation through the context-aware
implementation, and a regression covers both public calls.

### Nil-receiver validation for Form and font resource APIs

Page Form parsing, recursive Form-tree tracing, page Type 0 font lookup, and
Form-scoped Type 0 font lookup reject nil *Document receivers with structured
ErrInvalidInput before accessing the document task budget or lock. Context-free
wrappers inherit the same behavior from their context-aware implementations.

### Nil-receiver validation for DisplayList builders

Page image, recursive Form image/path, and recursive Form text DisplayList
builders reject nil *Document receivers at their context-aware entry points.
The receiver check precedes cancellation checks and document budget access, so
invalid receivers consistently produce structured ErrInvalidInput. Regression
coverage exercises user-space and display-space entry points.

### Nil-receiver validation for page and Form DisplayList builders

The page path, page text, combined page, and standalone Form text DisplayList
builders now reject nil Document receivers directly. Path/combined builders
retain their existing flatten-option validation precedence; after valid options,
a nil receiver returns structured ErrInvalidInput before page lookup or tracing.

### Nil-receiver validation for text and graphics tracing

Page text tracing, Form text tracing, and page graphics-state tracing reject nil
Document receivers at their public entry points. Form-null validation remains
first in Form text tracing; valid Form arguments with a nil receiver return the
standard structured ErrInvalidInput instead of a misleading ownership error.

### Form snapshot and document-bound resource lifetimes

A parsed Form retains an immutable-by-convention operation snapshot that can be
used by the standalone Form invocation tracer after its owner Document closes.
Operations that resolve Form-local font resources remain Document-bound and
must return ErrClosed after Close. Page and Form simple-font lookup now also
reject nil Document receivers before accessing the task budget or lock.

### Close ordering for budget-admitted resource operations

Document resource operations acquire a bounded task slot before taking the
Document read lock. A caller queued for a task slot therefore does not pin the
Document lock: Close can mark the handle closed and release the underlying
object resources. When the queued operation is later admitted, it must recheck
the closed state under the Document lock and return ErrClosed. The simple-font
regression test covers this ordering and verifies that the task slot is released.

### Resolver ownership during PDF open

During `OpenPDF`, the newly constructed object resolver remains locally owned
until the validated Catalog and page tree are published in `Document.pdfState`.
Every failure after resolver construction closes the resolver before closing
the temporary Document. This releases resolver cache entries and their
document-budget leases even when parsing fails before `pdfState` becomes
reachable from the Document. On success, ownership transfers to `pdfState`
and the ordinary `Document.Close` lifecycle closes it.

### Decoded page-content aggregation leases

When `DecodePageContentsContext` decodes individual streams before appending
them to the final page buffer, it uses `DecodeWithBudgetLease` and retains the
returned decoded-buffer lease until the copy completes. This closes the
unaccounted interval between decoder return and a later reservation, ensuring
the document-wide decoded-byte budget remains held for the entire lifetime of
the intermediate decoded slice. The lease is released on both successful and
failed aggregation.

### Parsed content operand byte ownership

The syntax parser copies name and string token bytes out of the decoded content
input. Public `ContentValue` conversion transfers those parser-owned slices
rather than cloning them again. This avoids a second allocation proportional
to every name and string operand while preserving isolation from the original
content-stream input. The converted values become the sole owners of those
byte slices.

### Content dictionary keys count toward parser object limits

The content parser's document-wide object counter includes dictionary
containers, keys, and values. This applies to both ordinary nested content
dictionaries and inline-image dictionaries. Without charging keys, an input
could create many distinct map entries while consuming only the budget for
their values, weakening the intended bound on parser allocations. Key budget
is charged before reading and constructing each corresponding value.

### Content parser decoded-token byte ownership

The syntax lexer allocates decoded byte buffers for names and strings. The
content parser transfers those lexer-owned buffers directly into the resulting
syntax objects instead of copying them again. The lexer does not expose slices
of the caller's original content-stream input for decoded names or strings, so
this removes a redundant allocation and copy without retaining an alias to the
caller's input buffer. The parser must treat each decoded token payload as
transferred ownership after conversion.

### Content operation operand-slice ownership

When an operator completes, the parser transfers its accumulated operand slice
directly into the resulting Operation rather than copying every element into
a second slice. The parser drops its reference to that backing array before
collecting operands for the next operation. This avoids the per-operation
slice copy while ensuring later appends cannot overwrite operands retained by
earlier operations. Operand-free operations retain a nil operand slice.

### Content parser operand-budget enforcement order

The parser checks the top-level operand count before constructing the next
operand. This includes the true, false, and null keyword operands as well as
composite values such as arrays and dictionaries. Checking before recursive
construction prevents an operand that cannot be retained from consuming
additional object allocations and parser work. Nested array elements and
dictionary entries continue to use their own per-container MaxOperands bound,
while MaxObjects remains the aggregate bound across all parsed values and keys.

### Nested content-container budget enforcement order

Array element and dictionary entry limits are checked before parsing or charging
the next child object. The same ordering applies to inline-image dictionary
entries. This ensures a container that has reached its MaxOperands bound fails
at that boundary instead of performing another recursive parse or reporting a
secondary aggregate MaxObjects exhaustion first.

### PDF hexadecimal-string token budgeting

Hexadecimal-string scanning charges every source byte against MaxTokenBytes,
including whitespace that does not contribute decoded nibbles. This prevents
whitespace-only hex tokens from bypassing the token scan bound. Decoding pairs
nibbles directly into the output buffer, padding an unmatched final high nibble
with zero, avoiding a separate nibble-per-byte temporary buffer and a second
conversion pass.

### Nested-array operand-limit regression setup

A nested array is itself one top-level operand and separately applies
MaxOperands to its child elements. A regression test for the array-element
boundary must therefore allow the array object and its first child object in
MaxObjects; the next child is then rejected by the array's MaxOperands check
before another object is charged. This keeps per-container operand-limit
behavior distinct from aggregate object-budget exhaustion.

### Literal-string source token budgeting

The syntax lexer applies `MaxTokenBytes` to the complete source representation
of a literal string, including its opening and closing parentheses, escaped
bytes, octal digits, and line-continuation bytes. The closing delimiter is
checked before returning the decoded payload so empty strings and strings
that cross the limit only at the final delimiter cannot bypass the bound.


### Stream length integer-conversion boundary

Indirect stream parsing validates the declared /Length against the available source
window and the platform's representable int range before converting the parsed
PDF number. This avoids a float64-to-int wrap at the 64-bit MaxInt rounding
boundary, which could otherwise produce a negative slice length. A regression uses
the exact 2^63 boundary with the largest configurable stream limit.


## XRef stream index integrity

XRef stream /Index ranges are checked for duplicate object numbers while entries
are materialized. Overlapping ranges are rejected instead of silently overwriting
an earlier entry in the result map. This keeps malformed cross-reference metadata
from assigning multiple conflicting records to one object identity.


XRef stream /Index ranges must also end at or before the stream's /Size value.
Checking this before decoding/materializing entries prevents malformed metadata
from introducing object numbers outside the declared cross-reference namespace.


## Classic XRef table namespace integrity

When a classic trailer supplies /Size, every subsection object number must be
strictly below that declared namespace bound. A malformed, fractional, negative,
or oversized /Size is rejected, as is any table entry at or beyond /Size. The
low-level table parser keeps /Size optional for compatibility with callers that
intentionally parse partial table fragments.


## Hybrid XRef namespace consistency

A classic trailer and its /XRefStm supplement describe the same revision and
must declare an identical /Size. Before merging supplemental entries, the
parser checks that both sizes are present and equal and that every supplemental
object number is below that shared bound. Classic table entries retain
precedence for duplicate object numbers; the supplement fills missing entries.


## Stream length numeric conversion

PDF stream /Length values use the syntax Number type. Convert explicitly to
float64 before comparing against platform integer and remaining-window bounds;
perform these checks before converting the validated value to int. This keeps
the MaxInt rounding guard portable while preserving the named numeric type.


Object-stream metadata is validated before Flate decoding: /ObjStm type, positive /N, /First, the configured member-count budget, and the requested type-2 xref member index are checked before allocating decoded bytes. After decoding, the parser validates /First against the actual decoded length and verifies the complete member header and object-number/index association. Each selected compressed member is then parsed as exactly one PDF object; any trailing non-whitespace token inside its bounded member range is rejected. A /Filter array is accepted only when it contains exactly one /FlateDecode entry; an accompanying /DecodeParms array must likewise contain exactly one dictionary or null entry.


Type-2 cross-reference entries identify their containing object stream by object number without a generation field. The resolver therefore requires the referenced /ObjStm to be an in-use generation-zero indirect object before resolving or decoding it; it does not silently follow a nonzero-generation container reference.

## Object-stream resolver defaults

The object resolver applies the same 100,000-member default as the standalone
object-stream parser when `MaxObjectStreamObjects` is unset or non-positive.
This default is applied before metadata preflight so a zero-value
`ResolverOptions` does not reject every non-empty compressed object stream.

### Shared object-stream decode cancellation

A caller's cancellation terminates only the decode it initiated. Callers waiting
on that shared decode retain their own contexts: if the producer is canceled,
a waiter whose context remains active retries the decode rather than inheriting
the producer's cancellation. Waiter cancellation still releases only its own
reference to the shared decode reservation.

### Resolver Object Stream limit normalization

Object Stream metadata preflight and decoded-member parsing obtain their
limits through one resolver helper. The helper preserves explicitly configured
positive limits and applies the parser's documented defaults when an internal
or partially initialized resolver carries zero values. This keeps both
validation phases consistent and prevents a zero member budget from rejecting
otherwise valid compressed objects.

### Resolver decoded-byte reservation callback locking

The `ReserveDecodedBytes` parent-budget reservation callback runs after the
resolver has installed the shared in-flight decoded-object-stream call and
acquired its local aggregate decoded-byte reservation, but before decoding is
published to consumers. It runs without the resolver mutex held, but it must
not synchronously call `Resolve` or `ResolveContext` on the same resolver.
A same-key nested resolve waits for the shared decode whose reservation
callback is still executing; a different-key nested resolve can wait for the
aggregate decoded-byte capacity held by the outer operation. Either pattern
can deadlock if the callback waits for the nested resolve to finish.

The returned release callback has a different lifetime and contract: it runs
after the final shared lease is detached and resolver-owned decoded capacity
has been returned, outside the resolver mutex. It may re-enter resolver
methods, including reacquiring the same object-stream key. Closing the resolver
from the reservation callback is permitted; already-admitted work still
completes for its current callers, subject to its context.

### Resolver cache reservation callback locking

Parent cache-byte reservation and release callbacks are external code and are
never invoked while the resolver mutex is held. The reservation callback runs
before entering the publication critical section; cancellation, closed-state
checks, cache insertion, and in-flight completion are then serialized under the
mutex. The reservation callback may re-enter cache inspection methods, but must
not synchronously call Resolve or ResolveContext on the same resolver because
the current in-flight resolve has not yet been published. The returned release
callback runs only after publication or cache detachment, also without the
mutex held, and may re-enter resolver methods. A panic in one detached cache
release callback does not prevent the resolver from attempting the remaining
releases in that batch; after the batch, the first panic is propagated. If the cache reservation callback panics before publication, the resolver removes the in-flight entry, wakes waiters with a resolution-panic error, releases any lease already acquired, and then propagates the original panic to the initiating caller.

### Object Stream metadata preflight defaults

Object Stream metadata preflight normalizes its own options before checking
/N and decoded-byte limits. Callers therefore receive the same bounded
defaults whether they enter through the resolver, the standalone parser, or
the metadata validation helper directly. Explicit positive limits remain
authoritative, so resource-limit enforcement is not weakened.

### Resolver Close and in-flight operations

`ObjectResolver.Close` marks the resolver closed, detaches cached entries, and
releases their retained cache-budget leases. It does not cancel or wait for
already-running `ResolveContext` calls. Such calls may finish for their
current callers, but cannot insert results into the cache after Close. If a
cache-budget reservation callback completes after Close, its lease is
immediately released. Callers that need operation cancellation must cancel
their ResolveContext contexts independently. Internal object-stream container
resolves required by an already-admitted compressed-object operation remain part
of that operation across Close; they may finish for the caller but cannot repopulate
the cache.

### Shared decoded Object Stream cancellation

A consumer joining an in-flight Object Stream decode holds a reference to the
shared call. If the producer is canceled, waiters release their reference and
retry instead of inheriting the producer's context cancellation. The decoded
buffer and aggregate/external byte reservations remain owned until the final
consumer releases its reference; the final release removes the in-flight entry
and returns each reservation exactly once.

### Resolver Close is terminal for new work

After `ObjectResolver.Close` publishes the closed state, subsequent
`Resolve` and `ResolveContext` calls fail with
`ErrObjectResolverClosed`. Calls admitted before Close are not canceled or
joined and may complete for their existing callers, but their results are not
cached. Close remains idempotent.


### Idempotent shared Object Stream release handles

Each successful acquisition of a shared decoded Object Stream returns its own
idempotent release handle. Repeated invocation of one consumer's handle cannot
decrement the shared reference count more than once, release the aggregate or
parent-document decoded-byte reservation while another consumer still uses the
buffer, or detach the shared in-flight entry prematurely. The final distinct
consumer still releases the shared buffer reservation exactly once.


### Deterministic resolver in-flight waiter tests

Concurrency regressions for `ObjectResolver` use observable synchronization rather than fixed sleeps when they need to prove that a waiter has joined an in-flight operation. A test context can signal from the second `Err` check, which occurs while `resolveContext` holds the resolver mutex. Reacquiring that mutex after receiving the signal proves the waiter has completed the protected in-flight lookup before the producer is released. This avoids scheduler-dependent timing assumptions while keeping the test bounded by an explicit timeout.


### Resolver resource lease callbacks must be panic-safe

Parent-document reservation callbacks execute outside resolver locks and are treated as untrusted extension points. If a decoded Object Stream reservation callback panics after the shared in-flight entry has been published, the producer must publish a descriptive failure, remove the entry, wake all attached consumers, release its resolver-owned aggregate byte reservation, and re-panic the original value. A final external release callback may also panic; resolver-owned byte accounting must still be returned, and the shared entry must already be detached.

Source-read leases follow the same ownership rule. Once a read slot and local byte budget have been acquired, a panic in the parent reservation callback, the underlying ReaderAt, or the returned release callback must not strand resolver-owned capacity. External release callbacks run outside internal locks, and local capacity is returned with deferred cleanup even when the external callback panics.


A panic from the underlying source `ReaderAt` is handled by the same read-lease
cleanup path as a panic from a parent reservation callback. The resolver returns
its aggregate read-byte reservation and concurrent-read slot before propagating
the original panic; a cleanup callback panic must not replace that original
failure.


When both the underlying `ReaderAt` and the parent lease-release callback
panic during one read, cleanup suppresses the secondary release panic and
rethrows the original I/O panic. Resolver-owned read capacity is returned in
either case.


Decoded object-stream consumer leases are idempotent under concurrent calls:
each returned release closure consumes at most one shared reference. The
aggregate decoded-byte reservation remains held until the final distinct
consumer releases its lease.

When the final decoded-stream lease is released, return the resolver-owned
aggregate byte reservation before invoking the parent release callback. Parent
callbacks may re-enter the resolver, including decoding the same object-stream
key; holding local capacity across that callback can deadlock the re-entrant
decode.


Closing an object resolver detaches cached-object leases but does not revoke
decoded object-stream leases already held by admitted consumers. Their shared
decoded-byte reservation remains charged until the final consumer releases it.


Hybrid-reference xref sections share one per-section entry budget. The classic
xref table and its supplemental `/XRefStm` are parsed independently under the
same configured limit, but their union is checked again before supplemental
entries are merged. Entries already supplied by the classic table retain
precedence and do not consume a second slot; each newly introduced object
number consumes one slot. Exceeding the combined limit returns
`ErrResourceLimit`.


### XRef revision-chain budgets apply before section allocation

`ParseXRefChain` constrains each revision parser's `MaxEntries` to the smaller
of its configured per-section limit and the chain-wide `MaxTotalEntries`
limit. This ensures a single oversized subsection is rejected from its
declared count before the parser allocates and populates its entry map; the
later merge-time check remains necessary to account for unique entries across
multiple revisions.

### XRef stream decompression retains bounded capacity

Flate-decoded XRef stream data is read in bounded 32 KiB output chunks.
The reader checks the caller context between chunks and enforces the exact
decoded-byte ceiling, including overflow detection when a read crosses the
remaining budget. Unfiltered streams reuse the parsed stream's immutable data
slice after the same size check instead of allocating a second full-size copy.

### Cancellation-aware XRef parsing

The public `ParseXRefTableContext`, `ParseXRefStreamContext`,
`LocateStartXRefContext`, `ParseXRefAtContext`, `ParseXRefChainContext`, and
`ParseXRefFileContext` entry points accept a caller context. Cancellation is
propagated through Lexer and indirect-object parsing, bounded Flate output
reads, ReaderAt operations, hybrid-section merging, revision traversal, free-list
validation, and trailer token/object detachment. ReaderAt calls are checked
immediately before and after each call; a generic `io.ReaderAt` cannot be
interrupted while its own `ReadAt` implementation is blocked. A canceled parse
returns a zero `XRefTable` rather than exposing a partially materialized index.
The original context-free APIs remain compatibility wrappers using
`context.Background()`.

### XRef stream decode parameters require a filter

An XRef stream that declares `/DecodeParms` without `/Filter` is rejected.
Decode parameters have no decoder to configure in that form; silently
ignoring them would accept malformed stream metadata. This matches the
object-stream decoder's filter/parameter pairing validation.

### Compressed XRef entries cannot name object zero as their container

Type-2 XRef entries identify the containing object stream by object number.
Object zero is reserved as the free-list head and cannot be an in-use `/ObjStm`
container, so the XRef stream parser rejects this impossible reference before
the resolver attempts to load the compressed member.

### Compressed objects cannot use themselves as object-stream containers

A type-2 XRef entry cannot name its own object number as the `/ObjStm`
container. The resolver gives this malformed self-reference an explicit
diagnostic before the general check that requires every container to be a
normal in-use object. This keeps the invalid relationship clear at the
resolution boundary.


### XRef stream /Index overlap preflight

The XRef stream parser validates the complete set of non-empty `/Index`
object-number intervals before decoding the stream payload. It sorts the
intervals and rejects any interval that begins before the previous interval
ends. This prevents malformed overlapping metadata from triggering unnecessary
Flate decompression. The existing duplicate-object check remains in the entry
materialization loop as defense in depth. Empty intervals do not overlap any
object-number range.


### Encoded XRef stream input budget

Before parsing an XRef stream indirect object, the parser options are
normalized to cap the declared encoded stream payload at 64 MiB plus 64 KiB
for DEFLATE framing overhead. A smaller caller-supplied `MaxStreamBytes`
remains authoritative. This limit is applied by the indirect-object parser
before it materializes the stream payload, independently of the decoded-byte
budget enforced by the XRef stream filter decoder.


### Strict XRef FlateDecode stream termination

XRef `/FlateDecode` processing consumes the bounded decoded reader through
EOF, which causes the zlib implementation to validate the stream checksum.
The context-aware input adapter implements both `Read` and `ReadByte`, so
zlib/flate does not wrap it in a read-ahead buffer that could consume bytes
past the end of the compressed member. The decoder is then explicitly closed,
and the underlying `bytes.Reader` is checked for unread bytes. Any payload
after the one supported zlib stream is rejected rather than silently ignored.
Decode/read errors take precedence over close and trailing-data diagnostics.


### Strict Object Stream Flate termination

Compressed `/ObjStm` payloads are read through EOF using the existing bounded,
context-aware decoder. The decoder receives the original `bytes.Reader`
directly; that type implements both `io.Reader` and `io.ByteReader`, allowing
zlib/flate to preserve the compressed-member boundary without a read-ahead
wrapper. The implementation explicitly closes the zlib reader and checks the
underlying byte reader for unconsumed bytes, rejecting trailing payload and
concatenated Flate streams. Read/checksum failures take precedence over close
and trailing-data diagnostics. This mirrors the strict termination policy
used for XRef streams while retaining Object Stream cancellation and
output-budget enforcement.


### Compressed stream resource-limit propagation

XRef Stream and Object Stream FlateDecode paths use bounded output readers and
wrap decompression failures with `%w`, preserving `errors.Is(err, ErrResourceLimit)`
for callers. If the output budget is exceeded before the compressed stream reaches
EOF, decoding stops immediately; the remaining encoded bytes are not classified
as trailing data because the decoder has not established the end of the Flate
member. Regression coverage verifies this distinction for Object Streams.


### Indirect Stream Length integer boundary

Indirect `/Length` references are represented as PDF numeric values (`float64`).
On 64-bit platforms, converting `math.MaxInt64` to `float64` rounds upward to
2^63. A comparison against `float64(MaxObjectBytes)` alone can therefore admit
2^63 when the configured byte ceiling is `MaxInt64`. The resolver explicitly
rejects values at or above `float64(math.MaxInt64)` before handing the length to
the stream parser, which performs its own source-window and platform-int checks.


### Indirect Stream Length budget comparisons

Resolved indirect `/Length` values are parsed as floating-point PDF numbers, but
resource ceilings are integer byte budgets. After verifying that the numeric
value is integral, non-negative, and below the `int64` conversion boundary, the
resolver converts it to `int64` and compares it directly with `MaxObjectBytes`.
Comparing `float64(length)` with `float64(limit)` is unsafe for limits above
2^53 because conversion can round the configured limit upward and admit an
out-of-budget stream length.


### Direct Stream Length budget comparisons

Direct stream `/Length` values must be checked against `MaxStreamBytes` using
integer comparisons. Because PDF numeric values are float64-backed, converting
an integer byte budget above 2^53 to float64 can round it upward and permit an
out-of-budget value. The parser first rejects values at or beyond the platform
`int` conversion boundary, then compares the safely representable length with
the configured integer budget and preserves `ErrResourceLimit` for budget
exhaustion.


### PDF numeric range validation

The lexical number grammar intentionally excludes exponent notation. Decimal
numbers are converted to the parser's float64-backed `Number` representation;
lexing rejects values outside the representable range, including non-zero
underflow that `strconv.ParseFloat` can otherwise round silently to zero. A
literal signed zero remains valid, as does the largest finite float64 value.
This prevents out-of-range input from silently changing into a different
numeric value before syntax and resource-limit validation.


### Classic XRef offset integer precision

Classic cross-reference offsets are stored as `uint64` and must retain the
exact decimal value from the source token. The parser validates that the token
is an integer, then uses `strconv.ParseUint` on its raw bytes rather than
converting the float64-backed token number. This preserves offsets above 2^53
and the full uint64 range while rejecting decimal values beyond `MaxUint64`.


### Trailer and subsection integer precision

Trailer `/Prev`, `/XRefStm`, and `/Size` values are still exposed through the
float64-backed `Number` type for general dictionary consumers. Integers above
2^53-1 cannot be reliably recovered from that representation: a decimal such
as 9007199254740993 may already have rounded to 9007199254740992. The XRef
file reader therefore parses these trailer integers from their original
decimal tokens instead of the rounded `Number`. The parser retains those
top-level integer tokens on `Dictionary`-producing streams as `IntegerTokens`
and on XRef tables as `TrailerIntegerTokens`. Trailer offsets are validated as
unsigned uint64 values and rejected when fractional, negative, out of range,
or outside the file, and are never used as rounded file positions. Classic
XRef subsection start and count integers are likewise parsed with
`strconv.ParseUint` on their raw decimal tokens so large headers cannot be
silently rounded into an in-range value. Classic XRef entry offsets remain
independently parsed from their raw decimal tokens and retain uint64
precision.


### Incremental revision merge precedence

Revision chains are traversed newest to oldest. The first entry for each object
number is authoritative, including free entries: a newer free entry is a
tombstone and must prevent an older in-use object from being resurrected.
Trailer keys use the same first-seen rule, so a newer /Root or other key
overrides its older value while keys absent from newer trailers can be inherited.


### XRef stream revision chains

A revision chain may begin with an XRef stream or transition between XRef
streams and classic tables. `/Prev` is read from the trailer dictionary of the
current section regardless of its encoding. Each section contributes its own
entries and trailer keys; newest entries and keys win, while absent keys are
inherited from older revisions.


### Reserved cross-reference object zero

Object number 0 is the permanent free-list head in every PDF cross-reference
representation. If an XRef section includes object 0, its entry must be free
and its generation number must be 65535. Enforce this invariant for both
classic table records and XRef stream type-0/type-1 records so malformed files
cannot expose object zero as an ordinary indirect object or alter its reserved
generation.


### Compressed-object generation semantics

An XRef stream type-2 entry identifies an object by its object-stream number
and member index; it has no independent generation field. The in-memory
`XRefEntry` representation therefore keeps `Generation` at zero for
compressed entries. The resolver rejects manually constructed or otherwise
malformed tables that attach a nonzero generation to a compressed entry, in
addition to requiring every reference to a compressed object to use generation
zero. This prevents an invalid table representation from being treated as a
valid compressed-object identity.


### Cross-reference free-list validation

After incremental revisions are merged newest-first, the parser follows the
free-object chain rooted at reserved object 0. Every traversed link must name
an existing Free entry, remain within the object-number range, and terminate
without a cycle. Validation intentionally does not require every Free entry
to be reachable: a newer revision can contribute a free tombstone without
rewriting the older free-list links, and the newest entry still takes
precedence for lookup.

### Object generation and stale references

Object generations are persisted in the current cross-reference entry. The
resolver accepts an in-use object only when the reference generation exactly
matches that entry, including the maximum value 65535. A Free entry is never
resolvable, even when a reference carries the same generation as the free
tombstone; references from before deletion remain stale. The parser does not
increment generations itself because it does not allocate or release objects;
a writer must encode the increment when creating the newer cross-reference
revision.

### Object-stream member header and range validation

The /ObjStm header must contain exactly /N object-number/offset pairs.
Object numbers are unique, the first member offset is zero, and subsequent
offsets are strictly increasing. Every offset must identify a non-empty range
inside the decoded member data. These invariants are checked across the entire
header, not only for the member selected by a type-2 XRef entry; malformed
duplicate identities or an invalid unrequested final member cannot be hidden
by resolving an earlier member. The selected header index must also name the
same object number as the corresponding type-2 XRef entry.

### Reference expansion direct-container depth budget

`ReferenceResolver` applies `MaxDepth` to direct Array, Dictionary, and Stream nesting as well as indirect-reference expansion. This bounds caller-constructed cyclic object graphs that bypass the syntax parser's own nesting checks. The node-count budget remains an independent aggregate bound; it is not used as a substitute for recursion-depth protection.


### Reference resolver Stream token metadata budget

`ReferenceResolverOptions.MaxTokenMetadataEntries` bounds the aggregate number of Stream token-map entries and Token records copied while expanding one object graph. Map entries count even when an `ArrayIntegerTokens` value is an empty slice, because the destination map still allocates storage for that entry. The budget is independent of `MaxCopiedBytes`, which continues to account only for copied byte payloads. The resolver counts and reserves metadata entries, with context checks, before allocating copied Stream data or token metadata containers.

### Required XRef revision namespace size

A complete XRef revision chain requires a valid trailer or XRef stream /Size
in every revision. /Size defines that revision's object-number namespace and
is also required to validate monotonic namespace growth across incremental
updates. The lower-level classic-table parser may still parse isolated partial
table fragments without /Size; the complete file/revision-chain entry point
must not treat such fragments as complete PDF revisions.


### Inline image ID separator handling

Inline image parsing recognizes the PDF exception to the usual single-whitespace
separator after the `ID` operator only when the final or only filter (the
filter applied first during decoding) is `ASCIIHexDecode` or `ASCII85Decode`.
The abbreviated `/F` key takes precedence over `/Filter`; for a filter array,
the final array element is applied first during decoding. These ASCII filters
also permit leading whitespace before encoded data. That skipped prefix
counts against a bounded scan budget (the configured image-byte budget plus
space for the two-byte `EI` marker), preventing arbitrarily long whitespace
runs from bypassing the scan bound. Because an unseparated ASCII payload can
be lexed as part of the `ID` keyword, the lexer checks for `ID` directly
before ordinary tokenization. The retained image data must still independently
fit the configured image-byte budget, and `EI` boundary checks remain active.


The lexer checks for the `ID` operator directly while the parser is inside an
inline-image dictionary. This prevents an unseparated ASCII payload from being
consumed as an ordinary keyword token or incorrectly rejected by the regular
token-size limit; the image-data budget remains the governing limit.


### Terminal startxref EOF marker boundary

The terminal `%%EOF` marker following a `startxref` offset must end at the
file boundary or be followed by PDF whitespace. A non-whitespace byte directly
after the five-byte marker makes that candidate malformed. The locator may
continue searching earlier candidates, preserving its fallback behavior when a
later decoy or malformed candidate appears in the tail.


### Explicit positive signs in XRef integer values

PDF numeric tokens permit an optional leading plus sign. XRef fields that
represent unsigned integer values accept that sign while still parsing the
original token bytes directly, without float64 conversion. A plus sign does
not make an empty or otherwise malformed token valid, and negative values,
fractions, and values outside the field's unsigned range remain rejected.

### Exact XRef Stream Predictor integer

XRef stream decoding currently supports only Predictor 1. The nested
/DecodeParms /Predictor value is validated from its original numeric token,
not only its float64-backed Number representation. Decimal values such as
1.00000000000000001 must not round to 1 and be accepted as an integer
predictor setting. The parser retains direct numeric tokens in one-level
nested stream dictionaries so format-specific validation can preserve this
lexical distinction. Token capture is limited to values directly contained by
the immediate nested dictionary; dictionaries reached through arrays or
deeper nested dictionaries cannot overwrite a direct value's token metadata.


Stream /Length values are required to be exact non-negative integer tokens. The parser retains the original value token for indirect objects so indirect stream-length resolution can reject decimal spellings that round to an integer in the float64-backed Number representation. Direct stream dictionary /Length values are validated against the original top-level integer token before any byte-budget or slice calculations.


Parsed object streams validate /N and /First against their original integer tokens, not only their float64-backed numeric values. This rejects fractional spellings that round to whole numbers while preserving the tokenless path for caller-constructed Stream values.


### Exact startxref offset integers

The byte offset following `startxref` is parsed from its original decimal
token using the same exact unsigned 64-bit validation as trailer `/Prev` and
`/XRefStm` offsets. PDF's optional leading plus sign is accepted; negative,
fractional, bare-sign, and overflowing values are rejected without passing
through the float64-backed PDF number representation.


### Constant-space XRef free-list validation

Complete XRef revision-chain validation walks the free-object list rooted at
reserved object zero using a traversal counter bounded by the number of merged
XRef entries. This detects cycles without allocating a second visited-object
map proportional to attacker-controlled free-list length. Every traversed link
is still checked for uint32 range, entry presence, and free-entry type; valid
chains may terminate early at object zero. The traversal bound follows from the
fact that at most len(entries)-1 distinct nonzero entries can precede object
zero.


### Incremental XRef object reuse and generation identity

A revision-chain regression covers an object moving from in-use generation 0 to a
free tombstone at generation 1 and then back to in-use at generation 1. The
merged XRef must select the newest entry, and the object resolver must reject
the stale generation-0 reference while resolving the incremented generation.


### Compressed XRef members require a live generation-zero object stream

A type-2 XRef entry is resolvable only while its referenced object-stream
container remains an ordinary in-use object at generation zero. Missing,
free, compressed, or nonzero-generation containers are rejected before any
container read, preventing stale compressed-member entries from reviving a
container invalidated by a later incremental revision.

### Bounded object-stream parser fuzzing

The decoded /ObjStm member parser has a fuzz target that varies the payload,
member count, /First boundary, and requested member index. Each iteration
uses a 64 KiB input ceiling and a 16-object metadata ceiling, keeping
malformed-header and member-range exploration bounded.


## Hybrid XRef precedence across incremental revisions

A hybrid revision is merged as one revision before `/Prev` traversal continues. Entries explicitly present in its classic XRef table take precedence over duplicate entries in its `/XRefStm` supplement; the supplement fills only object numbers absent from that table. The resulting hybrid revision then takes precedence over every older revision, including older free tombstones. The end-to-end regression in `internal/syntax/xref_hybrid_revision_test.go` locks both precedence boundaries and verifies their effect through `ObjectResolver`.


### Parsed object-stream PDF fuzz boundary

The object-stream fuzz suite includes a raw indirect-object target that constructs a bounded PDF `/ObjStm` dictionary and stream, then passes it through `ParseIndirectObject` before metadata validation and compressed-member parsing. Its deterministic seed regression locks valid single- and multi-member cases plus rejection of malformed `/N` and `/First`, duplicate member numbers, non-increasing offsets, oversized member numbers and offsets, incomplete headers, and extra header pairs. This keeps lexical parsing and the normalized stream metadata boundary covered together; mutation fuzzing remains capped at 64 KiB of payload and 16 declared members.


### Raw PDF object-stream filter fuzz boundary

A separate raw-PDF fuzz target now constructs indirect `/ObjStm` stream objects with exact `/Length` values and runs them through `ParseIndirectObject` and `parseObjectStream`. It exercises unfiltered data, valid `/FlateDecode`, unsupported filters, and incompatible `/DecodeParms`, complementing the metadata/header target and the lower-level decoder fuzz target. Both encoded input and decoded output are capped at 64 KiB.


### Raw object-stream Filter and DecodeParms representation fuzzing

The raw-PDF object-stream fuzz target also varies PDF-level representation shapes for /Filter and /DecodeParms: single- versus multi-entry filter arrays, null and dictionary entries in one-element parameter arrays, malformed parameter-array lengths, supported and unsupported predictors, and fractional predictor tokens that round to an integer in float64. It additionally covers parameter dictionaries without a filter. These cases exercise dictionary/array parsing and exact numeric-token validation before Flate decoding; encoded and decoded data remain capped at 64 KiB.


### Raw PDF object-stream Flate failure and budget fuzzing

The raw indirect-object object-stream fuzz target now includes compressed payloads that decode exactly to the 64 KiB limit or exceed it by one byte, as well as corrupted zlib checksums, truncated Flate streams, and trailing bytes after a completed Flate stream. Each case passes through the PDF indirect-object parser with an exact /Length before bounded object-stream decoding, so malformed compressed data and resource-limit behavior are exercised at the real file boundary.


### Raw PDF object-stream /Length fuzz boundary

The raw object-stream stream target now varies the original direct `/Length`
token independently from the encoded payload. Deterministic seeds cover exact
and explicitly positive integer spellings, negative and fractional values,
values beyond the signed 64-bit byte range, non-PDF exponent notation, and
declared lengths that truncate or overrun the actual stream boundary. These
cases pass through `ParseIndirectObject` before object-stream decoding, so
lexical integer validation and byte-boundary enforcement remain covered
alongside filter and decompression behavior.


### Indirect PDF stream /Length fuzz boundary

The indirect stream-length fuzz target builds a complete two-object PDF fragment and resolves its stream through the XRef-backed object resolver. It varies the referenced scalar object's original token, covering exact and explicitly positive integers, negative and fractional values, signed 64-bit overflow, strings, nested references, and null. This complements direct /Length token fuzzing by exercising the reference lookup, object identity, lexical integer validation, and stream boundary as one bounded path. Deterministic XRef-state cases also cover missing and free entries, generation mismatches, offsets outside the file, and object-body identity mismatches before a referenced scalar can be accepted. A malformed referenced object also exercises cleanup of both the nested length read reservation and the enclosing stream-object read reservation. A parent read-reservation callback failure is also covered by retrying the same resolution and verifying that subsequent nested reads succeed without retaining stale budget. A cancellation regression also holds one read lease, cancels a second read while it waits for aggregate byte budget, and verifies the waiting read returns its slot so a later read can proceed. Panic-path regressions additionally verify that a ReaderAt panic and a panic from the external lease-release callback still return resolver-owned byte budget and concurrency slots.


### ObjectResolver cancellation-aware source-window detachment

After parsing an indirect object, ObjectResolver detaches the top-level token and Stream data/token metadata from its transient ReaderAt window before releasing the read lease. These copies use context-aware helpers: large byte slices are copied in bounded chunks, and token maps/slices check cancellation while traversing and copying. A canceled ResolveContext therefore stops detachment and returns the read lease without publishing a partially detached object.


### Compressed object member storage independence

`parseObjectStreamDecodedContext` parses only the selected member while the shared decoded object-stream lease is held. The Parser copies decoded Name and String bytes into their returned object values; it does not publish Lexer token slices. Consequently, releasing the decoded-stream lease after member parsing does not leave the cached compressed object retaining the entire decoded object-stream buffer. A regression mutates the decoded source after parsing and checks that returned Name/String values remain unchanged.


### Object-stream header-index memory budget

The resolver accounts parsed /ObjStm header indexes separately from decoded payloads.
Before allocating the two retained uint32 index slices and the temporary duplicate-number
set, it reserves a conservative 32 bytes per declared member from
`MaxConcurrentObjectStreamHeaderBytes`. This accounting is intentionally independent
from the `ReserveDecodedBytes` callback, whose contract remains limited to decoded
payload reservations. The header-index reservation is returned when the final
decoded-stream lease is released. An index that cannot fit the aggregate
budget is rejected before header-index allocation. The default aggregate header-index
budget is 64 MiB and its hard ceiling is 1 GiB.


### Decoded object-stream lease ownership and idempotent release

Each successful acquisition of a shared decoded object-stream call returns its own
idempotent release closure. Repeating one consumer's release must decrement the
shared reference count only once; it must not invalidate the decoded payload or
release the aggregate decoded-byte reservation while another consumer still
holds a lease. The final distinct lease release evicts the shared call, clears
its retained payload and header-index state, and returns the corresponding
resolver-owned budgets. Regressions cover duplicate release, multiple consumers,
and final-lease cleanup.


A same-key acquisition racing the final release of an older decoded-stream
lease is serialized by the resolver mutex. It either increments the old call's
reference count before eviction or observes the old call removed and creates a
replacement; it must never revive an evicted call. If the racing acquisition is
canceled, its temporary reference (or any replacement producer reservation)
must be returned without retaining a call or payload. The regression repeats
this cancellation/final-release race and checks both the old call's cleared
state and aggregate budget/reservation balance.

Closing an ObjectResolver prevents new resolver work but does not revoke leases
already admitted on a shared decoded object-stream call. A same-key consumer
that joined the in-flight call before closure retains its own reference until
its acquisition completes or its context is canceled. Cancellation of one or
more followers racing successful producer publication releases only those
followers' references; it must not clear the producer's payload or return the
shared decoded-byte reservation while the producer still owns a lease. The
regressions combine resolver closure, concurrent follower cancellation, and
publication, and verify that the final distinct lease performs exactly-once
cleanup.


### Object-stream header cache-hit cancellation

A cached object-stream header lookup rechecks its consumer context after
obtaining the header mutex. Cancellation that occurs while the caller waits
for the mutex therefore wins over returning a cached header or cached parse
error. The shared immutable header and its budget lease remain owned by other
admitted consumers; a canceled lookup does not invalidate shared state.

The path trace itself treats its ledger reservations transactionally. If a
later malformed operator or resource-limit check aborts a trace after earlier
paints and clip snapshots were retained, its deferred rollback releases all
geometry, clip-descriptor, and Dash charges created by that trace while
preserving reservations already owned by the parent traversal. Successful
traces transfer only returned PathPaint-owned buffers to the caller.

### Shared Dash Pattern budget for combined page DisplayLists

The user-space and display-space combined page builders count Dash Pattern
entries retained by page `PathPaint` snapshots and their independent output
`DisplayList.Path.DashPattern` copies. Those page-owned arrays remain charged
while page clipping state is replayed. Recursive Form path expansion starts
with that live charge, then reserves its own source snapshots and emitted
DisplayList copies against the same 65,536-entry ceiling. This prevents page
paths and recursive Form paths from each consuming a separate full allowance.

Path-to-DisplayList conversion reserves each output dash copy before
conversion. If a later path fails flattening or aggregate geometry validation,
all output dash reservations made by that conversion call are rolled back;
successful conversion retains the charge for the lifetime of the returned
command list. The display-space combined builder uses the same accounting and
preserves its checked page transform.

Recursive Form image traversal also starts with the combined path Dash charge.
Although that builder emits image commands only, it traces Form path state to
capture W/W* clips; its parent and child PathPaint stroke snapshots therefore
coexist with already-retained page and Form path commands and share the same
Dash Entry ceiling until each Form traversal frame releases its PathPaints.

### Text glyph Dash Pattern ownership

Combined page DisplayLists include stroke Dash Patterns retained by text glyph
commands as well as path commands. Page and recursive Form text conversion
charge the traced `TextGlyphEvent` Dash snapshots while they coexist with the
newly transformed `Glyph.DashPattern` arrays. The output arrays remain charged
for the lifetime of their DisplayList commands; source event charges are
released after conversion. Recursive Form text traversal shares the page
ledger so parent and child glyph commands cannot multiply the Dash Entry cap.
Failed text conversion or Form BBox snapshot construction rolls back the glyph
output reservations before returning an error.

Recursive Form path conversion reserves each output Dash copy before flattening
the path. The in-progress reservation participates in deferred rollback, so a
conversion error releases the current path's reservation together with earlier
output copies from the failed list. A later aggregate-geometry failure likewise
releases output reservations from commands already converted by the failed list.
Successful no-op conversions release their temporary reservation immediately.

### Retained Form path Dash charges across combined components

After the recursive Form path builder returns, its source `PathPaint` snapshots are
no longer the owner of the Dash slices, but the resulting Form DisplayList keeps
independent `Path.DashPattern` arrays alive. The combined page builder therefore
reserves the completed Form path DisplayList's path and glyph Dash entries in
the shared ledger before constructing recursive Form text. The same retained
charge seeds Form image traversal, and the ledger remains authoritative for
subsequent Form text glyph output in both user-space and display-space builds.

### Combined retained-geometry budget propagation

Combined page construction measures retained path contours, glyph outlines, and
active clip contours from each completed component DisplayList. The user-space
and display-space builders pass the remaining allowance to subsequent page text,
recursive Form path, and recursive Form text builders instead of granting each
component the full combined limit. Image component output is included before
later builders are admitted. Recursive Form image builders and the final page
clip-state replay also receive only the remaining geometry allowance before
flattening and cloning clip snapshots, so temporary and retained clip geometry
cannot independently consume a fresh full combined budget.

### Form image pixel ownership across command-construction errors

Form image pixel ownership transfers to the immutable RGBA image as soon as
construction succeeds. The decoder's pixel alias is cleared before transform
validation, so subsequent malformed-transform and non-drawable exits cannot
leave the decoder retaining a second reference to the transferred buffer.

### Image color-key mask cancellation

Color-key mask application is row-wise and context-aware. The image decoder
must preserve a cancellation returned by that scan rather than wrapping it as
a malformed image mask; context cancellation takes precedence over input
classification when decoding is interrupted.

### Indexed image color-space error classification

Indexed lookup normalization may fail because its context was canceled or
because decoded-byte budget reservation was denied. The image decoder preserves
those classifications; only malformed palette data is reported as
`ErrMalformedPDF`.


### Recursive Form text display cancellation boundaries

Recursive Form text DisplayList construction checks cancellation before page XObject
invocation tracing, immediately after that non-context-aware trace, throughout
root and nested Form traversal, and once more before returning. This preserves
cancellation precedence over trace errors and prevents a canceled empty or
completed traversal from returning a successful partial result.


### Recursive Form path display cancellation boundaries

Recursive Form path DisplayList construction checks cancellation before and after
page XObject invocation tracing, throughout recursive traversal, and before
returning the completed list. The display-space wrapper checks cancellation
before page lookup, while transforming commands, and before returning, so
cancellation cannot be hidden by page lookup or a completed transform.


### Cancellation during recursive Form page-clip preparation

The recursive Form path builder checks cancellation before and after parsing
page contents, after tracing page paths, and after constructing the inherited
page clip-state tracker. Geometry, descriptor, and dash-ledger release handlers
are installed before cancellation can return after path tracing.


### Clip tracker source-reference release

Closing a path clip-state tracker drops references to its parsed operation stream
and traced paint geometry after releasing active and saved state. Caller-owned
snapshots remain valid and charged until their explicit ReleaseSnapshot call;
the tracker retains only the minimal release records needed for that ownership.


### Path graphics-state stack reference cleanup

When the path interpreter processes Q, it transfers the saved graphics-state snapshot
back into the active state and clears the corresponding stack backing-array slot
before shortening the stack. This prevents stale saved Dash Pattern and clip
descriptor references from remaining live after their budget charges are released;
the transferred active state retains the original buffers unchanged.


### One-shot path clip snapshot ownership

The one-shot pathClipStateAtOffset helper closes its private incremental tracker
after producing a snapshot. SnapshotAt returns an independent clone, so closing
the tracker releases its active and saved state without invalidating the
caller-owned result. The cleanup also runs when snapshot replay fails.


### Graphics-state stack resource ceiling

The path interpreter and incremental clipping-state tracker share an independent
65,536-frame ceiling for q/Q saved states. This bound applies even when saved
states contain no clip geometry or Dash Pattern entries, so caller-configured
graphics-state depth cannot bypass the engine's memory budget with empty frames.


### Content-operation and recursive event bound

The content parser applies an absolute ceiling of 1,048,576 operations, even when a
caller requests a larger MaxOperations value. Recursive Form path traversal
creates at most one command or XObject-invocation event for each parsed operator,
so this also bounds each temporary merged event list. Smaller caller-supplied
limits remain effective.


### Content parser hard resource ceilings

Content parser options preserve caller-selected limits below the defaults, but
cannot raise the hard ceilings: 16 MiB per token, 64 MiB per inline image,
nesting depth 256, 4,096 operands per operation/container, and 1,048,576
operations and parsed objects. This keeps recursive parsing and retained object
construction bounded even for callers that supply oversized option values.


### Inline-image ID separator and filter-chain ordering

For an inline image with a /Filter array, the array is interpreted in decoding
order. The first filter therefore consumes the bytes immediately following the
ID operator. The optional missing-whitespace exception applies only when that
first filter is ASCIIHexDecode or ASCII85Decode; the presence of either decoder
later in the chain does not waive the required separator. Abbreviated /F and
full /Filter keys follow the same rule, with /F taking precedence when both
are present.

### Context-aware inline-image parsing

The content parser exposes `ParseContext` for callers that need cancellation
while parsing large streams. Its Lexer token path, inline-image ID fast path,
and inline-image payload scan all observe the supplied context. The
cancellation-aware Lexer fast-path methods restore the starting offset when
canceled, so a caller can retry the interrupted scan with a live context.
Existing context-free methods remain compatibility wrappers using a background
context.


Inline-image payload ownership copies are also cancellation-aware: after the
terminator is identified, the lexer copies the bounded payload in fixed-size
chunks and checks the context between chunks. The lexer offset advances past
`EI` only after the copy completes successfully.


### Recursive Form path traversal ceilings

Recursive Form path DisplayList construction preserves its defaults and smaller
caller-selected limits, but clamps recursive depth to 256 and visited Form
objects to 65,536. These independent ceilings prevent caller overrides from
turning recursive expansion into unbounded call-stack depth or visited-reference
tracking. Negative limits are rejected before page parsing or traversal begins.


### Recursive Form XObject tree traversal ceilings

The page XObject tree tracing API shares the same hard traversal limits as
recursive Form path display construction: default depth 32 and 10,000 objects,
with absolute ceilings of 256 nested levels and 65,536 visited XObject nodes.
Caller-selected lower limits remain effective, and negative limits are rejected
before page invocation tracing begins.


### Context-aware stream filter decoding and decoded-byte lease ownership

The content decoder exposes `DecodeWithBudgetLeaseContext` for callers that need cancellation during filter processing. Existing context-free entry points remain wrappers using `context.Background`. The context-aware path checks cancellation between filters and during bounded Flate/LZW reads, RunLength validation/materialization, ASCIIHex/ASCII85 decoding loops, predictor processing, and final lease handoff. Any cancellation after a temporary decoded-buffer reservation releases that stage's lease before returning; the caller owns the final lease only after successful return. The unfiltered copy path also scopes its reserved final-buffer lease across allocation and chunked copying, so a panic from a caller-provided `Context.Err` cannot strand the reservation; successful return explicitly transfers that lease to the caller. Form XObject parsing passes its operation context into this decoder and preserves cancellation/deadline errors as control-flow results rather than malformed-PDF errors. ASCIIHex/ASCII85 output-reservation preflight now uses context-aware capacity scans and an ASCII85 EOD-marker search that also checks cancellation while skipping marker whitespace. The decoder propagates preflight cancellation before reserving output bytes, and the actual decoders reuse those context-aware capacity helpers.


### Context-aware Form content-object accounting

After a Form content stream is parsed and converted into its public operand
representation, aggregate retained-object accounting also observes the
operation context. Cancellation is checked between operations, inline-image
dictionary entries, operands, and recursively nested array/dictionary values.
This prevents a large but already parsed object graph from making the final
resource-budget accounting phase unresponsive. Existing context-free counting
helpers remain background-context wrappers, and integer-overflow rejection is
unchanged.


### Context-free page content metadata

`PageContentStreamInfo` is the context-free metadata accessor and resolves its selected stream through the context-free object resolver. Callers that need cancellation while resolving, decoding, or parsing page content use the corresponding explicitly context-aware APIs instead.

### Context-aware Form inline-image payload copying

Form parsing detaches inline-image payload bytes from parser-owned operation storage into one exact-capacity destination. The copy checks the caller's context before allocation, between bounded chunks, and before returning; its overflow-safe chunk progression avoids append-growth reallocations and discards the partial destination on cancellation. A successful result remains an independent caller-owned byte slice.


### Content parser cancellation before retained-container growth

After a nested content value has been parsed, the parser checks the operation context immediately before retaining it in an array, dictionary, inline-image dictionary, or top-level operand slice. Primitive boolean and null operands use the same boundary. This complements the pre-initial-allocation checks: cancellation observed between child parsing and container growth now aborts without returning a partial parse result. The operation-list append path retains its separate cancellation-aware growth/copy checks.


### Unfiltered object-stream cancellation boundary

The unfiltered object-stream path observes request cancellation after validating the decoded-byte budget and before returning the original stream payload. It follows the same cancellation contract as the FlateDecode path without copying or allocating the payload.


### Object-stream unfiltered return ordering

For unfiltered object streams, malformed filter metadata and decoded-byte budget violations are reported before the final cancellation check. The final check occurs immediately before returning the original payload, preserving resource-limit error precedence while preventing a successful return after cancellation.


### Parsed-object final cancellation boundary

`ParseObjectContext` checks the caller's context after parsing the value and confirming that only trailing whitespace/comments remain before EOF. This final check prevents a cancellation observed after EOF tokenization from being hidden by a successful object return. Compressed object-stream member parsing inherits the same final-return guarantee through this API.

### Indirect-object parser final cancellation boundary

The context-aware indirect-object parser checks the caller context after consuming the complete object wrapper and, when required, its trailing EOF token, immediately before returning the parsed identity, value, and source range. This applies to both strict and prefix parsing, including paths that resolve an indirect stream length. If cancellation becomes observable at that final boundary, the parser returns a zero IndirectObject and the context error rather than publishing a completed or partial result. A deterministic regression measures the normal check count and cancels exactly at the final return check.


### Shared decoded object-stream waiter panic cleanup

A waiter increments the shared decoded-stream consumer count before invoking its caller-provided Context methods. The waiter owns an idempotent lease until a successful decoded payload is returned. If `Context.Done()` or a result-delivery `Context.Err()` panics, stack unwinding returns that lease without masking the original panic. This prevents abandoned waiters from retaining decoded payload memory or parent and resolver byte-budget reservations.


### Object-stream header budget admission ownership

The header builder owns an aggregate header reservation only after the budget admission call returns successfully. The budget helper is responsible for rolling back a grant if a caller Context method panics during its post-grant checkpoint; the builder must not treat a requested-but-unreturned reservation as owned or release it twice. Panic cleanup must also clear the shared build marker so waiting consumers can retry.


### Parent cache-budget lease lifetime

A `ReserveCachedBytes` lease accounts for an object's residency in the resolver's parsed-object cache. A cache hit copies the `IndirectObject` value before returning it; callers may continue to hold that value after eviction or `ObjectResolver.Close` releases the cache lease. This is safe because the returned Go value retains references to its own slices and maps, but those caller-held values are outside the cache-residency budget after detachment. The callback must therefore not treat lease release as a signal that every previously returned value has become unreachable or that its backing memory may be manually invalidated.


### ObjectResolver context reentrancy contract

`ResolveContext` invokes the caller's `Context.Err` during serialized admission and publication checkpoints. To preserve the ordering between waiter admission and in-flight result publication, those checkpoints are protected by an internal admission gate. A custom `Context` implementation must therefore not synchronously call `Resolve` or `ResolveContext` on the same `ObjectResolver` from its `Err` method; doing so re-enters the gate and can deadlock. This restriction is specific to `Err` callbacks at those checkpoints; the implementation does not invoke `Deadline`, `Done`, or `Value` while holding the admission gate. Ordinary cancellation through standard contexts is unaffected. The gate must not be removed or weakened without retaining the tested guarantee that a waiter which reaches admission before publication joins the existing in-flight call.

### ObjectResolver source-read reservation callback reentrancy

`ReserveReadBytes` is called after the resolver has acquired both a concurrent
read slot and local aggregate read-byte capacity, but before allocating and
reading the source window. Its acquisition callback must not synchronously call
`Resolve` or `ResolveContext` on the same resolver: a nested resolution can
wait for the outer operation's read slot or the local capacity it currently
holds. The callback runs without the resolver state mutex, so inspecting state
or closing the resolver is distinct from starting nested resolution.

The returned release callback runs only after the local read-byte reservation
and read slot have been returned, and it runs without the resolver mutex held.
It may therefore re-enter resolver methods, including resolving the same
reference. This release-callback contract is intentionally different from the
acquisition callback contract.


### Parent resolver-budget callback rollback and failure semantics

The three parent reservation callbacks all return an optional release function
alongside an error. If both are returned, the resolver invokes the release
function to roll back the partial parent reservation; callers must therefore
make their release functions safe for this rollback path.

The effect of an acquisition error depends on the resource being reserved:

- A `ReserveReadBytes` error aborts the source read. The resolver returns its
  local byte capacity and read slot before propagating the error.
- A `ReserveDecodedBytes` error aborts the shared object-stream decode. The
  resolver returns its local decoded-byte capacity, releases any returned
  parent lease, and wakes shared-call waiters with the failure.
- A `ReserveCachedBytes` error rejects only cache admission. The parsed object
  is still returned to its callers, but is not retained in the resolver cache;
  any partially returned parent lease is released.

Release callbacks run after resolver-owned resources have been detached or
returned and outside the resolver mutex. If a release callback panics, the
resolver preserves the panic while completing the applicable internal cleanup.
For detached cache-lease batches, every release callback is attempted before
the first panic is propagated. These rollback guarantees do not make a
non-idempotent parent release callback safe to invoke independently more than
once; the resolver transfers and invokes each returned lease according to its
single-owner lifecycle.

## Page-content decoded-byte lease panic safety

`DecodePageContentsContext` keeps each stream's document-wide decoded-byte
reservation until its decoded bytes have been copied into the aggregate page
buffer. The reservation is scoped to that stream's post-decode checkpoint and
aggregation step, so it is returned on success, cancellation, append failure,
or panic from a caller-provided `Context.Err`. The document task slot and
lifecycle read lock are independently released by their operation-level
defers. A panic in a custom Context must not leave decoded-byte accounting
charged after the operation unwinds.


## Predictor decoded-buffer lease panic safety

A predictor stage allocates a second decoded buffer while the preceding filter
buffer remains live. Its reservation is guarded locally until prediction has
completed and passed the decoded-byte limit check; only then is the predictor
lease transferred to the filter-chain state. This ensures that cancellation,
ordinary errors, and panics from a caller-provided `Context.Err` return the
predictor reservation while the outer filter-chain cleanup independently
releases the preceding stage.


## Streaming and RunLength decoded-buffer lease panic safety

The bounded streaming reader and RunLength decoder keep a deferred cleanup
guard while their decoded buffer is locally owned. The guard is disarmed only
when a complete result and its release function are returned to the caller.
Thus cancellation, read/decode errors, and panics from caller-provided context
checkpoints cannot strand an intermediate decoded-byte reservation. The
bounded reader's cleanup clears its release slot, so its existing explicit
error cleanup remains safe alongside the deferred guard.


### Parser allocation admission and transient-object lease

Parser structural limits (`MaxObjects`, `MaxArrayElements`, `MaxDictEntries`, and `MaxTokenBytes`) are independent input-shape limits; they are not an aggregate allocation budget. Resolver-backed parsing must account for parser-owned allocation growth while the corresponding source-window or decoded-object-stream lease is still held. Admission after parsing is too late to bound the transient peak.

The parser allocation accounting contract must be explicit about what it measures. Slice and byte-buffer capacities that the parser chooses can be charged using their requested capacities, including the temporary overlap between old and replacement buffers during growth. Name/String payload copies, dictionary-key materialization, lookahead tokens, retained stream-token maps/slices, and detached token spellings must be included. Arrays should grow through controlled capacity changes so both old and new live backing arrays are charged during a copy. Lexer decoded-token growth follows the same rule.

Go map bucket allocation and allocator size-class rounding are runtime implementation details that the current public `Dictionary` map representation does not expose. Therefore a parser budget must not claim exact physical heap-byte accounting from map length or a nominal per-entry size. Either use a documented conservative weighted admission model for map entries and other opaque runtime allocations, or change the representation before claiming a hard byte bound. The configured unit and its conservative charge formula must be stable, overflow-checked, and tested independently from runtime heap measurements.

A successful resolver parse must return an internal transient-allocation lease alongside the object. The lease remains active through retained-cache admission and publication; only after a cache lease has been installed may the transient lease be released. Cache rejection, uncached caller handoff, cancellation, parse failure, callback error/panic, and resolver Close must each have one explicit owner and release path. The public `ParseObject` and `ParseObjectContext` signatures remain compatible; an internal leased parse entry point can serve Resolver callers.

The parser lease is separate from the source-window and shared decoded-object-stream leases: all applicable leases coexist during parsing, so concurrent peak accounting includes the source bytes plus parser allocations. Parser admission while holding either source lease must be non-blocking (or otherwise prove that it cannot wait for capacity held by the same operation), with deterministic resource-limit rejection and full rollback. Do not release or repurpose a shared decoded-payload lease to admit member allocations. This weighted accounting guarantee must not be described as an exact process-heap ceiling.


### Resolver parser-allocation ownership boundaries

The allocation-admission design must cover more than the recursive `Parser.parse` body. The current parser also allocates and retains: lexer decoded Name/String buffers; parser-owned Name/String copies; dictionary-key strings; Array backing slices; the `directTokens` slice captured for top-level arrays; top-level and nested integer-token maps; the `dictionaryPath` slice; the indirect-reference lookahead buffer `Parser.buf`; and Stream token maps, exact-length token slices, and detached `Token.Raw` byte copies. These allocations have different lifetimes: some are temporary parser state, while Stream token metadata and the returned object graph survive parsing.

The stream-object path has a second ownership boundary in `ObjectResolver.readObject`: after `ParseIndirectObjectPrefixWithLengthResolverContext` returns, the resolver separately clones `ValueToken` and the Stream's retained token metadata while the source-window lease is still held. Those clone allocations must either be included in the same transient parser/object lease or charged by an explicitly separate resolver-detachment lease. They must not be omitted merely because they occur after the parser function returns. The source-window lease is released before `resolveContextAttempt` calls `ReserveCachedBytes`, so the transient lease must span that interval.

Compressed members follow a different path: `readCompressedObject` holds the shared decoded-object-stream lease while `parseObjectStreamMemberContext` parses the selected member, but the member parser currently returns only an `Object`. Its lexer buffers and object graph allocations are not part of the shared decoded-payload reservation. The decoded lease is released when `readCompressedObject` returns, before retained-cache admission. A leased member parse result is therefore required if parser allocations are to be bounded independently of the shared payload.

Indirect stream `/Length` resolution is a nested operation invoked while the outer object read-window lease is held. The nested scalar lookup has its own bounded read path and currently requests non-waiting read-budget admission. Any new parser-allocation admission callback used in either parser must likewise be non-blocking while an outer source or decoded-payload lease is held; otherwise a parent aggregate budget can create a wait-for-self cycle. Keep nested length resolution and its rollback semantics explicit in tests.

A future implementation should define separate accounting for (1) source and decoded input leases, (2) parser/object transient allocations including resolver detachment, and (3) retained cache allocations. It must state which lease owns each allocation at every transfer point. A callback that returns both a release function and an error must release the returned lease exactly once. Panic-safe cleanup must cover callbacks, parse failure, nested length resolution, cancellation, cache admission rejection, Close, and cache-publication races. Until that ownership matrix and weighted charge formula are implemented and tested, no production parser budget should be advertised as a heap ceiling.


### Parser allocation weighted-unit model and ownership transfer matrix

The parser-allocation budget is a deterministic admission model, not a measurement of Go runtime heap bytes. Call its accounting unit a **parser allocation unit (PAU)**. PAU charges are stable policy constants and must not be derived from unsafe.Sizeof, map bucket internals, allocator size classes, or runtime-dependent capacity guesses. The initial charge schedule proposed for implementation is:

- Byte-backed owned storage: one PAU per requested backing-array capacity byte. This covers lexer-decoded Name/String buffers, parser-owned Name/String payload copies, detached token spellings, and resolver detachment copies. Borrowed Token.Raw and source-window slices are not charged as owned parser storage; their source/decoded lease already accounts for the input window or payload.
- Token backing arrays: 64 PAU per capacity slot. This covers Parser.buf, directTokens, retained []Token metadata, and their detached exact-length replacements. The constant is a policy weight, not a claim about unsafe.Sizeof(Token{}) on every architecture.
- Parsed Array backing arrays: 32 PAU per capacity slot, plus a 32 PAU object-node charge for each materialized non-container scalar/reference node. Array growth charges the full replacement capacity before allocation and retains the old-capacity charge until the copy and ownership swap complete.
- Map structures: 64 PAU on first materialization plus 96 PAU per entry and the byte length of each owned key. Apply this to Dictionary maps and parser token metadata maps, with separate per-entry constants if their value shapes differ during implementation. The entry charge deliberately covers opaque bucket/control overhead conservatively; it is not an exact map heap-size calculation.
- Parser-owned path/lookahead slices use their corresponding Token-slot or string-payload charges. Fixed parser/lexer structs and stack-only scalar temporaries are excluded and must be explicitly listed as excluded in the implementation contract.

All multiplication, addition, capacity growth, and conversion to the callback's signed integer type must be overflow-checked before admission. An overflow is a deterministic ErrResourceLimit, never a saturated successful reservation. Charges use requested capacities chosen by controlled growth helpers, not the runtime's hidden post-append capacity. Parser-owned slices that need accounting must therefore use explicit checked capacity planning and allocate/copy/swap helpers. During growth, old and new arrays coexist and both are charged until the old array becomes unreachable. A failed reservation must occur before the corresponding allocation.

The ownership matrix for a successful Resolver resolution is:

| Phase / allocation | Input or temporary lease | Parser/object transient lease | Retained cache lease |
| --- | --- | --- | --- |
| Ordinary source read window | Source-window lease acquired before ReaderAt; remains live through parsing and source-backed token detachment | PAU charged before lexer buffers, object graph, parser metadata, and resolver clone allocations; one lease spans the whole operation | Not yet acquired |
| Ordinary stream parsing | Source-window lease also covers the borrowed Stream.Data alias | Includes parser detachment of ValueToken and Stream token maps/slices, plus cloneTokenContext and cloneStreamForReadWindowContext; no second uncharged clone phase | Acquired only after source-window release, while transient lease is still held |
| Compressed member | Shared decoded-object-stream lease remains held by readCompressedObject | Member parser receives the same transient accounting facility and returns its lease with the parsed object; the decoded lease and transient lease overlap | Acquired after member parsing while both applicable leases still exist |
| Cache admission/publication | Source or decoded input lease may already be released | Remains held through ReserveCachedBytes, cache insertion/eviction, publication, and any Close race | On successful insertion, cache lease becomes the retained owner before transient release |
| Cache rejection, oversized entry, or Close wins | Input lease follows its existing independent release point | Released after the result is handed to the active caller and all resolver-side detachment is complete | Any partially returned cache lease is rolled back exactly once; no retained lease remains |
| Parse/read/callback error, cancellation, or panic | Input lease follows the existing read/decode cleanup | Transient lease is released exactly once; a callback returning both release and error is rolled back | Cache lease, if already acquired, is released exactly once unless ownership was transferred into the cache |

The parser result used internally by Resolver should therefore be an object plus an owned transient release handle (or an equivalent internal result type). The public ParseObject, ParseObjectContext, and indirect-object parser signatures remain unchanged and use a no-op admission implementation when called directly. The internal indirect-object path must keep the handle alive across the existing post-parse detachment work. The compressed member path must stop returning only Object internally and instead return the object plus the same transient handle. Resolver's resolveContextAttempt owns that handle until cache admission and publication have either transferred retained ownership or selected an uncached caller handoff.

The aggregate parser PAU admission used by Resolver must be non-blocking while a source-window or decoded-payload lease is held. In particular, nested indirect /Length parsing occurs while the outer source lease remains live and must fail promptly on unavailable PAUs rather than waiting for capacity held by its own parent operation. It must not release, borrow, or repurpose the outer decoded-object-stream lease to fund member parsing. A parent callback may be invoked for each incremental PAU delta; each returned release is accumulated under one transient lease and invoked once, outside resolver locks, after local PAU capacity has been returned. A callback that returns a release and an error is rolled back immediately. Callback panic, partial multi-delta acquisition, parse failure, cancellation, cache rejection, Close, publication races, and uncached return all require panic-safe exactly-once cleanup.

This model deliberately does not promise a hard process-heap ceiling. It bounds a stable weighted representation of parser-owned allocations. The implementation must publish the PAU schedule and excluded allocations, keep cache accounting and parser PAU accounting distinct, and avoid comparing PAU values to byte-valued APIs as though they were physical bytes. Before production implementation, add deterministic tests for every charge category, overflow, old/new growth overlap, callback partial failure/panic, nested /Length non-waiting rejection, compressed-member overlap, and transient-to-cache transfer under rejection/Close/publication races.


### Parser/lexer allocation-site inventory and accounting boundaries

This inventory maps the current internal/syntax allocation sites to the PAU schedule. It is an implementation checklist; a site is not budgeted merely because it appears in this table. The future admission hook must run before each owned allocation (including before the first eager capacity reservation) and unwind charges on every error/panic path.

| Current site | Owned allocation / lifetime | PAU treatment and required implementation |
| --- | --- | --- |
| Lexer literalStringContext, hexStringContext, decodeNameContext initial make and appendLexerByteContext growth | Decoded token byte buffer; the current growth helper explicitly allocates a replacement and copies the old contents | Charge requested initial capacity before make; on growth charge full new capacity before make, overlap old+new until swap, then release old-capacity charge. This is a primary lexer-owned byte-buffer category. |
| Parser copyBytesContext for Name/String and detachTokenRawContext | Independent retained payload/token spelling | Charge exact requested byte length before make; partial-copy cancellation releases the new charge. Empty non-nil slices have no backing capacity charge. |
| Parser copyStringContext for Dictionary keys | strings.Builder.Grow backing storage becomes the key string | Charge requested key byte length before Grow. The Dictionary key and the parser's top-level key indexes can share the same Go string backing bytes; charge that backing once, not once per map reference. |
| Parser Dictionary creation and out[name] = value | Map header/buckets and key/value entries | Charge one map-materialization weight plus per-entry weight before the first map creation / each insertion, plus only newly owned key bytes. Duplicate-key detection must not charge a second retained entry. |
| Parser Array creation and out = append(out, v) | Array backing storage and object graph references | Charge each materialized node before returning/attaching it. Replace append with checked explicit capacity growth; charge full new capacity while old storage remains live. The current MaxArrayElements is a count limit, not a byte/PAU budget. |
| Parser directTokens and Parser.buf append paths | Token backing arrays retained during parse | Charge capacity slots before allocation and overlap during growth. Parser.buf is usually small lookahead but remains a real owned slice; do not omit it. |
| Parser topLevelIntegerTokens, topLevelArrayTokens, nestedIntegerTokens | Map headers, entries, Token values, and retained []Token values | Charge map materialization/entries, Token slots, and owned nested-key bytes. directTokens ownership transfers into topLevelArrayTokens without double charging; its capacity remains charged until exact-capacity detachment replaces it. |
| Parser dictionaryPath = append(...) and nested key concatenation | Path slice plus a new topLevel.nested key string | Charge path Token/string slots before growth; charge the concatenated key bytes before creating the string. Pop changes length but does not release capacity until the backing array dies. |
| Indirect-object detachTokenRawContext, detachTokenMapRawContext, detachTokenSliceMapRawContext | ValueToken and Stream token spelling copies; exact-length replacement token slices | Charge byte copies and replacement Token slots before allocation. Old and new token slices overlap until map value replacement; release old slots only after replacement. |
| Resolver cloneTokenContext, cloneStreamForReadWindowContext | Resolver-side detached token and Stream metadata clones while source-window lease is still held | Charge the same transient PAU lease, not a second cache lease. Avoid double-counting aliases that are preserved rather than copied; charge each actual new backing store. |
| Lexer parseFloatContext | Temporary byte-to-string / numeric conversion scratch bounded by one numeric token | Include the maximum live temporary spelling length in transient PAU peak for the conversion; release immediately after ParseFloat. The source Raw slice itself remains borrowed. |
| Lexer ReadInlineImageDataAfterIDContext allocation | Owned inline-image data copy returned by the lexer | Charge exact output length before make; this allocation must be covered even though it is not a Name/String token. |
| Object-stream header numbers, offsets, and seenNumbers | Shared immutable header index | Keep under the existing independent object-stream-header reservation protocol, not the per-member parser PAU lease. The current header reservation is already a distinct retained resource. |
| Object-stream decode buffer and decoded payload | Shared decoded bytes and growth overlap | Keep under the existing decoded-object-stream lease. Member parser PAU lease is additional and overlaps it; do not charge the decoded byte payload again as parser-owned storage. |
| Borrowed lexer Token.Raw, stream Data, source-window slices, and decoded-member input slices | Views into caller/source/decoded buffers | No parser-owned byte charge; the owning source-window or decoded-payload lease accounts for the backing bytes. Their Token slot/header references are still charged when stored in parser-owned arrays/maps. |

Important sharing rules: the same Token value copied into multiple maps does not create a second Token backing allocation unless a distinct slice/array is allocated; the map entry itself is still charged. A Go string reused as a key in multiple maps does not create a second key byte backing allocation. directTokens transferred into the top-level array-token map remains one live backing allocation until detached; do not charge both source and destination merely because the slice header is assigned. Conversely, exact-length detachment creates a second Token array and must be charged concurrently with the old array until the map entry is replaced. Stream.Data is an alias, while Stream metadata maps/slices and each detached Raw spelling are owned copies.

The inventory also identifies work not covered by parser PAU: object-stream header-index accounting, decoded-payload accounting, source-window accounting, and retained cache accounting already have separate owners. Fixed-size Go object headers, map bucket layout, allocator rounding, GC metadata, stack frames, runtime internals, and arbitrary error formatting remain outside any exact byte guarantee. Any future implementation must state these exclusions and bound attacker-controlled temporary conversions by existing token/input limits plus the PAU temporary charge.


### Parser PAU lease primitive: initial implementation boundary

internal/syntax/parser_allocation.go now provides the first internal accounting primitive: unsigned checked addition/multiplication and capacity weighting, the documented PAU schedule constants, a non-blocking admission callback contract, and an incremental lease that rolls back earlier reservations on callback error or panic and releases in reverse acquisition order exactly once. A callback that returns both a release function and an error is rolled back immediately. Cancellation is checked before admission and after callback return.

This primitive is intentionally not wired into Lexer, Parser, indirect-object detachment, ObjectStream member parsing, or Resolver yet. It does not itself enforce non-blocking behavior; the callback implementation must honor that contract. The current primitive also does not account for allocations until each allocation site explicitly requests a charge. Production integration must add capacity-planning helpers that reserve before allocation and preserve old/new overlap. Its tests are in internal/syntax/parser_allocation_test.go; run the focused package test below before any integration:

    go test ./internal/syntax -run '^TestParserAllocation' -count=1

Do not interpret this primitive as a complete parser budget or a hard heap ceiling. In particular, do not wire a resolver callback until transient lease ownership is threaded through ordinary and compressed parse results and retained-cache admission.


### PAU lease cleanup panic semantics

The incremental parser allocation lease attempts every registered release callback in reverse acquisition order, even if an individual callback panics. It rethrows the first release panic only after all callbacks have been attempted. If acquisition itself panics (including while handling an admission error or cancellation), rollback is attempted while preserving the original panic. The focused regression test covers this cleanup guarantee. This is still infrastructure only: production allocation sites remain uncharged until their pre-allocation reservation hooks are wired.


### Parser PAU capacity growth planning

Parser-owned slice growth uses a checked, allocation-free capacity planner. Before allocating a replacement backing array, the caller must reserve PAU for both the currently live capacity and the planned replacement capacity. The old-capacity charge remains active through copying and ownership swap; only after the replacement is installed and the old backing array is no longer reachable may the old portion be released. The growth planner clamps to the caller's maximum and rejects invalid bounds or requests beyond that maximum. Its peak-charge helper uses checked multiplication and addition and returns `ErrResourceLimit` on overflow.

These helpers do not by themselves budget any allocation site. Lexer and Parser callers must explicitly acquire the returned peak reservation before allocation and implement rollback/release on cancellation, copy failure, or panic. PAU remains deterministic weighted accounting, not a measurement or hard ceiling for Go heap bytes.


### Parser PAU reservation release handles

A PAU lease may return an idempotent release handle for an individual reservation while retaining that handle in its own cleanup list. This permits a buffer-growth caller to reserve replacement capacity while the old backing store remains charged, allocate and populate the replacement, install it, then release the old-capacity reservation. The lease remains the fallback owner, so cancellation/error/panic cleanup and a concurrent final Release remain safe; the handle's once-only guard prevents double release. The older `acquire` helper intentionally keeps its reservation until the whole lease is released.

This primitive does not authorize releasing a parse lease at a public parse function's return if the returned object still owns allocations charged to that lease. Resolver integration must carry the transient lease through cache admission/publication or uncached ownership handoff.


### Source-window detachment under Parser PAU

Resolver-owned indirect-object parsing passes its transient parser-allocation lease through the final token-detachment phase. The retained value token's Raw and Bytes buffers, each retained stream integer-token Raw/Bytes buffer, and exact-length replacement Token slices are admitted before their allocations. Stream token maps are detached in place, so their already-budgeted map headers, entries, and shared top-level key strings are not allocated or charged a second time. Composite nested metadata keys reserve their owned string bytes before construction.

The Resolver separately copies Stream.Data under the same lease before releasing the ReaderAt source-window lease. Source-window bytes and destination Stream.Data bytes therefore overlap in the peak admission. The transient parser lease remains alive through cache admission and publication, then transfers to cache eviction/Close cleanup as before. Resolver-side duplicate copies of ValueToken and stream-token metadata were removed because the parser now owns and budgets those copies.

The exact-length replacement Token-slice reservation is conservatively retained until the overall parser lease is released; the previous direct-token capacity reservation is not yet individually returned at the slice-swap boundary. This can overstate retained PAU after detachment, but it does not understate the old/new overlap peak. Public parse/clone paths without an internal lease retain their existing unbudgeted compatibility behavior. PAU remains a deterministic weighted admission model, not a hard Go heap-byte ceiling.


### Strict Catalog page-tree root identity

In StrictMode, the Catalog's required `/Pages` entry must be an indirect reference before page-tree traversal begins. The generic PDF-value resolver intentionally accepts direct values for many dictionary fields, but that permissiveness must not bypass the page-tree root's indirect-object identity requirement. CompatibilityMode and RepairMode retain their tolerant behavior. The regression `TestOpenPDFRejectsDirectCatalogPagesRoot` protects this boundary.


### Strict page-tree root type

In strict parsing mode, the Catalog's indirect `/Pages` target must be a root `/Type /Pages` node. A `/Type /Page` leaf cannot serve as the page-tree root even if it has otherwise valid page geometry; leaf pages must occur below a Pages node through a parent's `/Kids` array. Compatibility and repair modes retain their existing tolerance policy.


### Strict page-tree child identity

In strict mode, each entry in a Pages node's /Kids array must identify an indirect Page or Pages object. Inline dictionaries in /Kids are rejected; the parent relationship is validated against the containing Pages object's indirect reference. Compatibility mode retains its permissive handling of direct child dictionaries.


### Page-tree duplicate and cycle rejection

The page-tree walker tracks indirect node references across the entire traversal. Reusing a Page or Pages reference in another `/Kids` position, or pointing a descendant back to an already visited ancestor, is rejected as malformed in every parse mode. This prevents duplicate logical pages and recursive page-tree traversal; `TestOpenPDFRejectsDuplicateAndCyclicPageTreeReferences` covers both shapes in StrictMode and CompatibilityMode.

