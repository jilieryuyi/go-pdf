### 383. Validate combined DisplayList options before document traversal

- Both user-space and display-space combined page builders validate flattening tolerance and the aggregate segment limit before resolving pages, tracing content streams, or acquiring document resources.
- Invalid options therefore produce deterministic `ErrInvalidInput` errors even when the receiver is nil or the requested page is invalid, and cannot trigger unnecessary parsing work.
- Regression coverage exercises both public builders with invalid tolerance and negative segment budgets.
- Status: implementation, regression tests, architecture note, and development-plan entry committed; runtime Go verification must be performed in a Go-enabled environment.

### 382. Restore page path clipping on combined Image DisplayList commands

- Replay completed page-level `W`/`W*` clip paths at their path-termination offsets while processing page `q`/`Q` state.
- Apply the active page clip intersection to image commands, including clip-only paths that are intentionally absent from visible path commands.
- Flatten clip geometry under the combined DisplayList segment budget and propagate errors; do not silently omit failed clip geometry.
- Keep Form-local inherited clip stacks separate from page-level clip state to avoid duplicate or cross-scope clipping.
- Repair the Form font fixture so object 7 has its own xref entry, and normalize the test dictionary helper's inserted `/Length` whitespace.
- Status: implementation and fixture fixes committed; runtime Go verification pending.

### 381. Match unfiltered decode allocation capacity to its byte lease

- Replace append-based copying in the no-filter decode path with an exact-length allocation.
- Preserve defensive-copy semantics and the `DecodeWithBudgetLease` ownership contract.
- Add a regression that checks exact capacity, input isolation, reservation size, and explicit lease release.
- Status: implementation, regression test, and architecture note committed; runtime Go verification remains pending in this remote editing session.

### 380. Fix RGBA retained capacity and Form budget compilation regressions

- Compact oversized owned RGBA slices with an exact-length allocation rather than append growth, ensuring the retained capacity equals the pixel length.
- Keep recursive Form decoded-byte budget propagation in int64 without narrowing conversions.
- Existing regression coverage includes oversized RGBA backing storage and recursive Form budget paths.
- Status: fixes and architecture notes committed; Go test execution is not available in this remote GitHub editing session.

### 379. Fuzz bounded object-stream decoding

- Add a dedicated fuzz target for the object-stream decode boundary, complementing the existing decoded-header/member parser fuzz target.
- Exercise unfiltered bytes, FlateDecode input, unsupported filters, and invalid DecodeParms/Filter combinations.
- Cap encoded input and decoded output at 64 KiB to keep malformed-input exploration resource-bounded.
- Status: fuzz target and architecture documentation committed; runtime fuzzing is not claimed in this remote editing session.

### 373. ASCII85 whitespace validation

ASCII85 accepts only horizontal tab, line feed, form feed, carriage return,
and space as whitespace. The tuple decoder now applies that exact byte set
both before the terminator and after it; NUL and other control bytes are
rejected rather than silently discarded. Regression tests cover both sides
of the terminator and all supported whitespace bytes.
### 372. ASCII85 partial-tuple decoding without buffer over-allocation

The standard-library ASCII85 decoder requires four destination bytes even for a
partial final tuple. Decode tuples through a fixed four-byte scratch buffer and
append only produced bytes to the budgeted result, allowing exact-budget short
and non-four-byte-aligned streams without reserving unused output capacity.
Regression tests cover partial tuples, tuple boundaries, zero shorthand, and
strict decoded-byte limits.
### 371. ASCII85 zero-shorthand output budgeting

ASCII85's `z` shorthand expands one input token to four zero bytes. Output
capacity and decoded-buffer reservations now account for that expansion,
including tuple boundaries around shorthand tokens and ignored whitespace.
A regression test decodes multiple shorthand tokens under an exact output
budget and verifies that the reservation is released.
### 370. Image XObject decode cancellation precedence

The shared Image XObject stream decoder now rechecks the caller context when
filter decoding or sample-to-RGBA conversion returns an error. A cancellation
that races with malformed image data is returned in preference to the decode
classification. If cancellation is observed after the decoded-sample lease has
been transferred, the lease is explicitly released before returning.
### 369. Recursive Form image cancellation precedence after resource work

The recursive Form image builder now checks cancellation immediately after
context-aware object resolution, Image XObject decoding, and Form stream
parsing. Cancellation takes precedence over a concurrent parse/decode error,
including both page-root and nested resource resolution. A focused unit test
covers the error-precedence helper for canceled and live contexts.

### 368. Recursive Form image tracing cancellation precedence

The recursive Form image DisplayList builder now rechecks the caller context
immediately after each synchronous Form path trace, BBox clip conversion, and
Form invocation trace. If cancellation races with one of these non-context-aware
phases, the context error takes precedence over a trace or conversion error.
Regression tests use a deterministic context that becomes canceled at the
post-phase checks, covering both path tracing and invocation tracing.

### 367. Recheck page-image cancellation after non-cancellable tracing

- Recheck the request context immediately after page XObject invocation tracing, which does not accept a context.
- Ensure cancellation during tracing takes precedence over a trace error or an empty invocation result.
- Add a deterministic context test that cancels on the post-trace check.
- Status: implementation, regression test, and architecture note committed; runtime Go verification unavailable in the remote editing environment.

### 366. Stop canceled page-image display builds before content tracing

- Check the context immediately after nil validation and before content-stream tracing, so pre-canceled image DisplayList requests do not parse page contents or allocate invocation state.
- Add a regression asserting cancellation takes precedence over an invalid page index when the request is already canceled.
- Status: implementation, regression test, and architecture note committed; runtime Go verification unavailable in the remote editing environment.

### 365. Clarify dedicated-allocation precondition for RGBA ownership transfer

- Document that a restricted-capacity subslice can still retain a larger backing array and cannot be detected from Go slice metadata.
- Require a dedicated allocation for the zero-copy ownership-transfer API; direct arbitrary caller slices to the defensive-copy constructor.
- Add a regression documenting the restricted-capacity aliasing behavior so future changes do not mistake cap equality for proof of allocation size.
- Status: implementation, regression test, and architecture documentation committed; runtime Go verification unavailable in the remote editing environment.

### 364. Bound backing-array retention in owned RGBA images

- Preserve zero-copy ownership transfer when the input slice capacity exactly matches its RGBA payload length.
- Compact short slice views backed by larger arrays before retaining them, so the configured byte budget bounds retained pixel storage.
- Keep validation-before-transfer semantics and cover oversized backing arrays with a regression test.
- Status: implementation, regression test, and architecture notes committed; runtime Go verification unavailable in the remote editing environment.

### 363. Transfer decoded RGBA storage into immutable display images

- Add an explicit ownership-transfer constructor to avoid copying a full decoded RGBA buffer when creating a retained DisplayList image.
- Switch page-level and recursive Form image builders to transfer their private decoded pixel slices.
- Preserve the defensive-copy constructor for public callers that need independent immutable storage.
- Add tests proving storage transfer avoids a second allocation and validates inputs before transfer.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 362. Verify predictor-buffer lease transfer and failure cleanup

- Exercise DecodeWithBudgetLease with Flate plus PNG predictor, proving the predictor output lease remains held after return and is released only by the caller.
- Assert peak reservations include simultaneous filter and predictor buffers.
- Force predictor-buffer reservation failure and assert the prior filter-stage lease is released without leaking bytes.
- Status: focused regression tests committed; Go runtime verification pending.

### 361. Transfer decoded image sample leases to the conversion caller

- Add DecodeWithBudgetLease so the final filter-stage lease remains active after decoding returns.
- Preserve DecodeWithBudget compatibility by releasing the transferred lease at its existing return boundary.
- Use the lease-transfer API for Image XObjects, ensuring sample memory is reserved before allocation and remains accounted throughout RGBA conversion.
- Add tests for filtered and unfiltered output lease lifetime.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 360. Keep decoded image samples budgeted during RGBA conversion

- Reacquire a decoded-byte lease for the caller-owned sample buffer after the filter decoder returns.
- Hold the lease until sample-to-RGBA conversion completes, so the temporary packed samples are not unaccounted while the output allocation is live.
- Align image XObject decoding with the existing page-content concatenation accounting pattern.
- Status: implementation committed; runtime Go verification pending.

### 359. Make recursive Form decoded-byte accounting overflow-safe

- Centralize traversal-wide decoded-byte accounting for every parsed Form stream.
- Reject negative counts and limits as invalid input.
- Check additions using remaining capacity before addition, preventing signed integer overflow from bypassing the aggregate limit.
- Add exact-boundary, over-budget, invalid-input, and overflow regression tests.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 358. Honor cancellation around recursive Form image tracing

- Check a caller context before starting page XObject tracing, then check it again immediately after the non-context-aware trace returns so cancellation is not masked by a tracing error.
- Check cancellation before successful return, including empty Form/image traversal results.
- Add a regression proving an already-canceled request exits before page-index tracing/validation.
- Keep cancellation errors unwrapped as the standard context sentinel.
- Status: implementation and regression test committed; runtime Go verification pending.

### 357. Share glyph-outline segment budget across recursive Form traversal

- Add one traversal-wide glyph segment counter for page-invoked Form XObjects.
- Charge each emitted glyph outline against the same counter, including glyphs emitted by nested child Forms.
- Preserve per-Form builder limits as early allocation guards while preventing each nested Form from independently consuming the full limit.
- Cover exact aggregate budget, one-over rejection, zero/default limit, and invalid negative inputs.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 356. Verify aggregate budgets include replayed page clipping state

- Add a regression where a page clipping path is replayed onto a later image command.
- Assert that both the clipping path geometry and the retained active-clip copy count toward the aggregate segment budget.
- Verify exact-budget acceptance and one-under resource-limit rejection.
- This protects the ordering requirement: replay clipping state before validating the merged DisplayList.
- Status: regression test and documentation committed; runtime Go verification pending.

### 355. Enforce an aggregate geometry budget on combined DisplayLists

- Validate the final merged page DisplayList against one shared segment budget spanning page paths, recursively emitted Form paths, glyph outlines, and retained active-clip contours.
- Keep the existing per-builder limits as early guards; the aggregate check prevents independent path/text/Form budgets from multiplying the final retained geometry.
- Apply the same check to user-space and display-space combined builders.
- Cover exact-budget acceptance, one-under rejection, default budget, and invalid negative limits.
- The final check bounds retained merged geometry; it does not claim to cap all transient allocations made by the individual builders.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 354. Recursively merge nested Form text into combined DisplayLists

- Replace direct-only Form text collection with recursive traversal using each Form's effective resource dictionary.
- Interleave local glyph/text-clip commands with nested Do invocations by hierarchical PaintOrder.
- Carry ancestor Form BBox and invocation-time path clips into child Form glyph commands; retain each child's own BBox and local text clipping.
- Enforce context cancellation, cycle detection, nesting/object limits, and a shared decoded-stream budget during traversal.
- Add a nested Form text regression covering child-local font resources, three-level paint keys, and parent/child BBox clips.
- Runtime Go verification pending.

# go-pdf 完整开发计划

> 项目定位：以 Go 为核心实现的 PDF 文档协议、处理、生成、渲染、验证与应用能力引擎。
>
> 本计划是项目的总纲和验收基线。所有功能必须落到规范条目、模块、测试样本和验收标准，不以“支持常见文件”代替协议覆盖声明。

- 仓库： https://github.com/jilieryuyi/go-pdf
- 目标语言：Go
- 目标平台：Linux、Windows、macOS；后续覆盖 WASM、Android/iOS（按能力分层）
- 目标规范：ISO 32000-1:2008（PDF 1.7）、ISO 32000-2:2020（PDF 2.0）及其勘误/修订；相关 ISO 配套标准和 Adobe 公开扩展按独立兼容层管理
- 核心原则：规范驱动、模块化、可流式处理、可恢复解析、确定性输出、可测试、可审计、默认安全

---

## 0. 项目目标、边界与“100%”定义

### 0.1 最终产品目标

构建一套完整 PDF 引擎，提供：

1. PDF 字节流与文件容器解析。
2. PDF 对象模型、对象图、增量更新和交叉引用解析。
3. 页面树、资源、内容流和图形状态解释。
4. PDF 创建、修改、保存、线性化与增量保存。
5. 文本、矢量图形、图像、透明度、颜色、字体和页面合成渲染。
6. 页面文本提取、结构化提取、布局分析和阅读顺序辅助。
7. 注释、AcroForm、XFA 兼容策略、动作、书签、链接、附件和图层。
8. 加密、权限、数字签名、签名验证和文档完整性检查。
9. PDF/A、PDF/X、PDF/UA 等标准配置文件的验证与受控生成。
10. CLI、Go API、流式 API、批处理 API，以及可选服务端接口。
11. 规范一致性测试、真实文件回归、差分渲染、模糊测试和安全测试。

### 0.2 覆盖等级

每个规范条目必须登记为以下状态之一：

- **Implemented**：实现完成，正向和负向测试通过。
- **Partial**：仅实现明确列出的子集，必须公开限制。
- **ReadOnly**：可解析/读取，但不能安全修改或生成。
- **PassThrough**：可保留原始对象/流并在不改变语义的前提下写回。
- **Unsupported**：明确不支持，并有可检测的错误或诊断。
- **NotApplicable**：不适用于当前配置或版本。

只有实现、测试、互操作和文档均满足验收条件，才允许标记 Implemented。

### 0.3 100% 的工程定义

“100%”以选定规范版本和明确的可选特性集合为边界：

- PDF 1.7 与 PDF 2.0 的规范条目逐条建立追踪矩阵。
- 所有必需条目均实现并有测试。
- 可选条目逐项实现，或明确标记不支持及其影响。
- 厂商私有扩展不混入 ISO 核心覆盖率，单独登记。
- 外部编码/字体/色彩配置文件必须标注版本、许可和依赖。
- 对无法实现或依赖外部运行环境的能力，提供适配器与明确降级行为。

不能承诺“任意 PDF 文件在所有阅读器中像素级一致”。不同阅读器的字体替代、色彩管理、缺陷兼容和厂商扩展会造成差异。项目应提供规范符合度、样本兼容度和渲染差异三类独立指标。

### 0.4 非目标与风险边界

- 不把调用 Poppler、MuPDF、PDFium 等外部引擎包装成 Go 原生引擎。
- 可以通过可选适配器调用系统工具，但核心解析、对象模型、内容解释和渲染架构由 Go 实现。
- 不默认执行 JavaScript、Launch、URI 自动跳转或任意外部动作。
- 不在没有许可审查的情况下捆绑字体、ICC 配置文件、压缩/图像编解码实现。
- 不把“能打开文件”视为安全；必须防范资源耗尽、对象循环、解压炸弹、路径穿越和解析器差异攻击。

---

## 1. 总体架构

### 1.1 分层架构

```
┌──────────────────────────────────────────────────────────┐
│                    Applications / CLI                    │
│  pdfinfo | pdftotext | pdftoppm | pdfimages | pdfvalidate │
├──────────────────────────────────────────────────────────┤
│                    Public Go APIs                         │
│ Document / Page / Object / Render / Extract / Create      │
├──────────────────────────────────────────────────────────┤
│                  Document Services                        │
│ Edit | Merge | Split | Optimize | Repair | Sign | Validate│
├──────────────────────┬───────────────────────────────────┤
│    Rendering Engine  │       Semantic Engine             │
│ Graphics State       │ Text/Layout/Structure/Forms       │
│ Path/Text/Image      │ Tags/Reading Order/Annotations    │
│ Transparency/Color   │ Search/Extraction/Accessibility   │
├──────────────────────┴───────────────────────────────────┤
│                  PDF Interpretation                       │
│ Content Operators | Resource Resolution | Page Tree      │
│ Actions | Annotations | Forms | Optional Content          │
├──────────────────────────────────────────────────────────┤
│                    PDF Object Model                       │
│ Null/Bool/Number/Name/String/Array/Dict/Stream/Reference  │
│ Object Graph | Resolver | Cache | Incremental Revisions   │
├──────────────────────────────────────────────────────────┤
│                     Syntax Layer                          │
│ Lexer | Parser | Serializer | XRef | Trailer | Repair     │
├──────────────────────────────────────────────────────────┤
│                     I/O and Codecs                         │
│ ReaderAt | Seek | Stream | Filters | Crypto | Image Codecs│
└──────────────────────────────────────────────────────────┘
```

### 1.2 核心包规划

建议从稳定的公共 API 与内部实现分离开始：

- `pdf`：公共入口、Document、Page、Open、Create。
- `internal/syntax`：词法、语法、对象序列化。
- `internal/object`：对象类型、引用、对象图、解析上下文。
- `internal/xref`：传统 xref 表、xref stream、混合引用表。
- `internal/document`：Catalog、Pages、Info、Metadata、版本和修订。
- `internal/content`：内容流 token、操作符、解释器。
- `internal/resource`：字体、XObject、Pattern、Shading、ColorSpace 等资源。
- `internal/graphics`：图形状态、路径、裁剪、变换和绘制。
- `internal/text`：字体映射、字形、编码、文本布局和度量。
- `internal/image`：图像对象、解码、采样和像素转换。
- `internal/color`：颜色空间、ICC、色彩转换和输出意图。
- `internal/render`：显示列表、栅格化、合成和输出后端。
- `internal/crypto`：标准安全处理器、密码学和权限。
- `internal/signature`：签名容器、ByteRange、CMS/PKCS#7 验证适配。
- `internal/forms`：AcroForm、字段树、外观流和计算/格式化。
- `internal/annotation`：注释模型、外观和交互。
- `internal/structure`：Tagged PDF、结构树和 ParentTree。
- `internal/validate`：规范规则、配置文件验证和诊断。
- `internal/writer`：完整写入、增量更新、对象编号和文件布局。
- `internal/security`：输入限制、沙箱策略和安全诊断。
- `extract`：文本、图片、元数据和结构化提取公共 API。
- `render`：页面渲染公共 API。
- `create`：文档生成和布局辅助 API。
- `cmd`：命令行工具。

内部包不承诺兼容性；公共 API 在 v1 后遵循语义化版本。

### 1.3 核心数据模型

- Document：文件、修订、对象解析器、Catalog、权限和诊断。
- Revision：每次增量更新的 xref/trailer/对象可见性。
- Object：PDF 原生对象的不可变或受控变更表示。
- Ref：对象号与 generation number。
- Stream：字典、原始字节源、过滤器链、解码状态。
- Page：页面字典、父节点、MediaBox/CropBox/Rotate/UserUnit、资源和内容。
- ResourceScope：页面与 Form XObject 的资源继承范围。
- DisplayList：渲染前的规范化绘制命令。
- Diagnostic：级别、规则 ID、对象引用、字节偏移、页面索引和修复建议。

### 1.4 架构约束

- 解析层不得依赖渲染层。
- 对象模型不得依赖具体图像后端。
- 渲染器通过 DisplayList 与资源接口解耦。
- 所有 I/O、解码、渲染和递归操作均支持 context 取消和资源预算。
- 默认保留未知字典项和可安全透传的扩展对象。
- 解析对象与修改对象必须区分，避免意外破坏增量修订。
- 错误必须携带阶段、对象引用、页面和偏移等上下文。
- 不允许通过全局可变状态共享文档解析器或渲染器。

---

## 2. 规范与协议覆盖矩阵

建立 `docs/spec/coverage.csv`，每一行至少包含：

`spec_version, clause, feature, module, status, tests, notes, owner`

### 2.1 文件结构与语法

- PDF 文件头、版本标识、二进制标记。
- 间接对象、对象号、generation number。
- Null、Boolean、Number、Name、String、Array、Dictionary。
- Literal String、Hex String、转义、嵌套括号和字符字节。
- Stream、Endstream、长度间接引用和边界校验。
- Endobj、Eof、注释和空白。
- 对象偏移、对象边界、损坏输入处理。
- 传统交叉引用表。
- xref stream。
- 混合引用表与 XRefStm。
- Prev 链与多次增量修订。
- Trailer、Root、Info、ID、Encrypt、Size。
- 对象流 Object Stream。
- 线性化字典和 Hint 表。
- 尾随数据与多重 EOF 的兼容策略。
- 错误 xref、错误偏移和对象扫描修复。
- 加密对象的解析顺序和例外规则。

### 2.2 PDF 版本支持

- PDF 1.0–1.3：历史文件兼容性研究和样本支持。
- PDF 1.4：透明度、软遮罩等。
- PDF 1.5：对象流、xref stream、可选内容等。
- PDF 1.6：相关新增特性。
- PDF 1.7：ISO 32000-1 核心目标。
- PDF 2.0：ISO 32000-2 核心目标。
- 版本扩展声明、Extension Dictionary 和 BaseVersion。
- 每个特性按实际引入版本登记，不用版本号猜测能力。

### 2.3 文档级结构

- Catalog。
- Pages 树、Count、Kids、Parent。
- 页面继承属性。
- Page Label。
- Page Mode、Page Layout。
- Viewer Preferences。
- Metadata、Info、XMP。
- Names Tree、Number Tree。
- Destination、Outline/Bookmark。
- OpenAction、Additional Actions。
- URI、GoTo、GoToR、Named、SubmitForm 等动作的安全策略。
- EmbeddedFiles、File Specification、Associated Files。
- Collection/Portfolio。
- PieceInfo、Private Data。
- Document ID、版本和修订历史。

### 2.4 页面字典与几何

- MediaBox、CropBox、BleedBox、TrimBox、ArtBox。
- Rotate、UserUnit、Resources、Contents。
- 页面框缺失、非法、超界和继承处理。
- 坐标系统、默认用户空间、设备空间。
- 页面旋转和缩放矩阵。
- 页面裁剪和可视区域。
- 打印区域与屏幕区域差异。

### 2.5 内容流协议

- 内容流词法和操作符解析。
- 操作数栈与操作符分派。
- q/Q 图形状态栈。
- cm 变换矩阵。
- w、J、j、M、d、ri、i、gs。
- m、l、c、v、y、h、re。
- S、s、f、F、f*、B、B*、b、b*、n。
- W、W* 裁剪路径。
- BT、ET。
- Tc、Tw、Tz、TL、Tf、Tr、Ts。
- Td、TD、Tm、T*。
- Tj、TJ、单引号、双引号。
- Do、BI、ID、EI。
- sh。
- CS、cs、SC、SCN、sc、scn、G、g、RG、rg、K、k。
- BMC、BDC、EMC、MP、DP。
- BX、EX 兼容区段。
- 未知操作符诊断和兼容处理。
- 内容流跨多个 Contents 数组元素的连接语义。
- 内联图像边界识别和二进制数据安全扫描。

---

## 3. 解析器与对象系统

### 3.1 Lexer

- 字节级扫描，不假定 UTF-8。
- PDF Name 的 #xx 解码。
- 数字格式、正负号、小数和指数边界。
- 字符串括号嵌套、转义、八进制转义、换行续接。
- Hex String 奇数长度和非法字符策略。
- 注释、空白、CR/LF/CRLF。
- Stream 原始字节边界。
- 位置追踪与错误恢复。
- fuzz-safe，无无限循环。

### 3.2 Parser

- 递归深度限制。
- 最大对象大小、数组长度、字典项数。
- 严格模式和宽容模式。
- 引用识别与延迟解析。
- 对象流内对象解析。
- 循环引用检测。
- 缺失对象、重复对象号和 generation 冲突处理。
- 保留原始字节范围，支持增量更新和诊断。

### 3.3 XRef 与对象解析

- xref table。
- xref stream。
- Hybrid-reference files。
- Prev 链递归和修订合并。
- Free/In-use/Compressed 条目。
- Object Stream 索引与对象偏移。
- 对象缓存和并发安全。
- 按需解析，避免无谓加载所有流。
- 损坏 xref 重建扫描。
- 修复前后差异报告。

### 3.4 对象模型与序列化

- 原生类型完整表示。
- Name/String 字节语义分离。
- 数字精度策略。
- Dictionary 顺序稳定输出策略。
- Stream Length 自动计算。
- 直接对象与间接对象转换规则。
- 引用重映射和对象回收。
- 循环引用写入保护。
- 未知键值保留。
- Canonical/compact/debug 三类序列化模式。
- 序列化 round-trip 属性测试。

---

## 4. Stream Filter 与编码体系

### 4.1 必须覆盖的过滤器

- ASCIIHexDecode。
- ASCII85Decode。
- LZWDecode。
- FlateDecode。
- RunLengthDecode。
- CCITTFaxDecode。
- JBIG2Decode。
- DCTDecode。
- JPXDecode。
- Crypt。
- Predictor：TIFF Predictor、PNG Predictors。
- DecodeParms 默认值、数组形式和过滤器链。
- 多过滤器顺序、异常参数与截断输入。
- Inline Image 的过滤器与参数解析。

### 4.2 解码器设计

- 统一 Filter 接口。
- 流式 Reader/Writer。
- 最大解压字节数、最大压缩比和超时/取消。
- 可选解码器注册机制。
- 解码失败保留原始流。
- 过滤器链错误定位。
- 编码和解码双向测试。
- 外部库依赖的许可证、CGo 和跨平台审查。

### 4.3 编码格式与外部依赖

对 JBIG2、JPEG 2000、CCITT 等复杂格式分别评估纯 Go 实现与合规第三方实现。每个适配器必须注明：

- 上游项目与固定版本。
- 许可证。
- 安全公告跟踪方式。
- 解码能力和编码能力是否对称。
- 精度、色彩和异常文件行为。
- 不可用时的降级策略。

---

## 5. 字体与文本引擎

### 5.1 字体类型

- Type 1。
- Multiple Master Type 1（适用范围单独评估）。
- TrueType。
- Type 0 Composite Fonts。
- CIDFont Type 0。
- CIDFont Type 2。
- Type 3。
- Standard 14 Fonts。
- 嵌入字体与未嵌入字体。
- 子集字体。
- OpenType 容器及其 PDF 允许的字体程序形式。

复合字形的 XY 组件偏移由整数与精确坐标展开路径共用同一变换辅助函数，确保 `SCALED_COMPONENT_OFFSET` 的完整二维矩阵应用及 `ROUND_XY_TO_GRID` 顺序一致；两种展开模式均覆盖含剪切项的回归样例。

TrueType 复合字形解析阶段即强制每个复合字形最多存在一个 `USE_MY_METRICS` 组件；该结构约束不再仅依赖度量感知展开 API 才能发现，并由底层解析器回归测试覆盖。

### 5.2 字符编码与映射

TrueType 复合字形解析要求 `WE_HAVE_INSTRUCTIONS` 仅出现在最后一个组件记录；在后续组件之前声明指令会被视为畸形字体并明确拒绝。该结构约束由复合字形解析器的负向回归测试覆盖。


当前实现进展（2026-12-28）：TrueType Unicode cmap 已提供 Format 4 与
Format 12 的基础解析和 Unicode→GID 查询。解析器对 encoding-record 子表偏移、
Format 4 的对齐字形数组偏移及终止哨兵、Format 12 的保留字段/精确分组长度/
分组数量预算/Unicode 标量范围进行校验；对应正负向测试和独立 fuzz targets
已纳入。该状态仍属于字体映射子集，不代表 Encoding CMap、ToUnicode、
CIDToGIDMap 或全部 PDF 字体编码链路已经完整支持。


- StandardEncoding。
- WinAnsiEncoding。
- MacRomanEncoding。
- PDFDocEncoding。
- MacExpertEncoding。
- Differences。
- Encoding CMap。
- ToUnicode CMap。
- Identity-H / Identity-V。
- CIDSystemInfo。
- CIDToGIDMap。
- Glyph 名称映射。
- 字符代码、CID、GID、Unicode 的独立映射。
- 缺失 ToUnicode 时的提取策略。
- 复合字符、代理字符和不可映射字符处理。

### 5.3 字体度量与文本布局

- FontMatrix、FontBBox、Widths、W、W2、DW、DW2。
- 字符间距、词间距、水平缩放、行距、基线偏移。
- 字形 advance、垂直书写和垂直度量。
- 文本矩阵、行矩阵和 CTM 合成。
- TJ 数组字距调整。
- 字体替代与字体回退策略。
- 子集字体识别和嵌入字体缓存。
- 字体损坏隔离和安全解析。

### 5.4 复杂文本

- Unicode 双向文本。
- 阿拉伯文连接与 shaping。
- Indic、东南亚文字 shaping。
- CJK 字符集、竖排和标点挤压策略。
- OpenType GSUB/GPOS。
- 组合附加符号。
- Emoji 彩色字体的支持边界。
- 文字提取顺序与视觉顺序分离。

### 5.5 文本提取

- 按内容流顺序提取。
- 按字形位置提取。
- 按行/段落聚合。
- 页面区域过滤。
- 字体与字号信息。
- 字符边界框。
- Unicode 纠错与替代策略。
- 阅读顺序启发式。
- Tagged PDF 结构顺序优先策略。
- 隐藏文字、OCR 文字层和重复文字识别。

---

## 6. 图形与渲染引擎

### 6.1 图形状态

- CTM 与矩阵运算。
- 线宽、线帽、连接、斜接限制。
- 虚线模式。
- 填充和描边规则。
- 裁剪路径与裁剪栈。
- ExtGState。
- 混合模式。
- Alpha 常量。
- AIS、TK、OP、op、OPM。
- 文本渲染模式。
- Soft Mask。
- 过印与 overprint 模拟策略。

### 6.2 路径与矢量绘制

- 直线、三次贝塞尔曲线和闭合路径。
- 非零环绕与奇偶填充。
- 描边扩展、斜接和虚线。
- 曲线平坦化误差控制。
- 裁剪和路径相交。
- 高 DPI 抗锯齿。
- 亚像素精度和边缘一致性。
- 复杂路径的性能预算。

### 6.3 XObject

- Image XObject。
- Form XObject。
- PostScript XObject 的兼容性策略。
- Form Matrix、BBox、Resources。
- Form 引用嵌套和循环保护。
- Group、Transparency Group。
- Image Mask、Soft Mask。
- Matte、Decode、Interpolate。
- Image Alternates 与高分辨率资源选择策略。

### 6.4 图像渲染

- Gray、RGB、CMYK、Indexed、Separation、DeviceN。
- ImageMask。
- Stencil Mask。
- Soft Mask。
- Decode 数组。
- BitsPerComponent。
- Image Interpolate。
- JPX、JBIG2、CCITT、DCT。
- 像素采样、缩放和重采样。
- Alpha 合成。
- 超大图像分块和内存预算。
- 图像方向、色彩配置和透明背景处理。

### 6.5 颜色管理

- DeviceGray、DeviceRGB、DeviceCMYK。
- CalGray、CalRGB、Lab。
- ICCBased。
- Indexed。
- Separation。
- DeviceN。
- Pattern ColorSpace。
- ICC Profile 解析。
- Rendering Intent。
- DefaultGray/DefaultRGB/DefaultCMYK。
- OutputIntent。
- 色域映射。
- 黑点补偿策略。
- 透明度组的色彩空间。
- 设备相关与设备无关输出差异测试。

### 6.6 Pattern 与 Shading

- Tiling Pattern：Colored / Uncolored。
- Pattern Matrix、BBox、XStep、YStep。
- Axial Shading。
- Radial Shading。
- Free-form Gouraud Triangle Mesh。
- Lattice-form Gouraud Triangle Mesh。
- Coons Patch Mesh。
- Tensor-product Patch Mesh。
- Function-based Shading。
- Function 类型 0、2、3、4。
- Function 输入输出范围和采样。
- 网格边界、插值和精度。

### 6.7 透明度与合成

- Alpha 常量和软遮罩。
- Isolated / Knockout Group。
- Blend Mode 全集。
- Soft Mask Group。
- Matte。
- Transparency Group 色彩空间。
- Backdrop 与初始 backdrop。
- 透明度扁平化（可选输出功能）。
- 透明度与剪裁、图案、文本、图像交叉测试。

### 6.8 渲染后端

- 统一 DisplayList。
- CPU 软件栅格器作为规范基准。
- 可选 GPU 后端，不能改变语义基线。
- PNG、JPEG、TIFF 等输出适配器。
- 页面缩略图。
- 指定 DPI、目标尺寸和裁剪区域。
- 旋转、背景色和透明背景。
- 多页并发渲染。
- 瓦片渲染和超大页面。
- 取消、进度、内存预算。
- 像素差异与感知差异评估。

---

## 7. 页面交互与文档高级功能

### 7.1 注释

- Text。
- Link。
- FreeText。
- Line。
- Square、Circle。
- Polygon、PolyLine。
- Highlight、Underline、Squiggly、StrikeOut。
- Stamp。
- Caret。
- Ink。
- Popup。
- FileAttachment。
- Sound、Movie、Screen、3D 的安全支持边界。
- Widget。
- Redact。
- RichMedia 的受限兼容策略。
- 注释外观流 AP。
- 注释状态、回复、作者和日期。
- QuadPoints、Border、BS、C、CA。
- 注释打印、隐藏、不可见和显示标志。
- 注释编辑、扁平化和外观生成。

### 7.2 AcroForm

- 字段树和继承属性。
- Text、Button、Checkbox、Radio、Choice、Signature。
- 字段名称、部分名称和完全限定名称。
- 值 V、默认值 DV、选项 Opt。
- Field Flags。
- Widget Annotation。
- 外观状态 AP/N/R/D。
- NeedAppearances。
- 字段格式化、校验和计算动作。
- XFA 存在检测、保留和不支持诊断。
- 表单填写、扁平化和重新生成外观。
- 字段签名锁定和权限处理。

### 7.3 数字签名

- Signature Dictionary。
- ByteRange 校验。
- Contents 中 CMS/PKCS#7 容器解析。
- Detached Signature。
- RFC 3161 时间戳。
- 证书链验证适配。
- OCSP/CRL 状态适配。
- DocMDP、FieldMDP。
- MDP 权限和增量修改检测。
- PAdES 基础能力与等级路线。
- 签名创建的确定性字节布局。
- 签名后禁止破坏原始字节范围。
- 验证结果分层：数学有效、证书可信、时间可信、文档修改状态。
- 私钥通过外部 KeyProvider/HSM 接口提供，不记录私钥。

### 7.4 加密与权限

- Standard Security Handler。
- RC4 历史文件读取兼容（按安全策略禁用新建）。
- AES-128。
- AES-256。
- PDF 2.0 安全处理器相关规则。
- User Password / Owner Password。
- Permissions。
- EncryptMetadata。
- 字符串和流加解密。
- Crypt Filter。
- 对象级密钥派生。
- 密码错误和权限拒绝。
- 加密文档增量更新。
- 不支持算法的明确拒绝和只读策略。

### 7.5 书签、链接与动作

- Outline 树。
- Named Destinations。
- Explicit Destinations。
- GoTo、GoToR、GoToE。
- URI。
- Named Actions。
- SubmitForm、ResetForm、ImportData。
- JavaScript Action 仅解析和隔离，默认不执行。
- Launch、GoToR 等外部动作默认受策略控制。
- 目标页面和坐标解析。
- 链接矩形和四边形区域。

### 7.6 可选内容与图层

- OCProperties。
- OCG。
- OCMD。
- Usage Application Dictionary。
- 默认配置和用户配置。
- 内容流 BDC/EMC 与 OC 引用。
- 图层显示/隐藏。
- 图层打印和导出策略。
- 图层状态对渲染、文本提取和扁平化的影响。

### 7.7 结构化与无障碍

- MarkInfo。
- StructTreeRoot。
- StructElem。
- ParentTree。
- RoleMap、ClassMap。
- MCID、MCR、OBJR。
- 标题、段落、列表、表格、图、公式、链接等角色。
- Alt、ActualText、Lang、Dir。
- 阅读顺序。
- Artifact 标记。
- Tagged PDF 检查。
- PDF/UA 相关规则验证。
- 结构树修复建议，不自动猜测语义并覆盖原文。

---

## 8. 文档创建、修改和写入

### 8.1 创建 API

- 新建 Document。
- 新建页面和页面树。
- 页面尺寸、方向和页面框。
- 添加文字、路径、图像、表格和链接。
- 字体嵌入和子集化。
- 页面资源管理。
- 内容流生成。
- 元数据、书签和附件。
- 注释和表单创建。
- Tagged PDF 创建路线。
- 输出 PDF 1.7 / 2.0 版本选择。

### 8.2 修改 API

- 修改元数据。
- 添加、删除、重排页面。
- 替换页面内容。
- 修改页面框和旋转。
- 添加/删除注释。
- 填写表单。
- 添加附件。
- 修改书签和链接。
- 页面旋转和裁剪。
- 图片压缩和资源去重。
- 字体子集优化。
- 页面扁平化。
- 对象清理与不可达对象回收。
- 加密/解密（遵循权限和签名限制）。

### 8.3 合并与拆分

- 多文档合并。
- 指定页范围合并。
- 页面拆分。
- 页面重排。
- 页面复制。
- 资源重映射。
- 字体、图片、Form XObject 去重。
- Names Tree、Outlines、AcroForm 冲突处理。
- 目标链接重写。
- Tagged PDF 结构树重建策略。
- 签名失效警告和保留策略。
- 加密文档权限检查。

### 8.4 Writer

- 对象编号分配。
- 对象写入顺序。
- xref table 写入。
- xref stream 写入。
- Trailer 写入。
- Stream Length 计算。
- 文件 ID。
- 完整重写。
- 增量更新。
- Revision 链。
- 线性化 PDF。
- 对象流压缩。
- Flate 压缩策略。
- 确定性输出模式。
- 写入原子性与失败清理。
- 保存后重新打开验证。
- 写入签名预留区和 ByteRange。

---

## 9. 标准配置文件与合规验证

每个配置文件应作为独立规则集，不把基础 PDF 解析能力与配置文件合规混为一谈。

### 9.1 PDF/A

- PDF/A-1a、1b。
- PDF/A-2a、2b、2u。
- PDF/A-3a、3b、3u。
- PDF/A-4、4e、4f（按对应规范版本）。
- 字体嵌入与 Unicode 映射。
- 颜色和 OutputIntent。
- XMP 元数据。
- 禁止特性检查。
- 附件规则。
- 透明度和图层限制。
- 文件标识和版本声明。
- 验证报告及定位信息。

### 9.2 PDF/X

- PDF/X-1a。
- PDF/X-3。
- PDF/X-4。
- 相关修订版本和配置文件。
- OutputIntent、色彩空间、分色和印刷要求。
- TrimBox/BleedBox。
- 字体和透明度规则。
- 印前检查报告。

### 9.3 PDF/UA

- PDF/UA-1。
- PDF/UA-2。
- Tagged PDF 完整性。
- 语言、标题、替代文本。
- 表格结构和列表语义。
- 阅读顺序与标记内容关联。
- Artifact 和装饰内容规则。
- 自动检测与人工检查项区分。

### 9.4 其他标准与扩展

- PDF/E。
- PDF/VT。
- PDF 2.0 配套标准。
- WTPDF 等新配置文件：按规范成熟度独立评估。
- ZUGFeRD / Factur-X 等嵌入式业务标准：作为上层配置和附件解析适配。
- 厂商扩展与行业私有规范单独登记。

### 9.5 验证器

- 规则注册机制。
- 版本与配置文件选择。
- 严重级别：Error、Warning、Info。
- 对象/页面/字节偏移定位。
- 机器可读 JSON 报告。
- HTML/文本报告。
- 可复现验证。
- 修复建议与自动修复分离。
- 验证器自身规则测试和已知合规样本。

---

## 10. 文本、图像和结构化提取

### 10.1 文本

- 全文提取。
- 页面级提取。
- 字符级位置。
- 字体和字号。
- 行、段落和块。
- 阅读顺序。
- 表格区域辅助识别。
- 页眉页脚识别辅助。
- 文本搜索与匹配。
- 正则与区域查询。
- Unicode 规范化选项。

### 10.2 图像

- 页面中嵌入图像提取。
- 原始压缩流提取。
- 解码后像素提取。
- 图像掩码与软掩码。
- 图像尺寸、色彩空间和位深。
- 重复图像去重。
- 页面坐标和变换信息。
- 内联图像提取。

### 10.3 结构化结果

- 页面树和页面信息。
- 文本块、字符框和图像框。
- 路径/矢量元素的可选输出。
- 注释和表单字段。
- 书签和链接。
- 结构树。
- JSON 与可扩展事件接口。

### 10.4 OCR 接口

OCR 不属于 PDF 核心协议解析器。提供独立 OCR Provider 接口：

- 页面图像输入。
- 区域裁剪。
- OCR 文字与置信度。
- 坐标映射。
- OCR 结果作为独立层或可选文字层写回。
- 不覆盖已有文本。
- 外部 OCR 引擎可选，不作为核心强依赖。

---

## 11. 公共 API 设计

### 11.1 打开与解析

```go
doc, err := pdf.OpenFile("input.pdf")
if err != nil {
    return err
}
defer doc.Close()

info := doc.Info()
pages := doc.Pages()
```

建议同时支持：

- Open(io.Reader)
- Open(io.ReaderAt, size)
- OpenFile(path)
- OpenWithOptions(reader, options)
- PasswordProvider
- Strict / Repair 模式
- 限制和诊断回调

### 11.2 渲染

```go
img, err := render.Page(ctx, doc, 0, render.Options{
    DPI: 144,
    Format: render.PNG,
})
```

### 11.3 文本提取

```go
result, err := extract.Text(ctx, doc, extract.Options{
    IncludePositions: true,
    ReadingOrder: true,
})
```

### 11.4 创建与保存

```go
doc := pdf.New()
page := doc.AddPage(pdf.PageSizeA4)
page.DrawText("Hello PDF", 72, 72, textStyle)

err := doc.SaveFile("output.pdf")
```

以上为 API 方向示意，最终签名以 API 设计评审为准。

### 11.5 API 设计要求

- context.Context 用于长耗时操作。
- Options 使用结构体，不使用大量位置参数。
- Reader/Writer 和 ReaderAt/Seeker 按能力组合。
- 错误使用可判断的类型和稳定错误码。
- 零值配置具备安全默认值。
- 文档对象并发访问规则明确。
- 不泄漏内部对象可变指针。
- 所有公共 API 提供示例和行为契约。

---

## 12. CLI 工具规划

统一入口：`go-pdf`，也可提供独立子命令。

- `info`：文档信息、版本、页数、加密和元数据。
- `validate`：PDF 语法和配置文件验证。
- `render`：页面渲染为图片。
- `text`：文本提取。
- `images`：图像提取。
- `merge`：合并。
- `split`：拆分。
- `extract`：按类型提取资源。
- `optimize`：资源去重和压缩。
- `repair`：损坏文件诊断和可选修复。
- `encrypt` / `decrypt`：受控加密操作。
- `form`：表单查看、填写和扁平化。
- `sign` / `verify-signature`：签名和验证。
- `compare`：文档结构和渲染差异比较。
- `benchmark`：基准测试。
- `version`：版本、构建信息和能力清单。

CLI 要求支持 stdin/stdout（适用时）、退出码、JSON 输出、批处理、取消和安全限制。

---

## 13. 安全、稳定性与性能

### 13.1 输入安全

- 文件大小限制。
- 最大对象数量。
- 最大递归深度。
- 最大字典/数组元素数。
- 最大 Stream 解压尺寸。
- 最大压缩比。
- 最大页面数。
- 最大图像像素数。
- 最大字体程序尺寸。
- 最大内容操作符数量。
- 循环引用和循环 Form XObject 检测。
- 超时与 context 取消。
- 外部文件和 URI 默认不访问。
- JavaScript 默认不执行。
- 路径和附件名净化。
- 加密与签名输入严格边界检查。

### 13.2 内存与并发

- 按需解析。
- Stream 零拷贝/分块读取。
- 对象缓存上限。
- 页面级并发。
- 文档级只读并发策略。
- 池化仅在基准证明有收益时使用。
- 大图像瓦片化。
- 避免无界 goroutine。
- 明确 Close 和资源生命周期。

### 13.3 性能目标

性能指标必须通过基准样本建立，不在没有测量前承诺固定倍数。

- 冷启动时间。
- 文件打开延迟。
- 首屏渲染时间。
- 页/秒。
- 像素/秒。
- 文本提取吞吐。
- 峰值内存。
- 单页和多页并发扩展性。
- 超大文件稳定性。
- 不同压缩和字体类型分组统计。

### 13.4 可观测性

- 结构化日志。
- 解析阶段耗时。
- 对象和流统计。
- 页面渲染耗时。
- 解码器耗时。
- 内存峰值。
- 诊断计数。
- 可选 trace hook。
- 不在日志中输出密码、签名私钥或敏感文档内容。

---

## 14. 测试体系与质量门禁

### 14.1 测试分层

1. 单元测试：每个对象、操作符、过滤器和规则。
2. 属性测试：序列化往返、矩阵运算、编码/解码。
3. Fuzz 测试：Lexer、Parser、XRef、Filter、CMap、内容流、图像和字体解析。
4. 集成测试：完整文档读取、提取、修改、保存、重开。
5. 规范测试：按 ISO 条款映射的正向和负向样本。
6. 回归测试：每个历史缺陷保留最小复现文件。
7. 差分测试：与多个成熟 PDF 阅读器/渲染器比较。
8. Golden Test：固定样本和渲染基准图。
9. 安全测试：恶意对象、解压炸弹、超深嵌套、循环引用。
10. 性能测试：固定硬件/环境、固定样本集和历史趋势。

### 14.2 样本库

按许可和来源建立测试样本清单：

- 自制最小 PDF。
- ISO/行业公开测试样本。
- 开源项目公开测试文件。
- PDF 版本分层样本。
- 扫描件、电子文档、印刷文件。
- 多语言、复杂字体和竖排样本。
- 表单、签名、加密、图层、透明度样本。
- 损坏与畸形样本。
- 超大文件和性能样本。

每个样本记录来源、许可、预期能力、测试类型和 SHA-256。不得提交来源不明或有版权风险的文档。

### 14.3 CI 门禁

- gofmt。
- go vet。
- golangci-lint（规则按项目实际配置）。
- go test ./...。
- race detector。
- fuzz smoke tests。
- 最低支持 Go 版本与当前稳定版本构建。
- Linux、Windows、macOS 构建。
- 依赖漏洞检查。
- 许可证扫描。
- API 文档示例编译。
- 覆盖率趋势门禁。
- Golden 渲染差异报告。

### 14.4 发布质量

任何模块不得仅因代码完成就宣布完成。必须同时满足：

- 功能实现。
- 正常输入测试。
- 畸形输入测试。
- 资源限制测试。
- 回归测试。
- API 文档。
- 已知限制。
- 性能基线（适用时）。
- 跨平台构建。

---

## 15. 分阶段实施路线图

以下阶段按依赖顺序推进。每个阶段结束都要提交代码、测试、文档和能力清单。

### Phase 0：项目治理与规范基线

- 初始化 Go module。
- 确定模块边界、包命名和 API 兼容策略。
- 建立 ADR 架构决策记录。
- 建立 PDF 1.7 / 2.0 规范条款清单。
- 建立 coverage.csv 和术语表。
- 建立样本许可政策。
- 建立 CI、lint、测试目录和安全策略。
- 交付：项目骨架、总架构文档、规范追踪模板。

### Phase 1：基础语法与对象模型

- Lexer。
- Parser。
- 原生对象类型。
- 引用和间接对象。
- Dictionary、Array、String、Name。
- Stream 边界。
- Serializer。
- 错误模型和资源预算。
- 交付：能解析和序列化基础 PDF 对象。

### Phase 2：XRef、Trailer 与完整文件打开

- xref table。
- xref stream。
- Trailer。
- Prev 修订链。
- Object Stream。
- Hybrid-reference。
- Catalog 和 Pages 树。
- 严格解析和修复模式。
- 交付：支持主流 PDF 文件结构的只读 Document API。

### Phase 3：Stream Filters

- ASCIIHex、ASCII85。
- Flate、RunLength、LZW。
- Predictor。
- DCT、CCITT。
- JBIG2、JPX。
- Crypt Filter。
- 过滤器链、预算和模糊测试。
- 交付：过滤器能力矩阵和可插拔解码器。

### Phase 4：页面、资源与内容流解释

- 页面继承和页面几何。
- Resource Dictionary。
- 内容流操作符解析。
- 图形状态栈。
- 路径、裁剪、矩阵。
- 文本操作符。
- XObject、Pattern、Shading。
- 交付：完整页面 DisplayList。

### Phase 5：字体与文本

- 字体类型和字体程序解析。
- Encoding/CMap/ToUnicode。
- CID/GID 映射。
- 字体度量。
- 文本布局和复杂文本。
- 字体回退。
- 文本提取与定位。
- 交付：多语言文本解析、提取和绘制。

### Phase 6：基础渲染器

- CPU 栅格器。
- 路径填充和描边。
- 文本绘制。
- 图像绘制。
- 裁剪、矩阵、抗锯齿。
- 页面缩放、旋转和裁剪。
- Golden Test。
- 交付：可用的 PNG 页面渲染器。

### Phase 7：高级图形与色彩

- 全部颜色空间。
- ICC 和 OutputIntent。
- Pattern 与 Shading。
- Transparency Group。
- Blend Mode 和 Soft Mask。
- Image Mask。
- 过印和印刷相关能力。
- 交付：复杂 PDF 高保真渲染能力。

### Phase 8：文档生成与修改

- Document Builder。
- 页面和资源创建。
- 文本、图像、矢量绘制。
- 完整 Writer。
- xref table / xref stream 输出。
- 增量更新。
- 对象清理和资源去重。
- 交付：可独立创建和修改 PDF。

### Phase 9：文档管理能力

- 合并、拆分、重排、复制。
- 元数据和 XMP。
- 书签、链接、Names Tree。
- 附件和 EmbeddedFiles。
- 页面标签、页面框。
- 优化和修复工具。
- 交付：完整文档管理 API。

### Phase 10：注释与表单

- 全部常见注释类型。
- 外观流解析与生成。
- AcroForm 字段树。
- Widget。
- 填写、重置、扁平化。
- XFA 检测和兼容策略。
- 交付：交互式文档处理能力。

### Phase 11：加密与数字签名

- Standard Security Handler。
- AES 系列算法。
- 权限和加解密。
- Signature Dictionary。
- ByteRange。
- CMS 验证。
- 时间戳、证书状态适配。
- 增量签名写入。
- 交付：加密与签名全生命周期能力。

### Phase 12：结构化 PDF 与高级特性

- Tagged PDF。
- Structure Tree。
- Optional Content。
- Actions 安全策略。
- RichMedia/3D 等高级对象的检测、保留和受控支持。
- 阅读顺序和无障碍辅助。
- 交付：高级文档语义和交互能力。

### Phase 13：标准配置文件与验证器

- PDF/A 全系列适用版本。
- PDF/X 相关配置文件。
- PDF/UA 相关配置文件。
- PDF 2.0 规则。
- 规则注册系统。
- 报告、诊断和自动修复边界。
- 交付：规范条款级验证报告。

### Phase 14：CLI、批处理与生态接口

- CLI 子命令。
- JSON 输出。
- 批处理和流式处理。
- 插件/Provider 接口。
- OCR 接口。
- 图像输出适配。
- 可选服务端包装。
- 交付：可供开发者和运维使用的工具链。

### Phase 15：兼容性、性能与安全收敛

- 大型真实文档测试。
- 跨平台测试。
- 差分渲染。
- 解析器 fuzz 长时间运行。
- 安全审计。
- 性能优化。
- 规范矩阵清零或明确例外。
- 发布候选版本。
- 交付：RC、兼容性报告、性能报告和安全报告。

### Phase 16：正式发布与长期维护

- v1.0 API 冻结。
- 规范覆盖声明。
- 支持矩阵。
- 迁移指南。
- 安全响应流程。
- 依赖升级政策。
- PDF 2.0 勘误跟进。
- 新标准和扩展跟进。
- 交付：稳定版及持续兼容性维护机制。

---

## 16. 里程碑与验收标准

| 里程碑 | 可验收结果 |
|---|---|
| M0 架构完成 | 规范矩阵、ADR、CI、目录骨架 |
| M1 可解析 | 基础对象、xref、trailer、页面树 |
| M2 可提取 | 文本、图片、元数据和资源 |
| M3 可渲染 | 基础页面到 PNG |
| M4 高保真渲染 | 字体、透明度、色彩、Pattern、Shading |
| M5 可生成 | 创建、修改、完整写入、增量更新 |
| M6 文档管理 | 合并、拆分、注释、表单、附件 |
| M7 安全能力 | 加密、签名、权限和验证 |
| M8 标准能力 | PDF/A、PDF/X、PDF/UA 规则集 |
| M9 发布候选 | 兼容性、差分、性能、安全报告 |
| M10 v1.0 | 公共 API 稳定、文档齐全、覆盖声明可审计 |

每个里程碑的通过条件：

1. 对应规范条目状态更新。
2. 对应测试全部通过。
3. 关键限制公开。
4. 代码评审完成。
5. 文档和示例同步。
6. 不引入未解释的安全回归。

---

## 17. 建议仓库目录

```
go-pdf/
├── README.md
├── LICENSE
├── go.mod
├── go.sum
├── Makefile
├── .golangci.yml
├── .github/
│   └── workflows/
│       ├── ci.yml
│       ├── fuzz.yml
│       └── release.yml
├── cmd/
│   └── go-pdf/
├── docs/
│   ├── DEVELOPMENT_PLAN.md
│   ├── ARCHITECTURE.md
│   ├── API_DESIGN.md
│   ├── SECURITY.md
│   ├── TESTING.md
│   ├── ROADMAP.md
│   ├── adr/
│   └── spec/
│       ├── coverage.csv
│       ├── pdf-1.7.md
│       ├── pdf-2.0.md
│       ├── filters.md
│       ├── fonts.md
│       ├── rendering.md
│       └── profiles.md
├── pdf.go
├── document.go
├── page.go
├── options.go
├── errors.go
├── render/
├── extract/
├── create/
├── validate/
├── internal/
│   ├── syntax/
│   ├── object/
│   ├── xref/
│   ├── document/
│   ├── content/
│   ├── resource/
│   ├── graphics/
│   ├── text/
│   ├── image/
│   ├── color/
│   ├── render/
│   ├── crypto/
│   ├── signature/
│   ├── forms/
│   ├── annotation/
│   ├── structure/
│   ├── writer/
│   ├── validate/
│   └── security/
├── testdata/
│   ├── minimal/
│   ├── syntax/
│   ├── xref/
│   ├── filters/
│   ├── fonts/
│   ├── rendering/
│   ├── forms/
│   ├── signatures/
│   ├── encrypted/
│   ├── malformed/
│   └── profiles/
├── test/
│   ├── integration/
│   ├── golden/
│   ├── differential/
│   └── fuzz/
└── examples/
    ├── open/
    ├── render/
    ├── extract/
    ├── create/
    └── modify/
```

目录是目标结构，不要求一次性全部创建。按阶段引入，避免空包和过早抽象。

---

## 18. 关键架构决策（初始建议）

### ADR-001：核心引擎使用纯 Go

核心协议、对象模型、内容解释和 CPU 渲染以 Go 实现。CGo 或外部命令仅允许作为可选 Provider，避免核心能力被平台依赖锁定。

### ADR-002：先建立规范对象模型，再实现渲染

不能直接从 PDF 操作符映射到图片。必须先有对象解析、资源解析、图形状态和 DisplayList，才能支持提取、渲染、修改和差分复用。

### ADR-003：严格模式与兼容模式并存

严格模式用于规范验证；兼容模式用于真实世界文件读取。兼容修复必须生成诊断，不能静默吞错。

### ADR-004：CPU 渲染器作为语义基准

GPU 后端只做加速，不拥有独立语义。所有后端共享 DisplayList 和渲染一致性测试。

### ADR-005：读、写、渲染、验证能力独立分级

一个特性可能先支持只读，再支持写入，再支持渲染或验证。能力矩阵必须细化到操作维度。

### ADR-006：安全默认值优先

不执行文档脚本、不访问外部资源、不无限解压、不无限递归；高风险能力通过显式策略启用。

### ADR-007：未知内容优先保留

对不理解但可安全保留的字典项、扩展对象和原始流采用保留/透传策略，避免简单编辑造成数据丢失。

---

## 19. 需要持续维护的项目文档

- DEVELOPMENT_PLAN.md：总开发计划。
- ARCHITECTURE.md：模块依赖和数据流。
- API_DESIGN.md：公共 API 契约。
- SECURITY.md：威胁模型和安全策略。
- TESTING.md：样本库、测试和差分策略。
- ROADMAP.md：阶段、进度和下一步。
- coverage.csv：规范逐条覆盖率。
- adr/：重要架构决策及变更理由。
- COMPATIBILITY.md：阅读器和真实样本兼容性。
- RELEASE_NOTES.md：版本变更和已知限制。

---

## 20. 实施顺序与当前下一步

不要同时启动所有子系统。推荐依赖链：

`治理/规范矩阵 → Lexer/Parser → Object/XRef → Stream Filters → Document/Page → Content Interpreter → Fonts/Text → DisplayList → Renderer → Writer → 高级功能 → 验证器 → 发布`

当前仓库刚初始化，下一步应按以下顺序推进：

1. 建立 `go.mod` 和最小项目骨架。
2. 将本计划拆成可追踪的规范覆盖表。
3. 写清架构、对象模型、错误模型和安全预算。
4. 定义最小 PDF 样本和测试框架。
5. 开始 Phase 1：Lexer、Parser 和对象模型。
6. 每个阶段完成后更新 ROADMAP 与 coverage.csv，不以文档计划代替代码验收。

**最终完成定义：** 对声明支持的 PDF 规范版本和配置文件，所有必需条款均有实现、测试、诊断和文档；所有可选能力均有明确状态；未支持能力不会被误报为支持；解析、渲染、生成、修改、验证和安全能力均有独立可复现的验收证据。


---

## 21. 性能优先与超大 PDF 内存架构（核心强制要求）

本章是全项目架构约束，优先级高于局部实现便利性。任何模块设计、代码评审和性能优化都必须遵守。超大 PDF（文件尺寸、对象数量、页面数量、单页图像尺寸均可能极大）必须在明确资源预算下可预测地运行，不允许因默认行为将整个文件、全部对象、全部解码流或全部页面位图载入内存。

### 21.1 性能设计目标

- 文件大小不应直接决定常驻内存大小；内存主要由工作集、缓存预算和当前操作决定。
- 打开文档应尽可能只读取文件结构和必要索引，不扫描/解码所有页面内容。
- 页面解析、文本提取、图像提取和渲染必须支持按页、按区域或按对象按需执行。
- 对超大 Stream、图像、字体和对象流采用流式或分块处理。
- 并发必须受统一资源调度器限制，不能让 goroutine 数量与页面数或对象数无界增长。
- 允许调用方指定内存预算；默认预算应安全且可配置，并在 API 文档中说明。
- 资源不足时返回可识别错误或按明确策略降级，不能通过 OOM、进程崩溃或静默截断来处理。
- 性能优化不得牺牲协议正确性、安全边界和可验证性。

### 21.2 I/O：禁止默认整文件载入

设计统一随机访问与顺序读取抽象：

- 优先使用 `io.ReaderAt` + 文件大小进行随机访问。
- 支持 `io.ReadSeeker`，必要时提供受限临时文件 spool。
- `io.Reader` 输入若无法随机访问，不得悄悄无限缓存到 RAM；提供显式 spool 策略，支持磁盘临时文件、最大 spool 大小和目录配置。
- 文件打开时仅读取 Header、尾部 xref/trailer 及必要的修订索引。
- xref 和对象读取采用 offset + length 定位，不复制整个文件。
- 对大文件使用固定大小缓冲区和复用缓冲池，缓冲池必须有上限。
- 不得把整个文件 mmap 作为唯一实现；mmap 作为可选优化并考虑 32 位地址空间、文件截断、平台差异和映射页驻留。
- 文件句柄、临时文件和映射生命周期由 Document.Close 统一管理。

验收：打开大型文件时，内存曲线不随文件字节数线性增长；只读取首页时，不应读取/解码所有页面的内容流。

### 21.3 延迟解析与对象缓存

- XRef 首先建立轻量索引；对象按引用首次访问时解析。
- 对象解析缓存采用可配置容量和淘汰策略（如 LRU/clock），区分强引用、弱引用和当前操作 pin。
- 页面树可按需遍历；不因获取页数而解析所有页面资源和内容。
- Stream 字典与原始数据源分离，避免读取对象时自动解码 Stream。
- 缓存对象必须估算实际占用，不能只按对象数量估算。
- 大对象、字体程序和图像像素数据使用独立缓存池和预算。
- 支持缓存淘汰、显式释放页面工作集以及文档关闭时完整释放。
- 避免全局缓存跨文档无限累积。
- 循环引用检测必须低成本且有上限。
- 对象解析过程支持并发 single-flight，避免同一对象被多个 goroutine 重复解析。

验收：打开文档、查询元数据、获取页数不触发全量对象解码；访问单页只加载其依赖对象；缓存达到预算后可淘汰非活动对象。

### 21.4 Stream 过滤器必须具备流式接口

不能将 Filter 接口设计成只接受和返回完整 `[]byte`。统一支持：

- Reader -> Reader 的流式解码接口。
- Writer -> Writer 的流式编码接口。
- 需要回看或随机访问的算法可使用有界内存缓冲或受限临时文件。
- 对 Flate、ASCIIHex、ASCII85、RunLength 等实现增量读取。
- LZW、CCITT、JBIG2、DCT、JPX 等逐个标注其内部内存特征；无法真正流式的解码器必须有输入、输出和像素预算。
- Predictor 按行处理，不缓存整个图像。
- 多层 Filter 链采用管道组合，并正确传播 Close、错误和取消。
- 解码后的长度未知时，必须限制累计输出量。
- 同时限制解压字节数、压缩比、处理时间和嵌套层数。
- 原始流可透传时优先透传，避免无意义解压再压缩。
- 解码失败不能留下半有效对象或泄漏临时资源。

### 21.5 图像：分块解码与分块渲染

- 禁止默认将超大图像完整解码为单块 RGBA。
- 评估并实现 scanline、tile、region decode；编解码格式不支持区域解码时采用有界中间缓存或受控临时文件。
- 依据目标 DPI 和页面变换决定实际采样尺寸，避免先解码原始超高分辨率再缩小。
- 图像绘制支持目标区域裁剪、缩放和分块合成。
- ImageMask、SoftMask、JPX、JBIG2 等额外缓冲单独计入预算。
- 设置最大宽、高、总像素数、每行字节数和解码输出字节数。
- 对畸形尺寸、整数溢出和乘法溢出做检查。
- 可选磁盘缓存，缓存键包含对象身份、修订和解码参数。
- 透明度与色彩转换尽量融合处理，减少中间整图副本。

验收：单张超大图像不会在无预算约束下分配数 GB 内存；低 DPI 渲染不会无必要地产生原始全分辨率位图。

### 21.6 渲染：页面瓦片与工作集

- DisplayList 可分段生成、消费和释放；避免将全书所有页面的绘制命令长期保留。
- 提供 Tile/Region 渲染 API，支持指定页面矩形、DPI 和目标尺寸。
- 对超大页面采用瓦片栅格化，瓦片之间正确处理裁剪、滤镜、透明组和重叠边缘。
- 对需要全局 backdrop 的透明度组，采用有界离屏表面、分层缓存或受控降级策略，并测试瓦片边界一致性。
- 页面位图输出可写入 io.Writer；不强迫调用方持有完整输出图片。
- 页面缓存和瓦片缓存均有独立容量、淘汰和并发预算。
- 不默认并行渲染整份文档；提供最大并发页数、最大并发瓦片数和总像素工作集限制。
- GPU 后端需限制纹理尺寸和显存，超限回退 CPU/瓦片处理。

### 21.7 文本、字体和资源的内存管理

- 字体程序按需加载、解析和缓存；字体缓存按字节预算，而非字体数量。
- CMap、ToUnicode 和字形映射使用紧凑结构，避免每个字符重复分配字符串。
- 文本提取支持事件流/回调或迭代器，允许逐页输出，不强制将整份文档文本拼接为一个大字符串。
- 页面文本块和字符位置可配置保留级别。
- 资源解析采用页面作用域缓存；文档级共享资源去重。
- 对大型结构树、Names Tree、嵌套字典使用迭代遍历或深度限制，避免递归栈增长。
- 大型附件导出到 Writer 或文件，不默认读入内存。
- 搜索索引由调用方显式构建，并提供磁盘持久化选项，不在 Open 时自动构建全文索引。

### 21.8 写入、合并与优化的低内存路径

- Writer 支持流式写出到 io.Writer。
- 大 Stream 可边编码边写入，必要时使用受限临时文件先计算长度或完成布局。
- 增量更新优先追加新对象和 xref，不重写原始文件。
- 完整重写/优化必须提供资源预算和临时磁盘预算。
- 合并文档采用逐页/逐资源迁移，不把所有输入文件的全部解码资源同时驻留内存。
- 资源去重采用哈希和分层索引；大资源哈希流式计算。
- 对象图遍历采用有界队列，避免一次性展开所有可达对象。
- 输出文件支持原子提交；失败时清理临时文件，不破坏原文件。
- 明确增量更新、签名保留和重写导致签名失效之间的关系。

### 21.9 统一资源预算与背压

设计 `ResourceBudget` / `ResourceManager`，至少管理：

- 最大文件输入字节数（可选）。
- 最大对象数量与最大解析对象字节数。
- 最大对象缓存字节数。
- 最大单个 Stream 解码输出和累计解码字节数。
- 最大图像像素数、图像解码内存和中间表面内存。
- 最大字体程序和字体缓存字节数。
- 最大页面 DisplayList 命令数/估算字节数。
- 最大输出字节数。
- 最大临时磁盘占用。
- 最大递归/嵌套深度。
- 最大并发解析、解码、渲染任务数。
- 最大运行时间或 context deadline。

要求：

- 所有预算有默认值、可配置项和禁用/无限值的显式语义。
- 资源申请必须先 reserve，失败时返回结构化 ResourceLimitError。
- 资源释放必须通过 defer/生命周期对象保证。
- 支持取消传播和生产者/消费者背压。
- 对无法精确估算的底层库内存，使用保守估算、硬输入上限和进程级隔离策略。
- 资源预算应按 Document、Operation 和全局进程分层，避免多个文档同时突破总内存预算。
- 诊断中说明触发的预算、当前用量和建议调整方式。

### 21.10 API 设计要求

增加明确的打开与操作选项，概念示意：

```go
type Limits struct {
    MaxObjectCacheBytes   int64
    MaxDecodedStreamBytes int64
    MaxImagePixels        int64
    MaxImageMemoryBytes   int64
    MaxTempDiskBytes      int64
    MaxConcurrentTasks    int
}

type OpenOptions struct {
    Limits       Limits
    Repair       bool
    Strict       bool
    TempDir      string
    SpoolPolicy  SpoolPolicy
}
```

具体字段和默认值必须通过 ADR 与基准测试确定。不能将示例数值直接作为所有环境的固定默认值。

API 还应提供：

- 逐页迭代器，避免 Pages() 必须返回全量页面对象。
- 文本和图像的流式导出。
- Region/Tile 渲染。
- 进度与诊断回调。
- context 取消。
- 显式缓存清理或工作集释放。
- 文档 Close 后所有底层资源确定释放。

### 21.11 超大 PDF 压力测试矩阵

建立独立 `test/large/` 测试集，使用合成文件和许可明确的真实文件，覆盖：

- 文件字节规模：小文件、中型文件、数 GB 级文件（受 CI 资源限制可在专用性能节点执行）。
- 页面数量：数千页、数万页合成文档。
- 对象数量：高对象密度和大量小对象。
- XRef：长 Prev 修订链、xref stream、大型 Object Stream。
- Stream：极大压缩流、高压缩比、损坏流。
- 图像：超高分辨率、多图像页面、重复图像。
- 字体：大型嵌入字体、复杂 CMap、多字体页面。
- 内容流：超长操作符序列、深层 Form XObject。
- 文档结构：大型 Names Tree、Outline、Structure Tree、附件集合。
- 并发：多文档同时打开、多页同时渲染、并发取消。
- 异常：预算耗尽、磁盘满、Reader 错误、文件截断、context 取消。

每个场景记录：

- 输入文件字节数。
- 页面数和对象数。
- 打开耗时。
- 首页面/指定页访问耗时。
- 峰值 RSS 与 Go heap。
- 分配次数和累计分配量。
- GC 次数及暂停。
- 读取字节数、解码字节数。
- 临时磁盘峰值。
- 并发数和吞吐。
- 是否按预算优雅失败。

### 21.12 性能验收门禁

- 打开文档不能默认全量解码所有页面内容。
- 只读取元数据时，不应触发页面图像解码。
- 只渲染单页时，不应将其他页面资源全部加载进内存。
- 内存峰值应由配置的工作集/资源预算控制，而不是随文件总字节数无界增长。
- 所有大规模集合遍历必须有取消和上限。
- 对每个核心路径提供 benchmark 和 pprof 分析基线。
- 每次性能优化必须有前后数据，不接受只凭主观判断。
- CI 运行稳定的小型内存回归测试；大型压力测试在专用 runner 定期运行。
- 性能回归阈值按平台和基线校准，避免噪声导致误报。
- 对不可避免的高内存算法，必须标注触发条件、内存复杂度和预算要求。

### 21.13 性能相关架构决策

- ADR-PERF-001：随机访问优先，禁止默认整文件读入内存。
- ADR-PERF-002：对象按需解析，缓存按字节预算。
- ADR-PERF-003：Filter 使用流式接口，禁止仅提供 []byte 全量接口。
- ADR-PERF-004：图像和渲染支持 Tile/Region。
- ADR-PERF-005：全局资源调度和背压，禁止无界并发。
- ADR-PERF-006：超大输入优先安全失败或磁盘 spool，不允许 OOM 作为正常失败路径。
- ADR-PERF-007：性能基准、内存基准和压力测试属于功能验收的一部分。

**本章验收定义：** 对超大文件，系统能够在明确配置的内存、临时磁盘、并发和时间预算内完成指定操作，或者返回结构化资源限制错误；不得因默认全量载入、无界解码、无界缓存或无界并发而导致内存失控。


---

## 22. 可读、可写、可编辑与修改回写能力（核心产品能力）

本项目不是只读解析器、图片渲染器或 PDF 生成器，而是完整的 PDF 文档处理引擎。必须同时规划读取、创建、编辑、修改、保存、增量更新和往返保真能力。所有读写能力按对象类型、操作类型和 PDF 特性建立覆盖矩阵，不能用“支持写 PDF”笼统代替编辑能力。

### 22.1 产品能力分层

建立以下明确能力层级，并在 API、文档、测试和兼容矩阵中逐项标识：

- Read：解析并读取对象、页面、文本、图像、字体、注释、表单、元数据和结构信息。
- Create：从空白文档创建页面、内容、资源、注释、表单和元数据。
- Edit：修改已有对象、页面内容、资源、文本绘制、图像、注释、表单和文档结构。
- Save：将修改持久化为 PDF，支持增量保存和完整重写。
- RoundTrip：未修改内容尽可能保持原始语义、对象关系和字节/视觉表现；对不能保证的范围明确说明。
- Transform：合并、拆分、抽页、重排、旋转、裁剪、压缩、优化、扁平化、添加水印等文档级操作。

能力矩阵必须细化到具体对象类型与操作，例如“读取注释”“新增注释”“修改注释”“删除注释”“复制注释”，不得仅记录一个总的支持状态。

### 22.2 双层编辑模型：语义编辑与底层对象编辑

提供两个互补层次：

1. 语义级高层 API：以 Document、Page、Text、Image、Annotation、FormField、Outline、Metadata 等概念进行操作，适合常规业务编辑。
2. PDF 对象级低层 API：允许受控访问 indirect object、dictionary、array、stream、reference、trailer 和资源图，支持高级用户实现未封装特性。

两层共享同一文档对象图和事务机制，不允许高层编辑另建一套无法回写到底层对象的影子模型。语义编辑应表达用户意图，而不是假装 PDF 内容流天然具有 Word 一样的段落模型。

### 22.3 文档对象图与修改跟踪

- 建立稳定的对象身份和间接引用管理，区分原始对象、修改对象、新对象和删除对象。
- 记录对象 dirty 状态、依赖关系、修改原因和所属事务。
- 修改对象时采用 copy-on-write，避免修改缓存中的共享对象而污染其他页面或文档。
- 维护反向引用或可重建的依赖索引，修改资源时能定位受影响的页面和 Form XObject。
- 支持对象替换、添加、删除、引用重映射和垃圾对象回收。
- 对共享字体、图像、ExtGState、ColorSpace、Pattern、XObject 等资源采用引用安全的去重与复制策略。
- 修改必须遵守对象生命周期、文档 Close 和资源预算规则。
- 不允许用户直接修改内部缓存对象而绕过 dirty tracking；低层编辑必须通过受控编辑会话或显式 mutation API。

### 22.4 编辑事务、撤销与冲突

- 提供 EditSession/Transaction：Begin、Commit、Rollback。
- 一次编辑中的多项变更应具备原子提交语义；提交失败不应留下半更新对象图。
- 支持批量修改与可选 undo/redo 命令记录；撤销记录按预算限制。
- 支持编辑前后对象快照或变更集导出，便于审计。
- 同一文档并发编辑必须明确锁粒度和冲突策略；默认禁止未协调的并发写事务。
- 读取视图应能明确看到已提交版本或当前事务视图。
- 保存期间若文档仍被修改，应检测版本冲突，禁止静默丢失更新。
- 事务 API 需支持 context 取消和资源预算。

### 22.5 文本编辑能力与边界

PDF 页面通常保存文字绘制指令、字形编码和定位信息，并不天然保存可重排的段落/字符流。因此文本编辑必须区分以下操作：

- 新增文本：选择字体、编码、字形映射、字号、矩阵、颜色、透明度和定位。
- 修改文本外观：颜色、字号、字体、字符间距、基线、变换等，在不破坏内容语义的前提下重写对应绘制指令。
- 替换文本：分析原始文本操作符、字体编码、字形宽度、ToUnicode、文字矩阵和定位；必要时重排或拆分文字片段。
- 删除文本：移除对应文字绘制操作，正确处理共享内容流和文本状态。
- 遮盖/涂黑：必须区分真正删除底层内容的 Redaction 与仅覆盖绘制的视觉遮挡；真正涂黑必须移除或净化被遮盖文本、图像、注释、隐藏层和相关可恢复内容。
- 保留布局：提供严格定位替换与允许重排两种策略；超出原空间时返回溢出/布局诊断，不可静默覆盖相邻内容。
- 对复杂脚本、Ligature、竖排、Type3、CID、缺失字体和未知编码提供能力状态及安全回退。

必须诚实说明：对任意 PDF 的“像 Word 一样自由编辑段落并自动重排”不能作为无条件保证。对于无法可靠语义化的页面，应提供定位文本叠加、局部重建或明确不支持结果，不得伪造成功。

### 22.6 图像、矢量与页面内容编辑

- 图像替换、插入、删除、裁剪、缩放、旋转、透明度和位置变换。
- 复用已有图像资源或新增 Image XObject；支持内联图像的安全转换。
- 路径、描边、填充、裁剪路径、变换矩阵和图形状态修改。
- 页面内容流可解析为操作符序列/DisplayList，并保留原始操作符和未知扩展信息。
- 编辑后可选择最小范围重写内容流，或完整规范化重写。
- Form XObject 支持独立编辑与多处引用影响分析。
- 资源名称冲突时自动分配新名称并更新引用。
- 对透明组、软蒙版、Pattern、Shading、Type3 glyph procedure 等复杂图形结构提供专门测试。
- 对不理解的合法操作符和私有扩展，默认保留原始字节/对象引用；不得因一次无关编辑而丢弃未知内容。

### 22.7 页面和文档结构编辑

支持并测试：新增、删除、复制、抽取、插入、移动和重排页面；页面旋转与 MediaBox/CropBox/BleedBox/TrimBox/ArtBox 修改；页面尺寸调整、裁剪和坐标变换；页眉页脚、水印、背景、页码和叠加/底层内容；页面资源和共享资源的克隆、重映射与引用维护；书签/Outline、Link、Named Destination、Page Label、Metadata、Attachments 管理；Catalog、Page Tree、Names Tree、结构树安全更新；合并和拆分时更新页面引用、注释目标、书签目标、表单字段和资源引用。

### 22.8 注释、表单和交互对象编辑

- Annotation：创建、读取、更新、删除、移动、外观流生成与刷新。
- AcroForm：字段创建、字段树维护、值更新、默认值、只读/必填标志、选项、外观生成、字段扁平化。
- Widget 与字段对象的引用关系必须保持正确。
- 支持按钮、复选框、单选框、文本框、列表框、组合框和签名字段的能力矩阵。
- JavaScript 动作只解析/保留，不默认执行。
- XFA 识别、保留、导出和兼容策略单独说明；不将不完整支持包装成完整编辑能力。
- Optional Content Group 图层状态和配置可读写。
- 编辑注释或表单时同步更新 appearance、资源和页面引用。

### 22.9 保存策略：增量更新与完整重写

提供两种明确保存模式：

**Incremental Save（增量保存）**
- 保留原始文件字节，追加修改/新增对象和新的 xref/trailer。
- 正确维护 Prev 链、对象 generation、xref table/xref stream 和混合引用结构。
- 不修改原始对象字节，未修改内容尽可能保持原样。
- 适用于保留既有签名修订历史、审计和快速保存等场景，但具体签名有效性必须按签名覆盖范围验证。
- 对删除对象使用正确的自由对象/引用更新策略；不能简单截断原文件。

**Full Rewrite（完整重写）**
- 重新分配对象编号或保留编号并规范化输出。
- 重建 xref、trailer、Object Stream（按选项）、资源引用和文件结构。
- 可执行对象去重、垃圾对象清理、压缩和线性化等优化。
- 提供保留未知对象/扩展的保守模式。
- 可能改变字节布局、对象顺序和签名有效性；必须在 API 和报告中明确提示。
- 支持写入 io.Writer、临时文件和原子替换路径。

保存 API 必须让调用者显式选择或清晰理解模式；默认策略由文档状态、签名和安全要求决定，不可静默采用会破坏重要属性的模式。

### 22.10 Round-trip 保真与未知特性兼容

- 建立 untouched round-trip 测试：打开并保存未修改 PDF，比较结构、对象语义、页面渲染和关键元数据。
- 对未修改对象尽可能保留原始字节，避免无关规范化。
- 对未知字典键、私有扩展、未知合法操作符、未支持 Filter 和外部关联对象采取保留/透传/拒绝修改等明确策略。
- 当编辑操作必须重写包含未知结构的对象时，提供风险诊断；安全优先时拒绝破坏性修改。
- 比较不能只依赖字节相等：分别验证语义等价、渲染相似、对象引用完整和元数据保留。
- 建立修改前后页面渲染差异测试，并允许对预期修改区域设置差异范围。
- 对无法保证保真的对象类型在覆盖矩阵标记 Partial/PassThrough/ReadOnly/Unsupported。

### 22.11 加密、权限与数字签名对写回的约束

- 加密文档写回必须正确处理对象加解密、字符串/Stream 加密边界、加密字典和权限标志。
- 未获得有效凭据或不允许修改时，必须返回明确权限错误，不得绕过限制。
- 增量更新与数字签名修订链关系必须明确；任何会改变已签名字节范围的操作都要报告签名影响。
- 签名字段填充、签名后增量更新、DocMDP/FieldMDP 权限和验证状态分别处理。
- Full Rewrite 通常会使既有签名失效，必须在执行前给出明确策略和结果说明。
- 不得声称“保留签名”而未验证 ByteRange、CMS 和修订链。
- Redaction、敏感数据清理和元数据清除必须覆盖可恢复对象、增量历史和附件；仅重写当前页面外观不构成安全擦除。

### 22.12 低内存编辑与回写

编辑能力必须继承第 21 章的内存预算：

- 采用 copy-on-write，仅保留被修改对象和必要依赖的工作集。
- 对大型内容流修改支持流式解析、流式写出或受限临时文件。
- 增量保存只写出变更对象，不将全文件复制到内存。
- 完整重写采用对象图遍历和流式输出，不把所有输出对象拼成单个大缓冲区。
- 大型图片替换/导出采用 Reader/Writer。
- Undo/Redo、变更集和对象快照均受内存/磁盘预算约束。
- 合并数个大 PDF 时按页和资源批次处理，避免所有输入对象图同时完整驻留。
- 临时文件配额、磁盘空间不足和取消必须安全清理并保证源文件不受损。

### 22.13 建议公共 API 形态

以下为方向性接口，最终签名须通过实现和 ADR 确定：

```go
doc, err := pdf.OpenReaderAt(readerAt, size, openOptions)
if err != nil { return err }
defer doc.Close()

edit, err := doc.BeginEdit(ctx)
if err != nil { return err }

page, err := edit.Page(0)
if err != nil { return err }

err = page.AddText(textOptions)
if err != nil { return err }

if err := edit.Commit(); err != nil { return err }

err = doc.Save(ctx, writer, pdf.SaveOptions{
    Mode: pdf.IncrementalSave,
})
```

建议公开能力包括 Open/Create/Close、BeginEdit/Commit/Rollback、Page/PageIterator/InsertPage/DeletePage/MovePage、AddText/ReplaceText/RemoveText、AddImage/ReplaceImage/RemoveImage、Annotation CRUD、表单字段读写、Metadata/PageBox/Rotation 修改、SaveIncremental/SaveFull/WriteTo、ChangeSet/Diagnostics/ValidationReport。所有操作均支持 context、资源预算、错误定位和可选进度回调。示例 API 不是承诺所有 PDF 都支持任意文本编辑。

### 22.14 读写覆盖矩阵与测试

为每类对象和操作维护 Read/Create/Update/Delete/IncrementalSave/FullRewrite/RoundTrip 七列能力矩阵，至少覆盖 Catalog、Trailer、Info、Metadata、Page Tree、Page Dictionary、Page Contents、Font、CMap、Encoding、ToUnicode、Image XObject、Inline Image、Mask、SoftMask、Form XObject、Pattern、Shading、ExtGState、ColorSpace、ICC Profile、Annotation、Appearance、AcroForm、Widget、Outline、Destination、Action、Name Tree、Embedded File、Portfolio、Optional Content、Tagged PDF、Structure Tree、Encryption、Signature、Permissions，以及 PDF/A、PDF/X、PDF/UA 特性。

测试必须包括每种对象新增/读取/修改/删除与保存后重开验证；增量保存和完整重写独立测试；保存前后对象引用图一致性检查；修改一个页面不意外更改其他页面的共享资源；未修改页面视觉回归；字体缺失、复杂编码、透明度和未知扩展降级；加密、权限和签名影响；事务提交、回滚、并发冲突和保存中断；大文件编辑、增量保存、完整重写的内存与临时磁盘压力测试；外部 PDF 阅读器交叉打开与渲染验证。

### 22.15 编辑能力路线图调整

- 基础解析阶段即设计对象身份、原始字节保留和 dirty tracking，不可事后补救。
- 对象模型稳定后尽早实现低层对象编辑和增量保存，验证修改回写闭环。
- 页面/内容流阶段实现页面级编辑、资源重映射和保守保存。
- 文本与图像阶段分别实现新增、替换、删除和定位编辑。
- 注释/表单阶段完成交互对象编辑闭环。
- 后续再实现复杂文本重排、结构树编辑、标准配置文件保持和高级优化。
- 每个阶段均交付“打开 -> 修改 -> 保存 -> 重新打开 -> 验证”的端到端用例。

### 22.16 编辑相关架构决策

- ADR-EDIT-001：语义编辑 API 与底层 PDF 对象编辑 API 双层共存。
- ADR-EDIT-002：对象修改采用 copy-on-write 和显式 dirty tracking。
- ADR-EDIT-003：编辑操作通过事务提交/回滚。
- ADR-EDIT-004：增量保存与完整重写是两条独立、可测试的路径。
- ADR-EDIT-005：未知合法对象和扩展默认保留，破坏性修改需诊断。
- ADR-EDIT-006：文本编辑按可验证能力分级，不承诺任意 PDF 都能像 Word 一样重排。
- ADR-EDIT-007：签名、加密、权限和 Redaction 是写回流程的强制约束。
- ADR-EDIT-008：所有编辑和保存操作受第 21 章资源预算约束。

**本章验收定义：** 不仅能读取和渲染 PDF，还必须建立完整的修改闭环：读取现有文档、按能力范围编辑对象/页面/内容、跟踪变更、选择增量或完整保存、重新打开并验证结果；对不支持或无法保真的内容明确报告，不得静默丢失数据。


---

## 23. SVG 矢量渲染与导出（正式输出后端）

SVG 是与 PNG/JPEG 并列的一等输出格式。不得采用“整页先栅格化，再将位图包进 SVG”的方式冒充矢量导出。必须建立 PDF 图形语义到 SVG 的映射后端，同时支持纯矢量输出与矢量/栅格混合输出。

### 23.1 输出格式与 API
- 支持页面导出为 SVG 1.1，评估 SVG 2 兼容能力并明确声明目标版本。
- 输出到 io.Writer，支持大页面流式序列化；提供字符串/字节便捷 API，但不能作为唯一接口。
- 支持单页、逐页和按区域导出；选项包括页面范围、DPI（仅影响栅格化部分）、裁剪区域、背景、文本/图像/字体策略、精度、压缩和资源内联/外链策略。
- 支持独立 SVG 文件，以及可选资源目录/资源回调模式。
- 正确处理 XML 转义、命名空间和安全校验；主流浏览器及 SVG 查看器兼容性纳入测试。

### 23.2 PDF 图形语义到 SVG 映射
建立独立 SVG Backend，将 DisplayList/图形状态映射为 SVG：
- Path：MoveTo、LineTo、Cubic Bezier、ClosePath。
- Stroke/Fill：线宽、线帽、连接、虚线、填充规则、颜色。
- CTM：矩阵变换、嵌套坐标系。
- Clipping：裁剪路径、非零/奇偶填充规则、嵌套裁剪。
- Text：文字定位、字形轮廓、字体样式、字距、水平/垂直缩放、文本矩阵。
- Images：Image XObject、内联图像、图像掩码和软掩码。
- Forms：Form XObject 嵌套绘制和资源作用域。
- Transparency：透明度、软蒙版、透明组和混合模式；按 SVG 支持能力映射或局部栅格化。
- Color：DeviceGray/RGB/CMYK、CalGray/CalRGB/Lab、ICCBased、Separation、DeviceN 等色彩空间转换。
- Pattern/Shading：Tiling Pattern、Axial/Radial Shading、Function-based shading；可映射时使用 pattern/gradient，不可映射时局部栅格化。
- Optional Content：按指定图层可见性配置输出，不能错误地同时绘制互斥图层。
- Annotation/Widget：按选项决定是否包含外观；明确 SVG 不等同于完整 PDF 交互语义。

### 23.3 文本与字体策略
提供三种文本导出策略：
1. PreserveText：尽量保留 SVG text 元素，适合搜索、复制和可访问性，但依赖目标环境字体和度量一致性。
2. OutlineText：将字形转换为 SVG path，最大程度保持外观，但文本不再天然可编辑/可搜索。
3. HybridText：按字体嵌入许可、字符覆盖和兼容情况选择文本或轮廓，并输出诊断。

正确处理字体编码、CID、CMap、ToUnicode、字形映射、Ligature、竖排、文本矩阵和字符定位。不得假设 Unicode 文本与 glyph 序列一一对应。字体嵌入必须遵循许可和浏览器兼容性；缺失字体、Type3 和无法映射字形需提供回退与诊断。不能默认全部轮廓化而丢失语义，也不能默认依赖系统字体造成布局漂移。

### 23.4 矢量/栅格混合输出
- 以 DisplayList 节点或隔离绘制组为单位决定是否矢量化。
- 对 SVG 无法等价表达的混合模式、透明组、软蒙版、复杂滤镜或解码限制内容，允许局部栅格化。
- 局部栅格化遵循目标 DPI、像素上限和第 21 章资源预算。
- 保持局部位图页面坐标、裁剪边界和透明通道正确。
- 避免单个复杂对象导致整页降级为位图。
- 导出报告标明矢量元素、栅格化区域、触发原因和近似级别。
- 提供 StrictVector 模式：遇到无法忠实矢量表达的内容时返回明确错误或诊断，不静默栅格化。

### 23.5 SVG 资源与结构优化
- 支持 defs/use 复用路径、渐变、裁剪和重复资源，避免重复输出巨大节点树。
- 对共享 Form XObject 和重复图像去重。
- 路径精度与数值格式可配置，兼顾体积和视觉误差。
- 可选优化：删除无用定义、合并安全的相邻路径、缩短数字表示；不得改变绘制顺序、透明度或裁剪语义。
- 支持 Data URI 内联与外部资源引用；默认安全策略避免生成任意外部资源链接。
- 外部资源提供命名、冲突处理和原子写入机制。
- 超大 SVG 使用流式输出；节点数量和输出字节数受资源预算限制。

### 23.6 安全与互操作
- 不默认输出脚本、事件处理器、外部实体、危险链接或不可信 PDF JavaScript。
- PDF URI/Launch/SubmitForm 等动作按显式策略处理，默认禁用或仅作为安全注释信息导出。
- 输出 XML 防止注入和实体扩展风险。
- 外链图像、字体和 CSS 资源默认受限。
- 对滤镜、递归 use、巨大 path、超大尺寸和高复杂度节点设置限制。
- 验证 SVG 结构完整性，支持可选 SVG 后处理/清理。

### 23.7 公共 API 方向
示意接口（最终签名以实现和 ADR 为准）：

```go
err := doc.ExportSVG(ctx, pageIndex, writer, pdf.SVGOptions{
    TextMode:  pdf.SVGTextHybrid,
    ImageMode: pdf.SVGImageEmbed,
    DPI:       144, // 仅用于需要栅格化的部分
})
```

另提供 Page.ExportSVG、逐页 SVG 导出迭代器、导出诊断报告和 StrictVector 模式。SVGOptions 复用统一 Limits/ResourceBudget，不能另起无界内存路径。

### 23.8 SVG 测试与验收
- 建立 PDF -> SVG -> 浏览器/渲染器栅格化的视觉回归链路。
- 覆盖路径、曲线、裁剪、线型、文字、字体、图像、透明度、软蒙版、渐变、Pattern、Shading、Form XObject、旋转和复杂变换。
- 覆盖混合输出和局部栅格化边界，检查拼接缝、裁剪和透明边缘。
- 对比 PDF 参考渲染与 SVG 渲染，使用像素误差、结构断言和人工样本评审。
- 检查文本可搜索性、字体回退、资源完整性和浏览器兼容性。
- 对超大页面、超长路径、大量对象和超大图像测试内存、输出体积和流式写入。
- 对恶意 XML/SVG 结构、外链和危险动作进行安全测试。
- 分别记录矢量保留率、局部栅格化比例、视觉误差、输出字节数、耗时和峰值内存。

### 23.9 SVG 架构决策
- ADR-SVG-001：SVG 是独立矢量输出后端，不是位图容器。
- ADR-SVG-002：默认混合导出，提供 StrictVector 模式。
- ADR-SVG-003：文本提供 PreserveText、OutlineText、HybridText 三种策略。
- ADR-SVG-004：复杂效果按对象/绘制组局部栅格化，不轻易整页降级。
- ADR-SVG-005：SVG 序列化流式化并受统一资源预算、安全策略约束。

**本章验收定义：** PDF 页面可导出为可独立使用的 SVG；基础矢量内容保持为矢量元素，文本策略可配置，复杂内容可按区域受控栅格化，SVG 在目标查看器中正确显示，且大页面导出不会突破资源预算。


---

## 24. 真实世界 PDF 兼容性、诊断与修复引擎

PDF 输入不仅来自规范化生成器，也来自扫描设备、办公软件、浏览器、第三方转换器和历史系统。工程目标不能局限于“正确文件可解析”，必须定义严格解析、兼容解析和受控修复三种行为。

### 24.1 三种处理模式
- **Strict Mode**：按选定 PDF 规范版本执行严格校验；遇到结构或语义错误时返回带对象号、偏移、页面和错误类别的诊断，不猜测修复。
- **Compatibility Mode**：对常见非规范写法采用有边界、可解释的兼容策略；每次容错均记录 Warning/Diagnostic，不能静默吞掉异常。
- **Repair Mode**：在原始输入只读的前提下，扫描并尝试重建可恢复结构，输出修复后的新文档及 RepairReport；不得覆盖原文件。

### 24.2 修复能力范围
- 从文件中扫描间接对象，重建损坏或缺失的 XRef 索引。
- 识别 XRef Table、XRef Stream、混合引用结构和增量修订链异常。
- 检查 Trailer、Root、Info、Encrypt、Prev、Size 等关键条目。
- 检查重复对象号、偏移越界、对象头不一致、孤立对象和无效引用。
- 检查 Stream Length、Filter 链、对象流和解压边界。
- 对页面树、父子关系、资源继承、Catalog 引用提供有限恢复策略。
- 检查损坏的 Name Tree、Outline、Annotation、AcroForm 和 Destination 引用。
- 对无法安全恢复的内容保留原始字节或标记为不可恢复，不凭空构造业务内容。

### 24.3 修复安全边界与报告
- 所有扫描、递归、对象数、解压比、扫描字节和临时文件均受 ResourceBudget 限制。
- 修复过程使用独立输出或事务临时文件；失败时原输入保持不变。
- RepairReport 记录发现的问题、采取的修复、未修复问题、受影响对象、置信等级和兼容性风险。
- 修复前后执行结构验证；可选生成对象级差异和页面渲染差异。
- 不得把“文件可以打开”作为修复成功的唯一标准。
- 加密、签名和权限相关结构不做绕过式修复；遇到签名覆盖范围或加密上下文不确定时必须停止或明确降级。

### 24.4 API 与验收
提供 ParseOptions.Mode、Validate、Diagnose、Repair 等稳定入口；错误统一包含阶段、类别、对象引用、文件偏移和可恢复性。测试语料包含真实软件生成的边缘文件、历史版本文件、截断文件、损坏 XRef、错误 Stream Length、畸形对象流和恶意高解压比样本。验收要求：严格模式可定位错误，兼容模式有诊断，修复模式不破坏原件且能解释每项改动。

### 24.5 架构决策
- ADR-COMPAT-001：严格、兼容、修复三种模式显式区分。
- ADR-COMPAT-002：容错行为必须产生可观测诊断。
- ADR-COMPAT-003：修复永不覆盖原始输入，且受资源预算约束。

## 25. 文档导入导出与格式转换适配体系

go-pdf 的核心职责是 PDF 内核，不将所有办公格式解析器耦合进 PDF 核心。通过独立适配器提供文档转换能力，允许用户只引入所需格式模块。

### 25.1 转换架构
- 定义 DocumentImporter、DocumentExporter、FormatDetector、ConversionOptions、ConversionReport 等接口。
- PDF 核心对象模型与外部格式适配层解耦；适配器可独立版本化、独立依赖。
- 评估 DOCX、XLSX、PPTX、HTML、SVG、PNG/JPEG/TIFF 等输入输出适配器。
- 外部转换程序或服务仅作为可选 Provider，不成为核心运行时的强制依赖。
- 明确每个适配器的纯 Go、CGO、外部二进制、许可证和平台支持情况。

### 25.2 中间模型与保真边界
- 以页面几何、文本片段、图像、矢量、字体、颜色、链接和元数据为共享转换语义。
- 不强求不同格式之间不存在的语义完全互转；每种格式定义能力矩阵和损失说明。
- 转换报告列出不支持元素、字体替换、布局变化、栅格化和近似处理。
- 对复杂办公布局允许适配器使用其专用布局引擎；不得将办公文档布局逻辑硬塞入 PDF Parser。
- SVG 导入应校验脚本、外链、递归引用和资源规模。

### 25.3 转换 API 与质量
支持 Reader/Writer、文件路径和流式转换入口；大文档逐页处理，资源通过统一预算控制。测试覆盖格式检测、字体缺失、表格、复杂布局、矢量图、透明度、分页、超大图片、异常输入和往返转换。验收以明确的保真等级、可解释的损失报告和资源上限为准，不承诺所有格式无损互转。

### 25.4 架构决策
- ADR-CONV-001：格式转换通过可插拔适配器实现。
- ADR-CONV-002：转换保真和损失必须可报告，不宣称普遍无损。
- ADR-CONV-003：外部程序、CGO 和商业/第三方依赖均为显式可选能力。

## 26. OCR、扫描 PDF 与可检索文本层

OCR 是扫描件处理能力，不应成为 PDF 解析核心的强制依赖。通过 Provider 接口接入本地或外部识别引擎。

### 26.1 OCR 能力
- 页面级、区域级和批量 OCR；支持逐页迭代及取消。
- 返回文本、字符/词/行/段落层级边界框、阅读顺序、语言、方向和置信度。
- 支持多语言、混合方向文本、竖排和页面旋转检测；具体语言能力由 Provider 声明。
- 可选图像预处理：方向校正、去倾斜、裁剪、降噪、对比度调整；原始图像默认不被覆盖。
- 支持 OCR 结果导出为 JSON/文本，或生成可搜索 PDF 的隐藏文本层。
- OCR 结果可用于全文搜索、文本定位、复制和辅助可访问性，但必须标识其来源及置信度。

### 26.2 OCR 与 PDF 写回
- 通过页面坐标变换把 OCR 边界框映射到 PDF 用户空间，正确处理 CropBox、Rotate 和页面矩阵。
- 生成隐藏文字层时定义字体、编码、ToUnicode、阅读顺序和文本定位策略。
- 不得将 OCR 识别结果伪装成原生文本；文档元数据或自定义标记应能区分 OCR 层。
- OCR 写回走编辑事务与增量/完整保存路径，并在重新打开后验证文本可提取、可搜索且不影响页面外观。
- Redaction 不得仅删除 OCR 隐藏层而留下图像中的敏感内容。

### 26.3 资源、隐私与验收
OCR Provider 必须声明模型/语言包体积、CPU/GPU/CGO 依赖、线程数和内存需求；页面队列、图像像素、并发数和缓存均受预算限制。测试包括倾斜扫描、多栏、低分辨率、混合语言、旋转页面、表格、噪声、坐标误差和 OCR 写回。验收同时衡量识别质量、定位误差、吞吐、峰值内存和取消响应。

### 26.4 架构决策
- ADR-OCR-001：OCR 为可插拔 Provider，核心不绑定单一引擎。
- ADR-OCR-002：OCR 文本必须可追溯地区分于原生 PDF 文本。
- ADR-OCR-003：OCR 坐标映射与写回必须复用统一页面几何系统。

## 27. HTML 与 Web 文档输出后端

HTML 是面向浏览器阅读、文本交互和 Web 集成的输出后端，与 SVG、PNG、JPEG 共享解析和 DisplayList，但不等同于 SVG 的简单包装。

### 27.1 输出模式
- Semantic HTML：优先输出可选择、可搜索、可访问的文本结构，并关联页面元素。
- Positioned HTML：在页面坐标体系下定位文字、图像和矢量元素，优先保持视觉布局。
- Hybrid HTML：语义文本与定位图形组合；复杂矢量可用 SVG 子树，必要时局部栅格化。
- 支持单页、逐页、页面区域和文档阅读包导出。
- 明确页面分页、缩放、阅读顺序、复制文本和搜索高亮能力。

### 27.2 语义与视觉边界
PDF 的绘制顺序不必然等于自然阅读顺序；Tagged PDF 结构可作为语义依据，但无标签文件需要启发式推断并标记置信度。不得将几何位置推断包装成确定的段落/标题语义。保留文本编码、链接、替代文本和结构信息的来源。

### 27.3 安全与资源
默认移除脚本、事件属性、危险 URL、Launch/SubmitForm 等动作；CSS、字体、图片资源采用安全的内联或受控资源目录策略。防止 HTML 注入、外链跟踪、路径穿越和资源耗尽。输出流、资源数、节点数和图片像素受统一预算约束。

### 27.4 验收与架构决策
测试浏览器视觉回归、文本选择、复制、搜索、阅读顺序、链接安全、字体回退、超大文档和资源加载。ADR-HTML-001：HTML 是独立输出后端；ADR-HTML-002：语义推断必须披露来源和置信度；ADR-HTML-003：输出默认安全且资源受控。

## 28. 色彩管理、印刷与 PDF 标准配置文件

屏幕渲染正确不等于印刷输出正确。建立统一色彩管理层，并把 PDF/A、PDF/X、PDF/UA 等配置文件验证作为独立能力，不将其简化为单一布尔值。

### 28.1 色彩管理
- 统一 DeviceGray、DeviceRGB、DeviceCMYK、CalGray、CalRGB、Lab、ICCBased、Indexed、Separation、DeviceN 等色彩空间模型。
- 管理 ICC Profile 的解析、缓存、嵌入、输出意图和转换。
- 定义 Rendering Intent、Black Point Compensation 和色彩转换策略。
- 正确处理专色、色彩分量、透明度与混合空间。
- 屏幕预览与印刷分色采用明确的目标配置，禁止隐式、不可追踪的颜色转换。
- ICC 数据和转换缓存均受资源预算控制。

### 28.2 印刷输出
- 支持出血框、裁切框、媒体框、成品框和艺术框的检查与设置。
- 提供分色预览/导出能力评估，保留专色名称和分量。
- 定义透明度扁平化策略、过印/陷印信息处理边界和打印输出意图。
- 支持打印参数、页面拼版等功能时，应置于独立 Print 模块，不污染 PDF 基础对象模型。

### 28.3 标准验证
- 为 PDF/A、PDF/X、PDF/UA 及适用版本建立独立规则集和验证报告。
- 分别验证语法结构、字体嵌入、色彩配置、元数据、动作限制、结构树、标记内容和输出意图。
- 验证器必须区分 Error、Warning、Info，并引用对象、页面和规则编号。
- “符合标准”必须由完整规则覆盖和测试证据支持；未实现的规则不得报告为通过。
- 创建/修改操作可提供目标配置文件约束和保存前验证。

### 28.4 验收与架构决策
使用标准测试语料、ICC Profile 样本、专色、透明度、混合色彩空间和印前文件进行验证。ADR-COLOR-001：颜色空间与转换策略统一建模；ADR-COLOR-002：印刷预览和标准验证是独立能力；ADR-COLOR-003：标准符合性报告必须可追溯到规则。

## 29. 数字签名、证书验证与长期可信性

签名能力拆分为签名创建、签名验证、修订历史分析和长期验证，避免把“存在 Signature 字段”误认为签名有效。

### 29.1 能力范围
- 支持常见 PDF 签名容器及 CMS/PKCS#7 相关数据结构。
- 评估并实现 PAdES 适用配置和版本要求。
- 支持签名字段创建、签名占位区、ByteRange 计算和签名后增量更新。
- 验证签名覆盖字节范围、摘要、证书链、签名时间和文档修订状态。
- 支持多签名和多次增量修订分析。
- 评估 TSA 时间戳、OCSP、CRL 和 LTV 验证数据。
- 解析 DocMDP、FieldMDP 和签名权限约束，并在编辑保存前给出影响分析。

### 29.2 安全与密钥边界
- 私钥操作通过 KeyProvider/Signer 接口接入；支持硬件密钥或外部密钥服务的适配，不要求核心导出私钥。
- 禁止日志记录私钥、口令、完整敏感签名材料。
- 明确证书信任根、吊销检查、时间源和离线验证策略。
- 证书链不可信、吊销状态未知、时间戳缺失等情况必须区分报告，不得简单返回有效/无效二值。
- 任何签名后修改都必须重新评估签名覆盖范围和权限，不得声称原签名仍然完整有效。

### 29.3 验收
覆盖有效/无效摘要、篡改字节、ByteRange 异常、多签名、增量修订、证书过期/吊销/未知、时间戳、权限冲突和不同阅读器互操作。ADR-SIGN-001：签名创建与验证分层；ADR-SIGN-002：密钥由外部 Provider 管理；ADR-SIGN-003：签名影响必须纳入编辑事务和保存报告。

## 30. 全文搜索、索引与文本定位

在文本提取之上提供统一搜索接口，支持原生文本和可选 OCR 文本来源。

### 30.1 搜索能力
- 字面查询、大小写选项、Unicode 规范化和可选正则查询。
- 页面范围、矩形区域、方向和文本来源过滤。
- 返回文档页码、文本片段、字符范围、词/行边界框和来源类型。
- 支持搜索命中高亮、跳转定位和区域导出。
- OCR 结果可参与搜索，但结果必须标记 OCR 来源和置信度。
- 提供逐页扫描模式，调用方可随时取消或停止迭代。

### 30.2 可选索引
- 为大型文档提供可选磁盘索引，支持构建、打开、更新和删除。
- 索引与文档版本/修订标识绑定；文档变化后通过 ChangeSet 局部失效或重建。
- 索引格式版本化，校验完整性，并限制索引大小、磁盘占用和构建并发。
- 默认不把整个文档文本永久复制进内存；索引可配置为内存、临时磁盘或持久化目录。
- 明确索引内容可能包含敏感文本，提供加密存储/安全删除的适用边界和访问控制建议。

### 30.3 验收与架构决策
测试 Unicode、连字、复杂脚本、竖排、跨行匹配、重复文本、OCR 低置信度、区域坐标和索引增量更新。ADR-SEARCH-001：搜索统一返回文本来源和几何位置；ADR-SEARCH-002：磁盘索引可选且版本化；ADR-SEARCH-003：索引生命周期绑定文档修订。

## 31. 高级页面元素编辑与编辑器能力边界

在第 22 章语义编辑和对象级编辑基础上，逐步提供编辑器使用的页面元素模型。高级编辑不应被误解为任意 PDF 都具有 Word 式段落语义。

### 31.1 页面元素模型
- 为文本片段、字形、图像、路径、Form XObject、注释和表单外观提供稳定元素标识及边界框。
- 提供按点、矩形、类型、阅读顺序和对象引用查询元素的 API。
- 记录元素来源、所属内容流、资源依赖和可编辑能力等级。
- 对共享资源建立引用关系；编辑一个实例时明确选择修改共享定义还是创建独立副本。

### 31.2 编辑操作
- 选择、移动、缩放、旋转、裁剪、删除和替换页面元素。
- 多元素分组、对齐、层级/绘制顺序调整和图层可见性控制。
- 提供文本新增、局部替换和外观覆盖；复杂重排作为独立高级能力，必须检测字体、编码、布局和阅读顺序风险。
- 提供页面元素差异、撤销/重做和事务预览。
- 对矢量路径编辑保留原始绘制语义或明确标记重建近似。

### 31.3 保真和安全
- 元素边界框属于几何近似时必须标记精度来源。
- 编辑共享 Form、字体、图像或资源字典前执行影响范围分析。
- 视觉覆盖不能冒充安全 Redaction；真正 Redaction 必须移除底层内容、相关资源和可恢复副本，并通过重新解析/文本搜索/对象扫描验证。
- 所有高级编辑仍遵循第 21 章预算和第 22 章事务/保存规则。

### 31.4 验收
覆盖选择坐标、旋转页面、共享资源、剪裁路径、透明度、文本定位、撤销回滚、保存重开和跨阅读器渲染。ADR-EDIT-009：页面元素模型作为高级编辑抽象，不替代原生对象模型；ADR-EDIT-010：高级编辑操作必须声明保真等级和影响范围。

## 32. 插件、Provider 与可选后端体系

核心保持精简、可预测；OCR、外部转换、GPU、特殊编解码和高级字体能力通过稳定接口扩展。

### 32.1 模块分层建议
- Core：PDF 语法、对象模型、页面几何、资源预算、诊断、读写和事务。
- Built-in Backends：CPU DisplayList、PNG/JPEG 输出适配、SVG 后端及基础文本提取。
- Optional Providers：OCR、HTML、GPU、特殊图像编解码、字体增强、外部文档转换、密钥/签名服务。
- Tooling：CLI、验证器、基准测试、样本集和诊断工具。

### 32.2 Provider 契约
- 接口版本化，明确能力声明、资源需求、线程安全、取消语义和错误分类。
- Provider 不得绕过统一 ResourceBudget、日志脱敏和安全策略。
- 定义注册、选择、优先级、能力协商和不可用时的回退行为。
- 核心 API 不因某个可选 Provider 缺失而无法编译或启动。
- 对动态插件加载保持谨慎；优先采用 Go 接口和显式依赖注入，避免不必要的运行时 ABI/插件机制。

### 32.3 依赖与许可证治理
维护依赖清单、许可证清单、SBOM 和版本升级策略；记录纯 Go、CGO、系统库和外部可执行程序依赖。对可选依赖进行构建标签/独立模块评估，避免默认构建引入不必要的重量级依赖。

### 32.4 架构决策
- ADR-PLUGIN-001：核心功能与可选 Provider 分层。
- ADR-PLUGIN-002：优先使用显式 Go 接口，不默认采用动态插件 ABI。
- ADR-PLUGIN-003：所有 Provider 遵循统一预算、取消、诊断和安全契约。

## 33. 跨平台、WASM 与运行时可观测性

### 33.1 平台矩阵
- 将 Linux、Windows、macOS 的 amd64/arm64 纳入 CI；其他架构按实际支持能力声明。
- 明确 32 位系统的地址空间和大文件限制，不作无法兑现的超大文件承诺。
- 评估 WASM/WASI：文件访问、随机读取、线程、临时存储、字体和图像解码能力分别列出限制。
- 纯 Go 核心优先；每个 CGO/系统库依赖必须有原因、替代方案和构建说明。
- 通过 build tags 或可选模块控制非核心平台能力。

### 33.2 可观测性
- 提供结构化日志、错误链、诊断事件和可选进度回调。
- 统计解析对象数、已读取字节、缓存命中/淘汰、解码字节、渲染像素、临时磁盘、并发任务、耗时和峰值资源。
- 指标接口可接入调用方监控系统；核心不强制绑定特定监控产品。
- 日志默认不输出文档正文、口令、私钥、敏感元数据或完整路径。
- 所有长任务支持 context 取消，取消后清理临时资源并保证文件写入原子性或报告部分输出。

### 33.3 质量门禁
- 多平台单元测试、集成测试、race detector、fuzzing、静态分析和依赖漏洞扫描。
- 建立稳定 API/ABI（Go API）兼容性检查和语义化版本策略。
- 维护 SBOM、许可证审查、依赖升级记录和安全响应流程。
- 对解析器、解码器、修复器、SVG/HTML 输出和签名模块进行专项安全测试。
- WASM 以独立构建目标和能力矩阵验收，不因无法支持某些宿主能力而拖累核心发布。

### 33.4 架构决策
- ADR-PLATFORM-001：平台能力按明确矩阵声明。
- ADR-PLATFORM-002：可观测性通过接口接入，不绑定特定供应商。
- ADR-PLATFORM-003：取消、清理、原子输出和敏感信息保护是跨模块要求。

## 34. 统一页面几何与坐标变换系统

坐标系统是渲染、编辑、搜索、高亮、OCR、SVG/HTML 和打印的共同基础，必须在早期实现并由所有模块复用。

### 34.1 坐标空间
明确区分 PDF User Space、页面空间、CropBox/MediaBox 等页面框空间、设备/像素空间、SVG viewport、HTML CSS 像素空间和 OCR 图像空间。所有坐标类型及单位应通过命名类型或明确 API 表达，避免裸 float 混用。

### 34.2 变换链
- 统一处理页面 Rotate、UserUnit、页面框偏移、缩放、DPI、设备像素比和 Y 轴方向。
- 提供正向/逆向矩阵转换、矩形四角变换和边界框重算。
- 明确裁剪、页面可视区域和超出页面边界元素的处理策略。
- 对浮点精度、舍入、奇异矩阵和极端页面尺寸设置边界。
- OCR、鼠标命中测试、搜索高亮和编辑拖动必须复用同一套转换实现。

### 34.3 验收
测试旋转 0/90/180/270 度、非零页面框原点、不同 UserUnit、负坐标、缩放、裁剪、超大页面和正逆变换误差。ADR-GEO-001：坐标空间必须显式区分；ADR-GEO-002：跨模块坐标转换由统一 Geometry 模块负责。

## 35. 统一 DisplayList / Page Scene 中间表示

DisplayList 是 PDF 页面绘制语义与各输出后端之间的共享中间表示，同时为命中测试、局部重绘和部分编辑提供基础。它不能成为全量物化所有页面的内存负担。

### 35.1 表示内容
统一描述路径、描边/填充、文本运行、字形、图像、变换、裁剪、图形状态、透明度、混合模式、色彩空间、Pattern、Shading、Form、可选内容和绘制顺序。保留源对象引用、内容流位置和诊断来源，以支持编辑映射和问题定位。

### 35.2 生产与消费
- DisplayList 按页面、分段或绘制组惰性生成，可迭代消费。
- 后端接口支持 BeginPage、Draw/Consume、EndPage 或等价流式协议；禁止要求所有后端先收集整页全部命令。
- 支持按区域/Tile 查询候选绘制节点，必要时建立受预算约束的空间索引。
- 节点可引用延迟解码资源，不强制把图像像素和字体轮廓提前载入。
- SVG、PNG/JPEG、HTML、打印、命中测试和视觉差异尽可能共享同一语义层。
- 对无法表达的 PDF 特性必须通过能力协商、诊断或受控局部栅格化处理。

### 35.3 编辑映射与生命周期
DisplayList 节点与 PDF 原始对象之间建立可选映射；中间表示不是 PDF 原始内容的替代品。编辑操作仍写入对象模型和内容流，不能只改 DisplayList 后宣称 PDF 已修改。缓存、空间索引和分段生命周期遵循统一资源预算。

### 35.4 验收与架构决策
验证同一页面经不同后端输出的一致性，覆盖绘制顺序、裁剪、透明度、字体、图像、复杂表单和局部区域。测试大页面分段消费、取消、缓存淘汰和后端背压。ADR-DL-001：DisplayList 是共享绘制中间表示；ADR-DL-002：分段惰性生成，不要求整页/整文档常驻内存；ADR-DL-003：中间表示保留到源对象的诊断/编辑映射。

## 36. 统一兼容性、差分测试与发布质量平台

测试平台必须同时验证规范符合性、真实文件兼容性、视觉结果、写回保真、安全边界和资源上限。

### 36.1 测试语料治理
- 建立按 PDF 版本、生成器、功能、损坏类型、加密状态和规模分类的样本集。
- 样本来源和许可证可追踪；敏感或受版权限制的文档不得未经授权进入公开仓库。
- 建立最小可复现样本，失败案例去敏并固定为回归测试。
- 记录样本预期结果、已知限制和参考渲染器/版本。

### 36.2 差分验证
- 与多个主流阅读器或成熟渲染器交叉打开、解析和渲染。
- 页面图像差分采用可配置阈值，并结合结构断言，避免只依赖像素比较。
- PDF -> SVG/HTML -> 浏览器渲染进行视觉与文本语义验证。
- 编辑保存后重新解析，比较对象图、文本、页面框、注释、表单、元数据和页面渲染。
- 对增量保存与完整重写分别验证签名、修订历史、未知对象保留和兼容性。
- 对修复前后输出结构差异和视觉差异报告。

### 36.3 性能、安全与可靠性
- 记录峰值 RSS、Go Heap、GC、分配次数、读取/写入字节、临时磁盘、吞吐和延迟分位数。
- 建立不同规模、页面复杂度、图像尺寸和对象数量的性能基线。
- Fuzz PDF Lexer、Parser、XRef、Filter、字体、图像、对象流、修复器、SVG/HTML 序列化和签名解析。
- 测试恶意递归、解压炸弹、整数溢出、超大尺寸、路径穿越、外链、XML/HTML 注入和资源耗尽。
- 对取消、磁盘满、Writer 失败、进程中断和并发访问进行故障注入。

### 36.4 发布门禁
每次发布必须通过：格式/规范测试、核心回归、跨平台构建、race/fuzz 基线、资源预算测试、依赖/许可证扫描、API 兼容性检查和文档更新。性能回退超过项目设定阈值必须解释并批准；不能以牺牲安全边界换取基准成绩。

### 36.5 架构决策
- ADR-QA-001：真实世界样本与规范样本并重。
- ADR-QA-002：视觉差分、结构断言和资源指标共同构成验收。
- ADR-QA-003：每个修复性 Bug 都尽量沉淀为最小回归样本。
- ADR-QA-004：发布质量门禁覆盖安全、性能、兼容性和 API 稳定性。

## 37. 总体架构分层与模块依赖约束

为避免功能增长后形成循环依赖，明确推荐分层。具体包名可在代码骨架阶段通过 ADR 固化。

### 37.1 推荐逻辑分层
1. **Foundation**：错误模型、上下文、Limits、ResourceBudget、IO 抽象、诊断和基础数值类型。
2. **Syntax**：Lexer、Parser、PDF 原始对象、间接引用、Stream、Filter、XRef、Trailer。
3. **Document Model**：Catalog、Page Tree、资源、字体、图像、注释、表单、书签、元数据、加密与签名对象。
4. **Geometry & Display**：统一坐标、图形状态、DisplayList、字体度量和绘制语义。
5. **Backends**：CPU Raster、SVG、HTML、打印等输出后端。
6. **Operations**：文本/图像提取、搜索、编辑事务、修复、验证、转换协调和 OCR 编排。
7. **Adapters**：可选 OCR、格式转换、特殊编解码、密钥服务和外部 Provider。
8. **Interfaces & Tooling**：稳定公共 API、CLI、示例、测试工具和诊断工具。

### 37.2 依赖方向
底层不得依赖上层；Syntax 不依赖 Renderer；Renderer 通过 Document Model/Display API 消费页面语义；编辑操作通过对象模型提交变更；后端不得直接修改原始 PDF 对象；适配器不得反向污染核心包。跨层能力通过窄接口、值对象和明确生命周期传递。

### 37.3 横切约束
所有长任务接受 context；所有大对象操作接受预算；所有外部输入经过长度、深度、数量和解压限制；所有修改通过事务/变更集；所有容错产生诊断；所有输出定义失败时的原子性和部分结果语义。

## 38. 更新后的分阶段实施路线图与阶段门禁

本路线图用于安排依赖顺序，不代表所有可选能力都必须进入最小核心发布。每阶段必须交付可运行代码、测试、文档和可量化验收结果。

### Phase 0：工程治理与架构基线
- 固化模块分层、包依赖规则、错误模型、日志/诊断规范、API 版本策略和 ADR 流程。
- 建立 CI、多平台构建、静态分析、race、fuzz 基础设施和样本许可证治理。
- 建立性能/内存基准框架及统一 ResourceBudget 接口。
- 阶段门禁：仓库可重复构建，架构约束和质量门禁自动执行。

### Phase 1：PDF 语法、对象模型与随机访问
- 完成 ReaderAt/流式 IO、Lexer、Parser、XRef、Trailer、对象流、Stream Filter。
- 对象身份、原始字节保留、延迟解析、引用图和诊断从第一版建立。
- 建立 Strict/Compatibility 模式的基础行为。
- 阶段门禁：标准样本解析、错误定位、资源预算、fuzz 基线通过。

### Phase 2：文档模型、页面几何与 DisplayList
- 建立 Catalog、Page Tree、字体/图像/资源模型。
- 实现统一坐标系统和分段惰性 DisplayList。
- 建立页面迭代、区域访问和基础文本/图像提取。
- 阶段门禁：坐标变换、页面遍历、共享资源和分段内存测试通过。

### Phase 3：核心渲染后端
- 实现 CPU Raster 基础能力及 PNG/JPEG 输出适配。
- 实现 SVG 矢量后端、文本模式、StrictVector 和局部栅格化。
- 以统一 DisplayList 接入后端，并建立视觉差分。
- 阶段门禁：基础图形、文字、图像和复杂页面样本跨后端验证通过。

### Phase 4：写入、编辑事务与保存闭环
- 实现 PDF 创建、对象级写入、copy-on-write、dirty tracking 和编辑事务。
- 完成页面/文本/图像/注释/表单基础编辑。
- 完成增量保存和完整重写两条路径。
- 阶段门禁：打开 -> 编辑 -> 保存 -> 重开 -> 验证端到端通过；未知对象保留和签名影响有报告。

### Phase 5：兼容性修复、验证与安全能力
- 完善兼容解析和受控 Repair Mode。
- 完善加密、权限、数字签名验证/创建、标准规则验证。
- 建立安全 fuzz、故障注入和恶意文件测试。
- 阶段门禁：修复报告、签名/权限约束、安全资源上限和跨阅读器验证通过。

### Phase 6：搜索、OCR 与 HTML
- 实现统一全文搜索、可选磁盘索引。
- 接入 OCR Provider、扫描 PDF 文字层和 OCR 搜索。
- 实现 HTML 输出及语义/视觉模式。
- 阶段门禁：搜索定位、OCR 坐标、隐藏文字层、HTML 安全与大文档处理通过。

### Phase 7：色彩、印刷与格式转换
- 完善 ICC/CMYK/专色和打印输出。
- 完成 PDF/A、PDF/X、PDF/UA 规则覆盖的分级验证。
- 通过独立适配器接入 DOCX/XLSX/PPTX/HTML/SVG/图像转换。
- 阶段门禁：能力矩阵、保真损失报告、标准测试和印刷样本通过。

### Phase 8：高级编辑、平台扩展与生态
- 增加页面元素选择/变换/分组、高级文本布局能力。
- 评估 GPU、WASM/WASI、更多图像编解码和外部 Provider。
- 完善 CLI、示例、性能调优、兼容性报告和稳定 API。
- 阶段门禁：平台矩阵、API 兼容、依赖许可证、性能与安全发布门禁通过。

### 38.1 路线图执行原则
- 不以章节完成或 API 数量作为交付标准，以可运行实现、测试证据和明确限制作为标准。
- P0 优先保障对象模型、随机访问、预算、坐标、DisplayList、写回闭环和测试平台。
- P1 完成核心渲染、基础编辑、加密/签名基础和兼容性。
- P2 扩展 OCR、搜索、HTML、色彩/印刷和转换适配器。
- P3 再投入高级编辑、GPU、WASM 和生态能力。
- 任一阶段发现底层抽象不满足后续需求时，先通过 ADR 修订设计，再扩展上层功能。

## 39. 跨章节统一验收与不可妥协的工程原则

以下要求适用于所有章节和模块，优先级高于单模块的局部便利：

1. **资源有界**：文件大小、对象数、递归深度、解压后字节、像素、节点、缓存、并发、临时磁盘和输出体积均有可配置上限。
2. **流式优先**：默认随机访问和延迟解析；不能避免的顺序流通过受控 Spool；不要求整份文档或整页资源常驻内存。
3. **失败可解释**：错误包含阶段、类别、位置/对象、资源指标和可恢复性；容错和近似处理必须可观察。
4. **修改可追踪**：所有写操作通过变更集/事务；保存策略明确；失败不破坏原件；保存后可重新解析验证。
5. **未知内容谨慎保留**：无法理解的合法对象尽可能原样保留；需要丢弃或重建时给出明确报告。
6. **安全默认拒绝**：外部动作、脚本、外链、危险 XML/HTML、资源路径和加密权限均采取安全默认策略。
7. **标准声明有证据**：PDF/A、PDF/X、PDF/UA、PAdES 等符合性必须基于规则覆盖和测试，不得仅凭有限样本宣称全面支持。
8. **后端语义一致**：Raster、SVG、HTML 和打印尽可能共享 DisplayList/Geometry；无法等价映射时显式报告或按策略局部降级。
9. **可取消与可恢复**：长任务支持 context 取消，释放临时资源；部分输出、原子提交和恢复语义有文档。
10. **可持续维护**：跨平台 CI、fuzz、差分测试、性能基线、许可证治理、SBOM 和 API 兼容检查进入日常开发。

**总体目标定义：** go-pdf 不只是 PDF Reader、Writer 或 Renderer，而是以纯 Go 核心、统一对象模型和绘制中间表示为基础，具备可控资源消耗、真实世界兼容性、可编辑写回、多后端输出、可插拔扩展和持续验证体系的 PDF 文档处理引擎。


---

## 40. Phase 0 工程骨架落地记录

本节记录仓库中的真实实现状态；状态以代码和自动化测试为准，不因规划章节存在而视为功能已实现。

### 40.1 已提交的工程基础

- Go Module：`github.com/jilieryuyi/go-pdf`，最低 Go 版本声明为 1.22。
- 根包 `pdf`：初始 Document 生命周期、ReaderAt 随机访问源、Open/OpenFile/ReadAt/Close。
- 统一错误：ErrorCode、结构化 Error、错误链和 IsCode。
- 资源预算：Limits 默认值、Budget 并发安全 Reserve/Release/Used。
- 诊断接口：Severity、Diagnostic、DiagnosticSink/DiagnosticFunc。
- 页面几何：Point、Rect、Matrix、正逆变换。
- DisplayList：页级绘制命令骨架和源对象映射字段。
- 自动化：Linux/Windows/macOS 与 Go 1.22/1.23 的测试、格式检查和 go vet 工作流。
- 开发入口：Makefile、README、架构基线和 ADR-0001。

### 40.2 当前明确未实现

- PDF Header、Lexer、Parser、XRef、Trailer、Object Stream 和间接对象解析。
- Catalog、Page Tree、页面读取和资源解析。
- Stream Filter、解密、字体、图像和内容流解释。
- PNG/JPEG/SVG/HTML 实际渲染。
- PDF 创建、对象修改、编辑事务、增量保存和完整重写。
- OCR、搜索、修复、签名和标准验证。

当前 Open/OpenFile 只建立有文件大小上限的随机访问源句柄，不代表 PDF 已完成解析。后续实现解析后，必须调整 Open 的成功条件，使非法或不支持的 PDF 返回结构化错误。

### 40.3 Phase 0 验收清单

- [x] 初始化 Go Module 和根公共包。
- [x] 建立结构化错误与诊断接口。
- [x] 建立基础资源预算接口。
- [x] 建立随机访问源生命周期。
- [x] 建立页面几何和 DisplayList 骨架。
- [x] 建立跨平台 CI、测试和静态检查入口。
- [x] 建立 README、架构说明和首个 ADR。
- [ ] 在 CI 实际运行并确认全矩阵通过。
- [ ] 补充资源预算并发、边界和溢出测试。
- [ ] 增加架构依赖检查与 fuzz 初始目标。

**阶段结论：** Phase 0 的第一批代码骨架已经进入仓库，但在 CI 首次成功运行、边界测试补齐之前，不宣称 Phase 0 全部验收完成。下一步进入 Phase 0 收尾和 Phase 1 Lexer 最小闭环。

---

## 41. Phase 1 第一批落地：PDF Lexer

### 41.1 已提交实现

新增 `internal/syntax/lexer.go`，提供字节级 `Lexer`、`Token`、`TokenKind` 和 `LexerOptions`。当前 Token 类型覆盖：

- PDF 数字（整数/实数）、Name、Literal String、Hex String。
- 数组起止符、字典起止符、普通关键字（包括 true/false/null，后续由 Parser 解释）。
- 原始 Token 字节切片、解码字节、起止偏移。

词法处理覆盖 PDF 空白与注释、Name 的 `#xx` 解码、字面字符串嵌套括号、标准反斜杠转义、最多三位八进制转义、CR/LF 行续接、十六进制字符串空白忽略及奇数半字节补零。单 Token 默认上限为 16 MiB。

新增单元测试和 Fuzz 测试种子，覆盖常见词法结构、转义、非法十六进制、截断字符串和数字语法。

### 41.2 当前边界与未完成项

- Lexer 目前接收内存字节切片，不代表整个 PDF 文件会被一次性读入；ReaderAt 分块/窗口扫描接口仍待实现。
- 普通关键字尚未解释为 PDF 对象；`n n R` 引用识别尚未实现。
- Stream 的二进制数据不能简单按普通 Token 扫描，必须由 Parser 根据字典和 Length/边界规则切换到受控原始字节读取。
- Strict/Compatibility/Repair 的恢复策略、递归深度和数组/字典条目预算将在对象 Parser 中落实。
- 代码已提交并从 GitHub 回读核对；当前环境未能连接 GitHub 进行本地 clone，因此不宣称本地 `go test` 已通过。必须以 Actions 的实际结果作为 CI 证据。

### 41.3 下一批交付

1. PDF 原生对象模型：Null、Boolean、Number、Name、String、Array、Dictionary、Reference。
2. 有界递归 Parser：最大深度、数组长度、字典条目数、字符串/Token 长度。
3. 两整数加 `R` 的间接引用识别，保留字节偏移和错误位置。
4. 严格模式下拒绝重复字典键/非法对象；兼容模式的宽容行为产生诊断，不静默吞错。
5. Parser 单元测试、边界测试和 Fuzz 入口。

**阶段状态：** Lexer 第一批代码已进入仓库；在格式检查、单元测试和 CI 矩阵实际通过前，不将该批标记为验收完成。

---

## 42. Phase 1 第二批落地：PDF 原生对象与 Parser

### 42.1 已提交实现

新增：
- `internal/syntax/object.go`：Null、Boolean、Number、Name、String、Array、Dictionary、Reference 原生对象模型。
- `internal/syntax/parser.go`：递归对象解析器及 `ParseObject` 入口。
- `internal/syntax/parser_test.go`：复合对象、间接引用、重复键、尾随内容、截断容器、深度和集合上限测试。
- `internal/syntax/parser_fuzz_test.go`：对象 Parser Fuzz 入口。

Parser 支持数组、字典、基本类型和 `object-number generation-number R` 引用；支持配置最大递归深度、数组元素数、字典条目数和 Token 大小。Name/String 使用字节语义，Dictionary key 用解码后的 Name 字节映射为 Go string。

### 42.2 当前限制

- Parser 只解析一个 PDF 原生对象，不解析 `n n obj ... endobj` 间接对象封装。
- Stream 需要独立的原始字节读取路径，不能把二进制 Stream 内容交给普通 Lexer。
- Reference 当前只保存对象号和 generation，不负责 XRef 定位或对象解析。
- 重复字典键当前采取明确报错；兼容模式下的重复键策略和诊断尚未接入。
- 当前尚未在本地执行 Go 测试；需要通过后续格式检查和 Actions 验证后再验收。

### 42.3 下一批交付

1. 间接对象封装解析（对象号、generation、obj、对象体、endobj）。
2. 原始对象字节范围与对象身份元数据。
3. Stream 字典后的 stream/EOL/data/endstream 边界识别，长度引用的延迟求值接口。
4. 解析错误统一携带阶段和字节偏移。
5. 再进入传统 XRef 表、Trailer 和 Catalog 读取闭环。

**阶段状态：** 原生对象模型与递归 Parser 已提交；未通过实际 Go 测试与 CI 前不宣称该批验收完成。

---

## 43. Phase 1 第三批落地：间接对象封装

新增 `IndirectObject` 元数据结构和 `ParseIndirectObject`，解析如下结构：

```text
object-number generation obj
  one PDF object
endobj
```

返回对象号、generation、对象体和源切片中的起止偏移。对象号 0（保留的 free object）和超范围 generation 会被拒绝；Stream 对象暂时明确报错并等待专用原始字节路径，避免将二进制流误交给 Lexer。新增间接对象正向和异常封装测试。

**当前 Phase 1 已具备：** Lexer、基础原生对象模型、受限递归 Parser、间接引用值识别、非 Stream 间接对象封装解析。

**当前仍缺少：** Stream 原始数据边界、XRef table/XRef stream、Trailer/Prev 修订链、Object Stream、对象解析器与 Document.ReaderAt 集成，以及真实 PDF 的 Catalog/Page Tree 读取。

### 43.1 Parser 资源预算补充

Parser 增加整棵对象树的 `MaxObjects` 节点预算，默认 2,000,000；每进入一个对象解析节点即计数，超过预算立即失败。该限制与最大递归深度、单数组元素数、单字典条目数和单 Token 字节数共同生效。新增精确预算边界测试。

---

## 44. Phase 1 第四批落地：有界 Stream 原始字节读取

### 44.1 已提交实现

新增 `Stream` 对象，包含原始字典、数据切片和源数据偏移。扩展 `ParserOptions.MaxStreamBytes`，默认 512 MiB。间接对象解析器识别字典后的 `stream` 关键字，要求关键字后紧跟 CR、LF 或 CRLF，然后严格按直接整数 `/Length` 读取数据。

Stream 二进制区域完全绕过普通 Lexer。数据后允许一个 CR/LF/CRLF 语法换行，再校验独立的 `endstream` token，之后继续解析 `endobj`。因此即使 Stream 数据本身包含字面文本 `endstream`，也不会被错误截断。

新增测试覆盖二进制 NUL、内嵌 endstream 字样、CRLF、声明长度错误、间接 Length 暂不支持、越界长度和关键字边界。

### 44.2 明确限制

- 当前只支持直接非负整数 `/Length`；间接 Length 引用需要对象解析器/XRef 解引用能力。
- Stream.Data 是输入缓冲区的只读别名，生命周期不得超过源缓冲区；尚未实现 ReaderAt 窗口读取、Spool 或真正的分块消费。
- 尚未应用 Flate/LZW/ASCIIHex/ASCII85/RunLength/CCITT/DCT 等 Filter，也未实现加密解码。
- Stream 长度默认上限 512 MiB；后续应与 Document Limits/Budget 统一，不应形成两套互不关联的预算。
- 尚未在本地运行仓库完整 Go 测试；需以 CI 实际结果验收。

**当前 Phase 1 已具备：** 字节级 Lexer、原生对象 Parser、间接引用值、非 Stream/Stream 间接对象封装、对象节点和 Stream 字节上限。

**下一批交付：** 修复 PDF Number/Name/字符串边界细节，完善错误位置；设计 ReaderAt 视图和对象解析器接口；随后实现传统 XRef 表及 Trailer，建立从文件偏移读取间接对象的链路。

---

## 45. Phase 1 第五批落地：传统 XRef 表

### 45.1 已提交实现

新增 `internal/syntax/xref.go`，提供 `ParseXRefTable`、`XRefTable`、`XRefEntry`、`XRefEntryKind` 和 `XRefOptions`。解析传统 `xref` 关键字、多个 subsection、对象号范围、entry 的 offset/generation/status（`n` / `f`）及 `trailer` 字典。

Entry 记录对象号、free/in-use 类型、文件偏移和 generation。Trailer 复用原生对象 Parser，`/Root` 等引用会成为 Reference。默认最多接收 2,000,000 个 entry，可由调用方调低。对越界 subsection、无效状态、generation 溢出、重复对象号、截断 entry 和非字典 Trailer 返回错误。新增单元测试和 Fuzz 入口。

### 45.2 当前限制

- 函数输入必须从传统 `xref` section 开始；尚未从 PDF 文件末尾解析 `startxref` 指针。
- 尚未实现 `/Prev` 修订链、增量更新条目合并、XRef Stream 和混合引用流。
- 当前仅建立索引数据结构，尚未通过 XRef entry 从 ReaderAt 随机读取并校验对应间接对象身份。
- 尚未解析 Catalog/Page Tree，尚未把解析链路接入根包 `Document.Open`。
- CI 工作流已有排队记录，但尚无可引用的全矩阵通过结论；当前环境无法连接 GitHub 执行本地 clone/test，因此不宣称测试通过。

### 45.3 下一批交付

1. PDF 文件尾部 `startxref` 定位及 `%%EOF` 处理。
2. 传统 XRef 与 Trailer 的文件级组合器。
3. `/Prev` 修订链解析和新旧 entry 合并策略。
4. 根据 XRef entry 经 ReaderAt 读取对象并核验对象号/generation。
5. Catalog 与 Page Tree 遍历，形成第一个真实 PDF 页面数量读取闭环。

**阶段状态：** 传统 XRef section parser 已提交；未通过实际测试和文件级集成前不标记验收完成。

---

## 46. Phase 1 第六批落地：startxref、文件级 XRef 与 /Prev 修订链

### 46.1 已提交实现

新增 `internal/syntax/xref_file.go`：
- `LocateStartXRef`：从文件尾部有界读取窗口寻找最后的 `startxref`，解析十进制偏移，验证 `%%EOF` 与文件范围。
- `ParseXRefAt`：基于 `io.ReaderAt` 从绝对偏移读取传统 XRef section，默认最大读取 16 MiB。
- `ParseXRefChain`：按 Trailer `/Prev` 从新到旧遍历修订链，检测循环和 revision 数量上限；新条目覆盖旧条目，旧 Trailer 的缺失 key 向新 Trailer 补充。
- 默认尾部窗口 1 MiB，最多 64 个 revision。
- 明确拒绝尚未支持的混合引用 `/XRefStm`。

新增测试覆盖 startxref 定位、文件级读取、增量修订覆盖与继承、/Prev 循环、偏移越界和格式错误。

### 46.2 当前边界

- 当前 `ParseXRefAt` 只支持传统 XRef table，不支持 XRef Stream。
- XRef section 最大读取窗口默认 16 MiB；更大的表可显式调高，但仍然受配置限制。
- 尚未校验 XRef entry 指向的数据是否真的对应相同对象号/generation。
- 尚未实现从 XRef entry 读取间接对象、对象缓存、间接 Length 解引用。
- 尚未把文件级 XRef 连接到 `Document.Open`，也未解析 Catalog/Page Tree。
- 当前 Number 使用 float64 表示，极大整数偏移的精确性仍需在对象模型升级为十进制整数/原始数字 token 时处理。

**下一批交付：** 实现 XRef 对象定位器（ReaderAt + entry identity check），然后接入间接对象解析与对象缓存；之后解析 Trailer Root 指向的 Catalog 和 Page Tree。

### 46.3 文件级组合入口与聚合预算

增加 `ParseXRefFile`，将尾部 startxref 定位和 /Prev 链解析组合成单一文件级 API。修订链另设 `MaxTotalEntries`（默认 2,000,000），防止每个 revision 都在局部 entry 上限内、但合并后总量随 revision 数放大的内存消耗。尾部和 section 的 ReaderAt 短读也显式检查。

---

## 47. Phase 1 第七批落地：XRef 驱动的 ObjectResolver

### 47.1 已提交实现

新增 `internal/syntax/resolver.go`：
- `NewObjectResolver`：绑定 `io.ReaderAt`、文件大小和已合并 XRef 索引；构造时复制 entry map。
- `Resolve(Reference)`：检查 XRef entry 存在、非 free、generation 一致、offset 在文件范围内；按偏移读取对象并解析。
- 对象体内的对象号/generation 必须再次与请求引用一致，防止错误 XRef 偏移静默解析成另一个对象。
- 单对象读取默认上限 16 MiB，缓存默认上限 4096 个对象；均可配置。
- 缓存以 `(object number, generation)` 为键；缓存满后仍可解析但不再增加缓存。
- `CachedObjects` 可观测当前缓存数量。

修改 `parser.go`，增加 `ParseIndirectObjectPrefix`。严格的 `ParseIndirectObject` 行为保持不变，继续拒绝尾随的非空白 token。

新增 resolver 测试：正常解析与缓存、generation 错误、对象体身份不匹配、free/missing entry、读取窗口不足、prefix parser 行为。

### 47.2 当前边界

- 单对象通过一次有界窗口读取，默认 16 MiB；超过上限的对象（尤其大型 Stream）当前会失败，而不是无界读取。
- Stream 仍要求直接整数 `/Length`；间接长度引用还未解引用。
- Resolver 尚未处理压缩对象（Object Stream）和 XRef Stream。
- 缓存对象和其中的 Stream.Data 按只读约定使用。
- 尚未接入顶层 `Document.Open`，也未解引用 Trailer `/Root` 和构建 Catalog/Page Tree。

**下一批交付：** 为 PDF 间接引用建立受控递归解析入口，并实现 Catalog 与 Page Tree 的最小可用遍历；同时处理对象解析预算、循环引用与页面树继承属性。


---

## 48. Phase 1 第八批落地：ObjectResolver 聚合缓存预算与 LRU

### 48.1 已提交实现

- `ResolverOptions` 新增 `MaxCachedBytes`，默认 64 MiB；原有 `MaxCachedObjects` 默认 4096 保留。
- 将对象缓存从“达到对象数量上限后停止缓存”改为 LRU 淘汰，同时受对象数量和估算保留字节数双重约束。
- 缓存命中会更新最近使用顺序；插入新对象前按需淘汰最久未使用的对象。
- 单个对象估算大小超过整个字节预算时，不缓存该对象，但仍正常向调用方返回解析结果。
- 新增 `CachedBytes()` 诊断接口；缓存字节数采用饱和算术估算，包含 Stream.Data 和嵌套对象内容，不宣称等同于 runtime heap 精确值。
- 新增聚合字节预算与超大单对象不缓存测试。

### 48.2 当前边界与风险

- 当前预算限制的是 Resolver 长期保留的缓存对象，不限制调用方主动保留的返回值，也不代表解析过程的瞬时分配上限。
- 每次对象解析仍按 `MaxObjectBytes` 分配读取窗口（默认 16 MiB）；后续应实现渐进式窗口读取，减少小对象解析时的瞬时分配。
- Stream 仍是对象读取窗口中的原始字节切片；大型 Stream 分块读取、间接 `/Length`、Filter 解码预算仍待实现。
- 缓存估算是可解释的工程预算，不是 Go 堆内存精确计量；后续性能阶段需要配合基准测试与 heap profile 校准。

### 48.3 下一批交付

优先实现 Resolver 的渐进式 ReaderAt 读取窗口：从小窗口开始，在对象边界未完整落入窗口时受控扩容，最终严格受 `MaxObjectBytes` 约束；同时确保 Stream 数据和绝对偏移正确。随后再接入受控间接引用解析、Catalog 与 Page Tree。


---

## 49. Phase 1 第九批落地：ObjectResolver 渐进式 ReaderAt 窗口

### 49.1 本批实现

- `ResolverOptions` 新增 `InitialReadBytes`，默认 4 KiB；非正值采用默认值，且不会超过 `MaxObjectBytes`。
- Resolver 不再对每个对象一次性分配默认 16 MiB 缓冲区，而是先读取 4 KiB；解析失败且仍有可读预算时，按 2 倍窗口扩容。
- 每次窗口均从 XRef 指定的对象绝对偏移重新读取；窗口上限同时受单对象预算和文件剩余字节数限制。
- 只有成功解析且对象号/generation 身份校验通过后才进行缓存。
- 保留 Stream 的精确 `/Length` 解析语义；扩容成功后 Stream.Data 仍指向最终读取窗口，DataOffset、IndirectObject.Offset/End 转换为文件绝对偏移。
- 增加 ReaderAt 请求大小测试，验证小对象只请求初始窗口、大对象按 4/8/16 KiB 扩容、配置最大值不被突破，以及跨偏移 Stream 数据不损坏。

### 49.2 当前边界

- 扩容过程中每次尝试都会重新分配更大的窗口；旧窗口可等待 GC 回收，尚未实现复用缓冲区或累计分配预算。
- 这是按对象边界提前停止的有界读取窗口，不是零拷贝，也不是大型 Stream 的分块消费；成功解析 Stream 时完整原始数据仍保存在最终窗口中。
- Parser 当前以普通错误表达部分截断情形，因此 Resolver 在解析失败时采用有界扩容；畸形输入最坏仍可能消耗配置的整个单对象读取预算。
- 尚未在本地执行完整 Go 测试；需要 CI 矩阵实际结果验收。

### 49.3 下一批交付

优先建立带访问预算的间接引用解析上下文：统一对象解析总量、引用深度、循环引用检测和跨对象缓存访问；随后解引用 Trailer Root，建立 Catalog 与 Page Tree 遍历，并处理 MediaBox/CropBox/Rotate 等页面树继承属性。


---

## 50. 渐进读取偏移修正与测试验收修复

- 修正 ObjectResolver 成功解析 Stream 后只转换对象范围、遗漏转换 `Stream.DataOffset` 的问题；现在 Stream 数据偏移也统一为文件绝对偏移。
- 强化偏移边界检查，防止非法数据偏移及平台 int 加法溢出。
- 修正新增测试使用 `fmt.Sprint` 却遗漏 `fmt` import 的编译问题。
- Stream 偏移测试改为直接断言返回的 `DataOffset` 等于文件绝对偏移，避免用人为补偿掩盖实现错误。
- 用户报告的“path 不存在或不是目录”尚未能从 GitHub Actions 日志确认：相关工作流目前仍排队，不能将该环境错误误判为本次代码测试结果。需要获得具体失败步骤/命令及路径才能进一步定点修复。

### 50.1 格式检查补充

- 对新增 ReaderAt 测试辅助结构执行 gofmt 字段对齐，避免格式检查先于功能测试失败。


---

## 51. CI 工作目录诊断与路径错误可观测性

- CI 在执行 Go 工具前新增 Workspace preflight，显式打印当前目录和 `GITHUB_WORKSPACE`，并检查工作区目录及仓库根目录的 `go.mod` 是否存在。
- 所有 shell 步骤显式使用 `github.workspace` 作为工作目录，避免依赖 runner 的隐式当前目录。
- 格式检查改为通过 NUL 分隔的 Git 跟踪文件列表逐个执行 gofmt，兼容含空格的文件路径，避免命令替换拆分文件名。
- 测试与 vet 步骤命名明确，并为每个矩阵任务设置 20 分钟上限。
- 此改动提升路径错误的定位能力；如果失败发生在 checkout 或 runner 启动工作目录之前，仍需查看对应 job 的原始日志，不能仅靠仓库代码修复外部执行环境。


---

## 52. ObjectResolver 并发读取优化

- 缩短 Resolver 缓存互斥锁的持有范围：缓存命中与 LRU 更新仍在锁内，XRef 校验、ReaderAt 读取和对象解析移到锁外执行。
- 不同间接对象可并发读取和解析，避免一个大 Stream 或慢 ReaderAt 阻塞所有其他对象。
- 解析完成后重新检查缓存；若并发请求已先缓存同一引用，则复用缓存中的规范结果，避免重复插入和缓存计数错误。
- XRef 在构造 Resolver 时复制，解析期间只读；ReaderAt 按接口约定支持并发 ReadAt。
- 增加并发 ReaderAt 测试，验证不同对象的底层读取确实发生重叠，并验证缓存对象数。
- 同一引用的并发首次请求仍允许重复解析；后续可按测量结果决定是否增加 per-key singleflight，避免为常见短对象引入额外同步成本。
- 本批仍需 CI / race detector 实际验证；由于当前 GitHub Actions 任务持续 queued，不能宣称测试通过。


---

## 53. Resolver 同一引用并发请求合并

- 为每个正在解析的 `(object number, generation)` 建立短生命周期 in-flight 状态。
- 首个调用负责读取与解析；同一引用的并发调用等待同一个完成信号并复用结果或错误。
- 不同引用仍可并行读取，不重新引入全局 I/O 锁。
- 成功后只执行一次缓存插入；失败时所有等待者收到同一解析错误，flight 状态随即清理，后续调用可重新尝试。
- 新增 12 个并发调用同一引用的测试，检查 ReaderAt 物理读取次数为 1、缓存对象数为 1。
- 需要在 CI 与 race detector 中验证并发同步；目前 GitHub Actions 长期 queued，尚无测试通过证据。


---

## 54. 受控递归间接引用解析

- 新增 `ReferenceResolver`，在现有随机访问 `ObjectResolver` 之上递归展开 PDF 间接引用。
- 遍历 Array、Dictionary 与 Stream 字典；返回新的复合对象，不修改 ObjectResolver 缓存中的对象图。Stream 原始数据切片保持只读共享，避免对大型二进制流进行额外复制。
- 通过当前递归路径集合检测循环引用；同一引用出现在不同分支时允许重复引用并复用底层对象缓存。
- 每次展开调用设置最大引用深度（默认 128）和引用访问次数（默认 100000），避免恶意 PDF 造成无限递归或资源耗尽。
- 新增嵌套/重复引用、循环引用、深度上限、对象访问预算与 nil 输入测试。
- 当前仍不等于完整 Document/Catalog 解析；Stream `/Length` 的间接引用尚未打通，因为解析 Stream 原始边界本身必须先解决长度解引用问题。
- CI 任务持续 queued，尚未获得 go test、race 或 vet 的实际通过结果。


---

## 55. Stream 间接 /Length 支持

- 新增 `ParseIndirectObjectPrefixWithLengthResolver`，允许 Resolver 为 Stream 的 `/Length` 间接引用提供受控解引用回调；直接 Parser API 在没有回调时仍明确拒绝无法解析的间接长度。
- ObjectResolver 通过 XRef 定位长度对象，采用渐进式 ReaderAt 窗口读取，并要求目标对象必须是非负整数标量且不超过单对象字节预算。
- 长度对象采用非递归解析路径，不通过普通 Resolve 进入同一组 in-flight 状态，避免 `/Length` 依赖形成死锁；非数值对象、代数不匹配、无效偏移及超限均拒绝。
- 新增间接长度成功解析及非数值长度拒绝测试，检查 Stream 原始数据与绝对 DataOffset。
- 仍需执行 gofmt、go test、race 与 vet 验证；当前 GitHub Actions 队列未启动，尚无 CI 验收结果。


---

## 56. XRef Stream 基础解析

- ParseXRefAt 根据 startxref 位置自动识别传统 xref 表或间接 /Type /XRef 流。
- 新增 XRef Stream /W、/Index、/Size 解析；支持默认 /Index [0 /Size]、宽度为零的默认字段语义及类型 0/1/2 记录。
- 新增无过滤及单一 /FlateDecode 流解码，解码结果受条目数量与 64 MiB 上限约束；只接受 Predictor 1，其他预测器明确拒绝。
- XRef 条目模型增加压缩对象类型及 Object Stream 编号/索引元数据，为后续 Object Stream 解码做准备。
- XRef Stream 要求直接 /Length；当前尚未实现 PNG/TIFF Predictor、多重 Filter、LZW 等其他过滤器。
- 新增基础记录与 FlateDecode 测试；尚未获得 CI 执行结果，必须在 Go 测试环境验证。


---

## 57. XRef type-2 压缩对象与 Object Stream 基础解析

- ObjectResolver 根据 XRef type-2 条目定位所属 /ObjStm，并解析指定索引处的压缩对象。
- 校验 /Type /ObjStm、/N、/First、对象流头部对象号/偏移对、偏移单调性、成员边界，以及 XRef 声明的对象号与索引一致性。
- 支持无过滤与单一 /FlateDecode；解压输出受默认 64 MiB 上限约束，可通过 ResolverOptions 调整；仅接受 Predictor 1，其他 Filter/预测器明确报错。
- 压缩成员 generation 必须为 0；压缩成员没有独立源文件字节范围，返回的 IndirectObject.Offset/End 为 -1。
- 新增未压缩/Flate 对象流读取、索引错配、非法头部、解压预算和 generation 拒绝测试。
- 当前仍不支持对象流的多重 Filter、PNG/TIFF Predictor、LZW 等过滤器；尚未接入 Document.Open/Catalog/Page Tree。
- GitHub Actions 当前仍在 queued，提交后继续观察 CI；未将未执行的本地测试标记为通过。


---

## 57. XRef type-2 压缩对象与 Object Stream 基础解析

- ObjectResolver 根据 XRef type-2 条目定位所属 /ObjStm，并解析指定索引处的压缩对象。
- 校验 /Type /ObjStm、/N、/First、对象流头部对象号/偏移对、偏移单调性、成员边界，以及 XRef 声明的对象号与索引一致性。
- 支持无过滤与单一 /FlateDecode；解压输出受默认 64 MiB 上限约束，可通过 ResolverOptions 调整；仅接受 Predictor 1，其他 Filter/预测器明确报错。
- 压缩成员 generation 必须为 0；压缩成员没有独立源文件字节范围，返回的 IndirectObject.Offset/End 为 -1。
- 新增未压缩/Flate 对象流读取、索引错配、非法头部、解压预算和 generation 拒绝测试。
- 当前仍不支持对象流的多重 Filter、PNG/TIFF Predictor、LZW 等过滤器；尚未接入 Document.Open/Catalog/Page Tree。
- GitHub Actions 当前仍在 queued，提交后继续观察 CI；未将未执行的本地测试标记为通过。


---

## 58. Hybrid-reference /XRefStm 基础合并

- ParseXRefAt 在读取传统 xref table 后识别 trailer 的 /XRefStm，按绝对文件偏移读取补充 XRef Stream。
- 将补充流中的条目合并到传统表；传统表已有对象号时保留传统条目，补充流填充缺失条目，支持 type-2 压缩对象索引。
- 对 /XRefStm 类型、整数性、文件范围、自指偏移及补充流解析错误进行校验。
- ParseXRefChain 不再把合法 /XRefStm 一律视为不支持。
- 新增 hybrid table + stream 的合并测试，验证 type-2 和 xref stream 自身条目，以及非法偏移拒绝。
- 需要后续对照更多 hybrid-reference 样本验证条目冲突优先级；当前合并策略为仅填补传统表缺失项。


---

## 59. CI 工作目录路径兼容性修正

- 移除 job 级别的默认 working-directory，避免 Runner 在启动 run step 前额外解析绝对工作目录。
- 移除 Bash 脚本中对 Windows 风格 `GITHUB_WORKSPACE` 字符串的 `cd` 和目录存在性检查；由 GitHub Actions 在 checkout 后提供的默认工作目录执行步骤。
- Workspace preflight 直接检查当前目录中的 `go.mod`，并输出 PWD、GITHUB_WORKSPACE 和 Git 仓库根目录，保留诊断信息。
- 该调整消除了 Bash 对 Windows 路径反斜杠的二次解释风险；但由于 GitHub Actions 仍全部 queued，尚不能确认用户报告的 path 错误已消除，需等待 Runner 实际执行日志。


---

## 60. Hybrid XRef supplement recursion hardening and status correction

- `/XRefStm` supplement parsing no longer calls `ParseXRefAt` recursively. The referenced bytes are read using the configured bounded section window and parsed directly with `ParseXRefStream`.
- This enforces the required supplement type at the parser boundary and prevents nested classic XRef tables from creating an attacker-controlled recursive hybrid-section chain.
- Added a regression test rejecting a classic XRef table used as an `/XRefStm` target.
- README capability inventory corrected: indirect stream length and compressed object streams are already implemented in the syntax layer; the public Document.Open path still does not initialize the PDF object model or Catalog/Page Tree.
- GitHub Actions for recent commits are still queued; no runner logs or test conclusions are available. This code and its tests have not been executed in this environment.


---

## 61. Parsed Document entry point, Catalog and Page Tree

- 新增公共 `OpenPDF` 与 `OpenPDFFile`，在保留原 `Open`/`OpenFile` 轻量随机访问语义的同时，提供明确的完整 PDF 结构初始化入口。
- `OpenPDF` 使用有界 XRef 文件解析和 `ObjectResolver`，从 Trailer `/Root` 解引用 Catalog，并校验 `/Type /Catalog` 与 `/Pages`。
- 遍历 Pages 树，按文档顺序生成叶页面索引；检测重复/循环间接引用，限制树深度、节点总数和页面数量，并在遍历中响应 Context 取消。
- 实现 `/MediaBox`、`/CropBox`、`/Rotate` 的祖先继承；CropBox 缺省时回退到 MediaBox；校验页面框坐标、正尺寸及旋转角度。
- 新增 `PageCount`、`Page(index)` 和 `PageInfo` 公共 API；增加最小 PDF 集成样本、文件所有权关闭及未解析文档拒绝访问测试。
- 当前页面模型尚未暴露/解析 Resources、Contents、Annotations、结构树与内容流操作；该阶段也尚未通过本地 Go 测试或 GitHub Actions 验证。


---

## 62. Page resource inheritance and bounded encoded content access

- 页面树遍历增加 `/Resources` 最近祖先继承，并提取 Font、XObject、ColorSpace、ExtGState、Shading、Pattern、Properties 资源名称；资源名称稳定排序。
- `PageInfo` 增加资源名称清单和内容流数量。`Page` 返回资源切片的防御性副本，避免调用方修改内部状态。
- 页面 `/Contents` 支持单个间接 Stream、Stream 引用数组、间接引用的数组对象，以及 Null/缺省内容。
- 新增 `PageContentStreamInfo` 和 `PageContentStream`，逐个暴露编码后原始内容流的长度、Filter 名称和字节副本；原始字节 API 不隐式解码或拼接；后续独立增加了带预算的 DecodePageContentStream。
- 新增测试覆盖资源继承、内容流读取和返回值防御性复制。
- 尚未运行 gofmt、go test、race、vet；GitHub Actions 目前仍需等待 Runner 启动。


---

## 63. Bounded content-stream operator parser

- 新增 `internal/content`，复用 syntax Lexer 将已解码内容流解析为有序 Operator 记录，保留操作符名称、操作数对象和源字节偏移。
- 支持 Number、Name、String、Boolean、Null、嵌套 Array 和 Dictionary 操作数；保留未知操作符，便于后续兼容扩展。
- 设置 Token 字节数、对象嵌套深度、单操作操作数数量和总操作数数量上限；拒绝悬空操作数、重复字典键和结构不完整的对象。
- 遇到 BI 内联图像时明确返回不支持错误，避免把任意二进制图像数据错误地当成普通词法 token。
- parser 核心接收已解码字节；公共 `Document.ParsePageContents` 已组合 Filter 解码、多个 Contents 流连接与操作符解析。图形状态解释和绘制仍未实现；新增单元测试覆盖基本操作、嵌套操作数、边界和拒绝路径。
- 测试仍需由可用 Go 环境执行；GitHub Actions 当前排队未启动。

---

## 64. Bounded PDF stream filter decoding

- 新增 content.Decode 与 content.Filter，按 PDF Filter 声明顺序解码，逐阶段限制输出字节预算。
- 支持 FlateDecode、ASCIIHexDecode、ASCII85Decode 及 Flate 的 TIFF Predictor 2、PNG Predictors 10–15。
- 处理 PDF ASCII85 ~> 与 ASCIIHex > 终止符，拒绝终止符后的非空白垃圾；检查非法数据、截断、超预算与不支持的 Filter。
- 新增 Document.DecodePageContentStream，解析单个流的 Filter/DecodeParms（含多过滤器数组和参数字典），每次仅解码一个页面内容流。
- 新增解码算法、预算、预测器、DecodeParms 映射和端到端页面内容流测试。
- 尚未实现 LZW、RunLength、CCITT、DCT/JPX 图像解码；所有新增测试仍待 Go Runner 实际执行。

---

## 65. Page Contents array decoding

- 新增 Document.DecodePageContents，按页面 Contents 顺序逐条解码内容流，并在流之间插入换行分隔符，避免操作符边界意外粘连。
- 总输出受调用方 maxDecodedBytes 限制；逐流解码，不将所有编码流预先合并为一个大型中间缓冲区。
- 增加整页内容解码和字节预算测试。
- 公共 `ParsePageContents` 已在后续阶段完成集成；图形状态解释与页面渲染仍待实现，测试尚待 CI Runner 执行。

---

## 66. Public page content operation API

- 新增 ContentParseOptions、ContentOperation、ContentValue 与 ContentValueKind，避免公共 API 直接暴露 internal/syntax 类型。
- 新增 Document.ParsePageContents，将页面 Contents 流逐条解码、按顺序拼接，再解析为操作符/操作数记录。
- 支持 Number、Name、String、Boolean、Null、Array、Dictionary 的递归公开表示；Name/String 保留原始字节，不假设 UTF-8。
- 对解码字节、Token 大小、嵌套深度、操作数数量、对象总数和操作总数提供预算。
- 增加端到端公共 API 测试；内联图像仍明确拒绝，尚未接入图形状态和 DisplayList。


## 67. q/Q/cm 图形状态解释

- [x] 新增页面级 `TracePageGraphicsState`，解释 `q`、`Q)、`cm)。
- [x] 输出每个受支持操作后的 CTM、字节偏移和图形状态栈深度。
- [x] 图形状态栈深度独立限额，检查 q/Q 操作数、栈下溢及 cm 六个有限数值操作数。
- [x] 增加线宽、线帽、线连接、虚线、渲染意图、平滑度和描边调整。
- [ ] 接入路径构造和 DisplayList。


## 68. 线条与渲染图形状态

- [x] 解释线宽、线帽、线连接、斜接限制（`w/J/j/M`）。
- [x] 解释虚线数组和相位（`d`），校验数组长度和非零模式。
- [x] 解释渲染意图、平滑度与描边调整（`ri/i/SA`）。
- [x] q/Q 保存和恢复完整图形状态，并复制虚线数组避免状态别名。
- [x] 解析页面 ExtGState 资源并应用 `gs`，覆盖线属性、CA/ca、BM、OP/op/OPM、AIS、TK、RI、FL、SA；未出现的键保留当前状态。
- [x] 对 Soft Mask 字典和非恒等 Transfer Function 明确报不支持，不静默忽略。
- [ ] 实现路径构造、裁剪与绘制。


---

## 69. CI 工作目录路径问题调查

- 工作流使用 `actions/checkout@v4` 默认 checkout 位置，不设置 job 或 step 级 `working-directory`，避免额外路径覆盖。
- Workspace preflight 改为检查 Runner 当前目录（`.`）、根目录 `go.mod` 和 Git 仓库根路径，同时打印 `PWD` 与 `GITHUB_WORKSPACE` 供诊断。
- 目前 GitHub Actions 最近一次有效运行仍在 queued/pending 阶段，尚未生成 job 或步骤日志；因此用户反馈的 `path 不存在或不是目录` 仍未定位到根因，不能标记为已修复。
- GitHub concurrency 每个 group 同时只保留一个 pending run；后续 push 可替换较早的 pending run，即使 `cancel-in-progress: false`。这不是 Go 测试失败证据。



## 70. ExtGState resource resolution and application

- 在页面树构建阶段保留继承后的资源字典（只读内部引用），不再只保留资源名称清单。
- 新增 `Document.PageExtGState`，按页面资源作用域解析命名 ExtGState，并校验资源类别、字典类型、数值范围、枚举值和数组结构。
- `TracePageGraphicsState` 现在解释 `gs`，应用 LW/LC/LJ/ML/D、CA/ca、BM、OP/op/OPM、AIS/TK、RI/FL/SA。
- 记录 ExtGState 实际提供的键；未提供的键不会重置当前状态，符合图形状态增量更新语义。
- 对 Soft Mask 字典和非恒等 Transfer Function 明确报错；复杂透明度组尚未实现，不会伪装成已支持。
- 增加部分键保留、Alpha 范围、线帽、Dash、Blend Mode 和 Soft Mask 拒绝测试。
- DisplayList/渲染后端尚未消费这些状态；路径、裁剪和绘制操作符仍是下一阶段工作。


---

## 71. PDF path construction, painting, and clipping trace

- 新增 `Document.TracePagePaths`，解释 `m/l/c/v/y/h/re` 路径构造操作符。
- 解释 `S/s/f/F/f*/B/B*/b/b*/n` 路径结束与绘制语义，记录描边、填充、非零/奇偶规则。
- 解释 `W/W*` 裁剪请求，并将其附着到随后结束当前路径的绘制记录；当前仅记录裁剪语义，不执行几何布尔裁剪。
- 路径坐标在构造时应用当前 CTM；q/Q/cm 状态由独立有界栈跟踪。
- 覆盖贝塞尔 c/v/y 控制点、矩形、CTM、闭合、填充描边、裁剪、错误操作数、未绘制路径和图形状态栈限制。
- 边界：尚无曲线扁平化、描边扩展、裁剪区域求交、DisplayList 绘制命令生成或栅格/SVG 后端消费。


## CI runner diagnosis and concurrency correction

- 最近多次 push 触发的 Actions run 在 job 尚处于 queued 时被后续提交取消；这与 Go 测试失败不同，不能据此判定为路径错误。
- 原工作流设置 `concurrency.cancel-in-progress: true`，连续提交会取消同一分支正在排队/执行的验证。本轮改为 `false`，保留验证队列，避免最新提交不断取消前一轮。
- Workspace preflight 仍检查 `GITHUB_WORKSPACE`、根目录 `go.mod` 和 Git 仓库根路径；必须取得真实 job 日志后才能进一步归因用户反馈的 `path 不存在或不是目录`。


## 72. Adaptive curve flattening and display-list path bridge

- geometry 新增 `FlattenCubic`，使用 De Casteljau 自适应细分，按页面空间误差控制折线近似。
- 细分深度固定上限，输出线段数量可配置；非法容差、非有限坐标和超预算均返回错误。
- `PathPaint.Flatten` 将语义路径转换为多个独立折线子路径，保留显式闭合，并对填充/裁剪路径应用 PDF 隐式闭合规则。
- display.Command 新增 Path 负载；`Document.BuildPageDisplayList` 将页面路径转换为带有轮廓、填充规则、描边/填充/裁剪语义及中心线包围盒的后端中立命令。
- 测试覆盖曲线细分顺序、线段预算、无效输入、轮廓边界、隐式闭合、显示列表语义和包围盒。
- 边界：包围盒尚未包含描边扩展；裁剪仅保留语义，不计算区域求交；尚未生成 SVG path data 或 PNG 像素。


## 73. CI workspace preflight refinement and geometry hardening

- Workspace preflight 不再将 `GITHUB_WORKSPACE` 作为文件操作的唯一路径输入，改为验证 Runner 当前目录及根目录 `go.mod`，同时保留环境变量供日志对照。
- 贝塞尔扁平化的平坦度判断改为控制点到有限线段的距离，避免共线但存在回退的曲线被错误折叠成单一直线。
- 细分预算检查采用无乘法溢出的剩余预算比较；包围盒纳入贝塞尔控制点凸包，避免仅按离散折线端点低估曲线范围。
- 最新 CI 仍未提供可读取的 Job 日志，工作目录反馈仍需真实 Runner 执行结果确认。


## 74. Polygon fill semantics and CI queue reduction

- geometry 新增 `FillRuleNonZero`、`FillRuleEvenOdd` 与 `ContainsPath`，对多个隐式闭合轮廓计算非零环绕或奇偶填充。
- 边界点按 inside 处理；拒绝非有限坐标和未知规则。
- `display.Path` 新增 `ContainsFillPoint` 与 `ContainsClipPoint`，便于后续渲染器进行像素/采样点覆盖测试。注意这里只评估单个路径，不代表已经完成多个裁剪区域的交集。
- 新增 geometry 与 display 测试，覆盖同向/反向内环、洞、边界、隐式闭合和无效坐标。
- CI Go 版本矩阵缩减为单一 Go 1.23 验证，减少当前 Runner 排队负载；不再通过每次 push 触发两个并行 Go 版本任务。
- 最新可见 Actions 状态表明 Runner 队列中积压大量 queued 运行，当前运行没有 job 日志；因此路径错误仍不能归因于 Go 测试阶段。


## 75. Bounded clipping-state intersection

- 新增 `display.ClipStack`，按顺序保存裁剪路径快照，并通过逐路径包含判断实现连续裁剪区域交集。
- 新增 `Save`/`Restore`，用于模拟 PDF 图形状态保存/恢复时的裁剪深度回退。
- 限制活动裁剪深度与保存深度；空栈表示初始无限制裁剪区域。
- 推入时深拷贝轮廓点，避免上游修改 Path 后污染已建立的裁剪状态。
- 该实现是点查询层的交集语义，不生成多边形布尔运算结果，也不生成位图裁剪蒙版。
- 新增测试覆盖连续交集、状态保存恢复、快照隔离、深度上限和无效输入。


## 76. CI pending-run cancellation and clip input validation

- 移除 CI concurrency group。GitHub 对每个 concurrency group 只保留一个 pending run，新 push 会替换旧 pending run；当前持续提交模式下，这会让验证任务长期得不到执行机会。
- 保留 push、pull_request 和 workflow_dispatch 触发方式；保留 checkout 后的 workspace/go.mod preflight。
- 修复 `ClipStack.ContainsPoint`：即使裁剪栈为空（无限制区域），NaN/Inf 查询点也必须拒绝，不能被错误视为有效覆盖。
- 新增非有限查询点测试。


## 77. Cumulative path clipping

- `W`/`W*` 裁剪区域按交集累积，并附着到后续路径的语义记录。
- `q` 保存、`Q` 恢复活动裁剪状态，历史快照与后续路径构造隔离。
- DisplayList 使用统一 flatten 容差和段数预算携带活动裁剪轮廓。
- 增加活动裁剪点查询；暂不宣称已实现多边形布尔裁剪或像素遮罩。


## 78. Stroke state and conservative bounds

- 路径解释器识别 `w/J/j/M/d`，校验线宽、线帽、线连接、斜接限制和虚线数组。
- 描边图形状态随 `q/Q` 保存恢复，虚线数组深拷贝；线宽、虚线长度和相位在绘制时按当前 CTM 的最大奇异值转换为页面空间。
- DisplayList 保留描边样式，并按半线宽及斜接限制保守扩张包围盒。
- 当前交付的是描边状态与保守 bounds，不是完整描边轮廓三角化或栅格化。


## 79. Compile regression cleanup: Document import and Object Stream fixture

- Remove the unused `context` import from `document.go`; cancellation remains handled through `OpenOptions.Context` in the existing implementation, without requiring a package-level import in this file.
- Pass the conditional `/Filter /FlateDecode` fragment to the Object Stream test fixture's `fmt.Sprintf` call. This fixes the unused local and ensures compressed fixtures actually declare their Flate filter.
- Regression reported by the full-package compiler; repository CI must confirm the complete suite after these fixes.


## 80. Document random-access boundary regression coverage

- Added a regression test for negative and beyond-source offsets, asserting the stable `ErrInvalidInput` classification.
- Added coverage for a zero-length read at the exact end of the source, preserving the `io.ReaderAt` contract.
- Reformatted `document.go` to make lifecycle locking, ownership, and EOF handling auditable; behavior is otherwise unchanged.
- Full-suite CI remains queued on the current GitHub runner and must be observed before claiming test success.


## 81. XRef stream, content budget, and nested clip regression fixes

- Corrected the XRef stream test fixture so the first free entry's generation bytes align with `/W [1 4 2]`; parser field decoding was not the source of the reported offset.
- Increased the page graphics-state trace test's aggregate decoded-byte allowance to cover both content streams. The production decoder's strict budget enforcement remains unchanged.
- Adjusted cumulative clip trace snapshots: the first clip establishes the baseline; each later clip path is recorded against the prior active clip and becomes active for subsequent paths. The clip stack remains saved/restored by `q`/`Q`.
- The reported failures are addressed in source/tests, but the complete 9-failure report must be rerun; no local full-suite execution is claimed.


## 82. Follow-up fixes from the expanded regression report

- `Document.ReadAt` now returns `(0, nil)` for a zero-length buffer after validating the offset and document lifecycle, without delegating to the underlying reader. This matches the `io.ReaderAt` zero-length contract at EOF.
- Refactored path trace snapshots so the first clip is included in its own baseline snapshot, subsequent clip paths are captured against the prior active intersection, and the new clip is appended only after the current path record is emitted.
- Improved the nested clip test's failure diagnostics to identify whether the initial clip snapshot or nested clip snapshot lost the outer clip.
- Confirmed the multi-stream page-content regression test uses an aggregate 256-byte budget. The 64-byte single-stream decode remains a separate test and is intentionally not reused for the full two-stream page.
- The latest CI run is queued; no full-suite success is claimed until the runner executes.


## 83. Correct malformed-stream and xref-stream regression fixtures

- Corrected the XRef stream test's first 7-byte record for `/W [1 4 2]`: type 0, next-free-object field 0, generation 65535. The previous byte sequence shifted the final byte of the first record into the next field, so the test was testing a malformed fixture rather than a parser defect.
- Corrected the stream-boundary negative fixture. A stream with declared `/Length 3`, payload `abc`, and the required EOL before `endstream` is valid PDF syntax; the old test incorrectly expected rejection. The replacement fixture uses a non-EOL byte immediately after the declared payload, which must be rejected.
- Re-verified that `Document.ReadAt` on the current main branch already returns `(0, nil)` for an empty buffer at EOF after validating document state and offset. The reported EOF result therefore came from a test run against a revision without that fix; verify the tested commit SHA against the current branch before attributing it to current source.


## 84. Progressive object reads may extend beyond declared EOF

- Removed the file-size clamp from the resolver's progressive ReaderAt window. Window sizes now follow the configured sequence (for example 4 KiB, 8 KiB, 16 KiB) while remaining bounded by `MaxObjectBytes`.
- A ReaderAt request may extend beyond the declared source EOF. A conforming ReaderAt returns the available bytes and `io.EOF`; the resolver first attempts to parse those returned bytes, allowing a complete final object to succeed without an unnecessary short-window retry.
- If parsing still needs bytes and the read ended at EOF, resolution fails with the parser error. The maximum object read budget remains enforced.
- Confirmed current main contains the corrected malformed-stream fixture (`abcX` after the declared payload) and the correctly aligned 7-byte XRef records. Reports still showing the old fixtures are from a revision preceding commits `d8d25c9` and `784a60a`.


## 85. Reference traversal fixtures preserve PDF token boundaries

- Updated the shared reference-resolver test fixture builder to insert a line break between independently-authored indirect objects when concatenating them into one ReaderAt source.
- Without a delimiter, the final `endobj` keyword of one fixture and the next object's number can merge into a single lexer keyword (for example, `endobj2`), causing object parsing to fail before cycle/depth/object-budget traversal is exercised.
- The fixture now represents a valid concatenated PDF object sequence, so cycle and traversal-budget tests validate the reference resolver rather than malformed lexical input.
- Reconfirmed that the current main progressive object reader requests its configured doubling windows without clamping them to the remaining file length. A report showing a final request of 12305 bytes is therefore not from this implementation revision.


## 86. Parser composite-array regression assertion

- Corrected `TestParsePrimitiveAndCompositeObjects` to compare the parsed `Kids` value against the public internal syntax type `Array`, rather than the distinct unnamed slice type `[]Object`.
- The parser already returned the expected two `Reference` values; `reflect.DeepEqual` correctly treated `syntax.Array` and `[]syntax.Object` as different types. This was a test expectation defect, not a reference-tokenization or object-decoding defect.
- No production parser behavior or public API was changed. Full test execution is still required to verify the branch after the correction.


## 87. Make indirect-reference parser regression diagnostics explicit

- Replaced the aggregate `reflect.DeepEqual` assertion for the page-tree `Kids` array with explicit length, dynamic-type, object-number, and generation checks.
- This makes a mismatch identify the exact array index and field instead of printing only the actual array. It also avoids treating an opaque aggregate comparison as evidence that the parser's reference values are wrong.
- The expected values and parser behavior remain unchanged. The targeted test and full suite must still be run in CI; no pass is claimed until the run completes.


## 88. Isolate expanded stream data from the object cache

- `ReferenceResolver` now copies `Stream.Data` when returning an expanded object graph, matching the copy semantics already used for Name and String byte slices and for Array/Dictionary containers.
- Added a regression test that resolves a stream, mutates the returned bytes, and verifies the cached `ObjectResolver` stream remains unchanged.
- Clarified that streams parsed directly may alias their source buffer, while streams returned by `ReferenceResolver` own independent data bytes.
- This protects cache integrity without changing the raw-stream parsing or zero-copy object-cache path. Full test execution remains required for the new commit.


## 89. Bound aggregate byte copies during reference expansion

- Added `ReferenceResolverOptions.MaxCopiedBytes`, defaulting to 64 MiB per `ResolveObject` call.
- The resolver accounts for bytes copied from Stream, Name, and String values and rejects expansion before a copy would exceed the aggregate budget.
- Added a regression test where individually valid referenced objects exceed the combined copy budget.
- This complements per-object read limits and reference-count/depth limits: a graph with many repeated references can no longer trigger unbounded aggregate duplication merely because each individual object is within its own limit.
- Callers processing intentionally larger graphs can raise the budget explicitly. The full suite must be run against the resulting commit before considering this change verified.


## 90. Bound total nodes visited during reference expansion

- Added `ReferenceResolverOptions.MaxNodes`, defaulting to 1,000,000 visited PDF objects per `ResolveObject` call.
- Count every visited value, including arrays, dictionaries, references, and primitive values. This complements `MaxObjects` (reference count), `MaxDepth` (nesting), and `MaxCopiedBytes` (aggregate copied payload bytes).
- Added a regression test proving a container with many primitive children is rejected when its total node count exceeds the configured budget.
- This prevents object graphs with relatively little copied byte payload but very high structural complexity from consuming unbounded traversal work and allocation.
- Full `go test ./... -json -timeout=300s` validation remains required for the resulting commits.


## 91. Add cancellation support to reference expansion

- Added `ReferenceResolver.ResolveObjectContext(ctx, obj)` and retained `ResolveObject(obj)` as a backward-compatible wrapper using `context.Background()`.
- Check cancellation before traversal, at every object-graph visit, and immediately after each indirect-object lookup. Cancellation is propagated unchanged so callers can use `errors.Is(err, context.Canceled)` and `errors.Is(err, context.DeadlineExceeded)`.
- Explicitly document the boundary: a synchronous `ReaderAt` implementation or parser call already in progress cannot be interrupted by this API; cancellation is observed immediately after it returns.
- Added regression coverage for pre-canceled contexts, nil contexts, and ensuring a pre-canceled request does not populate the object cache.
- Full suite validation is required for the resulting commit.


## 92. Add cancellation support to object resolution and bounded reads

- Added `ObjectResolver.ResolveContext(ctx, ref)`; existing `Resolve(ref)` remains a backward-compatible wrapper using `context.Background()`.
- A caller waiting for an in-flight resolution can now leave promptly when its own context is canceled, without waiting for the leader's I/O.
- The resolving caller checks cancellation before and after each synchronous `ReaderAt` call and between bounded read/parse attempts. Canceled work is not inserted into the shared object cache.
- Stream-length indirect lookups inherit the same context. Compressed-object resolution propagates it when loading the containing object stream.
- A synchronous `ReaderAt` call or parser operation already in progress cannot be forcibly interrupted; cancellation is observed at the next boundary.
- Added deterministic tests for canceling an in-flight waiter, canceling the leader during a blocked read, ensuring canceled results are not cached, and successfully retrying after cancellation.
- Validate with the full test suite and race detector.


## 93. Enforce cancellation at object-cache boundaries

- Recheck the request context after acquiring the resolver mutex and before returning a cache hit. A request canceled while waiting for the lock must not report a successful cached lookup.
- Recheck cancellation while holding the cache mutex immediately before publishing a newly resolved object. This closes the gap between the post-I/O cancellation check and cache insertion.
- Preserve already-cached entries when a canceled lookup is rejected; cancellation affects the request, not shared valid cache contents.
- Added a regression test for canceled lookups against an existing cache entry.
- Run the full suite and race detector to validate the resolver's concurrent cache behavior.


## 94. Bound concurrent source reads

- Added `ResolverOptions.MaxConcurrentReads`, defaulting to 64 simultaneous `ReaderAt` calls.
- Route normal indirect-object reads and indirect stream-length reads through a context-aware read-slot limiter.
- Requests waiting for a slot can return promptly when their context is canceled; acquired slots are released after each synchronous read.
- Keep independent object parsing concurrent while preventing unbounded overlapping source reads and their associated temporary read buffers.
- Added a regression test proving a configured limit of one serializes source reads across independent object resolutions.
- Run the full suite and race detector, including custom concurrent `ReaderAt` implementations.


## 95. Cap resolver source-read semaphore allocation

- Keep `MaxConcurrentReads` defaulting to 64 and enforce a hard maximum of 1,024 during `NewObjectResolver` construction.
- Reject excessive values with a configuration error before allocating the channel-backed read semaphore. This prevents a malformed or accidental option from triggering an oversized allocation before any PDF is parsed.
- Add regression tests for the hard-limit rejection and the default semaphore capacity.
- The limit applies to simultaneous source `ReaderAt` calls; it does not serialize parsing after a read completes.
- Run `go test ./... -json -timeout=300s`, `go test -race ./...`, and `go vet ./...` before treating this batch as validated.


## 96. Bound aggregate concurrent source-read buffer allocation

- Add ResolverOptions.MaxConcurrentReadBytes, default 64 MiB, with a hard configuration ceiling of 1 GiB.
- Reserve requested read-window bytes before allocating each ReaderAt buffer; waiters observe context cancellation and reservations are released after the synchronous read.
- Keep the existing concurrent-read count limit as a separate guard against excessive in-flight calls.
- Reject an initial read window larger than the aggregate budget at construction and reject later progressive windows that cannot fit the configured budget.
- Add regression tests for invalid configuration, cancellation while waiting for budget, correct reservation release, and oversized individual windows.
- The budget covers active source-I/O buffers, not parsed objects or caller-retained values; those remain subject to object and cache budgets.
- Run the full test suite, race detector, and vet before treating this batch as validated.


## 97. Keep source-read memory reservations through parsing

- Extend the source-read budget lease across the parser operation; do not release it immediately after ReaderAt returns.
- Copy parsed Stream.Data into an exact-length owned slice before releasing the read-window lease, preventing a small cached stream from pinning the entire progressive buffer.
- Ensure every success, parse-error, read-error, and cancellation path releases its lease exactly once.
- Add regression coverage proving the budget is zero after a completed stream-object resolution.
- Make nested indirect /Length reads fail fast when their additional window cannot fit alongside the parent lease, avoiding self-deadlock.
- Audit Stream.Data ownership: parsed stream payloads may alias the read window, so the cache's retained-byte estimate must not be mistaken for the temporary read-window budget.
- Run the full suite and race detector before treating this batch as validated.


## 98. Bound live resolver parse windows with read-slot leases

- Keep each MaxConcurrentReads slot reserved until the corresponding read window has been parsed and any retained Stream.Data has been detached.
- Make slot and byte-budget lease release idempotent so all error and cancellation paths can safely release once.
- Use non-blocking acquisition for nested indirect /Length reads across both the slot semaphore and byte budget, preventing parent-child self-deadlocks at a concurrency limit of one.
- Add regression tests proving the slot remains occupied through parsing, nested reads fail promptly when no slot is available, and repeated release does not corrupt accounting.
- Re-run the full suite and race detector.


## 99. Bound aggregate decoded object-stream memory

- Add ResolverOptions.MaxConcurrentDecodedObjectStreamBytes with a 64 MiB default and 1 GiB hard ceiling.
- Reserve the configured per-object-stream decoded-byte ceiling before /ObjStm decompression, because compressed input size cannot safely predict decoded allocation.
- Require the aggregate budget to be at least the per-stream decode limit; waiters honor context cancellation and release reservations on success and failure.
- Add tests for incompatible configuration, cancellation while waiting, and prevention of concurrent overcommit.
- Document that the budget covers decoded payload buffers, not all header/member bookkeeping allocations.
- Run the full test suite and race detector.


## 100. Coalesce concurrent object-stream decompression

- Key in-flight decoded payloads by the containing object-stream reference.
- Concurrent compressed-member resolutions share one decompression result and one aggregate memory reservation.
- Use reference-counted leases; release decoded bytes and budget only after the final member parse exits.
- Ensure cancellation and decompression errors wake all waiters and release reservations.
- Add tests proving decoded payload identity is shared and budget remains reserved until the final release.
- Run full tests and race detector.


## 101. Keep implicit decoded-stream aggregate budget compatible

- When MaxConcurrentDecodedObjectStreamBytes is omitted, default it to the larger of 64 MiB and MaxDecodedObjectStreamBytes.
- Preserve constructor rejection when callers explicitly configure an aggregate budget below the per-stream ceiling.
- Add regression tests for a 512 MiB per-stream limit with omitted aggregate setting and for explicit incompatible configuration.


## 102. Align OpenPDF object-stream budgets

- Pass the normalized document MaxDecodedBytes limit as both the per-stream decoded object-stream ceiling and aggregate concurrent decoded object-stream budget.
- Add an OpenPDF regression test to ensure the public document-opening path constructs its resolver with default limits.
- Preserve strict validation for callers that explicitly configure incompatible low-level resolver budgets.

## 103. Cap object-stream decode backing capacity

- Replace io.ReadAll over a LimitedReader for Flate /ObjStm payloads with bounded chunk accumulation.
- Grow the retained decoded slice geometrically, but never beyond MaxDecodedObjectStreamBytes.
- Reject the first decoded chunk that would exceed the configured byte ceiling and preserve empty payload behavior.
- Add tests for successful bounded growth, backing capacity, exact empty output, and budget overflow.
- The capacity guarantee applies to the retained decoded payload slice; zlib internal state and member-header bookkeeping remain separate allocations.
- Run the full test suite, race detector, and vet before treating the change as validated.

## 104. Bound object-stream member-header bookkeeping

- Reject `/N` values that cannot fit the minimum token/separator footprint inside `/First` before allocating member metadata.
- Scan header pairs incrementally and retain only the requested member number/offset and its successor offset; remove full-size number and offset arrays.
- Preserve duplicate object-number detection, strict offset ordering, bounds checks, and exact `/N` pair/trailing-token validation.
- Add regression tests for impossible large `/N` with a tiny `/First` and for extraction of a non-first member through the incremental scan.
- The duplicate-detection set remains proportional to the number of valid header entries actually scanned; `/N` and decoded-byte limits remain independent guards.
- Run the complete test suite and race detector before marking this batch validated.

## 105. Propagate cancellation through object-stream decompression

- Add context-aware object-stream decode and bounded-reader helpers while preserving existing context-free internal entry points.
- Check cancellation before decoding and before/after each bounded output read.
- Use the resolver request context for shared object-stream decode work so canceled owners exit through the existing reservation/refcount cleanup path.
- Add deterministic tests for cancellation during a bounded read and for a context canceled before decode starts.
- Document that synchronous ReaderAt/Reader calls already in progress cannot be forcibly interrupted; cancellation is observed when they return.

## 106. Account for retained backing allocations in the object cache

- Change cache size estimation for byte-backed PDF names and strings, arrays, and stream payloads to include slice capacity rather than logical length.
- Add regression tests where short values retain deliberately oversized backing arrays, including rejection of an entry whose retained capacity exceeds the entire cache budget.
- Keep cache accounting explicitly documented as an estimate: Go map bucket and runtime object overhead cannot be measured exactly through the current object model.
- Recheck LRU byte-budget behavior with the revised larger estimates and run the complete suite/race detector in CI.

## 107. Count hidden references in cached array backing storage

- Extend recursive Array cache estimation across the full slice capacity, because elements beyond the current length can remain reachable in the backing array after reslicing.
- Add a regression test with a large Name value stored beyond the shortened Array length.
- Keep the accounting conservative and document that it estimates retained allocations rather than exact runtime heap usage.
- Continue auditing temporary parse buffers and stream payload copies against aggregate memory budgets.


## 108. Verify detached Stream payload ownership and peak-memory boundaries

- Add a resolver regression test proving returned Stream.Data has exact payload capacity and remains unchanged after the source buffer is mutated.
- Keep the read-window lease active through parsing and Stream.Data detachment; release it only after the resolver no longer retains the temporary window.
- Document that the source-read window budget and retained-object/cache budget are separate accounting domains; the owned payload and parse window briefly coexist during detachment.
- Do not describe these independent budgets as a strict process-wide heap ceiling. A future document/global operation budget must account for their combined peak plus parser/runtime overhead.
- Preserve the distinction between detached raw Stream storage and future chunked Stream consumption; this batch does not claim zero-copy or bounded-memory streaming for an individual large Stream.


## 109. Verify compressed object member ownership

- Add a regression test proving Name and String byte values parsed from a shared decoded /ObjStm payload are copied into independent storage.
- Mutate the decoded source payload after member parsing and verify returned values remain unchanged.
- Document the separation between the shared decoded-payload reservation and the independently retained parsed member/cache allocations.
- Keep the decoded payload reservation alive until the last concurrent member parser releases its shared reference.
- Run the full test suite, race detector, and vet before marking the ownership and concurrency behavior validated.


## 110. Honor partial data returned by ReaderAt

- Follow the io.ReaderAt contract by parsing the bytes actually returned before deciding whether a non-EOF read error makes the request unusable.
- Accept an indirect object or indirect stream-length scalar when its complete syntax is present in the returned byte count, even if the requested read window extends beyond available data and ReaderAt reports another error.
- If parsing is incomplete, preserve and return the non-EOF source error instead of retrying with a larger window that cannot repair the failed read.
- Keep cancellation checks, read-budget lease release, object identity validation, and progressive reads unchanged.
- Add regression coverage for ordinary objects and streams whose indirect /Length object are complete in partial ReaderAt results.
- Validate with the full test suite, race detector, and vet.


## 111. Enforce the document concurrent-task budget

- Make Budget own a bounded task-slot semaphore sized from normalized Limits.MaxConcurrentTasks.
- Add context-aware AcquireTask with an idempotent release function and active-task diagnostics.
- Ensure canceled waiters do not consume or leak slots, including cancellation racing with an available slot.
- Add tests for the concurrency ceiling, waiting and release, cancellation, nil contexts, and repeated release.
- Document this as admission control for document-scoped work; it does not itself estimate or reserve task memory.


## 112. Add scoped resource-budget leases

- Add Budget.ReserveLease for temporary or retained resources whose accounting lifetime is tied to an operation.
- Return an idempotent release function so duplicate cleanup paths cannot release another operation's reservation.
- Preserve Reserve/Release for cumulative counters and existing callers.
- Cover independent concurrent leases, repeated release, invalid resource names, negative amounts, and limit rejection.
- Document that lease accounting coordinates participating modules but does not measure Go runtime overhead or automatically govern allocations.


## 113. Share document resource budgets with resolver allocations

- Add a document-wide MaxReadBytes limit for simultaneous random-access read windows.
- Allow ObjectResolver to acquire parent-budget leases for source read windows and decoded object-stream payloads while retaining its local admission limits.
- Wire OpenPDF resolver allocations into the owning Document Budget; keep temporary read bytes and decoded payload bytes as distinct resource classes.
- Hold shared decoded-payload leases until the final concurrent consumer releases the single-flight payload.
- Cover parent-budget rejection, read-window cleanup, shared decoded-payload lifetime, and document-level enforcement.


## 114. Account resolver cache entries in the document budget

- Add a parent-budget reservation callback for retained parsed-object cache entries.
- Skip optional cache admission when the parent cache budget rejects an entry; object resolution itself must remain successful.
- Release the exact cache lease on LRU eviction and release all remaining leases when the resolver/document closes.
- Keep resolver-local count/byte cache bounds as an additional limit.
- Cover eviction, parent-budget rejection, idempotent resolver close, and Document.Close cleanup.


## 115. Account page-content filter-chain intermediate buffers

- Add a budget-aware content decoder that reserves document-wide decoded-byte leases for each filter output while it remains an intermediate in a multi-filter chain.
- Keep the prior stage's lease alive while the next stage is produced, then release it as soon as the previous buffer is no longer retained.
- Account for the simultaneous compressed-filter output and PNG/TIFF Predictor output buffers; reserve predictor output capacity before allocating the predictor result.
- Release all acquired leases on unsupported filters, malformed input, budget rejection, predictor failure, and successful return.
- Wire OpenPDF page-content decoding to the owning Document Budget so concurrent page decodes share the same decoded-byte ceiling.
- Preserve ErrResourceLimit classification when the parent budget rejects an intermediate buffer.
- Keep the returned final []byte caller-owned and bounded by the API's MaxDecodedBytes argument; transient leases cover decoder-owned pipeline buffers only and do not claim to account for caller-retained output after return.
- Add tests for multi-filter overlap, Predictor overlap, parent-budget rejection, and cleanup after failure.
- Validate with the full test suite, race detector, and vet.


## 116. Reserve content decode capacity before allocation

- Move document-wide decoded-byte reservations ahead of filter output allocation, rather than accounting only after a []byte has already been produced.
- Grow Flate output incrementally, reserving each new backing array before allocation while the previous array remains leased during copying; ASCII filters reserve bounded capacities derived from encoded input.
- Keep the previous stage's lease while the next stage is allocated and decoded, then release it only after replacement succeeds.
- Continue reserving Predictor output before allocation and release the reservation on all failure paths.
- Add regression coverage proving parent-budget rejection occurs before Flate decoding begins.
- Review the conservative reservation tradeoff against concurrent small-page workloads and keep per-call output limits distinct from document-wide transient capacity.


## 117. Enforce document concurrency limits for page-content decoding

- Acquire a document-scoped task slot before entering page-content decode operations, using the existing MaxConcurrentTasks budget.
- Release the slot on every return path and ensure cancellation while waiting does not consume or leak a slot.
- Preserve the existing synchronous API as a compatibility wrapper and add Context variants for callers that need cancellation while waiting for admission.
- Acquire the slot before the Document read lock so queued tasks do not prevent Document.Close from obtaining exclusive lifecycle access.
- Document that cancellation is admission-time only: once a synchronous decode has acquired its slot and started, the operation runs to completion.
- Add tests for pre-canceled contexts, timed-out waiters, legacy API compatibility, and slot accounting after completion.


## 118. Preserve page-tree resource-limit classification

- Classify page-tree depth, node-count, and page-count exhaustion as ErrResourceLimit.
- Preserve resource-limit errors through nested /Kids traversal and the OpenPDF boundary instead of reclassifying them as malformed PDF input.
- Keep genuine page-tree structural errors classified as ErrMalformedPDF.
- Add a nested-page-tree regression fixture proving the configured recursion ceiling is surfaced as ErrResourceLimit.


## 119. Validate page-tree parent links and declared counts

- In strict mode, require each non-root page-tree node to be an indirect child reference with a /Parent reference matching the containing /Kids node.
- Reject /Parent on the root page-tree node.
- Validate that each /Pages node has a non-negative integer /Count matching its actual descendant leaf-page count.
- Preserve tolerant traversal in compatibility and repair modes while retaining all resource limits.
- Add regression tests for missing and incorrect parents and missing or incorrect counts.


## 120. Preserve parser resource-limit classification through OpenPDF

- Introduce a stable syntax-layer resource-limit sentinel for parser budgets.
- Wrap nesting, object-count, array, dictionary, and stream-byte budget errors with the sentinel.
- Map the sentinel to the public PDF `ErrResourceLimit` code at OpenPDF stage boundaries.
- Add syntax parser classification tests and retain the page-tree depth regression test.


## 121. Preserve object-stream resource-limit classification

- Report `/ObjStm` member-count and decoded-byte budget exhaustion with the syntax-layer `ErrResourceLimit` sentinel.
- Preserve the sentinel through bounded object-stream decompression and compressed-member parsing.
- Keep malformed `/N`, `/First`, member offsets, and unsupported filters classified as syntax errors rather than resource exhaustion.
- Add regression tests for member-count and decoded-byte budget exhaustion.


## 122. Preserve cross-reference resource-limit classification

- Classify classic xref table entry ceilings and xref-stream entry/decode ceilings with `syntax.ErrResourceLimit`.
- Classify aggregate entries across `/Prev` revisions and maximum revision-chain depth as resource exhaustion.
- Preserve the sentinel through `ParseXRefAt`, hybrid xref parsing, and `ParseXRefChain` wrappers.
- Add regression tests for classic tables, xref streams, aggregate revision entries, and revision-count ceilings.
- Keep malformed xref offsets, cycles, record syntax, and unsupported filters distinct from resource limits.


## 123. Complete page geometry metadata

- Preserve inherited MediaBox, CropBox, and Rotate behavior and expose a stable page display-size calculation.
- Clip effective CropBox to MediaBox; reject an empty intersection.
- Parse page-local /UserUnit (not inheritable), defaulting to 1 and enforcing finite values greater than 0 and no greater than 75000.
- Compute display dimensions in points using CropBox, UserUnit, and 90/270-degree rotation swapping.
- Add tests for CropBox intersection, UserUnit validation/defaults, page-dictionary integration, and rotated display dimensions.


## 124. Add page-to-display and page-to-device transforms

- Expose a PDF-user-space to top-left-origin display-point affine matrix.
- Correctly map all four normalized page rotations, CropBox offsets, and UserUnit scaling.
- Expose the inverse display-to-user transform where invertible.
- Compose a DPI-aware device-pixel matrix using 72 points per inch and reject invalid DPI values.
- Add corner mapping, inverse round-trip, and device-scale regression tests.


## 125. Harden affine matrix inversion

- Reject non-finite matrix inputs and non-finite inverse outputs.
- Evaluate singularity using a determinant normalized by the largest absolute linear coefficient, avoiding false rejection of uniformly small but well-conditioned transforms.
- Retain a relative conditioning threshold and reject inverse or translated-offset overflow.
- Add tests for uniformly small/large transforms, singular and ill-conditioned matrices, NaN/Inf coefficients, and overflow.
- Document that the check is a conservative floating-point validity guard, not arbitrary-precision arithmetic.


## 126. Validate page geometry and device transforms

- Add an explicit PageInfo validation boundary for finite and non-degenerate page boxes, CropBox containment, rotation, and the PDF UserUnit range.
- Reject scaled page dimensions and DPI-composed device matrices that overflow floating-point values.
- Preserve the existing DisplaySize signature; document validation requirements for caller-constructed PageInfo values.
- Add invalid geometry and transform-overflow regression tests.


## 127. Close checked page-coordinate transform boundaries

- Add a checked user-to-display transform API that validates caller-constructed page metadata and every resulting affine coefficient.
- Make the inverse display-to-user API reject invalid geometry instead of attempting to invert an unchecked matrix.
- Route DPI/device composition through the checked transform.
- Require normalized page rotations (0, 90, 180, 270) at the public validation boundary.
- Keep the legacy no-error transform method for source compatibility and document the safer alternative.
- Add round-trip and invalid-rotation regression tests.


## 128. Connect page transforms to DisplayList commands

- Preserve path contours, active clipping regions, and command bounds in PDF default user space after applying the content-stream CTM at path construction time.
- Add a page-aware DisplayList builder that attaches the checked CropBox/UserUnit/rotation transform to each command without rewriting its geometry.
- Keep the existing builder source-compatible and identity-transformed.
- Reject non-finite command transforms and add tests that prove geometry and clipping coordinates are not transformed twice.
- Document the backend contract: apply Command.Transform exactly once.

## 129. Preserve inverse-transform API compatibility

- Keep `DisplayToUserMatrix` as the legacy direct inverse operation.
- Provide `DisplayToUserMatrixChecked` for validated untrusted page geometry.
- Cover checked forward/inverse round trips at all four normalized page rotations.


## 130. Harden DisplayList stroke bounds

- Expand path bounds conservatively for stroke width and miter joins.
- Reject overflow or invalid rectangles created by stroke expansion.
- Add regression coverage using finite input coordinates and widths whose combined bounds overflow floating-point range.


## 131. Enforce aggregate DisplayList path and clipping budgets

- Apply one segment limit to the painted path and all active clipping regions rather than resetting the limit for each clip.
- Count implicit fill/clip closure edges as generated geometry.
- Return a resource-limit error when the combined flattened geometry exceeds the configured per-path budget.
- Add regression coverage where each contour fits independently but their aggregate exceeds the limit.


## 132. Bound standalone ClipStack snapshot memory

- Add a configurable aggregate retained-geometry budget to the standalone DisplayList ClipStack without changing the existing NewClipStack signature.
- Charge each contour for its copied points and one contour descriptor so empty/single-point contour collections cannot bypass the limit.
- Preserve budget state across Save/Restore and release discarded snapshot references on Restore to avoid retaining large backing arrays.
- Expose a stable resource-limit sentinel and test aggregate rejection, failed-push atomicity, empty contours, Restore reuse, and Reset reuse.
- Run the full test suite, race detector, and vet; CI results must be checked separately.


## 133. Correct DisplayList resource-limit classification

- Replace invalid `errors.Is` comparisons against the string-backed `ErrorCode` constant with the repository's `IsCode` helper.
- Apply the same correction to regression tests, preventing test code from repeating the compile-time type error.
- Preserve wrapped resource-limit classification for both primary paths and active clipping paths.
- Re-run validation in CI; local execution status must be reported separately.


## 134. Make ErrorCode compatible with errors.Is

- Implement `error` on `ErrorCode` and code matching on contextual `*Error`.
- Add regression coverage for direct, outer, and nested error-code matching with `errors.Is`.
- Retain `IsCode` for exhaustive traversal of joined error trees.
- This also makes older callers/tests that use `errors.Is(err, ErrResourceLimit)` compile and behave correctly.


## 135. Correct ClipStack restore-budget regression scenario

- Correct the geometry-budget test so the saved outer clip plus one inner clip fit the configured budget.
- Verify a third clip is rejected without mutation.
- Restore the saved state and verify the discarded inner clip's geometry budget is reusable.
- Keep the test's accounting explicit: each four-point contour costs five units including its descriptor.


## 136. Add bounded DisplayList spatial queries

- Build an immutable, page-scoped bounding-volume hierarchy over command bounds.
- Bound node allocation with a configurable ceiling and reject invalid/non-finite bounds before building.
- Query intersecting command indices in deterministic original-list order, including edge-touching bounds.
- Keep command geometry and transforms unchanged; document query coordinate space and rebuild requirements after list mutation.
- Add brute-force comparison, empty-list, invalid-input, edge-intersection, and node-budget tests.


## 137. Connect spatial queries to target-space viewports

- Add a viewport query API that accepts the backend-space rectangle and the command-to-target affine transform.
- Invert the transform, map all four viewport corners, and query their conservative command-space AABB.
- Reject singular transforms and invalid/non-finite viewports or transformed corners.
- Document conservative candidate semantics for rotation/shear and require exact backend clipping after candidate selection.
- Add rotation/translation and invalid-transform regression tests.


## 138. Bound spatial query result memory

- Add strict candidate-count limits to command-space and target-space viewport queries.
- Return a stable sentinel and no partial result when a query exceeds its cap.
- Preserve existing unbounded methods for source compatibility.
- Avoid preallocating result capacity equal to an untrusted caller-supplied limit.
- Test exact-limit success, overflow, zero-limit rejection, and transformed-query behavior.


## 139. Add bounded raster tile planning

- Partition a raster target into deterministic, non-overlapping row-major pixel tiles.
- Bound each tile's pixel area independently from the total tile-count ceiling.
- Validate dimensions and calculate tile counts without integer overflow.
- Check the tile-count ceiling before allocating the descriptor slice.
- Keep planning separate from pixel-buffer allocation and worker scheduling.
- Test edge tiles, exact limits, invalid dimensions, and overflow boundaries.


## 140. Add bounded concurrent tile rendering

- Execute tile callbacks through a fixed-size worker pool.
- Compute per-tile buffer sizes with checked integer arithmetic.
- Derive a conservative worker ceiling from the aggregate temporary-buffer budget.
- Bound worker count from the largest tile and aggregate scratch-buffer budget; see follow-up task 141 for fixed per-worker buffer reuse.
- Stop dispatch on caller cancellation or first callback error; propagate the first callback error.
- Test concurrency ceilings, buffer sizing, cancellation, error propagation, and invalid dimensions.


## 141. Reuse fixed per-worker tile buffers

- Allocate one largest-tile scratch buffer per worker after validating the aggregate budget.
- Reuse the worker-owned storage for subsequent tiles and clear each active slice before invoking the callback.
- Restrict each callback slice capacity to its exact length so a smaller edge tile cannot expose the unused scratch tail.
- Make the configured aggregate buffer budget bound actual scheduler-owned backing allocations, independent of garbage-collector timing.
- Document that callbacks must not retain worker-owned buffers.
- Test zeroing between callbacks and exact slice capacity while preserving cancellation and error behavior.


## 142. Select transformed DisplayList commands per raster tile

- Build a bounded immutable target-space BVH using each command's own affine transform.
- Query tile pixel rectangles with strict candidate-count limits and deterministic original DisplayList ordering.
- Reject invalid transformed bounds, invalid tile rectangles, integer overflow, and mismatched DisplayList snapshots.
- Preserve conservative candidate semantics; exact path, stroke, and clip visibility remains a backend responsibility.
- Test independent translations, rotation, edge-touching candidates, invalid transforms, tile bounds, and stale index/list mismatch.


## 143. Rasterize bounded antialiased path fill coverage

- Add a tile-scoped 8-bit coverage-mask primitive using regular N×N supersampling.
- Inverse-map target samples into default user space and evaluate non-zero/even-odd fill rules.
- Intersect all captured active clipping regions for each sample.
- Validate affine invertibility, tile arithmetic, destination length, sample density, and total sample-evaluation budget.
- Prepare polygon contour views once per tile to avoid per-sample temporary allocations.
- Keep stroke, color, alpha compositing, blend modes, and image sampling outside this primitive.
- Test transformed geometry, active clips, even-odd holes, exact coverage, and resource-limit failures.


## 144. Composite bounded path-fill masks into RGBA tiles

- Add a solid-color RGBA compositor that consumes the coverage mask from task 143.
- Use explicitly documented straight-alpha channel semantics and Porter-Duff source-over compositing.
- Validate exact destination sizing with overflow-safe arithmetic before modifying pixels.
- Preserve zero-coverage and zero-source-alpha destination pixels exactly.
- Keep color-space conversion, blend modes, overprint, soft masks, and image sampling outside this primitive.
- Test opaque and fractional coverage, translucent destinations, no-op pixels, and invalid buffer lengths.


## 145. Connect path fill rasterization to RGBA tile output

- Add a caller-buffer-based API that runs bounded fill-mask rasterization followed by RGBA source-over compositing.
- Validate tile pixel arithmetic and exact mask/RGBA buffer lengths before modifying either buffer.
- Preserve the RGBA destination when fill rasterization fails.
- Avoid allocating a second full-tile scratch buffer; callers own and budget mask storage.
- Test successful pixel output, invalid buffers, and failure atomicity.


## 146. Add bounded solid path-stroke rasterization

- Rasterize flattened stroked paths into 8-bit coverage masks using inverse affine mapping and bounded supersampling.
- Support Butt, Round, and ProjectingSquare caps; Miter, Round, and Bevel joins; miter limits; and active clipping intersections.
- Account for segment, join, and clip predicate work in the sample budget.
- Rasterize bounded dashed on-runs with phase, cap, join, and closed-seam handling; reject unsupported hairline semantics explicitly.
- Test caps, joins, clipping, invalid geometry, transform/buffer validation, and adversarial path-work budgets.


## 147. Connect solid stroke rasterization to RGBA tile output

- Add a caller-buffer-based stroke-mask plus RGBA source-over convenience API.
- Validate tile pixel arithmetic and exact mask/RGBA buffer lengths before rendering.
- Preserve the destination if stroke rasterization fails.
- Test visible stroke pixels and failure atomicity.


## 148. Reject overflowing derived stroke geometry

- Validate every segment delta and computed length after subtracting finite endpoint coordinates; reject overflow before normalization can produce NaN directions.
- Compute the conservative maximum cap/join expansion and validate expanded coordinates for every source point before mutating the caller's coverage mask.
- Preserve the existing bounded sample-work accounting and explicit rejection of dashed strokes.
- Add regression tests for finite endpoints with overflowing deltas and extreme miter expansion, including destination-buffer atomicity.
- Validate with the full Go test suite, race detector, and vet; report CI separately from local execution.


## 149. Correct stroke coverage fixtures and preserve boundary antialiasing

- Move the shared solid-stroke fixture centerline to the center of the asserted pixel so full-coverage assertions test the intended geometry.
- Retain a separate pixel-boundary regression asserting 50% coverage on both adjacent rows with 2x2 supersampling.
- Strengthen the miter-expansion overflow fixture so the finite expansion is large enough to overflow when added to a maximum finite coordinate.
- Preserve the production rasterizer's supersampling and alpha-compositing behavior.


## 150. Separate full-coverage and antialiased-edge stroke assertions

- Give the solid-mask and RGBA compositing fixtures a two-unit stroke so both rows of the 2x2 sample grid are strictly inside the stroke.
- Keep the one-unit, pixel-boundary fixture as the explicit 50% coverage regression.
- This isolates paint compositing and full-coverage behavior from antialiasing edge behavior without changing production rasterization.
- Verify the full suite after the fixture correction; do not infer success from source inspection.


## 151. Restrict round stroke joins to the outer sector

- Replace full-disk round-join coverage with the circular sector between the adjacent segments' outer offset normals.
- Preserve segment-body coverage on the inner side of a turn.
- Add a focused geometric regression proving the outer sector is included and the opposite, non-stroke sector is excluded.
- Keep miter and bevel join handling unchanged.


## 152. Cover round-join orientation in both turn directions

- Exercise outer-sector selection for both clockwise and counterclockwise turns.
- Assert the opposite quadrant remains outside the stroke in both orientations.
- Keep the round-join predicate independent of the rasterizer's pixel sampling so orientation errors are localized.


## 153. Preserve representable near-collinear stroke joins

- Avoid treating every turn below an arbitrary absolute cross-product threshold as exactly collinear.
- Retain joins for representable small nonzero turn angles; let geometric construction and the configured miter limit determine the resulting wedge.
- Add a focused regression for a near-collinear round join whose outer sector remains representable.


## 154. Treat closed two-point stroke contours as closed

- Preserve the closed flag for contours with two distinct points instead of silently treating them as open.
- Ensure closed two-point contours do not acquire endpoint caps for Butt, Round, or ProjectingSquare cap settings.
- Add raster-level regression coverage for all cap styles.


## 155. Verify closed-contour seam joins

- Add a raster-level regression for the join at the first vertex of a closed contour.
- Choose a sample in the outer round-join sector that neither adjacent segment body covers, proving the closing seam is included.
- Preserve open-contour cap behavior and existing closed-contour indexing.


## 156. Bound aggregate stroke-raster geometry memory

- Add an independent aggregate geometry-element budget for stroke path contours, active clip descriptors, clip contours, and their points.
- Charge empty contour descriptors so descriptor-heavy inputs cannot bypass the budget.
- Validate the complete aggregate before copying geometry or clearing the destination mask.
- Keep geometry-memory accounting independent from per-sample predicate-work accounting.
- Add regression tests for aggregate path/clip overflow, empty-contour floods, destination atomicity, and caller-raised limits.


## 157. Fix closed two-point stroke contour reversal

- Avoid emitting a duplicate reverse segment for a closed contour with exactly two distinct points.
- Treat the degenerate closed contour as one undirected stroked edge with no endpoint caps and no artificial 180-degree joins.
- Preserve cap-style independence for Butt, Round, and ProjectingSquare.
- Keep the raster-level regression that exercises all three cap styles and verify the complete test suite.


## 158. Bound closed-contour join iteration by generated segments

- Iterate closed joins by the actual generated segment count rather than raw point count.
- Ensure a closed two-point contour (represented by one undirected segment) has no synthetic joins and cannot index beyond the segment slice.
- Preserve seam joins for ordinary closed contours with three or more points.
- Keep regression coverage for the two-point cap-free contour and the multi-segment closed seam join.


## 159. Avoid eager open-join indexing on closed contours

- Select the closed-contour vertex before any open-contour `points[ji+1]` access.
- Prevent the final closed seam join from evaluating an out-of-range open-path vertex expression.
- Retain explicit seam-join and degenerate closed-contour regression tests.


## 160. Validate stroke join topology before indexing

- Centralize open and closed join geometry selection in a bounds-checked helper.
- Ensure closed joins use matching point/segment counts and never evaluate open-contour indices.
- Reject inconsistent derived geometry with an error rather than allowing a runtime panic.
- Keep closed seam and two-point contour regressions.


## 161. Separate closed and open stroke join traversal

- Use independent traversal branches for cyclic closed joins and interior open joins.
- Bound closed joins by the generated segment slice and skip the one-segment degenerate contour.
- Bound open joins before reading the interior vertex and successor segment.
- Add direct invalid-index tests for the join geometry helper.


## 162. Add Windows to the blocking validation matrix

- Run the existing Go 1.23 test and vet job on both Ubuntu and Windows.
- Keep the same workspace preflight, formatting, test, and vet steps across operating systems.
- Update the README to describe the actual CI coverage rather than implying unconfigured platform support.


## 163. Implement PDF stroke dash segmentation

- Validate even-length finite non-negative dash arrays, positive aggregate length, and finite phase.
- Normalize positive and negative phase modulo the pattern period, skipping zero-length entries safely.
- Split subpaths into on-runs while preserving continuity across vertices and merging runs across closed seams.
- Route dash-run endpoints through the configured line-cap behavior and retain joins at original vertices.
- Add focused tests for phase, zero entries, closed seams, and invalid patterns.
- The bounded segmentation helper is integrated into the public stroke mask and RGBA rasterization paths; zero-width hairlines remain unsupported.


## 164. Bound derived dash geometry and floating-point progress

- Charge generated dash points, run descriptors, and closed-seam merge copies against the stroke geometry budget.
- Reject dash intervals that cannot advance either path distance or representable coordinates.
- Verify dense patterns fail deterministically before unbounded allocation or iteration.


## 165. Integrate bounded dash segmentation into stroke rasterization

- Validate dash array parity, finite non-negative entries, positive finite period, and finite phase.
- Feed bounded on-runs into the existing stroke geometry pipeline so dash gaps remain transparent and dash endpoints use configured line caps.
- Preserve original vertices within runs for configured joins and merge closed-seam runs.
- Charge generated dash geometry against the aggregate stroke geometry budget.
- Verify both mask and RGBA tile output, invalid patterns, and dense-pattern resource rejection.

## 166. Verify dash continuity at polyline vertices and closed seams

- Assert that an on-run crossing an original polyline vertex retains that vertex so configured joins are constructed instead of replaced by artificial caps.
- Assert that a closed contour whose dash is on at both sides of its seam produces one merged open run with the expected traversal order.
- Assert that other dash runs remain open and retain cap semantics rather than being incorrectly marked as closed.
- Keep seam and vertex behavior covered at the segmentation boundary independently of pixel sampling.

## 167. Lock down dash phase boundary semantics

- Cover phase offsets at the start, inside on/off intervals, exact pattern boundaries, and positive/negative whole-period equivalents.
- Assert the generated on-interval endpoints, not merely that output is non-empty.
- Verify each independent subpath restarts from the declared dash phase rather than inheriting the previous contour's accumulated distance.

## 168. Correct closed-seam dash phase regression expectation

- Correct the seam test's expected first point to match the phase-consistent traversal around the full closed contour.
- Preserve the algorithm and the independently verified seam merge ordering; this is a test expectation correction, not a rasterization behavior change.

## 169. Verify dash lengths in user space under affine transforms

- Compare dashed raster output with explicit user-space on-runs under non-uniform scaling and shear transforms.
- Ensure dash interval lengths are not recomputed from transformed device-space segment lengths.
- Keep stroke width and cap geometry subject to the same current transformation matrix as the undashed reference geometry.

## 170. Cover combined affine transforms for dashed strokes

- Extend user-space dash equivalence coverage to a combined rotation, non-uniform scale, shear, and translation matrix.
- Compare rasterized dashed paths against explicit user-space on-runs so dash phase and stroke geometry share the same affine mapping.


## 171. Fuzz bounded stroke dash segmentation

- Add a Go fuzz target for dash phase normalization, zero/positive interval transitions, polyline vertex crossings, and closed-contour seam handling.
- Require successful outputs to contain only finite coordinates and to remain within the configured derived-geometry budget.
- Treat explicit bounded rejection as valid for inputs that cannot be represented safely; retain deterministic seed coverage in ordinary `go test ./...`.
- Run sustained fuzz campaigns separately from the default test suite and preserve any discovered regression as a named test.


## 172. Expand stroke dash fuzz topology coverage

- Generate multiple independent polylines with varied point counts, repeated vertices, open/closed topology, and signed coordinates.
- Exercise phase normalization and dash transitions across arbitrary vertex layouts while keeping pattern entries and geometry budgets bounded.
- Assert returned runs have valid topology, finite coordinates, no adjacent duplicate points, and no redundant repeated seam point for closed runs.
- Keep deterministic seed cases in the standard test suite; run a bounded 10-second fuzz campaign on Linux CI for every push and pull request.


## 173. Stroke dash phase regression coverage

- Verify zero-length path edges do not consume dash distance or shift subsequent on/off intervals.
- Verify dash phase restarts independently for each PDF subpath.
- Keep expected segment endpoints explicit so changes to dash-state transitions cannot silently alter geometry.

## 174. Dashed stroke and active clip integration

- Compare raster coverage from a dashed path with the equivalent explicit on-run contours under the same active clip.
- Assert that dash gaps remain empty and stroke samples outside the clip are rejected.
- Keep clipping after stroke geometry evaluation so dash segmentation and clip intersection remain independently testable.

## 175. Closed-contour dash seam under clipping

- Assert the exact open-run geometry when a closed-contour on-run crosses the closing seam.
- Keep seam topology and active-clip raster rejection as separate assertions so the oracle does not conflate dash segmentation with unrelated endpoint-coverage behavior.
- Verify that clipped raster output rejects samples beyond the active clip boundary.

## 176. Stroke raster traversal-cost accounting

- Include per-sample traversal of normalized path contours, active clip descriptors, and clip contour descriptors in the operation budget.
- Cover degenerate one-point path contours and empty active clips, which still incur loop and predicate-dispatch work.
- Preserve overflow-safe budget accumulation before destination mutation.

## 177. Stroke raster derived-allocation accounting

- Reserve normalized path copies, stroke-segment descriptors, and converted active-clip polygon copies against the geometry budget before allocating them.
- Use conservative upper bounds based on source contour descriptors and points so degenerate clip contours cannot bypass the allocation limit.
- Verify geometry-budget rejection preserves the destination mask for both path-derived and clip-derived allocations.


## 178. Reuse audit: penpilot-source PDF implementation

Reference implementation: [jilieryuyi/penpilot-source/pdf](https://github.com/jilieryuyi/penpilot-source/tree/master/pdf) (Apache-2.0). This audit is additive: it does not change the package layout, dependency direction, public API, or current implementation sequence of go-pdf.

### Reuse policy

- Keep go-pdf as the authoritative implementation and preserve its current layered architecture: public root package, `internal/syntax`, `internal/content`, `geometry`, and `display`.
- Reuse algorithms, tables, fixtures, and behavioral knowledge selectively. Do not import the penpilot `pdf` package or its module: its package is tightly coupled to a much larger application and its dependency graph; this would compromise the pure-Go, bounded, independently testable foundation.
- Do not wholesale transplant legacy parser/reader/writer code. The current go-pdf ReaderAt, explicit limits, immutable syntax objects, bounded decoding, and error contracts remain authoritative.
- Every copied or adapted source file must retain the applicable Apache-2.0 notices and attribution, and the repository must include the Apache-2.0 license text/notice required for redistribution. Before copying, verify file-level copyright notices and preserve provenance in the adapted file header.
- Port one capability at a time behind the existing package boundary. Add focused positive, malformed-input, resource-limit, and regression tests before marking a capability implemented.

### Reuse candidates and integration boundaries

| Existing source area | Reuse value | go-pdf integration boundary |
| --- | --- | --- |
| `CMapParser.go`, `cmap.go`, `UnicodeMap.go`, `UnicodeMapTables.go`, `cid_to_unicode.go` | CMap syntax/lookup behavior, predefined character maps, CID-to-Unicode mapping | Adapt into a future text/font resource layer; do not couple syntax parsing to font semantics. |
| `NameToUnicodeTable.go`, `FontEncodingTables.go`, `Encoding-*.go` | Glyph-name Unicode mapping and standard PDF font encoding vectors | Reuse static data and mapping rules in the future text/font layer, with provenance and table-driven tests. |
| `filter_LZWDecoder.go`, `filter_RunLengthDecoder.go`, `filter_CCITTFaxDecoder.go`, `filter_JBIG2Decoder.go`, `filter_JPXDecoder.go`, `filter_DCTDecoder.go`, `filter_decodeparms.go`, `predictor.go` | Additional stream filters and DecodeParms behavior not yet covered by the current bounded decoder | Port incrementally into `internal/content`; each decoder must enforce output budgets, cancellation where applicable, and bounded intermediate allocations. Preserve existing Flate/ASCIIHex/ASCII85/Predictor implementations unless differential tests prove a defect. |
| `ContentStreamParser.go`, `inline_image.go`, `content_processor.go`, `content_unknown_ops.go` | Inline-image boundary handling, operator semantics, unknown-operator compatibility behavior | Use as a behavioral reference for extending `internal/content`; retain the current syntax lexer/object model and operation budget. |
| `GraphicsState.go`, `content_colors.go`, `extgstate.go`, `mesh_shading.go`, `pattern_shading.go`, `cie_colors.go`, `icc.go` | PDF graphics state, color spaces, patterns, shadings, ICC behavior | Port semantic algorithms into future resource/graphics layers; bridge to the existing geometry and DisplayList rather than replacing them. |
| `Font.go`, `Font_type*.go`, `font_face.go`, `render_font.go`, `render_sfnt.go`, `render_cff.go`, `render_type1.go`, `embed_font_subset.go` | Font program parsing, glyph metrics, font fallback/subsetting and rendering behavior | Future font/text subsystem only; isolate external font dependencies behind internal interfaces and preserve deterministic behavior. |
| `image_decode_mask.go`, `image_samples.go`, `page_images.go`, `filter_*.go` | Image masks, sample unpacking, image decode and filter edge cases | Future image resource layer; decoded buffers must be charged to the shared resource budget. |
| `writer.go`, `writer_incremental.go`, `writer_stream.go`, `document_catalog_write.go`, `document_meta_write.go` | Full rewrite and incremental-update edge cases | Use as a requirements/test oracle when the object mutation and revision model is ready; do not introduce a second object model or bypass current resolver invariants. |
| `reader.go`, `trailer.go`, `PdfBlock.go`, `PdfDictionary.go`, `Xref.go` | Real-world malformed-file compatibility cases and historical parser behavior | Reference and regression-fixture source only where behavior conflicts with the stricter ReaderAt/budgeted syntax implementation. Do not transplant their unbounded or permissive parsing paths. |
| `acroform_*.go`, `annot_*.go`, `signature_*.go`, `structure_*.go`, `optional_content*.go`, `outline_*.go` | Mature feature semantics and compatibility cases for later document services | Defer until the corresponding object/resource APIs exist; reuse tests and rules incrementally, not the monolithic package structure. |

### Current overlap: do not duplicate

- go-pdf already owns the lexer, native object parser, indirect object/stream parser, classic XRef and revision-chain parser, XRef streams, object streams, ReaderAt resolver/cache, bounded Flate/ASCIIHex/ASCII85/RunLength/LZW decoding, Predictor, content operator parser, graphics-state/path semantics, geometry, DisplayList, and path rasterization.
- The source repository's corresponding implementations are useful for differential behavior and regression discovery, but are not replacements for these already-established modules.
- In particular, the source reader's stream scanning and legacy object/trailer parsing are not suitable substitutes for go-pdf's declared-length and bounded ReaderAt design.

### Next reuse work, in the existing sequence

1. LZWDecode and RunLengthDecode are now integrated in the existing content filter chain; retain the source decoders as behavioral references and differential-test edge cases rather than duplicating them.
2. Before text extraction, port the glyph-name and standard encoding tables, then CMap parsing/lookup as separate, testable increments.
3. Use source inline-image and content-processor cases when implementing the next content-stream capability; keep the existing operation representation.
4. Revisit font, image, color/shading, editing, and incremental writer candidates only when their current go-pdf layer is ready.

No source implementation is considered integrated merely because it appears in this inventory; implementation status changes only with code, tests, and verified results.

## 179. Bounded RunLengthDecode support

- Add RunLengthDecode / RL to the existing internal/content.Decode filter chain; do not introduce a parallel decoder package or alter the public API.
- Use a validation/counting pass before allocation, then reserve the exact decoded output size and perform a single bounded materialization pass. Reject missing EOD markers, truncated literal/repeat packets, platform-size overflow, and output-budget excess.
- Preserve the existing shared intermediate-buffer reservation lifecycle so chained filters release prior-stage reservations only after the next stage has been safely materialized.
- Cover literal packets, repeat packets, aliases, malformed streams, exact output limits, and reservation release with focused tests.
- Treat the reference decoder as a behavior guide, not code to copy: its append-per-byte growth and lack of an output budget are intentionally not retained.
- LZWDecode is integrated with explicit EarlyChange=0/1 handling, a fixed-size prefix/suffix dictionary, phrase scratch storage, and the existing bounded output-buffer reservation path.
- The reference implementation's unbounded bytes.Buffer.ReadFrom and additional x/image dependency were intentionally avoided; PDF LZW is implemented in the existing internal/content layer.
- Validation status: focused tests and full CI are pending for the latest commit.

## 180. Bounded PDF LZWDecode support

- Add LZWDecode / LZW to the existing internal/content filter chain without introducing an external decoder dependency or changing the package layout.
- Implement MSB-first 9-to-12-bit codes, clear/EOD handling, dictionary saturation, the KwKwK case, and PDF EarlyChange=0/1 semantics; default EarlyChange to 1 and reject other values.
- Store dictionary entries as prefix/suffix pairs and reconstruct only the active phrase in fixed scratch storage, avoiding one allocation per dictionary entry.
- Stream decoded phrases through the existing readBoundedWithBudget path so output growth is reserved before allocation and bounded by the document budget.
- Apply existing Predictor processing after LZW output, as required by PDF DecodeParms.
- Cover both EarlyChange thresholds through 12-bit dictionary saturation, standard-library interoperability for EarlyChange=0, the KwKwK case, clear-code reset, malformed/truncated streams, EOD enforcement, predictor integration, output limits, and reservation cleanup.
- Validation status: implementation and focused tests committed; wait for the push-triggered Linux/Windows CI run before marking verified.


## 181. 有边界的参考实现迁移阶段与退出条件

本阶段的目标是借鉴 penpilot-source 中对当前引擎有直接价值、且能独立验证的资料和算法；不是将参考仓库整体移植进 go-pdf。迁移工作必须服从现有架构和本计划的核心能力顺序。

### 本阶段纳入迁移范围（按依赖顺序执行）

1. **标准字体编码与 Glyph Name 数据**
   - 核对并按许可要求迁移 StandardEncoding、WinAnsiEncoding、MacRomanEncoding、MacExpertEncoding 等标准编码向量，以及确有必要的 Glyph Name 到 Unicode 数据。
   - 明确 Adobe Glyph List 名称、.suffix、uniXXXX / uXXXXX、多码点字形和别名的解析优先级；不得依赖 map 遍历顺序或让别名覆盖规范映射。
   - 数据表与解析规则分离；采用紧凑、只读的数据表示，避免初始化时构造大量重复字符串或多份反向表。
   - 测试覆盖标准编码边界、未定义槽位、别名、后缀、非法名称、多码点映射和确定性结果。

2. **CMap 基础能力与预定义映射**
   - 在字体/文本层需要时，迁移 CMap 解析与查找规则、预定义 CMap 及 CID 到 Unicode 的必要映射数据。
   - 将 CMap 语法解析与字体语义、CID/GID/Unicode 映射分离；明确 codespace、bfchar/bfrange、cidchar/cidrange、usecmap、垂直写入和继承行为的支持边界。
   - 对映射范围、递归 usecmap、输入大小和展开条目数设置明确上限；优先保留范围表达，不把大范围无条件展开成逐项 map。
   - 用规范样例、畸形输入、边界与差分测试验收；未实现的预定义 CMap 不得伪装成完整支持。

### 不纳入本阶段的整体移植承诺

- 不迁移参考仓库的完整字体渲染栈、SFNT/CFF/Type1 解析器或字体子集器；这些属于后续字体引擎建设，必须先确定独立的字体程序解析接口和资源预算。
- 不迁移完整图像、颜色、Pattern/Shading、表单、注释、签名、结构树、Reader 或 Writer 子系统。
- CCITT/JBIG2/JPX/DCT 等过滤器仅在本项目对应能力排期且许可、纯 Go、内存上限和安全边界完成评估后单独立项；不因参考实现存在就自动纳入迁移。
- 对 go-pdf 已有的解析、XRef、ReaderAt、Filter、Predictor、内容操作符、几何和 DisplayList 能力，只做差分验证与缺陷修复，不重复移植。

### 迁移实施与验收门槛

- 每次只推进一个可独立交付的子项；实施前核对源文件级版权/许可和目标代码边界，保留 Apache-2.0 归属声明。
- 迁移后的代码必须适配 go-pdf 的错误模型、不可变数据约束、纯 Go 目标、资源预算与现有包边界；不保留参考实现中无界展开、隐式全量分配或不确定行为。
- 每个子项必须具备规范/来源说明、正向测试、畸形输入测试、边界/资源测试及必要的差分测试，并通过完整测试和 CI 后才标记完成。
- 只有当第 1、2 项中确有必要的表与基础 CMap 能力完成，且许可和覆盖边界有文档记录，才关闭本迁移阶段。若某项经评估不值得迁移，应记录“不迁移及原因”，不为清单完成率而实现。
- 关闭后不再主动扫描参考仓库寻找下一批可搬运代码；参考仓库仅作为后续开发中的按需规范行为/回归样本来源。

### 迁移阶段之后的主线

迁移阶段关闭后，立即转入 go-pdf 自身的字体与文本引擎建设：先建立字体资源模型、编码链路（字符代码 -> CID/GID -> Unicode 的独立映射）、ToUnicode 与缺失映射诊断，再逐步推进字体度量、字体程序解析、文本布局和提取。后续是否借鉴参考实现，由具体缺口决定，不再以迁移作为阶段目标。


## 182. 标准 PDF 8-bit 字体编码向量

- 在独立的 `internal/font` 层纳入 Standard、WinAnsi、MacRoman、MacExpert、Expert、Symbol 与 ZapfDingbats 七种 256 槽位编码向量；不引入参考项目的字体对象模型或运行时依赖。
- 将每张向量固定为 `[256]string`，通过只读查询函数返回字形名称；空槽位和未知编码均显式返回未定义，不把缺失项猜测为 .notdef 或替代字形。
- 数据来源为 penpilot-source `pdf/FontEncodingTables.go`，保留 Apache-2.0 归属与完整许可证文本；该文件无独立文件级版权头，来源信息记录于 NOTICE。
- 本项仅迁移编码名称向量，不包含 Glyph Name 到 Unicode 的映射；AGL 数据与解析规则继续作为独立子项，避免把编码语义和 Unicode 语义混为一体。
- 参考向量中 WinAnsi 的 0x81、0x8D、0x8F、0x90、0x9D 被填为 bullet 替代符；这些位置按 PDF WinAnsi 规范恢复为空槽，避免把解码替代策略误当成编码定义。
- 验收：七种编码各 256 项由固定数组长度保证；覆盖每种编码的代表性槽位、Standard/WinAnsi 未定义槽位和未知编码；完整测试及 CI 由后续验证确认。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；GitHub Actions 平台验证仍待完成。


## 183. Adobe Glyph Name 到 Unicode 映射

- 纳入 Adobe-style Glyph Name -> Unicode 静态映射，使用按名称排序的固定数据表和二分查找，不构造全局可变 map，避免初始化分配与并发读写风险。
- 名称解析支持标准名称、点后变体后缀（如 `.alt`）、下划线复合名称、`uniXXXX...` UTF-16 序列（校验代理对）及 `uXXXXX` Unicode 标量形式。
- 复合名称逐段解析并限制总名称长度与段数；未知名称、空段、非法十六进制、孤立代理项、越界码点均明确失败，不输出 U+FFFD 伪装成功。
- 数据来源为 penpilot-source `pdf/NameToUnicodeTable.go` 的文本与 Zapf Dingbats 两张映射表；完整许可证及 NOTICE 归属沿用阶段 182 建立的 Apache-2.0 文件。
- 当前数据源按 Unicode 码点反向列出字形名，转换后按 glyph name 排序；数据中名称唯一、码点均为有效 Unicode scalar。此表不声称覆盖 Adobe Glyph List For New Fonts 的全部多码点别名；多码点序列由 `uni` 与下划线算法表达。
- 验收：标准名称、Zapf 名称、后缀、复合名称、BMP/补充平面算法名称、代理项异常和资源边界测试；完整测试与 CI 验证后标记完成。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 184. CMap 基础解析与紧凑映射模型

- 在 `internal/font` 建立独立 CMap 层，不依赖字体对象或渲染器；以 PDF 字节代码为键，明确区分 codespace、Unicode 映射和 CID 映射。
- 首批支持 codespacerange、bfchar、bfrange（顺序目标与数组目标）、cidchar、cidrange；UTF-16BE 目标校验代理项，拒绝奇数字节长度、孤立代理项及越界 CID。
- 区间映射保留为有序范围记录，不按范围长度展开 map；仅 bfrange 显式数组按 MaxArrayItems 展开。输入、条目数、源代码长度、数组长度均设上限。
- 提供 codespace 匹配、最长代码读取、Unicode 查找、CID 查找及防御性 codespace 副本；未知代码和未命中映射显式返回 false。
- usecmap 目前仅记录 BaseName，不隐式解析外部/预定义基表；递归解析、基表合并、垂直 CMap 语义和预定义 CMap 数据列为后续阶段，避免不受控递归和错误宣称完整支持。
- 迁移来源仅用于核对语法行为；实现为本项目独立代码，不复制参考仓库 CMap 对象模型。当前阶段不引入新的第三方数据集或依赖。
- 验收覆盖单/双字节 codespace、最长匹配、bfchar/bfrange、CID 映射、补充平面 Unicode、畸形代理项、重叠范围、块计数不匹配和资源上限。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；GitHub Actions 跨平台 CI 仍待完成。


## 185. Simple Font Encoding 与 ToUnicode 解析链

- 在现有 8-bit 标准编码向量、Glyph Name -> Unicode 与 CMap 基础层之上，建立简单字体编码的组合层，不引入 PDF 字体对象或渲染器依赖。
- 以固定 256 槽位保存有效字形名称；从预定义编码复制基向量，再按 PDF Differences 的顺序覆盖连续槽位。差异运行必须检查空名称、名称长度、NUL 与 255 槽位越界；后续运行覆盖先前运行，保持输入顺序语义。
- Unicode 解析优先使用 ToUnicode CMap；只有源代码未命中时才回退到有效 Glyph Name -> Unicode。未知字形名称不得伪造 Unicode，未定义编码槽位必须明确失败。
- 构造过程复制调用方提供的 Differences 切片内容，完成后不暴露内部数组，保证并发只读安全。
- 暂不处理 Type 0/CID 字体的多字节编码链、字体字典继承、BaseEncoding 默认规则判定、字体宽度与文本布局；这些需要后续字体资源模型统一承载。
- 验收覆盖基编码、连续 Differences、覆盖顺序、槽位边界、非法名称、调用方切片变更隔离、ToUnicode 优先级及 Glyph Name 回退；完成完整测试与 Linux/Windows CI 后再标记完成。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 186. Type 0 / CID 字体多字节字符映射

- 组合 Encoding CMap 与可选 ToUnicode CMap，支持从文本字节流按 codespace 最长匹配规则读取 1–4 字节字符码。
- Encoding CMap 必须具有 codespace 和 CID 映射；缺少 CID 映射的字符码作为未映射输入停止，不伪造 CID 0。
- ToUnicode 查询使用原始源字符码，并优先保留其 Unicode 语义；严禁把 CID 数值直接当作 Unicode。
- 提供单字符读取和受 maxGlyphs 限制的前缀解码接口；结果保留源字符码、CID、Unicode 与 Unicode 是否存在的标志。
- 不负责 CIDToGIDMap、字体程序、垂直排版、WMode、预定义 CMap/UseCMap 继承及字体字典装配；这些留待字体资源与渲染层统一设计。
- 验收覆盖混合长度 codespace、CID char/range 既有映射、ToUnicode BMP/补充平面、无 ToUnicode 时不推断 Unicode、未映射码停止、输出数量限制及空输入。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 187. CIDToGIDMap 字符标识到字形索引映射

- 独立实现 CID -> GID 映射，不把 CID 与 GID 混为同一命名空间；为 PDF `/Identity` 提供显式 identity mapper。
- 支持 CIDToGIDMap 流的连续大端序 16-bit GID 表；奇数字节长度拒绝，流字节数由调用方上限约束，默认上限 16 MiB。
- 对流映射表越界 CID 返回未命中，不默认为 GID 0；identity 映射仅接受 16-bit GID 可表达的 CID。
- 映射数据构造时复制为内部 uint16 表，查询只读；不暴露底层切片。
- 本阶段不负责字体程序解析、GID 有效性校验、CIDFont 字典解析或 CIDToGIDMap stream 解压；输入应为 PDF stream filters 解码后的字节。
- 验收覆盖大端序、0/最大 GID、Identity 边界、奇数字节、空表、超限及越界 CID。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 188. Type 0 字体字符解析统一链路

- 新增统一解码器，将原始字符码读取、Encoding CMap 的 CID 映射、CIDToGIDMap 的 GID 映射与可选 ToUnicode 结果组合为单个字符记录。
- 保持 Code、CID、GID、Unicode 四个字段的语义独立；不通过 CID 或 GID 数值推断 Unicode。缺少 ToUnicode 项不阻止有效字形被解析。
- 当字符码没有 CID 映射或 CID 没有 GID 映射时，停止并仅返回此前完整解析的前缀；不将缺失项伪装成零号字形。
- Decode 通过 maxGlyphs 限制结果数量；单字符 Code 由 CMap 复制，避免引用调用方输入缓冲区。
- 不引入字体字典、字体程序、GID 范围校验、字宽与布局依赖；这些作为独立后续层建设。
- 验收覆盖混合长度字符码、CID/GID 非恒等映射、ToUnicode 命中与缺失、GID 缺失截断、构造参数校验和数量上限。
- 状态：实现与测试已提交；等待用户完整测试及 CI 结果。


## 189. CMap writing mode (WMode)

- Parse the PostScript CMap `/WMode 0 def` and `/WMode 1 def` declaration, retaining the PDF default of horizontal mode when the entry is absent.
- Expose read-only `WritingMode()` and `IsVertical()` accessors so Type 0 font assembly and later text layout can distinguish horizontal and vertical CMaps without inferring direction from character codes or CIDs.
- Reject values outside 0/1, non-integer values, missing `def`, and duplicate declarations instead of silently selecting an ambiguous mode.
- This stage reports writing mode only; vertical displacement metrics (`DW2`/`W2`), vertical origins, glyph positioning, and predefined CMap/UseCMap inheritance remain separate work.
- Tests cover default, explicit horizontal/vertical, malformed values/operators, duplicate declarations, and nil receiver behavior.
- Status: implementation and regression tests committed; local execution is unavailable in this GitHub-only editing session.


## 190. Predefined Type 0 identity Encoding CMaps

- Add explicit support for the built-in `Identity-H` and `Identity-V` Encoding CMaps without loading an external CMap stream.
- Both maps accept exactly two-byte big-endian character codes and map each code to the numerically identical CID using one compact range, not a 65,536-entry expansion.
- Return writing direction as separate metadata; Identity-V does not change CID values and is not a complete vertical text-layout implementation.
- Reject all other predefined names rather than silently substituting identity behavior. Custom CMap streams and other Adobe predefined CMaps remain separate work.
- Tests cover endpoints, representative CIDs, code length rejection, writing-mode distinction, unsupported names, and composition with the existing Type 0 CID/GID decoder.
- Status: source and regression tests committed. Tests have not been executed in this GitHub-only editing session.


## CID range off-by-one regression clarification

- Keep the CMap parser's standards-compliant rule: the numeric operand after a `begincidrange` interval is the CID for the first source code, not a one-based offset.
- Align the Type 0 range regression fixture with its asserted first CID (41), then assert 41/42/43 for the three consecutive source codes.
- Do not add one in `LookupCID` or while parsing the range; that would shift every valid CID range and break compatibility.
- Status: regression fixture and architecture note committed; execution remains pending local Go test access.


## 191. CIDFont horizontal width model

- Parse the CIDFont `/W` array in both standard forms: `firstCID [w1 ... wn]` and `firstCID lastCID width`.
- Parse optional `/DW`; when absent, use the PDF default width 1000.
- Preserve constant-width ranges compactly and retain explicit array widths only for the entries supplied by the file; use sorted ranges and binary search for lookup.
- Reject malformed array structure, non-integral or out-of-range CIDs, descending/overlapping intervals, negative/non-finite widths, and explicit width entry counts exceeding configurable `MaxEntries`.
- Accept already-resolved syntax objects only. PDF indirect-reference resolution, font dictionary assembly, vertical `/W2` and `/DW2`, and text positioning remain separate integration work.
- Regression tests cover both /W forms, default behavior, malformed input, overlap, integer overflow, and resource budget boundaries.
- Status: implementation, tests, and architecture documentation committed; awaiting user execution of the full Go test suite.


## 192. CIDFont vertical metrics

- Parse `/DW2` as the default vertical origin-Y and vertical displacement-Y pair; absent values use the PDF defaults `880` and `-1000`.
- Parse both `/W2` forms: `firstCID [w1y v1x v1y ...]` and `firstCID lastCID w1y v1x v1y`.
- Preserve signed finite values, exposing vertical displacement Y and vertical origin X/Y as a named metric.
- Keep constant metric ranges compact, sort for binary-search lookup, reject overlaps, malformed triples, CID overflow, and excessive explicit entries.
- Accept already-resolved syntax objects only. Indirect-reference resolution, font dictionary assembly, vertical text-matrix advancement, and integration with the content interpreter remain subsequent work.
- Regression tests cover both forms, PDF defaults, signed metrics, malformed data, overlap, overflow, and entry-budget boundaries.
- Status: implementation, tests, and architecture documentation committed; awaiting user execution of the full Go test suite.

 
## 193. Unified Type 0 font runtime model

- Introduce `CIDFontMetrics` as a single query surface for horizontal width and vertical displacement/origin, with PDF defaults when a table is absent.
- Introduce `Type0Font` to combine the Type 0 Encoding/ToUnicode character map, descendant CID metrics, and optional CIDToGIDMap.
- Preserve source code, CID, Unicode, and GID as distinct namespaces in each decoded glyph.
- Make GID optional so CIDFontType0 outline backends are not incorrectly forced through a TrueType CIDToGIDMap.
- Return both horizontal and vertical metrics per glyph; writing mode is derived from the Encoding CMap.
- Tests cover Identity-V mapping, ToUnicode, identity GID mapping, default metrics, and a font with no GID map.
- Status: runtime assembly model, tests, and architecture documentation committed. PDF font dictionary parsing and stream decoding remain subsequent integration tasks.

 
## 194. Type 0 PDF font dictionary assembly

- Parse a fully resolved Type 0 font dictionary and validate its Type/Subtype/BaseFont fields.
- Require exactly one descendant CIDFont and validate descendant Type, CIDFontType0/2 subtype, BaseFont, and CIDSystemInfo.
- Support Identity-H/V names and bounded Encoding/ToUnicode stream parsing through an explicit stream-decoder callback.
- Assemble /W, /DW, /W2, /DW2 into the unified metric model.
- Support CIDFontType2 Identity or stream CIDToGIDMap; default to Identity when omitted. Do not invent GIDs for CIDFontType0.
- Reject unresolved references and unresolved Encoding usecmap bases; stream decoding and reference expansion remain explicit document-layer responsibilities.
- Tests cover valid dictionary assembly, stream-backed CMaps and metrics, both descendant subtypes, malformed dictionaries, decoder requirements, and output budgets.
- Status: parser and tests committed; local execution of the new Go tests is pending.

 
## 195. Page Font resource to Type 0 runtime integration

- Add `Document.PageType0Font` and cancellable `PageType0FontContext` to resolve named page Font resources, including inherited resources.
- Expand indirect references throughout the selected font dictionary and descendant graph using bounded reference traversal.
- Reuse the document's existing Filter/DecodeParms parser and PDF stream decoder for Encoding, ToUnicode, and CIDToGIDMap streams.
- Charge decoded font stream buffers to the shared document decoded-byte budget and preserve resource-limit error classification.
- Add end-to-end PDF fixture coverage for indirect font/descendant/stream references, ToUnicode extraction, CIDToGIDMap lookup, and CID width.
- Status: page-resource assembly API and integration tests committed. Text-showing operator interpretation and glyph positioning remain subsequent work.


## 196. Type 0 text-showing and text-positioning interpreter

- Add a document-level \`TracePageText\` API that consumes the existing decoded page content operations and resolves selected page Type 0 font resources.
- Interpret text object boundaries, font selection, text-state parameters, text and line matrices, line movement, and string/array text-showing operators.
- Emit per-glyph source code, CID/GID, optional Unicode, font size, user-space origin, writing mode, and transformed advance.
- Apply horizontal glyph widths, character/word spacing, horizontal scaling, rise, and \`TJ\` numeric adjustments; use vertical metrics for vertical writing.
- Bound emitted glyph records and reject malformed operands, invalid state transitions, missing font selection, and undecodable character codes.
- Add end-to-end PDF tests for a Type 0 glyph, glyph positioning/advance, \`TJ\` adjustment, and glyph-event budget.
- Status: initial Type 0 extraction/layout path committed. Outline loading, painting semantics, and broad operator conformance remain future work.


### 197. Vertical Type 0 glyph placement and text-state metadata

- Extend glyph events with the actual vertical glyph origin, distinct from the text pen origin, using CIDFont \`/W2\` and \`/DW2\` origin metrics.
- Apply character spacing to vertical displacement in the PDF-defined direction; retain word spacing only for the applicable one-byte space code.
- Include the active text rendering mode in each glyph event.
- Compute transformed advances from the text matrix linear component and reject non-finite glyph coordinates before emission.
- Add real-PDF integration tests for vertical origin/advance, character spacing, horizontal scaling, and rendering-mode propagation.
- Status: implemented; full rendering/painting integration remains future work.


### 198. Text-state integration with q/Q

- Implement bounded graphics-state snapshots in the text tracer for font selection, font size, character/word spacing, horizontal scale, leading, rise, and rendering mode.
- Restore text-state parameters on \`Q\` without restoring text and text-line matrices.
- Reject invalid q/Q operands, underflow, unbalanced saves, and stack-depth overflow.
- Add integration tests proving text-state values restore while the text pen position continues forward.
- Status: implemented; graphics CTM and full painting integration remain separate follow-up work.


### 199. Text tracing with the current transformation matrix

- Interpret \`cm\` in the text tracer and keep CTM independent from text and text-line matrices.
- Save and restore CTM through the existing bounded \`q\`/\`Q\` graphics-state stack.
- Expose both user-space and CTM-transformed glyph origins and advances in each text event.
- Reject non-finite CTM concatenation and transformed glyph coordinates.
- Add integration coverage for CTM scale/translation composition and CTM restoration across \`Q\`.
- Status: implemented; raster device mapping and actual glyph painting remain separate.


### 200. Bounded SFNT directory and random-access table reader

- Parse supported single-face SFNT headers and table directory records from `io.ReaderAt`.
- Bound table count, directory bytes, and individual table reads.
- Reject unsupported flavors, TTC collections, duplicate tags, directory overlap, and out-of-file table ranges.
- Keep table payloads lazy and return caller-owned buffers from bounded reads.
- Add malformed-directory, duplicate-tag, short-read, and table-budget tests.
- Status: implemented as the SFNT directory/access foundation; table-specific parsing, checksums, TTC, and glyph outlines remain future work.


### 201. TrueType core horizontal metric tables

- Parse and validate the 54-byte `head` table, including magic, units-per-em, bounding box, and `indexToLocFormat`.
- Parse version 1.0 `maxp` glyph count and `hhea` horizontal metrics header.
- Cross-check `numberOfHMetrics` against `numGlyphs` and bound `hmtx` reads from the validated counts.
- Resolve per-GID advance widths and left side bearings, including the shared final advance width rule.
- Test malformed headers, invalid counts, truncated metric arrays, and out-of-range GIDs.
- Status: implemented; `loca` and `glyf` outline parsing remain future work.


### 202. TrueType loca glyph offset index

- Decode short `loca` offsets as unsigned 16-bit values multiplied by two and long offsets as unsigned 32-bit values.
- Derive the required boundary count from validated `maxp.numGlyphs`; use `head.indexToLocFormat` to select the representation.
- Require the companion `glyf` table and validate monotonic offsets and the final range against its declared length.
- Expose immutable half-open per-GID byte ranges; equal offsets identify empty glyphs.
- Test both formats, empty glyphs, truncated arrays, descending offsets, out-of-range offsets, and GID bounds.
- Status: implemented; simple and composite `glyf` outline decoding remains future work.


### 203. TrueType simple glyph outline decoding

- Add bounded random-access reads of SFNT table subranges so one glyph can be loaded without allocating the complete `glyf` table.
- Decode simple glyph headers, bounds, contour endpoint indices, instruction bytes, point flags and repeat runs.
- Decode X/Y short-vector and signed-word deltas, accumulate checked design-unit coordinates, and retain on-curve flags.
- Return contour boundaries and points in a stable intermediate representation; recognize empty glyph ranges.
- Enforce per-glyph byte, contour, point and instruction budgets; reject malformed flags, truncated streams, invalid endpoints and coordinate overflow.
- Keep this low-level API focused on simple glyphs; composite records are handed to the separate bounded composite parser and expansion API.
- Status: implemented with regression fixtures; composite expansion is tracked separately.


### 204. TrueType simple contour to quadratic path conversion

- Normalize each simple glyph contour into independent move/line/quadratic/close path commands.
- Apply TrueType contour start selection: first on-curve point, otherwise last on-curve point, otherwise the implied midpoint of the first and last off-curve points.
- Insert implied on-curve midpoints between consecutive off-curve points, including wraparound at the contour boundary.
- Preserve quadratic control points and half-unit implied coordinates without prematurely converting to cubic curves.
- Validate contour endpoint ordering, point assignment, empty glyphs, single-point contours, and multiple contours.
- Keep path conversion independent of SFNT loading; callers can pass simple glyphs directly or first expand composite glyphs with `ExpandTrueTypeGlyph`.
- Status: implemented with focused contour conversion regression tests; renderer integration remains future work.


### 205. TrueType composite component record decoding

- Parse component GID, continuation and instruction flags, and byte/word argument encodings.
- Distinguish signed XY offsets from unsigned parent/child point indices.
- Decode uniform scale, independent X/Y scale, and 2×2 F2Dot14 transforms.
- Validate reserved/conflicting flags, component GID bounds, truncated arguments/transforms/instructions, and trailing data.
- Bound glyph bytes, component records, and instruction bytes.
- Preserve flags and raw placement semantics for the subsequent outline-expansion stage.
- Status: component record parsing is implemented with focused tests; recursive expansion and placement are tracked in item 206.


### 206. TrueType composite outline expansion

- Add a unified `ExpandTrueTypeGlyph` entry point that dispatches simple glyphs through the existing decoder and recursively expands composite components.
- Apply component 2×2 transforms to child points, then resolve either signed XY placement or unsigned parent/child point matching.
- Respect scaled and unscaled component offset flags, optional XY grid rounding, and the currently selected unscaled default when neither offset flag is present.
- Append transformed points and contour endpoints while preserving on-curve flags and the composite glyph's declared bounding box and instructions.
- Detect active-chain cycles and enforce independent recursion-depth, total component-instance, total point, per-glyph point/contour, glyph-byte, and instruction-byte budgets.
- Reject invalid point matches and transformed coordinates outside the supported int16 design-unit representation.
- Make expanded composite output directly consumable by the existing quadratic path converter.
- Defer fractional transformed point retention, TrueType hint execution, and direct PDF renderer painting. Composite glyph trailing alignment is restricted to a single zero byte, with positive and negative fixtures.
- Add `ExpandTrueTypeGlyphWithMetrics` to resolve the unique `USE_MY_METRICS` component, including nested inheritance; retain the composite's own `hmtx` metric when no component is marked and reject multiple marked components.
- Status: metric-aware API, bounded inheritance resolver, and regression fixtures committed; local execution remains unavailable in the GitHub-only editing session.
- Status: implementation and focused fixtures committed; this change's Go test execution has not been run in the current remote-editing session.



### 207. TrueType fractional composite outline precision

- Add a separate float64 point/glyph representation; retain the existing int16 expansion API unchanged.
- Preserve fractional coordinates across nested F2Dot14 component transforms, scaled offsets, and point matching.
- Apply `ROUND_XY_TO_GRID` only to XY component placement offsets; do not round transformed outline points at each nesting level.
- Convert precise glyphs directly to the shared quadratic `TrueTypePath` representation, preserving fractional control and implied midpoint coordinates.
- Retain recursion, component, point, contour, glyph-byte, and instruction budgets; reject non-finite and excessive coordinates.
- Tests cover nested half-scale transforms, legacy integer API compatibility, fractional path controls, and budget/input failures.
- Status: implementation and regression tests committed; this GitHub-only editing session has not executed Go tests.


### 208. Integrate precise TrueType outlines with USE_MY_METRICS

- Add `ExpandTrueTypeGlyphPreciseWithMetrics` so precise composite outlines and inherited horizontal metrics are resolved through one call.
- Reuse the existing bounded metric resolver rather than duplicating component-selection logic.
- Preserve nested metric inheritance, multiple-marker rejection, missing-metric rejection, and cycle/depth limits.
- Align precise expansion total-point accounting with the established integer expansion semantics: charge decoded leaf points once and do not double-charge composite concatenation.
- Add regression coverage for nested precise outline + metric inheritance and fractional point-matching alignment.
- Status: implementation and focused regression tests committed; full-suite execution was reported passing by the user for the immediately preceding revision, not yet rerun for this change.


### 209. TrueType precise glyph to PDF user-space conversion

- Add a single conversion boundary that accepts a high-precision outline, its resolved horizontal metric, units-per-em, font size, and baseline origin.
- Apply the same `fontSize / unitsPerEm` factor to outline points, advance width, and left side bearing to prevent inconsistent text layout and painting scales.
- Translate outline points to the supplied PDF user-space baseline without mutating source glyph data.
- Keep the default y-up orientation: TrueType design coordinates and default PDF user space are both y-up; do not introduce an implicit vertical flip.
- Support signed font sizes for mirroring and zero font size for degenerate output; reject invalid units-per-em and non-finite inputs/results.
- Add regression coverage for fractional outlines, shared metric scaling, baseline translation, mirroring, zero-size output, and invalid values.
- Status: implementation and focused regression tests committed; this GitHub-only editing session has not executed Go tests.


### 210. Type 0 character to PDF TrueType glyph resolution

- Join the existing Type 0 source-code decoder, Encoding CMap, CID, and CIDToGIDMap with precise TrueType composite outline expansion.
- Convert the precise outline using the embedded font's units-per-em and the caller's PDF baseline origin.
- Preserve the PDF CIDFont /W or /DW width as the authoritative horizontal text displacement; do not substitute the embedded TrueType hmtx advance width.
- Retain the resolved TrueType left side bearing and USE_MY_METRICS component inheritance for outline-side metrics.
- Convert /W2 and /DW2 vertical advance and origin values from PDF text-space units using fontSize / 1000.
- Return the consumed source-code length when outline resolution fails after successful character decoding.
- Add tests for horizontal PDF widths differing from hmtx, vertical metrics, missing GID mappings, invalid sizes, and nil inputs.
- Status: implementation and focused tests committed; full-suite execution has not been performed in this GitHub-only editing session.


### 211. Embedded CIDFontType2 FontFile2 program integration

- Parse the descendant FontDescriptor /FontFile2 stream through the existing bounded stream decoder.
- Retain an owned copy and validate the payload as a single-face TrueType SFNT.
- Build the bounded TrueType horizontal metrics and loca indexes needed for precise glyph expansion.
- Expose the parsed program from Type0FontResource and provide a resource-level ResolveTrueTypeGlyph convenience API.
- Keep CIDFontType0, missing FontFile2, CFF/FontFile3, and TTC collection support as explicit separate boundaries; do not block text decoding when outlines are unavailable.
- Test valid embedded program indexing, ownership isolation, malformed SFNT, and SFNT directory budget enforcement.
- Status: implementation and focused tests committed; execution awaits the repository test run.


### 212. Type 0 writing-mode-specific PDF text displacement

- Apply horizontal /W and /DW metrics only in horizontal writing mode, producing displacement (w0, 0).
- Apply vertical /W2 and /DW2 metrics only in vertical writing mode, producing displacement (0, w1y) and the configured vertical origin.
- Keep both metric tables available on the decoded glyph model for inspection, but do not apply inactive writing-mode metrics to text positioning.
- Add regression assertions for zero cross-axis displacement in both writing modes.
- Status: implementation, regression tests, and architecture note committed; Go test execution is environment-dependent and must be reported separately.


### 213. Page text trace reuse and focused regression coverage

- Cache immutable Type 0 runtime fonts by resource name within one TracePageText call, avoiding repeated font dictionary/CMap/SFNT assembly across repeated Tf selections.
- Keep the cache operation-local so no document-global state or additional concurrency contract is introduced.
- Add focused horizontal and vertical glyph-position tests, including text-matrix and CTM transforms, character spacing, rise, and vertical origin.
- Add event-budget and truncated-code error tests plus an Identity-H fuzz target.
- Status: implementation and regression tests committed; local Go execution remains unavailable in this GitHub-only session.


### 214. Type 0 TrueType glyph outlines in page DisplayList

- Connect TracePageText events to the page's Type 0 FontFile2 resolver.
- Preserve quadratic TrueType outline segments in display commands instead of rasterizing or flattening them.
- Apply text matrix, horizontal scaling, vertical origin, and CTM once; retain page display transform separately.
- Retain glyph identity, Unicode, resource, and rendering-mode metadata.
- Enforce an aggregate per-page outline segment budget and add explicit display-space builder.
- Status: implementation and API committed; local Go execution unavailable in the GitHub-only session.


### 215. DisplayList glyph command contract regression coverage

- Add direct package tests for appending a text glyph command and preserving font resource, source code, CID/GID, optional Unicode, font size, writing mode, rendering mode, and fill/stroke flags.
- Verify quadratic outline control and endpoint coordinates survive the backend-neutral display model without flattening.
- Pin the segment-kind ordering to the normalized TrueType path command sequence so future enum edits cannot silently reinterpret outlines.
- Status: focused regression tests and architecture note committed; full-suite execution remains unverified in this GitHub-only editing session.


### 216. Rotated glyph horizontal-scale transform regression

- Define the transform order explicitly: glyph-local horizontal scaling precedes text-matrix and graphics-CTM composition.
- Cover a 90-degree text rotation where the local horizontal axis maps into device Y, requiring the composed `B` coefficient to carry the horizontal scale.
- Correct the transformed-point expectation to match the affine composition and retain the separate vertical-writing scale regression.
- Status: corrected focused regression and architecture contract committed; full Go test execution remains unverified in this GitHub-only editing session.


### 217. Reject text-clipping glyph modes until DisplayList models clipping

- Support direct glyph painting modes 0-3 with explicit fill/stroke flags.
- Reject modes 4-7 because their text-outline clipping effect cannot currently be represented by DisplayList; do not silently degrade their semantics.
- Reject out-of-range rendering-mode values defensively.
- Add table-driven tests for all eight PDF rendering modes and invalid values.
- Status: implementation, regression tests, and architecture boundary documentation committed; local Go execution remains unavailable in this GitHub-only session.


### 218. Preserve invisible text glyphs without outline dependencies

- Emit mode-3 glyph commands with complete text identity metadata and no painted outline.
- Avoid resolving embedded FontFile2 outlines for invisible text, preserving OCR/search text layers even when outline data is unavailable.
- Retain page transform and a zero-area origin bound without claiming visible geometry.
- Add regression coverage for metadata, source-code ownership, empty segments, paint flags, bounds, and transform.
- Status: implementation, focused tests, and architecture documentation committed; run the full Go suite after synchronization.

### 219. Convert quadratic glyph outlines for path raster backends

- Add a bounded adapter from backend-neutral quadratic `display.Glyph` commands to the existing flattened `display.Path` representation.
- Preserve fill/stroke intent and contour boundaries; leave stroke style sourced from the active PDF graphics state rather than inventing glyph-local style.
- Flatten quadratic segments with a caller-selected geometric tolerance, finite-coordinate validation, a subdivision-depth ceiling, and an aggregate output-edge budget.
- Reject malformed contour sequencing, non-finite geometry, unsupported segment kinds, and exhausted budgets instead of returning partial geometry.
- Status: implementation and focused regression tests committed; full Go suite and race/vet checks have not been run in this GitHub-only editing session.

### 220. Carry PDF stroke graphics state through glyph path conversion

- Extend the glyph-to-path adapter with an explicit options structure for tolerance, segment budget, line width, cap, join, miter limit, dash pattern, and dash phase.
- Copy stroke style into the resulting Path so existing path fill/stroke rasterizers can consume the same PDF stroke semantics as ordinary paths.
- Validate finite non-negative stroke width (zero is a valid PDF hairline), cap/join enums, miter limit, dash phase, and dash-array structure before returning a stroked path.
- Copy dash storage to prevent caller mutation from changing an emitted display path.
- Status: implementation and focused regression tests committed; run the complete Go test suite after synchronizing the branch.

### 221. Capture active PDF stroke state on text glyph events

- Enrich each Type 0 text glyph event with line width, cap, join, miter limit, dash array, and dash phase active at its text-show operator.
- Reuse the graphics-state trace so q/Q restoration and ExtGState inheritance stay consistent with ordinary path painting instead of maintaining a second independent state machine.
- Associate state snapshots by content-stream operator offset and defensively copy dash arrays per glyph event.
- Convert line width and dash metrics into page-user-space units using the same maximum CTM scale convention as ordinary path tracing.
- Preserve the captured stroke style on DisplayList Glyph commands for subsequent flattening/raster backends.
- Status: implementation and focused unit tests committed; full Go suite not run in this editing session.

- Add `Glyph.FlattenCapturedStroke` as the direct adapter from DisplayList glyph metadata to the existing path rasterizer, avoiding manual reconstruction of stroke options.

- Compatibility follow-up: the legacy `Glyph.Flatten` entry point supplies PDF default stroke parameters so pre-existing callers that only set the Stroke paint flag continue to receive a valid paintable path. Explicit options and captured-state APIs remain strict.

### 222. Implement PDF text clipping rendering modes 4–7

- Preserve BT/ET text-object identity and the ET operator offset on each emitted glyph event.
- Implement the fill/stroke paint combinations for rendering modes 4, 5, 6, and 7 while marking clipping glyphs.
- Flatten clipping glyph outlines into a deferred nonzero-winding clip path that becomes active at ET, not at the text-show operator.
- Add content-operator offsets to display commands and provide combined page display-list builders that merge path and text commands in source order.
- Carry active clip regions onto subsequent glyph/path commands and save/restore them across q/Q; ordinary path clip geometry continues to come from `TracePagePaths`.
- Add bounded clip-outline segment accounting and focused tests for ET activation, command ordering, clip lifetime, and q/Q restoration.
- Status: implementation and focused tests committed; full Go suite not run in this editing session.

### 223. Implement device-space PDF hairline strokes

- Treat a finite zero-width PDF path or captured glyph stroke as a one-target-unit hairline instead of rejecting it.
- Transform the centerline and active clip geometry into target space, then reuse the bounded stroke rasterizer with a one-unit stroke.
- Preserve PDF dash semantics by splitting dash runs in source user space before transforming hairline geometry.
- Keep negative and non-finite stroke widths invalid, and bound transformed path/clip copies with the existing stroke geometry budget.
- Add tests for target-space width, transformed clipping, user-space dash lengths, geometry-budget rejection, and invalid widths.
- Status: implementation and focused tests committed; full Go suite not run in this editing session.


### 224. Fuzz PDF hairline dash splitting and target-space conversion

- Add a Go fuzz target for the bounded hairline conversion boundary, including arbitrary short subpaths, closed contours, affine transforms, optional dash arrays/phases, and active clipping geometry.
- Assert successful conversions produce finite target-space path/clip coordinates, a one-unit stroke, and no remaining user-space dash state.
- Verify conversion preserves clip metadata and does not mutate caller-owned source geometry.
- Keep the conversion's aggregate geometry budget active during fuzzing so pathological dash expansion remains bounded.
- Status: fuzz target and architecture/development documentation committed; execution of the fuzz campaign requires a Go-enabled checkout.


### 225. Stabilize stroke join predicates for large finite coordinates

- Replace unscaled triangle cross products in stroke join hit-testing with a scale-normalized orientation sign.
- Avoid overflow in both coordinate subtraction and determinant multiplication, including opposite-sign coordinates near the finite float64 limit.
- Preserve winding-independent point-in-triangle classification and collinear boundary behavior.
- Add regression coverage for large finite triangles and extreme opposite-sign coordinates.
- Status: implementation, regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 226. Make round-join sector classification overflow-safe

- Replace squared-distance radius checks with `math.Hypot`, avoiding `Inf > Inf` false negatives for large finite coordinates.
- Normalize the point-to-vertex vector before the outer-sector cross-product sign checks, since only their signs are needed.
- Preserve the existing outer-sector semantics for clockwise, counter-clockwise, and near-collinear joins.
- Add regression tests for large finite points both outside and inside a round-join radius.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 227. Stabilize miter joins near reversing segments

- Replace determinant-division line intersection with the unit-direction bisector construction.
- Compute the miter ratio as `2 / |prev + next|`, avoiding cancellation in the line-intersection denominator near a reversal.
- Apply the miter limit before constructing the offset point; reject unrepresentable expansion and fall back to the bevel wedge.
- Use an FMA-based turn determinant for the orientation sign.
- Add regression tests for near-reversal fallback and ordinary right-angle miter coverage.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 228. Make round-cap radius checks overflow-safe

- Replace squared-distance comparisons for round start/end caps with `math.Hypot`.
- Avoid the `Inf <= Inf` false-positive that can admit points outside a cap when both squared values overflow.
- Add extreme finite-coordinate regressions for start-cap rejection, end-cap rejection, and large finite interior acceptance.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 229. Stabilize stroke-segment projection at extreme coordinates

- Normalize point-to-segment deltas before computing longitudinal projection and perpendicular distance, keeping dot/cross products bounded.
- When direct subtraction overflows for opposite-sign finite coordinates, scale coordinates before subtracting.
- Compare cap extensions and segment bounds in the same normalized coordinate scale.
- Add regressions for overflowing finite-coordinate projection and ordinary Butt/Square/Round cap boundaries.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 230. Reject invalid and degenerate stroke-segment predicates

- Validate sample coordinates, segment endpoints, segment length/direction, and radius before projection.
- Reject zero-length derived segments instead of allowing a zero-delta fast path to report coverage.
- Prevent NaN sample deltas or radii from bypassing ordered comparisons and being treated as covered geometry.
- Add regressions for NaN/Inf samples, invalid radii, zero-length segments, and the smallest representable non-zero segment.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 231. Enforce stroke contour-to-segment topology invariants

- Extract segment construction into `newStrokeSegment`, with explicit finite endpoint, delta, length, and direction validation.
- Treat a zero-length edge reaching segment construction as an invariant violation rather than silently skipping it and potentially desynchronizing contour vertices from segment indices.
- Preserve valid subnormal non-zero edges.
- Add regressions for zero-length construction and raster coverage equivalence after repeated-vertex normalization on open and closed contours.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 232. Reject non-finite derived stroke-join offsets

- Validate join samples, vertices, segment endpoints, directions, and positive lengths before evaluating join geometry.
- Reject bevel/miter offset vertices when finite source coordinates and radius overflow during offset construction; do not pass infinities or NaNs into triangle orientation predicates.
- Add regression coverage for overflowing offset construction and an ordinary finite bevel join.
- Status: implementation, focused regression tests, and documentation committed; the user's full-suite pass report predates this batch, and this batch has not been executed in a Go-enabled environment.


### 233. Stabilize miter ratio and bisector geometry near reversal

- Extract miter ratio and outward bisector calculation into `strokeMiterGeometry`.
- Use `math.Hypot` on the sum of adjacent unit directions; reject an exactly reversing pair with no defined bisector while preserving finite, large ratios for near-reversing directions.
- Add focused tests for right-angle geometry, near reversal, exact reversal, and finite ratio output.
- Status: implementation, focused regression tests, and documentation committed; the user's full-suite pass report predates this batch, and this batch has not been executed in a Go-enabled environment.



### 234. Bound aggregate fill-raster geometry

- Add an independent `MaxGeometryElements` budget for fill contours, active-clip descriptors, clip contours, and their source points.
- Validate aggregate geometry before allocating per-tile polygon descriptor slices or mutating the destination mask.
- Keep independent budgets for sample predicates, worst-case point visits, and retained geometry; all three costs must be bounded.
- Add exact-limit, over-limit, active-clip aggregation, point-traversal, and destination failure-atomicity regressions.
- Status: implementation, focused tests, and documentation committed. The user reported the full Go test suite passed before this batch; this batch has not been executed in a Go-enabled environment.



### 235. Reject non-finite fill geometry before rasterization

- Validate every fill and active-clip contour point for finite X/Y coordinates during the existing aggregate geometry preflight.
- Reject NaN and positive/negative infinity before clearing the destination mask or constructing polygon views.
- Add fill-contour and active-clip regressions that verify destination failure atomicity.
- Add a bounded fuzz target for finite contour geometry, optional active clips, and deterministic repeat rasterization.
- Status: implementation, regression tests, fuzz target, and documentation committed. Go execution remains pending in a Go-enabled checkout.


### 236. Ignore zero-area fill contours

- Make point-in-path skip contours with fewer than three non-collinear vertices, including collinear contours with three or more entries and contours made only from repeated vertices.
- Scale coordinate differences before cross-product tests to avoid overflow while detecting non-degenerate geometry.
- Preserve boundary-inclusive behavior for non-degenerate contours and both PDF fill rules.
- Add geometry-level tests for collinear/repeated contours and large finite non-degenerate input, plus a display raster regression.
- Status: implementation, tests, and documentation committed. The user's full-suite pass report predates this batch; Go execution remains pending.


### 237. Stabilize point-in-path orientation and ray crossings

- Replace raw determinant arithmetic with a scaled orientation-sign predicate shared by winding, even-odd crossing, and boundary tests.
- Determine even-odd ray crossings from edge orientation and Y direction instead of constructing a potentially overflowing intersection coordinate.
- Preserve boundary-inclusive behavior for both fill rules.
- Add large- and small-finite-coordinate regressions for interior and edge samples, plus an outside-point ray-crossing regression.
- Status: implementation, regression tests, and documentation committed. The user's full-suite pass report predates this batch; Go execution remains pending.


### 238. Normalize fill coordinates before orientation arithmetic

- Normalize finite coordinates before subtraction in orientation and zero-area contour predicates, avoiding overflow from opposite-sign extremes while preserving subnormal-scale geometry.
- Extend the large finite triangle regression to cover both fill rules and values at math.MaxFloat64.
- Status: implementation and regression committed; full Go suite pending user execution.


### 239. Self-intersection and scan-ray vertex semantics

- Add deterministic point-in-path regressions for a self-intersecting bow-tie contour, horizontal edges, scan rays aligned with vertices, and coincident contours with equal or opposite winding.
- Assert the distinct NonZero and EvenOdd outcomes without changing the established boundary-inclusive contract.
- Status: regression coverage committed; full Go suite pending execution in a Go-enabled checkout.


### 240. Repeated vertices and degenerate active clips in fill rasterization

- Verify that consecutive duplicate vertices and an explicit repeated closing point do not change supersampled coverage.
- Verify that a zero-area active clipping contour excludes all fill coverage, while the rasterizer continues to use the shared geometry predicate.
- Keep geometry-budget accounting based on source input size, not normalized polygon size, so adversarial input remains bounded before evaluation.
- Status: deterministic regression tests committed; full Go suite pending execution in a Go-enabled checkout.


### 241. Affine transform alignment for fill and active clips

- Add metamorphic raster tests comparing source geometry with explicitly transformed fill and clip contours under non-uniform scale, quarter-turn rotation, reflection, and shear.
- Replace per-sample inverse mapping with one-time forward transformation of fill and active-clip contours into target space. Samples and both geometry classes now share the exact same coordinate space and transformed vertex values.
- Validate all transformed coordinates before clearing the destination mask; reject affine overflow without partial writes.
- Retain invertibility validation for API compatibility and retain bounded source-geometry accounting before transformed polygon allocation.
- Add a failure-atomic regression for transform overflow.
- Status: implementation and regression coverage committed. Full Go test execution remains pending in a Go-enabled checkout.

### 242. Reject non-finite active clipping geometry in stroke rasterization

- Validate every point in every active clipping contour before polygon conversion and before destination-mask mutation.
- Return a diagnostic identifying the active clip, contour, and point for NaN or positive/negative infinity.
- Preserve failure atomicity by verifying rejected clipping geometry leaves the caller's destination bytes unchanged.
- Add table-driven regression coverage for all three non-finite classes.
- Status: implementation, regression tests, and architecture/development documentation committed; Go test execution remains unverified in this GitHub-only editing session.


### 243. Fuzz affine fill and active-clip equivalence

- Add a bounded Go fuzz target varying all six affine matrix coefficients.
- Compare rasterizing source-space fill and active-clip geometry through the transform against explicitly transformed geometry rasterized with identity.
- Compare complete output masks, not selected pixels, and skip singular or unsupported transforms.
- Retain fixed regression coverage for named transforms and failure-atomic transformed-coordinate overflow.
- Status: fuzz target and architecture documentation committed; full Go suite and a dedicated fuzz run remain pending.


### 244. Fuzz affine stroke raster determinism

- Add a bounded Go fuzz target for stroke contours under invertible affine transforms.
- Vary line caps, line joins, miter limits, optional dash patterns, and active clipping contours.
- Compare complete coverage masks across repeated rasterizations of identical inputs.
- Bound input length, tile dimensions, and supersampling; skip singular transforms.
- Status: fuzz target and architecture documentation committed; full Go suite and dedicated fuzz execution remain pending.


### 245. Restore stroke clipping polygon conversion helper

- Restore the contour-to-polygon view helper required by stroke active-clip rasterization after its former location in the fill rasterizer was removed as obsolete.
- Keep the helper owned by the stroke rasterizer so fill implementation cleanup cannot silently break stroke compilation.
- Existing active-clip coverage and non-finite-clip failure-atomic regressions exercise the call path.
- Status: compile regression fixed; user-reported full Go suite passes.


### 246. Remove stroke clip helper symbol dependency

- Inline the small contour-to-polygon conversion at the active-clip call site in RasterizePathStrokeMask.
- Remove the standalone rasterPolygonContours symbol so the stroke rasterizer no longer depends on a helper whose former fill-owned location was removed.
- Preserve the existing rule that contours with fewer than three points do not form clipping polygons.
- Status: symbol dependency removed; user-reported full Go suite passes.


### 247. Fuzz stroke dash segmentation output invariants

- Generate bounded finite polylines, closed/open topology, positive even-length dash patterns, and positive/negative phases.
- For successful segmentation, assert run/closed-flag topology agreement, at least two points per run, finite coordinates, no adjacent duplicate points, and output accounting within the supplied geometry budget.
- Treat explicit precision and budget rejections as valid defensive outcomes rather than fuzz failures.
- Status: fuzz target committed; full Go suite and dedicated dash fuzz execution await verification.


### 248. Verify periodic dash-phase equivalence

- Strengthen stroke dash fuzzing with a metamorphic invariant: adding an integer multiple of the complete dash period must preserve generated on-runs, closed flags, and every output coordinate.
- Use bounded binary-fraction dash lengths and phases so the periodic comparison does not conflate the invariant with unrelated decimal-rounding differences.
- Status: metamorphic assertion committed; full Go suite and dedicated fuzz run await verification.


### 249. Verify dash invariance under zero-length edge insertion

- Extend the bounded stroke dash fuzz target by duplicating every input vertex, thereby inserting zero-length edges without changing the represented path.
- Require exact equality of successful dash runs, closed flags, and generated coordinates between original and duplicated paths.
- Treat a new precision or budget error on the equivalent duplicated path as a regression.
- Status: metamorphic assertion committed; full Go suite and dedicated fuzz run await verification.


### 250. Support odd-length PDF stroke dash arrays

- Apply PDF's odd-length dash-array repetition semantics without allocating a duplicated pattern slice.
- Keep dash/gap parity continuous across the repeated-array boundary and normalize phase against the effective repeated period.
- Apply odd-length semantics consistently in the `d` graphics-state operator, `/D` ExtGState parser, ordinary stroke rasterization, and zero-width hairline conversion; reject effective-period overflow.
- Add graphics-state, ExtGState, geometry, raster, and hairline regressions for odd-length arrays; preserve rejection of negative, non-finite, zero-period, and overflowing patterns.
- Status: implementation and regression tests committed; execution of the Go test suite remains to be verified in the current environment.


### 251. Make dash segmentation reject malformed internal inputs safely

- Make dash-state construction return validation errors rather than discarding them.
- Validate at the segmentation boundary, including when the input has no contours, so malformed patterns cannot reach modulo-by-zero, invalid indexing, or a non-progressing all-zero state loop.
- Reuse the validated initial state by value for each subpath, retaining independent phase restart semantics.
- Add table-driven tests for empty/all-zero patterns, negative/non-finite entries, non-finite phases, and even/odd effective-period overflow; verify both empty and non-empty contour inputs fail atomically.
- Status: implementation, regression tests, and architecture/development documentation committed; Go test execution remains to be verified after this batch.


### 252. Harden dash transitions at closed seams and zero-length entries

- Add deterministic coverage for zero-length dash entries, zero-length gaps, and transitions where adjacent on-intervals must remain one run.
- Verify closed-subpath seam joining when a dash crosses the closure point, and preserve closed topology when one dash covers the complete perimeter.
- Extend dash-segmentation fuzz inputs to include zero-valued entries while maintaining a positive effective period; retain phase-periodicity and zero-length-edge metamorphic checks.
- Status: regression cases, fuzz-input expansion, and documentation committed; Go test execution remains to be verified after this batch.


### 253. Include dash metadata in stroke geometry resource budgets

- Charge dash-array entries against the stroke segmentation budget so very large arrays cannot bypass the resource limit merely because the path has few points.
- Include the pattern in both ordinary stroke and hairline aggregate accounting, while preserving exact-budget behavior for empty paths.
- Add direct segmentation, rasterizer failure-atomicity, and hairline exact/over-limit regressions.
- Status: implementation, regression tests, and documentation committed; Go test execution remains to be verified after this batch.


### 254. Fuzz zero-length dash transitions and path-equivalence invariants

- Generate valid even-length PDF dash patterns containing zero-valued dash or gap entries while ensuring the effective period remains positive.
- Require insertion of duplicate consecutive vertices to preserve successful run geometry and closed flags exactly.
- Require adding one complete effective dash period to the phase to preserve all generated runs exactly, using binary-fraction inputs to avoid unrelated decimal-rounding differences.
- Retain bounded geometry accounting and treat explicit precision/budget rejections of the original input as valid defensive outcomes.
- Status: fuzz target and deterministic zero-entry seed committed; full Go suite and dedicated dash fuzz execution await verification.


### 255. Fuzz odd-length PDF dash-array repetition

- Extend the dash segmentation fuzz generator to produce both even- and odd-length arrays, including zero-valued entries.
- Exercise the PDF rule that an odd-length dash array is logically repeated once so dash/gap parity continues across the repetition boundary.
- Reuse the existing bounded-geometry, duplicate-vertex, and one-effective-period phase-equivalence invariants for both array forms.
- Add a deterministic odd-length seed containing zero entries.
- Status: fuzz generator and seed committed; full Go suite and dedicated fuzz execution await verification.

### 256. Interpret quote text-showing operators

- Implement the single-quote (`'`) operator as a text-line advance followed by string showing.
- Implement the double-quote (`"`) operator by applying word and character spacing, advancing the text line, then showing its string.
- Validate operand count, operand types, finite spacing values, and resulting line-matrix coordinates before emitting glyph events.
- Add end-to-end Type 0 PDF regressions for line positioning and character-spacing advances.
- Status: implementation and focused tests committed; Go suite execution after this batch remains to be verified.

### 257. Parse PDF simple-font Encoding objects

- Parse predefined simple-font Encoding names for Standard, WinAnsi, MacRoman, MacExpert, Expert, Symbol, and ZapfDingbats vectors.
- Parse Encoding dictionaries with optional BaseEncoding and Differences arrays, applying sequential glyph-name assignments and numeric code resets.
- Keep subtype-specific missing-Encoding defaults supplied by the document/font layer; resolve indirect objects before calling the parser.
- Reject unsupported names, malformed object shapes, fractional/out-of-range character codes, names before the first code, and Differences runs that exceed code 255.
- Add table-driven tests for predefined names, default selection, Unicode fallback, Differences resets, and malformed arrays.
- Status: parser and focused tests committed; execution of the Go suite after this batch remains to be verified.

### 258. Parse PDF simple-font width arrays

- Parse the `/FirstChar` and `/LastChar` bounds and require `/Widths` to contain exactly one entry for each covered byte code.
- Apply the font descriptor's `/MissingWidth` to codes outside the explicit range; use zero when no descriptor default is supplied.
- Reject malformed bounds, mismatched array lengths, non-finite or negative widths, and incomplete width metadata.
- Expose immutable-by-contract width lookup, explicit-width presence, and the configured default.
- Add focused tests for range mapping, defaults, byte boundaries, and malformed inputs.
- Status: implementation and focused tests committed; execution of the Go suite after this batch remains to be verified.


### 259. Assemble resolved PDF simple-font dictionaries

- Add a document-independent SimpleFontResource model that combines validated /Subtype and /BaseFont metadata, the effective 8-bit Encoding vector, and the character-width table.
- Parse optional /Encoding through the existing predefined-name and /Differences parser; require the caller to provide the subtype-specific default when /Encoding is absent.
- Parse optional /FontDescriptor /MissingWidth together with /FirstChar, /LastChar, and /Widths; keep indirect-reference resolution in the document resource layer.
- Reject unsupported simple-font subtypes, malformed metadata, invalid descriptor shapes, and incomplete width ranges.
- Add focused tests for encoding/width composition, caller-supplied defaults, implicit widths, and malformed dictionaries.
- Status: parser and focused tests committed; Go test execution remains to be verified.


### 260. Resolve simple-font resources from pages

- Add Document.PageSimpleFont and cancellable PageSimpleFontContext APIs for named page Font resources, including inherited page resources.
- Resolve the selected font dictionary and nested Encoding and FontDescriptor references through the bounded reference resolver.
- Select StandardEncoding for Type1/Type3 and WinAnsiEncoding for TrueType by default, with Symbol and ZapfDingbats BaseFont exceptions; permit an explicit caller override.
- Preserve document task accounting, context cancellation, page-index/resource validation, and structured parse-error classification.
- Add end-to-end PDF tests for inherited resources, nested references, subtype defaults, explicit overrides, missing resources, and cancellation.
- Status: implementation and focused tests committed; Go test execution remains to be verified.


### 261. Decode simple-font character codes into glyph records

- Add a bounded-by-input-length, allocation-predictable conversion from simple-font byte codes to glyph records containing source code, byte offset, effective glyph name, Unicode mapping, and text-space width.
- Preserve the PDF mapping precedence: a matching ToUnicode CMap entry wins; otherwise use the effective simple-font encoding's glyph-name Unicode fallback.
- Keep undefined glyph names and Unicode mappings explicit rather than inventing replacement characters; absent width tables produce the documented zero-width fallback.
- Add tests for ToUnicode precedence, glyph-name fallback, undefined codes, optional tables, nil resources, and empty input.
- Status: implementation and focused tests committed; full-suite execution remains to be verified.


### 262. Trace simple-font text in page content streams

- Extend the page text interpreter to select either an assembled Type 0 font or a page-level simple-font resource while preserving existing Type 0 behavior and API compatibility.
- Emit simple-font glyph records alongside the existing Type 0 glyph field, retaining byte code, string offset, glyph name, Unicode fallback, and PDF width.
- Apply horizontal text displacement using font width, character spacing, word spacing, horizontal scaling, and the active text matrix; support the existing Tj, TJ, quote-operator, and graphics-state flow.
- Add an end-to-end PDF regression proving simple-font selection, Unicode fallback, widths, and successive glyph positions.
- Status: implementation and focused tests committed; execution of the Go test suite remains to be verified.


### 263. Parse and apply simple-font ToUnicode CMaps

- Resolve the optional simple-font /ToUnicode stream through the existing bounded font-object resolver.
- Decode its filter chain with a dedicated decoded-byte budget and parse it using the existing bounded CMap parser.
- Store the parsed map on SimpleFontResource and apply ToUnicode precedence during page text glyph decoding, retaining glyph-name fallback for unmapped codes.
- Reject malformed non-stream /ToUnicode values and malformed CMap programs with structured parse errors.
- Add a PDF-level regression for an indirect ToUnicode stream and verify both resource lookup and glyph decoding.
- Status: implementation and focused tests committed; Go suite execution after this batch remains to be verified.


### 264. Load embedded TrueType programs from simple-font descriptors

- Resolve /FontDescriptor /FontFile2 through the existing bounded indirect-object resolver and decode stream filters under a dedicated decoded-byte budget.
- Validate the decoded SFNT and construct the existing bounded TrueType metrics and loca indexes; retain the parsed program on the simple-font resource for subsequent glyph-ID and outline resolution.
- Reject /FontFile2 on non-TrueType simple fonts, non-stream values, malformed SFNT programs, and decoded payloads exceeding the configured limit.
- Add PDF-level integration tests for successful loading, malformed programs, and subtype mismatches.
- Status: implementation, integration regressions, and development-plan entry committed; new tests await execution.


### 265. Resolve embedded TrueType Unicode cmap entries to glyph IDs

- Parse supported Unicode cmap formats 4 and 12 from embedded SFNT data with strict directory, length, segment, and group bounds.
- Expose Unicode-scalar-to-GID lookup on TrueType font programs and attach the resolved GID to simple-font decoded glyphs when ToUnicode or glyph-name fallback yields one Unicode scalar.
- Preserve unmapped/multi-scalar characters as explicitly lacking a GID; do not guess from the 8-bit character code.
- Add cmap format 4/12 lookup and malformed-table regression tests.
- Status: implementation and focused tests committed; full suite awaits execution.


### 266. Resolve embedded TrueType glyph IDs into PDF-space outlines

- Add a single font-program entry point that expands a GID (including bounded composite expansion), resolves the effective horizontal metric including USE_MY_METRICS, and converts the precise quadratic outline plus metrics into PDF user-space units at a supplied baseline.
- Keep outline and advance scaling tied to unitsPerEm and font size; reject incomplete programs, invalid GIDs, malformed outlines, and non-finite transformations through existing validation paths.
- Add integration-level font-package tests covering resolved contours, baseline translation, metric scaling, and invalid GIDs.
- Status: implemented and committed; full suite awaits execution.


### 267. Render embedded TrueType simple-font outlines in page text display lists

- Extend BuildPageTextDisplayList to resolve simple-font Unicode-to-GID mappings and load outlines through the embedded TrueTypeFontProgram.GlyphToPDF entry point.
- Preserve source byte, Unicode, GID, paint mode, stroke state, clipping behavior, text/graphics transforms, and the existing PDF /Widths-based text advance.
- Keep Type 0 resolution unchanged and report unsupported simple-font cases (missing embedded program or missing GID mapping) explicitly.
- Add a two-glyph embedded TrueType PDF fixture and verify the resulting display-list outline, bounds, identity metadata, and invisible-text metadata.
- Status: implemented and committed; full test suite awaits execution.

### 268. Use retained ToUnicode mappings during simple-font text decoding

- Make `SimpleFontResource.DecodeCodes` default to the resource's parsed `/ToUnicode` CMap when no per-call override is supplied.
- Preserve explicit per-call CMap override behavior and glyph-name fallback for unmapped source bytes.
- Add regression coverage for a retained non-ASCII mapping and explicit override precedence.
- Status: implementation, regression coverage, and architecture documentation committed; execution of the Go test suite remains pending.

### 269. Reject ambiguous individual and range CMap mappings

- Validate `bfchar` sources against `bfrange` intervals and `cidchar` sources against `cidrange` intervals after compact ranges are sorted.
- Preserve compact range storage and use ordered interval lookup; do not expand potentially large ranges.
- Add positive and negative regression coverage for overlapping and adjacent non-overlapping mappings.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 270. Accept bounded zero padding in TrueType glyf records

- Permit up to three trailing zero bytes in a glyph's `loca`-bounded record, covering alignment padding after the logical simple-glyph payload.
- Continue rejecting non-zero trailing bytes and suffixes longer than three bytes.
- Add regression cases for one-, two-, and three-byte padding and malformed suffixes.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 271. Unify simple and composite glyf padding validation

- Route composite-glyph trailing bytes through the same bounded zero-padding validator as simple glyphs.
- Cover one-, two-, and three-byte zero suffixes and reject non-zero or overlong suffixes.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 272. Correct embedded simple-font TrueType glyph fixture payload

- Fix the minimal embedded TrueType SFNT fixture so its two coordinate-delta bytes match the declared point flags and its remaining `loca`-bounded bytes are zero alignment padding.
- Preserve strict rejection of non-zero trailing glyph data; do not weaken production validation to accommodate malformed test fixtures.
- Status: fixture correction committed; Go test execution remains pending.

### 273. Keep TrueType glyph padding test fixtures type-safe

- Convert the computed test glyph byte length to the `uint32` size expected by the shared loca/SFNT fixture builder.
- Preserve the explicit long-loca fixture so odd logical glyph lengths can be tested without short-loca alignment masking the case.
- Status: compile-time fixture mismatch corrected; Go test execution remains pending.


### 274. Guard SFNT table allocations against platform int overflow

- Validate the final table and subrange allocation length against the current platform's maximum `int` after applying the configured byte budget and before converting to an allocation size.
- Keep `MaxTableBytes` configurable without allowing a caller-supplied large limit to turn a 32-bit length conversion into a wrapped or negative slice allocation.
- Add focused tests for valid lengths, negative lengths, and simulated 32-bit address-space overflow.
- Status: implementation, regression tests, and architecture documentation committed; full-suite execution was not available in the editing environment.


### 275. Reject overlapping SFNT table ranges

- Validate physical table intervals after per-record file/directory bounds checks.
- Reject partial overlap and identical non-empty ranges while preserving adjacent tables and zero-length records.
- Keep tag-sorted public directory and lookup behavior unchanged by sorting a temporary copy for physical validation.
- Add regression coverage for overlap rejection and valid adjacency/empty ranges.
- Status: implementation, tests, and architecture documentation committed; runtime test execution unavailable in this editing environment.


### 276. Bound retained TrueType programs and read only required hmtx bytes

- Add SFNTOptions.MaxFontProgramBytes for the owned copy retained by ParseTrueTypeFontProgram, with a 128 MiB default and pre-copy rejection.
- Keep the whole-program budget distinct from per-table MaxTableBytes and preserve lazy, zero-copy ParseSFNT behavior.
- Read only the exact hmtx metric payload derived from validated maxp and hhea metadata through ReadTableRange.
- Add exact-limit/over-limit tests, trailing hmtx suffix coverage, and a bounded whole-program parser fuzz target.
- Status: implementation, regression tests, fuzz target, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 277. Validate glyph bounding boxes against the font-wide head bounds

- Add a bounded pass over the loca index when constructing an embedded TrueType program.
- Read only each non-empty glyph's ten-byte header; reject truncated headers, inverted glyph bounds, and glyph bounds outside the global head rectangle.
- Include composite glyph headers without requiring component expansion, and skip empty glyphs.
- Add regressions for valid containment, xMin/xMax violations, and truncated glyph headers.
- Status: implementation, integration, tests, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 278. Decode the complete TrueType maxp 1.0 profile

- Retain all fourteen maxp 1.0 resource and outline profile fields alongside numGlyphs.
- Validate maxZones as one or two, rejecting malformed profile metadata before outline processing.
- Add field-decoding assertions and malformed maxZones coverage; keep glyph-by-glyph maxima comparison as a subsequent validation step.
- Status: implementation, regression tests, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 279. Cross-validate decoded TrueType glyphs against maxp maxima

- Parse each non-empty simple glyph during embedded-font validation and compare actual points, contours, and instruction bytes with maxp 1.0 declarations.
- Parse composite component records and compare direct component count and instruction bytes with maxComponentElements and maxSizeOfInstructions.
- Reject resource-profile under-declarations before retaining an embedded font program; preserve bounded glyph and table reads.
- Keep expanded composite point/contour totals and recursive component depth as a distinct follow-up requiring component graph expansion.
- Add regressions for understated simple point/contour limits, understated composite component limits, and valid declared maxima.
- Status: implementation, integration, tests, and documentation committed; full-suite execution awaits user confirmation.


### 280. Validate recursive TrueType composite outline graphs

- Resolve component references with memoized depth-first traversal and reject cyclic composite references.
- Cross-check expanded composite point and contour totals against maxCompositePoints and maxCompositeContours.
- Verify intrinsic nested component depth against maxComponentDepth, with an independent hard recursion ceiling.
- Preserve direct component-count and instruction-byte checks from item 279; empty glyph references contribute zero outline points and contours.
- Add regressions for self-reference cycles, understated depth, and expanded point/contour maxima.
- Status: implementation, integration, regression tests, and documentation committed; full-suite execution awaits user confirmation.


### 281. Bound aggregate TrueType composite graph traversal work

- Add a font-wide component-reference budget independent of maxp's per-glyph component maximum, preventing many individually valid composite records from multiplying traversal work without bound.
- Count each component edge only when its containing composite is expanded; memoized glyphs do not repeatedly charge their already-validated outgoing edges.
- Keep the existing cycle detection, expansion-depth ceiling, and maxp point/contour/depth checks unchanged.
- Add exact-budget, over-budget, and invalid-budget regressions.
- Status: implementation and regression tests committed; runtime verification was not available in the editing environment.


### 282. Cross-check expanded TrueType outlines against glyph header bounds

- Validate simple glyph decoded points against their declared glyf header bounding box.
- Validate composite glyph points only after nested transforms and both XY and point-attachment placement have been applied.
- Reject non-finite or out-of-box points with glyph-local diagnostic context.
- Add regressions for all four bbox edges and exact-boundary acceptance.
- Keep this point-bound check distinct from curve-extrema path geometry and font-wide head-table containment.
- Status: implementation, regression tests, and documentation committed; runtime verification was not available in the editing environment.


### 283. Unify TrueType outline bounds validation across expansion APIs

- Share one point-level bounds predicate between integer and precise glyph expansion.
- Validate simple glyph points and fully assembled composite points in both expansion APIs.
- Reject inverted glyph header boxes and coordinates outside declared bounds with glyph-local diagnostics.
- Preserve precise fractional coordinates and validate them before conversion or rounding.
- Add legacy API regressions for simple and composite out-of-bounds outlines, plus shared predicate edge cases.
- Status: implementation, regression tests, and documentation committed; runtime verification not performed in this environment.


### 284. Exercise TrueType composite transform numeric behavior

- Add direct regressions for negative scale and mixed-axis shear in both integer and precise expansion placement paths.
- Add a fuzz target covering the full signed F2Dot14 coefficient range and signed design-unit point inputs; successful results must remain finite and within the precise expansion coordinate ceiling.
- Preserve the existing scaled/unscaled offset flag handling and ROUND_XY_TO_GRID semantics.
- Status: transform regression tests and fuzz seeds committed; runtime verification not performed in this environment.


### 285. Verify TrueType composite offset placement semantics

- Add integer and precise expansion regressions for SCALED_COMPONENT_OFFSET, UNSCALED_COMPONENT_OFFSET, and the neither-flag default.
- Verify that ROUND_XY_TO_GRID applies to the resolved XY offset after any requested scaling and before adding it to transformed component points.
- Add parser coverage for accepted individual offset flags and rejection of mutually conflicting flags.
- Keep point-attachment placement independent of XY offset flags.
- Status: implementation behavior covered by regression tests and documented; runtime verification not performed in this environment.


### 286. Correct TrueType transform-only placement fixtures

- Mark direct negative-scale/shear placement fixtures as XY-argument components, because those tests validate the transform matrix with an implicit zero translation rather than point attachment.
- Preserve production validation for point-matching components: when XY arguments are not selected, parent and child point indices must refer to existing outline points.
- Keep integer and precise placement tests aligned.
- Status: test-fixture correction committed; runtime verification not performed in this environment.

### 287. Verify integer TrueType point attachment after transformed components

- Add a successful integer-expansion regression matching the existing precise-path scenario: append a transformed first component, then attach a second transformed component to a point in the already assembled parent outline.
- Assert the attachment uses the global parent point index, aligns the selected child point exactly, preserves remaining transformed coordinates, and offsets contour endpoints correctly.
- Keep invalid parent/child index rejection intact; do not weaken production bounds checks.
- Status: regression test and development-plan entry committed; runtime verification reported separately.

### 288. Verify point attachment against nested composite outlines

- Add integer and precise expansion regressions where the first parent component is itself a transformed composite glyph and the following component attaches to a point in that nested, flattened outline.
- Assert the global parent point index resolves across recursive component expansion, transformed child points align as expected, and contour endpoints are rebased across both nested and sibling components.
- Keep both expansion APIs behaviorally aligned while preserving their distinct coordinate precision.
- Status: nested-composite point-attachment regressions and plan entry committed; runtime verification reported separately.

### 289. Preserve composite point indices across empty components

- Add integer and precise expansion regressions with an empty glyph inserted between a populated component and a later point-attached component.
- Verify that the empty component contributes neither outline points nor contour endpoints, so subsequent parent-point indices remain stable.
- Include a non-zero XY placement on the empty component to prove that placement does not fabricate outline geometry or shift subsequent indexing.
- Status: integer and precise empty-component regressions and development-plan entry committed; runtime verification reported separately.

### 290. Count empty references against composite expansion budgets

- Add integer and precise regressions with a three-component parent containing a zero-length empty glyph between populated references.
- Verify every component record consumes the global MaxTotalComponents budget, even when expanding that component contributes no points or contours.
- Verify the exact budget boundary succeeds and one fewer component slot fails consistently across both expansion APIs.
- Status: integer and precise component-budget regressions and plan entry committed; runtime verification reported separately.

### 291. Account for repeated nested glyph references in aggregate budgets

- Add integer and precise expansion regressions where a parent references the same composite child twice and each child references the same simple leaf.
- Verify component accounting counts every traversed component occurrence rather than deduplicating glyph IDs.
- Verify leaf points are charged for each expansion occurrence, with exact aggregate component/point limits accepted and one-below limits rejected.
- Confirm both APIs produce the expected flattened point count.
- Status: repeated-reference budget regressions and plan entry committed; runtime verification reported separately.

### 292. Lock recursive depth and per-glyph component budget boundaries

- Add integer and precise tests for a three-level glyph chain: depth 2 succeeds exactly, while depth 1 rejects the leaf expansion.
- Add integer and precise tests for a composite with two direct component records: per-glyph limit 2 succeeds exactly, while limit 1 rejects the second record.
- Keep global aggregate budgets covered separately; these tests isolate the recursion-depth and local parser component-count boundaries.
- Status: exact-boundary and one-over-limit regressions committed; runtime verification reported separately.

### 293. Reject malformed composite records consistently during expansion

- Exercise both integer and precise expansion APIs against truncated component headers, truncated word arguments, truncated transform payloads, out-of-range component GIDs, and per-glyph component-count overflow.
- Reuse one malformed-input matrix so both APIs are held to the same rejection contract.
- Keep parser failures surfaced as errors rather than allowing partial or silently accepted composite geometry.
- Status: shared malformed-record regression matrix and plan entry committed; runtime verification reported separately.

### 294. Validate composite instructions, padding, and flag combinations through expansion

- Extend the shared integer/precise malformed-record matrix with truncated instruction lengths, instruction-byte budget overflow, non-zero trailing padding, reserved component flags, conflicting transform flags, and conflicting scaled/unscaled offset flags.
- Verify both public expansion paths consistently propagate composite parser rejection for these malformed encodings.
- Preserve parser-level focused coverage while ensuring the recursive expansion entry points cannot bypass validation.
- Status: shared expansion regression matrix and plan entry committed; runtime verification reported separately.

### 295. Cross-validate TrueType metrics and loca glyph counts

- Require metric-aware integer and precise expansion entry points to verify that loca glyph count matches maxp.numGlyphs before resolving any GID.
- Share one validation helper so both APIs reject mismatched parser inputs with the same diagnostic.
- Add regressions for both public metric-aware expansion APIs.
- Status: implementation, regression tests, and documentation committed; runtime verification not performed in this editing environment.



### 296. Transform inherited TrueType horizontal phantom points

- Resolve the selected component's left and right horizontal phantom points instead of copying its raw advance and side-bearing fields.
- Carry both phantom points through nested component matrices and XY placement offsets, then derive the composite advance width and left side bearing from the transformed positions and parent glyph xMin.
- Share the resolver between integer and precise metric-aware APIs and add matching scaled-component regressions.
- Resolve point-attached USE_MY_METRICS placement from the already assembled parent points and the selected child's transformed attachment point.
- Reuse the integer and precise component placement paths so phantom-point translation matches each outline expansion mode; cover both APIs with scaled point-attachment regressions.
- Status: XY-offset and point-attachment inheritance implemented with regression coverage; runtime verification not performed in this editing environment.



### 297. Preserve caller resource budgets during TrueType metric inheritance

- Normalize glyph expansion limits once and reuse the same effective options for outline expansion and USE_MY_METRICS Phantom Point resolution.
- Pass MaxGlyphBytes, MaxPoints, MaxContours, MaxInstructionBytes, MaxComponentsPerGlyph, MaxDepth, MaxTotalComponents, and MaxTotalPoints through recursive metric and point-attachment expansion.
- Prevent the metric pass from silently replacing caller-supplied aggregate limits with global defaults when it reconstructs preceding components to calculate point-attachment offsets.
- Status: shared option normalization and complete metric-path budget propagation implemented; runtime verification pending.


### 298. Fuzz TrueType path transforms and quadratic bounds

- Generate bounded, structurally valid path contours from arbitrary IEEE-754 bit patterns, including NaNs, infinities, subnormals, and extreme finite magnitudes.
- Assert successful affine transforms preserve segment count, keep all output coordinates finite, and do not mutate the source path.
- Assert every successful bounds result is finite and ordered; keep each generated fuzz case capped at 30 segments.
- Status: fuzz target and architecture documentation committed; runtime fuzzing and full-suite verification remain to be run.


### 299. Fuzz CIDFontType2 CID-to-GID stream parsing

- Exercise arbitrary CIDToGIDMap byte streams, including empty, odd-length, and arbitrary big-endian entries.
- Verify successful entries match the source stream exactly and the first CID beyond the map is absent.
- Verify odd-length streams and one-byte-short resource budgets are rejected, and parsing never mutates caller-owned input.
- Status: fuzz target and architecture/development documentation committed; runtime fuzzing and full-suite verification remain to be run.


### 300. Correct affine cancellation regression fixture

- Correct the cancellation test input so its X and Y source coordinates exercise the intended distinct products: X = 1.0000000000000002 and Y = 1.0.
- Keep the expected result as the fused residual of 1e16 × 1.0000000000000002 − 1e16 for both transformed axes.
- Preserve the production FMA implementation and strict equality assertion; do not weaken the numerical precision requirement.
- Status: regression fixture corrected and committed; local Go test execution is unavailable in the GitHub-only editing environment.


### 301. Preserve exact cancellation across all affine coordinate terms

- Replace nested FMA evaluation with a single high-precision accumulation of both products and the translation, rounding only once when converting the complete result to float64.
- Use sufficient binary precision to cover the exponent span of products formed from finite float64 inputs, including subnormal operands and maximum finite values.
- Retain regression coverage for a nonzero product residual and add exact cancellation coverage for equal, opposite products, including a translated cancellation case.
- Status: implementation and regression tests committed; standalone Go arithmetic checks passed for residual preservation, exact cancellation, and translated cancellation. Full repository test suite remains to be run.


### 302. Parse binary inline images in page content streams

- Parse the inline image dictionary between BI and ID, retaining decoded PDF name keys and typed values while enforcing the existing object, nesting, token, and dictionary-entry budgets.
- Consume exactly one required PDF whitespace separator after ID (treat CRLF as one line ending), preserve opaque binary image bytes, and resume content tokenization after an EI marker preceded by whitespace and followed by a delimiter.
- Add a configurable per-image byte ceiling (64 MiB default), platform-overflow guards, malformed-input checks, and regression coverage for binary bytes, false EI-like sequences, empty payloads, CRLF, multiple images, and subsequent operators.
- Expose inline-image dictionary/data through ContentOperation; leave codec decoding, XObject/image resource resolution, and rendering as separate follow-up work.
- Status: parser, lexer, public API, resource guards, tests, fuzz target, and architecture/README documentation committed; full-suite verification was reported by the user for the preceding numerical fix, not yet run for this inline-image change.


### 303. Fuzz the complete content-stream parser state machine

- Add a bounded fuzz target for arbitrary content-stream bytes, covering lexer/parser transitions across operands, nested arrays and dictionaries, operators, and inline-image framing.
- Assert parsing never mutates caller-owned input and every successful result respects operation, operand, inline-image byte, and inline-image dictionary-entry budgets.
- Seed valid operator streams, nested values, empty/multiple inline images, binary payloads, malformed ID framing, and excessive nesting.
- Keep this as an adversarial parser-state target alongside the focused inline-image payload fuzzer.
- Status: fuzz target committed; runtime fuzzing and full-suite verification remain pending.


### 304. Validate inline-image dimensions and packed sample budgets

- Add an internal image metadata boundary that normalizes inline-image dictionary abbreviations and validates positive integral dimensions, supported sample depths, image-mask constraints, and recognized device/Indexed color spaces.
- Compute packed row bytes and total uncompressed sample bytes with overflow-safe arithmetic, including sub-byte sample packing.
- Enforce pixel and sample-byte ceilings before any pixel/sample allocation; explicitly distinguish sample-layout estimates from compressed input length and codec-decoder peak memory.
- Reject alias collisions, malformed Indexed parameters, unsupported color spaces, and invalid dimensions rather than guessing.
- Status: metadata validation, supported stream-filter integration, and focused regression/fuzz tests committed. JPEG/JPEG2000/JBIG2 codec decoding, XObject/resource resolution, color conversion, and pixel production remain unimplemented; runtime verification is pending.


### 305. Connect inline-image filters to bounded sample decoding

- Normalize inline-image /Filter and /DecodeParms values, including standard filter abbreviations and aligned parameter arrays.
- Reuse the existing content-stream filter pipeline for Flate, LZW, RunLength, ASCIIHex, and ASCII85 decoding rather than implementing duplicate codecs.
- Validate DecodeParms integer values and reject unknown keys, malformed arrays, and unsupported filters.
- Bound encoded input and decoded sample bytes, expose a caller reservation callback for aggregate temporary filter/predictor memory, then require the decoded result to match the dimension-derived packed sample length exactly.
- Status: filter parsing, Flate/PNG-predictor integration, output-length checks, regression tests, and a filter-parser fuzz target committed. JPEG-family/JBIG2 image codecs, color conversion, resource resolution, and runtime test execution remain pending.


### 306. Convert decoded inline-image samples to RGBA pixels

- Expand packed 1/2/4/8/16-bit samples row-by-row, respecting byte padding at each row boundary.
- Apply the image Decode array and convert DeviceGray, DeviceRGB, DeviceCMYK, and Indexed palette samples to RGBA8.
- Validate sample/spec consistency and bound the output allocation before creating the pixel buffer.
- Keep image-mask painting outside this layer because the mask's paint color comes from graphics state; reject it explicitly rather than inventing a color.
- Add regressions for Decode inversion, sub-byte packing, Indexed palettes, malformed arrays, sample lengths, and output budgets.
- Status: conversion API, regression tests, and bounded sample-conversion fuzz target committed; runtime Go verification remains pending.


### 307. Provide an end-to-end bounded Inline Image RGBA entry point

- Compose supported filter decoding, exact packed-sample validation, and RGBA8 conversion behind `DecodeInlineRGBA`.
- Keep encoded/filter scratch budgets independent from the final pixel-output budget.
- Return caller-owned pixel storage and expose both budget groups through options.
- Add an end-to-end regression covering dimensions, pixel values, and output-budget rejection.
- Status: API and regression test committed; runtime Go verification remains pending.


### 308. Add immutable display images and bounded tile rasterization

- Add a defensive-copy RGBA image object with private pixel storage and explicit dimensions.
- Allow `KindImage` display commands to carry the immutable image snapshot.
- Rasterize image pixels into caller-owned tiles using affine inverse mapping and nearest-neighbor sampling.
- Composite straight-alpha source pixels over the destination; leave pixels outside the transformed image unchanged.
- Validate dimensions, integer arithmetic, tile buffers, transform invertibility, and finite transformed coordinates before writes.
- Add ownership, transform, tile-offset, alpha, command dispatch, and fuzz regressions.
- Status: display primitive, command payload, tests, and documentation committed; PDF content-stream/resource integration and runtime Go verification remain pending.


### 309. Bound immutable RGBA image snapshot allocation

- Add `RGBAImageOptions.MaxBytes` and `NewRGBAImageWithOptions`.
- Keep `NewRGBAImage` as a convenience constructor with a 512 MiB default.
- Validate exact pixel length and integer arithmetic before copying.
- Reject snapshots above the configured copy budget before allocation.
- Add exact-budget acceptance and over-budget rejection tests.
- Status: implementation, regression test, and documentation committed; runtime Go tests and vet remain to be run.

### 310. Reject inline DecodeParms dictionaries without filters

- Treat a dictionary-valued inline-image `/DecodeParms` as invalid unless a
  corresponding `/Filter` is declared; accept both full and abbreviated keys
  through the existing normalization path.
- Return a descriptive parse error before indexing per-filter parameter
  storage, avoiding a panic on malformed content.
- Preserve null DecodeParms as a no-op when no filter exists.
- Add regression coverage for both `DecodeParms` and `DP` spellings.
- Status: implementation, regression tests, and architecture documentation
  committed; runtime Go verification remains pending.

### 311. Decode supported page Image XObject resources

- Resolve a named page `/XObject` resource and validate the indirect stream
  and `/Subtype /Image` boundary.
- Resolve only consumed metadata fields under bounded reference/node/copy
  limits; do not recursively expand unrelated soft-mask graphs.
- Reuse the existing stream filter chain and packed-sample-to-RGBA converter.
- Bound encoded bytes, decoded sample bytes, pixel count, and final RGBA bytes.
- Reject image masks, `/Mask`, `/SMask`, and unsupported codecs/color spaces
  explicitly until their graphics-state and color semantics are implemented.
- Add raw RGB, Flate, output-budget, subtype, mask, and caller-ownership tests.
- Status: decoding API, regression tests, LZW EarlyChange support, and
  architecture documentation committed; runtime Go verification remains pending.
- Remaining integration: interpret `Do` placement/CTM and emit operator-ordered
  `KindImage` commands in the page DisplayList.

### 312. Correct PNG predictor regression fixture

- Keep the three-pixel RGB image width, `/Colors 3`, and `/Columns 3` consistent; the encoded fixed-PNG-predictor row contains nine sample bytes.
- Preserve strict predictor row-length validation; do not weaken malformed-row rejection to accommodate an inconsistent fixture.
- Verify expected Sub-filter reconstruction and decoded sample length in `TestDecodeInlineSamplesFlateAndPNGDecodeParms`.
- Status: fixture and architecture note committed; user-side `go test ./...` and `go test -race ./...` rerun required. The reported `go vet ./...` passed, but it does not execute tests.

### 313. Fix inline DecodeParms validation and PNG Sub fixture

- Validate non-null `/DecodeParms` before the no-`/Filter` early return;
  dictionary and array values require a filter, while null remains a no-op.
- Preserve both full and abbreviated key coverage.
- Correct the Predictor 11 fixture to encode Sub-filter deltas, and assert
  parsed Predictor, Colors, Columns, and BitsPerComponent values directly.
- Add a null DecodeParms/no Filter acceptance regression test.
- Status: parser fix, corrected predictor fixture, regression tests, and
  architecture note committed; rerun Go tests and race tests required.

### 314. Trace image XObject placement operators

- Add an ordered trace of page-content `Do` operators with resource names,
  byte offsets, and the CTM active at each invocation.
- Interpret and validate `q`, `Q`, and `cm`; reject malformed operands,
  stack underflow, unbalanced saves, non-finite transforms, and depth overflow.
- Keep resource resolution, decoding, Form recursion, clipping, and display
  list emission explicitly out of this trace-only stage.
- Status: trace API, focused ordering/CTM tests, and architecture note committed;
  Go test and race verification pending.

### 315. Fix inline DecodeParms compile regression

- Remove the unused type-switch binding in the no-Filter DecodeParms validation
  branch; the branch only needs to discriminate the dynamic type.
- Status: source fix committed; user-reported `go test ./...`,
  `go test -race ./...`, and `go vet ./...` all pass.

### 316. Integrate Image XObjects into page DisplayLists

- Resolve each page `Do` resource subtype and decode Image XObjects into
  immutable RGBA display images.
- Map top-to-bottom sample coordinates through the PDF image unit square and
  active CTM; preserve content offsets for stable path/text/image ordering.
- Carry active clipping regions into image commands and enforce them during
  RGBA command rasterization.
- Keep Form XObject recursion and image-mask/soft-mask processing explicitly
  outside this increment.
- Status: image display-list builder, combined-list integration, clip-aware
  rasterization, and focused tests committed; user-reported full
  `go test ./...`, `go test -race ./...`, and `go vet ./...` all pass.

### 317. Parse Form XObject content streams

- Resolve named page Form XObjects and validate the required /BBox and
  optional six-number /Matrix (identity when omitted).
- Decode and parse Form streams using the bounded content filter/parser path.
- Resolve a Form's own /Resources dictionary; inherit invoking page resources
  when /Resources is absent.
- Keep nested Do execution, Form CTM composition, BBox clipping, recursion and
  cycle limits, and DisplayList emission for the next integration increment.
- Status: parsing API and focused tests committed; local Go verification pending.


### 318. Trace Form XObject invocation placement

- Add a bounded Form-local interpreter for `q`, `Q`, `cm`, and `Do`.
- Compose the invoking CTM with the Form /Matrix before interpreting operators.
- Preserve nested XObject resource names and source offsets in trace records.
- Validate operands, finite matrix arithmetic, stack underflow/unbalanced saves, and configurable graphics-state depth.
- Carry the enclosing Form's BBox and its fixed invocation-time transform on every child invocation, independent of later Form-local CTM changes.
- Validate the BBox before emitting invocation records.
- Keep resource resolution, recursive Form expansion, nested clip-stack composition, and DisplayList emission outside this trace-only increment.
- Status: implementation, focused matrix/order/state/limit/BBox regression tests, and architecture documentation committed; runtime Go verification pending.


### 319. Preserve decoded-byte budget error classification

- Distinguish decoded-output budget exhaustion from malformed stream syntax in the content decoder.
- Expose a stable sentinel for the unfiltered-stream budget path and map it to the public `ErrResourceLimit` classification.
- Add decoder-level and Form XObject regression coverage.
- Status: sentinel, public error classification, and focused regression tests committed; runtime Go verification pending.


### 320. Retain Form resource scopes and share XObject lookup

- Keep the resolved Form /Resources dictionary private on the parsed Form snapshot, including inherited page resources when /Resources is absent.
- Extract named /XObject lookup into a scope-based resolver used by page Form parsing and future nested traversal.
- Validate missing categories, invalid category types, missing names, and non-reference entries.
- Add regression coverage proving Form-local lookup does not leak page-only XObjects when the Form defines its own resource scope.
- Status: implementation, focused resource-scope tests, and architecture documentation committed; runtime Go verification pending.


### 321. Parse child Form streams from parent resource scopes

- Separate Form stream validation, dictionary parsing, content decoding, and operation conversion from page-index resource lookup.
- Add an internal child-Form parser that resolves names through the parent Form's private /Resources scope and applies PDF resource inheritance.
- Add a nested-Form fixture proving that a child Form resolves and parses through its parent's resource dictionary.
- Status: shared stream parser, child-Form parsing primitive, focused regression test, and architecture documentation committed; runtime Go verification pending.


### 322. Correct Form budget classification and matrix overflow regression

- Reject unfiltered Form streams whose already-decoded bytes exceed MaxDecodedBytes before copying.
- Preserve the resource-limit error classification at the Form parsing boundary.
- Correct the matrix regression fixture to compose a finite large caller matrix with a scale of two, producing a real floating-point overflow rather than multiplying by identity.
- Status: source and regression fixture committed; runtime Go verification pending.


### 323. Recursively trace page Form XObject trees

- Add a cancellable page-level XObject tree walker that resolves each Do through the active resource scope and recursively expands Form streams.
- Preserve invocation order, CTM, subtype, and nesting depth.
- Detect cyclic indirect Form references and bound recursion depth, total XObject count, and cumulative decoded Form bytes.
- Add a regression test where a Form resolves an Image only through its own /Resources dictionary.
- Added focused checks for both depth and total-object ceilings. An exhausted cumulative byte budget now stops before parsing another Form (zero remaining is not treated as the public API's default budget).\n- Status: implementation and focused regression tests committed; runtime Go verification pending.


### 324. Harden Form matrix finiteness checks

- Use an explicit six-coefficient finite check at Form tracing boundaries and after matrix composition.
- Strengthen the overflow regression to assert the documented malformed-PDF classification; cover positive infinity, negative infinity, and NaN.
- Status: committed; runtime Go verification pending.


### 325. Repair Form child-resource test PDF fixture

- Stop mutating serialized PDF bytes after xref offsets and startxref have been generated.
- Add a fixture helper that accepts the complete child XObject object bytes, so the child Form is present when object offsets and xref entries are built.
- Status: verified by the user-reported full `go test ./... -json -timeout=300s`, `go test -race ./...`, and `go vet ./...` passes after the fixture guard landed.


### 326. Preserve Form invocation BBox clips in recursive XObject traces

- Extend each recursive XObject invocation record with the enclosing Form's /BBox and the fixed invocation-time transform that maps the BBox into caller user space.
- Propagate the clip context independently of later Form-local CTM changes; page-root invocations carry an empty clip and identity transform.
- Reject negative decoded-byte budgets before starting page-content tracing.
- Add regression coverage for nested image clip metadata, root clip defaults, and invalid budget classification.
- Status: implementation, regression tests, and documentation committed; covered by the user-reported full test, race, and vet passes.


### 327. Preserve the complete ancestor Form clipping stack

- Add an ordered clip-stack snapshot to each recursive XObject invocation, retaining every enclosing Form `/BBox` from outermost to innermost.
- Keep the existing nearest-clip fields unchanged for source compatibility.
- Capture each clip transform at its Form invocation boundary so child-local `cm` operations cannot move ancestor clips.
- Add a two-level Form-to-Form-to-Image regression fixture with distinct matrices and BBoxes.
- Status: implementation, regression fixture, and documentation committed; covered by the user-reported full test, race, and vet passes.


### 328. Guard generated Form test fixture xref pointers

- Add a regression test that parses the generated fixture's final `startxref` value and verifies it points at the actual classic xref table.
- Keep child Form object bytes in the fixture object list before offsets and xref entries are calculated; never mutate serialized bytes after xref generation.
- Status: regression guard committed; covered by the user-reported full test, race, and vet passes.


### 329. Trace and emit Form-local vector paths

- Generalize path interpretation to accept an initial CTM and inherited clip intersection while preserving the page-path identity-state entry point.
- Add Form-local path tracing with caller CTM × Form /Matrix composition and an invocation-time /BBox clip that survives balanced q/Q operations.
- Add a path-only Form DisplayList builder with explicit boundaries: nested XObjects and text are not emitted by this API.
- Cover matrix composition, transformed BBox corners, inherited clip lifetime, DisplayList clip propagation, and non-finite matrix rejection.
- Status: implementation and regression tests committed; covered by the user-reported full test, race, and vet passes.


### 330. Recursively emit nested Form vector paths

- Add a cancellable page-level builder that expands page-invoked Form XObjects through each Form's own resource scope.
- Merge each Form's vector path commands with child Form invocations in source operator order, retaining the hierarchical list order even though byte offsets remain local to each content stream.
- Compose caller CTM, Form /Matrix, and Form-local cm state once for each level.
- Carry the complete ancestor Form /BBox clip stack into descendant path commands.
- Bound recursion depth, Form count, cumulative decoded Form bytes, and per-path flattening; detect cyclic Form references and honor context cancellation.
- Keep Image XObject and text painting explicitly outside this path-only API. Path clips established by ordinary clipping operators in an ancestor Form are not yet propagated across Do boundaries.
- Status: implementation and focused nested ordering/clip/limit tests committed; runtime Go verification pending.


### 331. Merge recursive Form paths into page Combined DisplayList

- Anchor every path emitted by a Form subtree to its root page `Do` offset while retaining stable hierarchical paint order inside the subtree.
- Include recursive Form path commands in `BuildPageCombinedDisplayList` and its display-space counterpart.
- Preserve Form BBox and Form-local active clips when replaying page-level q/Q and path clipping state, without duplicating page-path clips.
- Verify root and nested Form commands survive combined-list assembly and retain page-invocation ordering metadata.
- Keep Form-local image/text expansion and ordinary ancestor path clipping across nested Do boundaries as explicit remaining work.
- Status: implementation and focused integration regression committed; runtime Go verification pending.


### 332. Resolve duplicate Form path method declarations

- Keep the public `FormXObject.TracePaths` and `BuildPathDisplayList` declarations in `form_path_display.go` as the single API definitions.
- Retain the recursive implementation's private `tracePathsWithClips` helper for ancestor BBox clip propagation.
- Delegate the public TracePaths method to that helper with an empty inherited clip stack, so single-Form and recursive Form paths share one implementation.
- Status: duplicate declarations removed and source-level declaration count checked; Go build/test verification pending.


### 333. Normalize recursive Form test source after illegal backslash report

- Rewrote the recursive Form display test file with normalized LF line endings and trimmed trailing whitespace.
- Rechecked the package/import header and confirmed there are no backslash characters in its first 15 lines; the import declaration is plain Go syntax.
- Retained the recursive Form path and Combined DisplayList regression cases.
- Status: source normalization committed; runtime Go test, race, and vet verification pending.


### 334. Expose recursive Form paths in display space

- Add cancellable and convenience `BuildPageFormPathDisplayListForDisplay` APIs.
- Keep path contours and captured Form BBox clips in page default user space; attach the checked page User-to-Display transform exactly once to each emitted command.
- Reuse the dedicated Form display-space builder from `BuildPageCombinedDisplayListForDisplay` instead of duplicating transform attachment logic.
- Add a regression comparing user-space and display-space command geometry, transform metadata, and preserved Form clip count.
- Status: implementation and regression committed; user-side focused/full/race/vet verification pending.


### 335. Share Image XObject stream decoding across resource scopes

- Extract the bounded Image XObject stream decoder from page-resource lookup into a package-private helper that accepts an already-resolved stream and indirect reference.
- Preserve the existing subtype, mask, encoded-byte, metadata-reference, filter, sample, RGBA-output, and cancellation checks in the shared helper.
- Keep the public page decoder responsible for page resource lookup and delegate actual stream decoding to the shared path.
- Establish the reuse boundary needed for nested Form-local `/XObject` resources without weakening the existing decoder limits.
- Status: refactor committed; runtime Go focused/full/race/vet verification pending. Recursive Form image emission is still a separate next increment.

### 336. Emit images from recursive Form XObjects

- Add cancellable and convenience page APIs for recursive Form-local Image XObject DisplayList emission, plus display-space wrappers.
- Resolve child images against the active Form's own /Resources dictionary and reuse the bounded shared Image XObject stream decoder.
- Compose nested Form invocation CTMs and image pixel transforms into page user space; retain every enclosing Form /BBox clip from outermost to innermost.
- Bound Form decoding, nesting, total XObject visits, and image decoding; honor context cancellation and report unsupported XObject subtypes explicitly.
- Add regression coverage for Form-local image lookup, transformed image bounds, root BBox clipping, cancellation, and object budgets.
- Scope: this dedicated builder does not yet merge Form-local images with Form paths/text into one correctly interleaved paint stream, nor propagate ordinary Form path clipping across nested Do boundaries.
- Status: implementation, tests, and documentation committed; runtime Go verification pending.

### 337. Include recursive Form images in the page Combined DisplayList

- Invoke the bounded recursive Form image builder from both user-space and display-space combined-list APIs.
- Preserve decoded RGBA payloads, composed image transforms, and Form BBox clip snapshots through combined clip-state replay.
- Add an end-to-end regression using a Form-local XObject image and assert that the combined list contains the image command and its inherited clip.
- Keep the known ordering boundary explicit: Form path and image subtrees currently share the root page invocation offset, so their relative paint order within one Form subtree is not yet reconstructed. Form-local text and ordinary ancestor path clipping across nested invocations remain follow-up work.
- Status: implementation and regression committed; runtime Go verification pending.


### 338. Remove duplicate Form PDF test fixture declarations

- Reuse the existing package-level `formXObjectPDFForTest` and `formXObjectPDFForTestWithChildObject` helpers from `image_xobject_test.go`.
- Remove the duplicate helper implementations from `form_image_display_test.go`; keep the Form image and combined-display-list regression tests unchanged.
- This repairs the package build failure reported by the focused test, full test, race, and vet commands.
- Status: source fix committed; Go commands still require execution in a Go-enabled environment.


### 339. Preserve hierarchical paint order across recursive Form paths and images

- Add a hierarchical `PaintOrder` key to DisplayList commands while retaining `ContentOffset` as the page-stream offset used for page-level graphics-state replay.
- Record each Form-local paint operator and nested `Do` invocation offset as a traversal key, so parent commands before and after a nested Form sort around child commands correctly.
- Apply the same key scheme to Form-local Image XObjects and merge combined display lists by hierarchical paint order rather than grouping all Form paths before all Form images.
- Add regression coverage for stable lexicographic ordering across parent paths, nested Form content, and image events.
- Form-local text emission and propagation of ordinary Form-local path clips across nested XObject boundaries remain separate follow-up work.
- Status: implementation and focused regression committed; Go runtime verification must be performed in a Go-enabled environment.


### 340. Propagate ordinary Form path clipping across nested Do boundaries

- Extract Form BBox path-clip construction into a reusable checked helper.
- Replay Form-local q/Q and completed W/W* clipping paths up to each nested Do operator.
- Pass the resulting inherited clip intersection into child Form path tracing, preserving parent BBox, parent path clips, and child BBox order.
- Add a regression where a parent Form establishes a rectangular W n clip before invoking a child Form, and assert all three clip regions reach the child path command.
- Reuse the same clip-state replay for Form-local Image XObjects, including parent W/W* clips and all ancestor BBoxes; flatten inherited image clips under an aggregate segment budget.
- Add nested Form image regression coverage proving a parent W n clip reaches a descendant image.
- Form-local text still needs to consume this inherited ordinary-clip state as the recursive traversal is unified.
- Status: path and image propagation implementation and focused regressions committed; runtime Go verification pending.


### 341. Bound aggregate retained image pixels in DisplayLists

- Add `ImageXObjectOptions.MaxTotalPixelBytes` with a documented 512 MiB default, separate from the per-image `MaxPixelBytes` limit.
- Enforce the aggregate budget while emitting page-level and recursive Form image commands, reducing each image decoder's pixel allowance to the remaining budget before allocation.
- Share one aggregate budget between page images and recursive Form images in both user-space and display-space combined builders.
- Release temporary decoded pixel references after the immutable DisplayList image takes its defensive copy.
- Add a regression proving a single image that exceeds the aggregate budget fails with `ErrResourceLimit`.
- Clarify that this bounds retained RGBA payloads, not every codec temporary allocation.
- Status: source, regression, README, and architecture updates committed; Go runtime tests remain pending because this session has no network-enabled Go checkout.


### 342. Verify aggregate image budget across repeated Form invocations

- Add a regression where two Form-local `Do` operators reference the same 1×1 Image XObject.
- Assert that a 7-byte aggregate budget rejects the second retained 4-byte RGBA image with `ErrResourceLimit`.
- Assert that an 8-byte budget accepts both commands, proving exact-boundary behavior.
- Keep the test focused on retained DisplayList payload accounting; codec temporary allocations remain outside this budget's guarantee.
- Status: regression test committed; runtime Go verification pending.


### 343. Resolve fonts from Form XObject resource scopes

- Extract shared Type 0 and simple-font assembly into resource-scope helpers used by both page and Form APIs.
- Add cancellable `Document.FormType0FontContext` / `FormType0Font` and `FormSimpleFontContext` / `FormSimpleFont` APIs.
- Resolve fonts only from the parsed Form's effective `/Resources /Font` dictionary, including inherited resources when the Form omits `/Resources`.
- Bind parsed Form snapshots to their originating Document and reject attempts to resolve their indirect references through a different Document.
- Add end-to-end regressions for Form-local simple and Type 0 font dictionaries, widths, Identity CID/GID mapping, inherited resources, cancellation, missing names, and foreign-document use.
- Scope: this batch establishes safe Form-scoped font assembly; recursive Form text interpretation and glyph DisplayList emission remain follow-up work.
- Status: implementation, tests, and architecture notes committed; Go runtime verification pending because the environment cannot resolve github.com for a checkout.


### 344. Trace text operators in Form XObject streams

- Extract the page text operator interpreter into a shared operation-stream engine with injected font resolvers.
- Add `Document.TraceFormText` using Form-local Simple Font and Type 0 resource scopes.
- Compose caller CTM and Form `/Matrix` before Form-local `cm` operators; preserve local text coordinates and transformed device positions.
- Preserve page TracePageText behavior and graphics-state style attachment.
- Add regressions for Form-local simple-font glyph decoding, advances, caller transform composition, default glyph stroke state, foreign-Document rejection, and non-finite transforms.
- Correct the nested Form clip regression to inspect flattened `display.ClipRegion.Contours` and repair double-escaped newline sequences in the affected PDF fixtures.
- Scope: this batch adds direct Form glyph tracing; recursive nested Form glyph expansion and unified DisplayList text emission remain follow-up tasks.
- Status: source, tests, README, and architecture notes committed; Go runtime verification pending.


### 345. Capture Form-local line graphics state on text glyph events

- Add a bounded Form-stream graphics-state trace for q/Q, cm, w, J, j, M, and d.
- Attach the resulting stroke snapshots to TraceFormText glyph events, preserving PDF defaults and q/Q restoration.
- Add a Form fixture that exercises line width, cap, join, miter limit, dash array, and dash phase.
- Keep Form /ExtGState (gs), recursive nested Form text expansion, and glyph-outline DisplayList emission explicitly out of scope for this batch.
- Status: implementation, focused regression fixture, and documentation committed; Go runtime verification remains pending.

### 346. Harden Form PDF test dictionary construction

- Replace raw delimiter-count heuristics with a nesting-aware scan for the root Form dictionary terminator.
- Ignore dictionary delimiters inside PDF literal strings, including escaped characters and nested parentheses.
- Support both complete dictionaries and open dictionary prefixes before inserting the stream /Length entry.
- Add focused regression cases for nested dictionaries, open prefixes, and literal strings containing `>>`.
- Keep the production path-display filters for non-painting `W n` paths in both generic conversion and recursive Form event merging.
- Status: fixture helper and regression tests committed; Go runtime verification remains pending because this environment cannot run a checkout.

### 347. Complete PDF lexical boundaries in Form test dictionary helper

- Extend the nesting-aware root-dictionary scan to ignore PDF comments through end-of-line.
- Ignore hexadecimal strings so embedded angle-bracket bytes cannot affect dictionary depth.
- Preserve literal-string nesting and escaped-character handling.
- Add regressions for comment text containing a fake dictionary close and hex strings containing encoded delimiter bytes.
- Status: implementation and focused regression cases committed; runtime verification remains pending because this environment cannot resolve github.com for a Go checkout.

### 348. Emit glyph DisplayLists for Form text

- Extract the shared glyph-outline emission pipeline so page and Form text use the same TrueType outline conversion, rendering-mode handling, text clipping, and aggregate segment limits.
- Add `BuildFormTextDisplayList`, resolving fonts through the Form resource scope and using the Form's traced text events.
- Attach the transformed Form /BBox clip to emitted glyph commands, including invisible text commands that still participate in text extraction/accessibility.
- Add regression coverage for empty Form text, foreign-Form and non-finite-transform rejection, and an invisible glyph with a caller-transformed Form /BBox clip.
- Scope: this API handles text within one Form; recursive nested-Form traversal and inherited caller clipping still require integration into the combined recursive DisplayList pipeline.
- Status: code and focused tests committed; Go runtime verification remains pending.

### 353. Merge page-invoked Form text into combined DisplayLists

- Add a page-level Form text emitter that resolves each page Do invocation in its resource scope and reuses BuildFormTextDisplayList for glyph outline, rendering-mode, and Form BBox behavior.
- Assign each Form glyph a hierarchical paint key rooted at the page invocation offset, allowing Form text to interleave with page and Form path/image commands.
- Preserve Form-local glyph clipping when the combined page clip replay adds inherited page clipping; avoid replacing the Form BBox/text clip stack.
- Attach the checked page user-to-display transform in the display-space combined builder.
- Add an end-to-end regression for invisible Form text, Form BBox clip retention, and hierarchical paint keys.
- Scope: this first integration handles page-invoked Forms; recursively invoked child-Form text and inherited nested Form clip state remain follow-up work.
- Status: implementation and regression committed; runtime Go verification pending.

### 352. Validate DisplayList budgets before page tracing

- Introduce a shared option validator for flattening tolerance and per-path segment limits.
- Invoke it at both public page DisplayList entry points before page lookup, content parsing, or path tracing, avoiding expensive work and ensuring invalid caller options take precedence over document-content errors.
- Retain the lower-level validation in the synthetic-path conversion helper so internal callers cannot bypass the contract.
- Cover zero, negative, NaN, and infinite tolerances, negative segment limits, and the documented zero-as-default segment budget.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 351. Harden DisplayList regression diagnostics

- Expand invalid flatten-option coverage to zero, negative, NaN, and positive/negative infinity, and assert the public error category.
- Validate negative segment budgets at the same conversion boundary.
- Guard the Bézier control-hull regression against empty command lists and nil path payloads so filtering regressions fail with actionable assertions instead of panicking.
- The current `main` implementation already validates options before filtering and retains unpainted/unclipped path geometry; this item hardens regression detection for stale or regressed implementations.
- Status: regression tests updated; runtime Go verification pending.

### 350. Validate DisplayList flatten options independently of path emission

- Validate flattening tolerance and segment limits at the DisplayList conversion boundary before iterating or filtering paths.
- Keep invalid caller options observable for empty input and clip-only paths, which otherwise emit no paint commands and could bypass per-path validation.
- Add regression coverage for empty and clip-only inputs with zero tolerance and negative segment limits.
- Preserve the existing distinction between clip-only paths and unpainted/unclipped geometry.
- Status: implementation and focused regression tests committed; runtime Go verification pending.

### 349. Correct DisplayList path filtering regression

- Narrow the clip-only suppression condition to paths explicitly marked `Clip=true` with no fill or stroke paint.
- Preserve geometry for paths whose fill/stroke flags are both unset but which are not clipping paths; this maintains the existing helper contract and ensures invalid flatten options are still validated for those paths.
- Add regression tests for unpainted/unclipped path geometry and explicit clip-only path suppression. The existing Bezier control-hull and invalid-tolerance tests exercise the reported failures directly.
- Status: source and regression tests committed; runtime test execution must be confirmed separately.


### 374. Reject unsupported PDF predictor values

Filter-chain validation now rejects predictor values outside the PDF-supported
set before decoding a stage. Zero remains the API's default (equivalent to
Predictor 1); 1, TIFF Predictor 2, and PNG Predictors 10 through 15 remain
accepted. Negative values and reserved values 3 through 9 or above 15 can no
longer silently bypass predictor processing. Regression tests cover rejected
and accepted values on LZW streams.


### 375. Reject unsupported predictor/filter combinations before decoding

- Validate predictor values and their filter-stage compatibility before decoding each stage.
- Reject TIFF/PNG predictor parameters on ASCIIHex, ASCII85, RunLength, and unsupported filters before allocating or reserving decoded output.
- Preserve Flate/LZW aliases and existing predictor value validation.
- Add regression tests proving incompatible combinations fail before malformed input is inspected or decoded-byte budget reservations occur.
- Status: implementation, regression tests, and architecture documentation committed; Go runtime verification remains pending in this session.


### 376. Validate LZW EarlyChange placement and value before decoding

- Reject an explicit EarlyChange parameter on non-LZW filter stages instead of silently ignoring it.
- Validate explicit LZW EarlyChange values as exactly 0 or 1 in the common pre-decode filter-parameter validator.
- Preserve the omitted-parameter default of 1 and both LZW aliases.
- Add regressions for all supported non-LZW filter names/aliases and negative, reserved, and oversized EarlyChange values; assert rejection precedes decoded-buffer reservations.
- Status: implementation, regression tests, and architecture documentation committed; runtime Go verification remains pending in this session.


### 377. Validate object-stream DecodeParms against Filter

- Reject /DecodeParms when an object stream has no /Filter, rather than silently ignoring a parameter dictionary.
- Reject the LZW-only /EarlyChange parameter when the supported object-stream filter is /FlateDecode.
- Keep the existing Predictor=1-only object-stream policy and perform parameter compatibility checks before opening zlib.
- Add focused regressions for both invalid dictionary combinations.
- Status: implementation, regression tests, and architecture documentation committed; Go runtime verification remains pending in this session.


### 378. Fuzz object-stream header and member parsing

- Add a bounded Go fuzz target for attacker-controlled object-stream bytes and /N, /First, and requested-index metadata.
- Seed valid single- and multi-member streams plus empty and impossible headers.
- Cap fuzz input, object count, and decoded-byte budget to focus on parser correctness and panic resistance.
- Status: fuzz target and architecture documentation committed; execute `go test ./internal/syntax -run=^$ -fuzz=FuzzParseObjectStreamDecoded` locally for extended fuzzing.


### 383. Align combined clipping replay call sites

- Remove a duplicate short declaration in the display-space combined-list builder that prevented compilation.
- Update every clipping replay call to pass the page path trace, graphics-state depth, and segment budget explicitly.
- Update focused tests to model page clipping with `PathPaint` clip events, matching the production replay contract where clip-only paths need not be visible paint commands.
- Preserve Form-local image clips while prepending replayed page clips and retain segment-budget coverage.
- Status: source and regression-test updates committed; runtime Go verification remains pending in this session.


### 384. Stabilize recursive Form traversal regressions

- Align cancellation checkpoint assertions with the current post-trace checks in recursive Form image traversal.
- Correct the nested-Do path test to count only painted paths; a clipping-only parent path is retained as graphics state, not emitted as a paint command.
- Keep explicit assertions that nested paths inherit the parent BBox and q-scoped path clip, and that Q restores the parent clip before the next invocation.
- Status: regression tests and documentation committed; runtime `go test -race ./...` verification remains pending.


### 385. Prevent stale-checkout regression reports

- Add `scripts/test-main-race.sh`, which fetches `origin/main`, creates a detached temporary worktree at the fetched commit, and runs the race suite there.
- Add `make race-main` as the supported entry point. The caller's existing worktree and uncommitted changes are preserved.
- Print the exact tested commit before running Go tests so failure reports can be tied to a reproducible source revision.
- Status: clean-worktree verification runner committed; execution still requires a Go-enabled checkout with GitHub access.


### 386. Add clean-main standard test entry point

- Add `scripts/test-main.sh` to fetch `origin/main`, create a detached temporary worktree, print the exact commit, and run `go test ./... -json -timeout=300s`.
- Add `make test-main` so standard verification does not depend on a potentially dirty or stale caller worktree.
- Preserve the caller's local changes and clean up the temporary worktree on exit.
- Status: runner and Makefile target committed; runtime test execution requires a Go-enabled checkout with GitHub access.


### 387. Fix duplicate page-clip test variable

- Rename the page-space contour fixture in `TestApplyCombinedClipStatePreservesFormImageClips` to `pageClipContour`, keeping the `PathPaint` replay event named `pageClip`.
- Preserve the regression's distinct checks for the page clip geometry and the Form-local clip stack.
- Status: compile-time name/type collision fixed and committed; Go test execution remains unverified in this session.


### 388. Make page-clip regression fixtures unambiguous

- Rename the page-space `PathPaint` fixture in `TestApplyCombinedClipStatePreservesFormImageClips` to `pageClipPaint`, distinct from the page contour fixture.
- Keep the geometry fixture and the replay event explicitly separate so stale or partially synchronized test edits cannot reintroduce a Go short-declaration/type collision.
- Status: change committed; execution of Go tests is not available through the GitHub file-editing interface and remains to be verified in a local checkout.


### 389. Replay clipping commands at the correct paint boundary

- Apply a display path's clipping region only after that path command has captured its own active clip stack, so a path is not clipped by itself.
- Preserve q/Q restoration while applying ordinary display-list clip commands to subsequent glyph, path, and image commands.
- Treat a page PathPaint trace at the same source offset as the matching display path as one event, avoiding duplicate active regions and double-counted segment budgets.
- Correct the Form-image fixture so its ordinary preceding path is not incorrectly marked as a clip; move the image after the page clip event to test the intended page/Form intersection.
- Status: implementation and focused regression updates committed; Go test execution remains pending in a Go-enabled checkout.


### 390. Preserve page-trace clip scope across q/Q

- Consume page PathPaint clip events before applying a q or Q operator at a later source offset, so clips created inside a saved graphics state are discarded by the matching restore.
- Keep same-offset clip events deferred until after their matching display command, preserving the rule that a clipping path does not clip its own paint operation.
- Add a regression with an outer page clip and a nested clip inside q/Q; verify the post-Q glyph retains only the outer clip.
- Status: implementation, focused regression, and development-plan entry committed; Go runtime verification remains pending.


### 391. Assert canonical closed-contour representation for replayed page clips

- The Form-image clip regression now expects a three-vertex triangle with `Closed: true`, matching the canonical contour representation emitted by path flattening.
- Keep the assertion that the page clip is prepended before the preserved Form-local clip, including independent point-origin checks for both regions.
- The latest CI run for the previous commit passed the other clipping regressions on Windows and Linux; this assertion correction addresses the sole remaining CI failure.
- Status: regression assertion and plan update committed; CI verification pending.


### 392. Run the Go race detector in continuous integration

- Add a Linux-only CI step for `go test -race ./... -timeout=60s` after the normal cross-platform test step.
- Keep Windows validation on the ordinary test suite; the race-detector step is explicitly scoped to Ubuntu.
- This makes race regressions observable on the exact committed `main` revision rather than relying only on developer-local output.
- Status: CI workflow and development plan updated; validation pending.



### 393. Ensure clean-main test worktrees are fully removed

- Update both `scripts/test-main.sh` and `scripts/test-main-race.sh` cleanup traps to return to the caller's repository before removing the detached worktree.
- Git cannot reliably unregister a worktree while the invoking shell's current directory is inside that worktree; previously the cleanup could fall through to deleting the temporary directory while leaving stale worktree metadata.
- Keep signal handling routed through the EXIT cleanup path and preserve the caller's uncommitted files.
- Status: both scripts and this development-plan entry committed; shell/runtime verification remains pending in a Go-enabled checkout.



### 394. Bound retained clipping snapshots during combined DisplayList replay

- Charge active page/Form clip geometry before copying it into each path, text, or image command snapshot.
- Charge graphics-state `q` stack copies against the same aggregate segment budget.
- Reject an over-budget snapshot before allocating its deep copy, rather than relying only on the final combined-list validation after memory has already been retained.
- Add regressions for repeated image snapshots, q-stack copies, and closed-contour edge accounting.
- Status: implementation, regression tests, and this plan entry committed; Go test execution remains pending in a Go-enabled checkout.


### 395. Release graphics-state clip snapshot budget on Q restore

- Treat each q-stack deep copy as live retained geometry only until its matching Q restores the saved state.
- Release the snapshot's segment charge when popping the graphics-state stack, and clear the popped backing-array slot so restored snapshots do not remain unnecessarily reachable.
- Add a regression with sequential q/Q pairs and multiple command snapshots to ensure historical stack copies do not cause false resource-limit failures.
- Preserve the aggregate budget for active geometry, live q-stack snapshots, and command-owned snapshots.
- Status: implementation, regression, and this plan entry committed; Go test execution remains pending.


### 396. Verify nested graphics-state clip snapshot budget lifecycle

- Add a nested q/q/Q/Q regression with three command-owned clip snapshots.
- Assert the exact peak retained-geometry budget is accepted and a budget one segment below the peak is rejected.
- Verify restored snapshots release only their own q-stack charge while command-owned snapshots remain charged.
- Status: regression and this plan entry committed; Go test execution remains pending.


### 397. Aggregate retained glyph and text-clip geometry under one budget

- Charge original glyph outline segments and separately retained flattened text-clipping contours to the same aggregate segment limit.
- Bound clip flattening by the remaining budget after glyph geometry has been retained.
- Add exact-limit, one-over-limit, and invalid-count regression coverage for combined retained geometry.
- Status: implementation and regression committed; Go test execution remains pending.


### 398. Charge repeated Form BBox clip snapshots to the aggregate text budget

- Revalidate Form text display lists after the Form BBox clip has been cloned onto each paint command.
- Count each command-owned BBox snapshot together with glyph segments and pre-existing active clips.
- Add exact-limit and one-under-limit coverage for repeated Form BBox snapshots.
- Status: implementation and regression committed; Go test execution remains pending.


### 399. Aggregate retained clipping snapshots across nested Form text trees

- Charge every emitted Form text command's active-clip snapshots against a tree-wide retained-geometry budget.
- Include deferred text-clip path contours as retained geometry, in addition to glyph outlines and active clip copies.
- Enforce the budget before appending each command, preventing nested Form invocations from multiplying inherited clip snapshots.
- Add regression coverage for glyph-command clip snapshots and deferred text-clip path geometry.
- Status: implementation and regression committed; Go test execution remains pending.


### 400. Include temporary inherited Form text clips in peak geometry budget

- Bound flattening of inherited Form clip state by the remaining page-wide text geometry budget instead of a fixed per-Form allowance.
- Charge each active Form's flattened working clip snapshot while its commands and nested invocations are processed.
- Keep working snapshots charged alongside emitted command-owned copies and glyph outlines, releasing the temporary charge when recursion unwinds.
- Add exact-limit, over-limit, and invalid-count coverage for the combined working/emitted snapshot budget.
- Status: implementation and regression committed; Go test execution remains pending.


- Replay completed page-level `W`/`W*` clip paths at their path-termination offsets while processing page `q`/`Q` state.
- Apply the active page clip intersection to image commands, including clip-only paths that are intentionally absent from visible path commands.
- Flatten clip geometry under the combined DisplayList segment budget and propagate errors; do not silently omit failed clip geometry.
- Keep Form-local inherited clip stacks separate from page-level clip state to avoid duplicate or cross-scope clipping.
- Repair the Form font fixture so object 7 has its own xref entry, and normalize the test dictionary helper's inserted `/Length` whitespace.
- Status: implementation and fixture fixes committed; runtime Go verification pending.

### 381. Match unfiltered decode allocation capacity to its byte lease

- Replace append-based copying in the no-filter decode path with an exact-length allocation.
- Preserve defensive-copy semantics and the `DecodeWithBudgetLease` ownership contract.
- Add a regression that checks exact capacity, input isolation, reservation size, and explicit lease release.
- Status: implementation, regression test, and architecture note committed; runtime Go verification remains pending in this remote editing session.

### 380. Fix RGBA retained capacity and Form budget compilation regressions

- Compact oversized owned RGBA slices with an exact-length allocation rather than append growth, ensuring the retained capacity equals the pixel length.
- Keep recursive Form decoded-byte budget propagation in int64 without narrowing conversions.
- Existing regression coverage includes oversized RGBA backing storage and recursive Form budget paths.
- Status: fixes and architecture notes committed; Go test execution is not available in this remote GitHub editing session.

### 379. Fuzz bounded object-stream decoding

- Add a dedicated fuzz target for the object-stream decode boundary, complementing the existing decoded-header/member parser fuzz target.
- Exercise unfiltered bytes, FlateDecode input, unsupported filters, and invalid DecodeParms/Filter combinations.
- Cap encoded input and decoded output at 64 KiB to keep malformed-input exploration resource-bounded.
- Status: fuzz target and architecture documentation committed; runtime fuzzing is not claimed in this remote editing session.

### 373. ASCII85 whitespace validation

ASCII85 accepts only horizontal tab, line feed, form feed, carriage return,
and space as whitespace. The tuple decoder now applies that exact byte set
both before the terminator and after it; NUL and other control bytes are
rejected rather than silently discarded. Regression tests cover both sides
of the terminator and all supported whitespace bytes.
### 372. ASCII85 partial-tuple decoding without buffer over-allocation

The standard-library ASCII85 decoder requires four destination bytes even for a
partial final tuple. Decode tuples through a fixed four-byte scratch buffer and
append only produced bytes to the budgeted result, allowing exact-budget short
and non-four-byte-aligned streams without reserving unused output capacity.
Regression tests cover partial tuples, tuple boundaries, zero shorthand, and
strict decoded-byte limits.
### 371. ASCII85 zero-shorthand output budgeting

ASCII85's `z` shorthand expands one input token to four zero bytes. Output
capacity and decoded-buffer reservations now account for that expansion,
including tuple boundaries around shorthand tokens and ignored whitespace.
A regression test decodes multiple shorthand tokens under an exact output
budget and verifies that the reservation is released.
### 370. Image XObject decode cancellation precedence

The shared Image XObject stream decoder now rechecks the caller context when
filter decoding or sample-to-RGBA conversion returns an error. A cancellation
that races with malformed image data is returned in preference to the decode
classification. If cancellation is observed after the decoded-sample lease has
been transferred, the lease is explicitly released before returning.
### 369. Recursive Form image cancellation precedence after resource work

The recursive Form image builder now checks cancellation immediately after
context-aware object resolution, Image XObject decoding, and Form stream
parsing. Cancellation takes precedence over a concurrent parse/decode error,
including both page-root and nested resource resolution. A focused unit test
covers the error-precedence helper for canceled and live contexts.

### 368. Recursive Form image tracing cancellation precedence

The recursive Form image DisplayList builder now rechecks the caller context
immediately after each synchronous Form path trace, BBox clip conversion, and
Form invocation trace. If cancellation races with one of these non-context-aware
phases, the context error takes precedence over a trace or conversion error.
Regression tests use a deterministic context that becomes canceled at the
post-phase checks, covering both path tracing and invocation tracing.

### 367. Recheck page-image cancellation after non-cancellable tracing

- Recheck the request context immediately after page XObject invocation tracing, which does not accept a context.
- Ensure cancellation during tracing takes precedence over a trace error or an empty invocation result.
- Add a deterministic context test that cancels on the post-trace check.
- Status: implementation, regression test, and architecture note committed; runtime Go verification unavailable in the remote editing environment.

### 366. Stop canceled page-image display builds before content tracing

- Check the context immediately after nil validation and before content-stream tracing, so pre-canceled image DisplayList requests do not parse page contents or allocate invocation state.
- Add a regression asserting cancellation takes precedence over an invalid page index when the request is already canceled.
- Status: implementation, regression test, and architecture note committed; runtime Go verification unavailable in the remote editing environment.

### 365. Clarify dedicated-allocation precondition for RGBA ownership transfer

- Document that a restricted-capacity subslice can still retain a larger backing array and cannot be detected from Go slice metadata.
- Require a dedicated allocation for the zero-copy ownership-transfer API; direct arbitrary caller slices to the defensive-copy constructor.
- Add a regression documenting the restricted-capacity aliasing behavior so future changes do not mistake cap equality for proof of allocation size.
- Status: implementation, regression test, and architecture documentation committed; runtime Go verification unavailable in the remote editing environment.

### 364. Bound backing-array retention in owned RGBA images

- Preserve zero-copy ownership transfer when the input slice capacity exactly matches its RGBA payload length.
- Compact short slice views backed by larger arrays before retaining them, so the configured byte budget bounds retained pixel storage.
- Keep validation-before-transfer semantics and cover oversized backing arrays with a regression test.
- Status: implementation, regression test, and architecture notes committed; runtime Go verification unavailable in the remote editing environment.

### 363. Transfer decoded RGBA storage into immutable display images

- Add an explicit ownership-transfer constructor to avoid copying a full decoded RGBA buffer when creating a retained DisplayList image.
- Switch page-level and recursive Form image builders to transfer their private decoded pixel slices.
- Preserve the defensive-copy constructor for public callers that need independent immutable storage.
- Add tests proving storage transfer avoids a second allocation and validates inputs before transfer.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 362. Verify predictor-buffer lease transfer and failure cleanup

- Exercise DecodeWithBudgetLease with Flate plus PNG predictor, proving the predictor output lease remains held after return and is released only by the caller.
- Assert peak reservations include simultaneous filter and predictor buffers.
- Force predictor-buffer reservation failure and assert the prior filter-stage lease is released without leaking bytes.
- Status: focused regression tests committed; Go runtime verification pending.

### 361. Transfer decoded image sample leases to the conversion caller

- Add DecodeWithBudgetLease so the final filter-stage lease remains active after decoding returns.
- Preserve DecodeWithBudget compatibility by releasing the transferred lease at its existing return boundary.
- Use the lease-transfer API for Image XObjects, ensuring sample memory is reserved before allocation and remains accounted throughout RGBA conversion.
- Add tests for filtered and unfiltered output lease lifetime.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 360. Keep decoded image samples budgeted during RGBA conversion

- Reacquire a decoded-byte lease for the caller-owned sample buffer after the filter decoder returns.
- Hold the lease until sample-to-RGBA conversion completes, so the temporary packed samples are not unaccounted while the output allocation is live.
- Align image XObject decoding with the existing page-content concatenation accounting pattern.
- Status: implementation committed; runtime Go verification pending.

### 359. Make recursive Form decoded-byte accounting overflow-safe

- Centralize traversal-wide decoded-byte accounting for every parsed Form stream.
- Reject negative counts and limits as invalid input.
- Check additions using remaining capacity before addition, preventing signed integer overflow from bypassing the aggregate limit.
- Add exact-boundary, over-budget, invalid-input, and overflow regression tests.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 358. Honor cancellation around recursive Form image tracing

- Check a caller context before starting page XObject tracing, then check it again immediately after the non-context-aware trace returns so cancellation is not masked by a tracing error.
- Check cancellation before successful return, including empty Form/image traversal results.
- Add a regression proving an already-canceled request exits before page-index tracing/validation.
- Keep cancellation errors unwrapped as the standard context sentinel.
- Status: implementation and regression test committed; runtime Go verification pending.

### 357. Share glyph-outline segment budget across recursive Form traversal

- Add one traversal-wide glyph segment counter for page-invoked Form XObjects.
- Charge each emitted glyph outline against the same counter, including glyphs emitted by nested child Forms.
- Preserve per-Form builder limits as early allocation guards while preventing each nested Form from independently consuming the full limit.
- Cover exact aggregate budget, one-over rejection, zero/default limit, and invalid negative inputs.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 356. Verify aggregate budgets include replayed page clipping state

- Add a regression where a page clipping path is replayed onto a later image command.
- Assert that both the clipping path geometry and the retained active-clip copy count toward the aggregate segment budget.
- Verify exact-budget acceptance and one-under resource-limit rejection.
- This protects the ordering requirement: replay clipping state before validating the merged DisplayList.
- Status: regression test and documentation committed; runtime Go verification pending.

### 355. Enforce an aggregate geometry budget on combined DisplayLists

- Validate the final merged page DisplayList against one shared segment budget spanning page paths, recursively emitted Form paths, glyph outlines, and retained active-clip contours.
- Keep the existing per-builder limits as early guards; the aggregate check prevents independent path/text/Form budgets from multiplying the final retained geometry.
- Apply the same check to user-space and display-space combined builders.
- Cover exact-budget acceptance, one-under rejection, default budget, and invalid negative limits.
- The final check bounds retained merged geometry; it does not claim to cap all transient allocations made by the individual builders.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 354. Recursively merge nested Form text into combined DisplayLists

- Replace direct-only Form text collection with recursive traversal using each Form's effective resource dictionary.
- Interleave local glyph/text-clip commands with nested Do invocations by hierarchical PaintOrder.
- Carry ancestor Form BBox and invocation-time path clips into child Form glyph commands; retain each child's own BBox and local text clipping.
- Enforce context cancellation, cycle detection, nesting/object limits, and a shared decoded-stream budget during traversal.
- Add a nested Form text regression covering child-local font resources, three-level paint keys, and parent/child BBox clips.
- Runtime Go verification pending.

# go-pdf 完整开发计划

> 项目定位：以 Go 为核心实现的 PDF 文档协议、处理、生成、渲染、验证与应用能力引擎。
>
> 本计划是项目的总纲和验收基线。所有功能必须落到规范条目、模块、测试样本和验收标准，不以“支持常见文件”代替协议覆盖声明。

- 仓库： https://github.com/jilieryuyi/go-pdf
- 目标语言：Go
- 目标平台：Linux、Windows、macOS；后续覆盖 WASM、Android/iOS（按能力分层）
- 目标规范：ISO 32000-1:2008（PDF 1.7）、ISO 32000-2:2020（PDF 2.0）及其勘误/修订；相关 ISO 配套标准和 Adobe 公开扩展按独立兼容层管理
- 核心原则：规范驱动、模块化、可流式处理、可恢复解析、确定性输出、可测试、可审计、默认安全

---

## 0. 项目目标、边界与“100%”定义

### 0.1 最终产品目标

构建一套完整 PDF 引擎，提供：

1. PDF 字节流与文件容器解析。
2. PDF 对象模型、对象图、增量更新和交叉引用解析。
3. 页面树、资源、内容流和图形状态解释。
4. PDF 创建、修改、保存、线性化与增量保存。
5. 文本、矢量图形、图像、透明度、颜色、字体和页面合成渲染。
6. 页面文本提取、结构化提取、布局分析和阅读顺序辅助。
7. 注释、AcroForm、XFA 兼容策略、动作、书签、链接、附件和图层。
8. 加密、权限、数字签名、签名验证和文档完整性检查。
9. PDF/A、PDF/X、PDF/UA 等标准配置文件的验证与受控生成。
10. CLI、Go API、流式 API、批处理 API，以及可选服务端接口。
11. 规范一致性测试、真实文件回归、差分渲染、模糊测试和安全测试。

### 0.2 覆盖等级

每个规范条目必须登记为以下状态之一：

- **Implemented**：实现完成，正向和负向测试通过。
- **Partial**：仅实现明确列出的子集，必须公开限制。
- **ReadOnly**：可解析/读取，但不能安全修改或生成。
- **PassThrough**：可保留原始对象/流并在不改变语义的前提下写回。
- **Unsupported**：明确不支持，并有可检测的错误或诊断。
- **NotApplicable**：不适用于当前配置或版本。

只有实现、测试、互操作和文档均满足验收条件，才允许标记 Implemented。

### 0.3 100% 的工程定义

“100%”以选定规范版本和明确的可选特性集合为边界：

- PDF 1.7 与 PDF 2.0 的规范条目逐条建立追踪矩阵。
- 所有必需条目均实现并有测试。
- 可选条目逐项实现，或明确标记不支持及其影响。
- 厂商私有扩展不混入 ISO 核心覆盖率，单独登记。
- 外部编码/字体/色彩配置文件必须标注版本、许可和依赖。
- 对无法实现或依赖外部运行环境的能力，提供适配器与明确降级行为。

不能承诺“任意 PDF 文件在所有阅读器中像素级一致”。不同阅读器的字体替代、色彩管理、缺陷兼容和厂商扩展会造成差异。项目应提供规范符合度、样本兼容度和渲染差异三类独立指标。

### 0.4 非目标与风险边界

- 不把调用 Poppler、MuPDF、PDFium 等外部引擎包装成 Go 原生引擎。
- 可以通过可选适配器调用系统工具，但核心解析、对象模型、内容解释和渲染架构由 Go 实现。
- 不默认执行 JavaScript、Launch、URI 自动跳转或任意外部动作。
- 不在没有许可审查的情况下捆绑字体、ICC 配置文件、压缩/图像编解码实现。
- 不把“能打开文件”视为安全；必须防范资源耗尽、对象循环、解压炸弹、路径穿越和解析器差异攻击。

---

## 1. 总体架构

### 1.1 分层架构

```
┌──────────────────────────────────────────────────────────┐
│                    Applications / CLI                    │
│  pdfinfo | pdftotext | pdftoppm | pdfimages | pdfvalidate │
├──────────────────────────────────────────────────────────┤
│                    Public Go APIs                         │
│ Document / Page / Object / Render / Extract / Create      │
├──────────────────────────────────────────────────────────┤
│                  Document Services                        │
│ Edit | Merge | Split | Optimize | Repair | Sign | Validate│
├──────────────────────┬───────────────────────────────────┤
│    Rendering Engine  │       Semantic Engine             │
│ Graphics State       │ Text/Layout/Structure/Forms       │
│ Path/Text/Image      │ Tags/Reading Order/Annotations    │
│ Transparency/Color   │ Search/Extraction/Accessibility   │
├──────────────────────┴───────────────────────────────────┤
│                  PDF Interpretation                       │
│ Content Operators | Resource Resolution | Page Tree      │
│ Actions | Annotations | Forms | Optional Content          │
├──────────────────────────────────────────────────────────┤
│                    PDF Object Model                       │
│ Null/Bool/Number/Name/String/Array/Dict/Stream/Reference  │
│ Object Graph | Resolver | Cache | Incremental Revisions   │
├──────────────────────────────────────────────────────────┤
│                     Syntax Layer                          │
│ Lexer | Parser | Serializer | XRef | Trailer | Repair     │
├──────────────────────────────────────────────────────────┤
│                     I/O and Codecs                         │
│ ReaderAt | Seek | Stream | Filters | Crypto | Image Codecs│
└──────────────────────────────────────────────────────────┘
```

### 1.2 核心包规划

建议从稳定的公共 API 与内部实现分离开始：

- `pdf`：公共入口、Document、Page、Open、Create。
- `internal/syntax`：词法、语法、对象序列化。
- `internal/object`：对象类型、引用、对象图、解析上下文。
- `internal/xref`：传统 xref 表、xref stream、混合引用表。
- `internal/document`：Catalog、Pages、Info、Metadata、版本和修订。
- `internal/content`：内容流 token、操作符、解释器。
- `internal/resource`：字体、XObject、Pattern、Shading、ColorSpace 等资源。
- `internal/graphics`：图形状态、路径、裁剪、变换和绘制。
- `internal/text`：字体映射、字形、编码、文本布局和度量。
- `internal/image`：图像对象、解码、采样和像素转换。
- `internal/color`：颜色空间、ICC、色彩转换和输出意图。
- `internal/render`：显示列表、栅格化、合成和输出后端。
- `internal/crypto`：标准安全处理器、密码学和权限。
- `internal/signature`：签名容器、ByteRange、CMS/PKCS#7 验证适配。
- `internal/forms`：AcroForm、字段树、外观流和计算/格式化。
- `internal/annotation`：注释模型、外观和交互。
- `internal/structure`：Tagged PDF、结构树和 ParentTree。
- `internal/validate`：规范规则、配置文件验证和诊断。
- `internal/writer`：完整写入、增量更新、对象编号和文件布局。
- `internal/security`：输入限制、沙箱策略和安全诊断。
- `extract`：文本、图片、元数据和结构化提取公共 API。
- `render`：页面渲染公共 API。
- `create`：文档生成和布局辅助 API。
- `cmd`：命令行工具。

内部包不承诺兼容性；公共 API 在 v1 后遵循语义化版本。

### 1.3 核心数据模型

- Document：文件、修订、对象解析器、Catalog、权限和诊断。
- Revision：每次增量更新的 xref/trailer/对象可见性。
- Object：PDF 原生对象的不可变或受控变更表示。
- Ref：对象号与 generation number。
- Stream：字典、原始字节源、过滤器链、解码状态。
- Page：页面字典、父节点、MediaBox/CropBox/Rotate/UserUnit、资源和内容。
- ResourceScope：页面与 Form XObject 的资源继承范围。
- DisplayList：渲染前的规范化绘制命令。
- Diagnostic：级别、规则 ID、对象引用、字节偏移、页面索引和修复建议。

### 1.4 架构约束

- 解析层不得依赖渲染层。
- 对象模型不得依赖具体图像后端。
- 渲染器通过 DisplayList 与资源接口解耦。
- 所有 I/O、解码、渲染和递归操作均支持 context 取消和资源预算。
- 默认保留未知字典项和可安全透传的扩展对象。
- 解析对象与修改对象必须区分，避免意外破坏增量修订。
- 错误必须携带阶段、对象引用、页面和偏移等上下文。
- 不允许通过全局可变状态共享文档解析器或渲染器。

---

## 2. 规范与协议覆盖矩阵

建立 `docs/spec/coverage.csv`，每一行至少包含：

`spec_version, clause, feature, module, status, tests, notes, owner`

### 2.1 文件结构与语法

- PDF 文件头、版本标识、二进制标记。
- 间接对象、对象号、generation number。
- Null、Boolean、Number、Name、String、Array、Dictionary。
- Literal String、Hex String、转义、嵌套括号和字符字节。
- Stream、Endstream、长度间接引用和边界校验。
- Endobj、Eof、注释和空白。
- 对象偏移、对象边界、损坏输入处理。
- 传统交叉引用表。
- xref stream。
- 混合引用表与 XRefStm。
- Prev 链与多次增量修订。
- Trailer、Root、Info、ID、Encrypt、Size。
- 对象流 Object Stream。
- 线性化字典和 Hint 表。
- 尾随数据与多重 EOF 的兼容策略。
- 错误 xref、错误偏移和对象扫描修复。
- 加密对象的解析顺序和例外规则。

### 2.2 PDF 版本支持

- PDF 1.0–1.3：历史文件兼容性研究和样本支持。
- PDF 1.4：透明度、软遮罩等。
- PDF 1.5：对象流、xref stream、可选内容等。
- PDF 1.6：相关新增特性。
- PDF 1.7：ISO 32000-1 核心目标。
- PDF 2.0：ISO 32000-2 核心目标。
- 版本扩展声明、Extension Dictionary 和 BaseVersion。
- 每个特性按实际引入版本登记，不用版本号猜测能力。

### 2.3 文档级结构

- Catalog。
- Pages 树、Count、Kids、Parent。
- 页面继承属性。
- Page Label。
- Page Mode、Page Layout。
- Viewer Preferences。
- Metadata、Info、XMP。
- Names Tree、Number Tree。
- Destination、Outline/Bookmark。
- OpenAction、Additional Actions。
- URI、GoTo、GoToR、Named、SubmitForm 等动作的安全策略。
- EmbeddedFiles、File Specification、Associated Files。
- Collection/Portfolio。
- PieceInfo、Private Data。
- Document ID、版本和修订历史。

### 2.4 页面字典与几何

- MediaBox、CropBox、BleedBox、TrimBox、ArtBox。
- Rotate、UserUnit、Resources、Contents。
- 页面框缺失、非法、超界和继承处理。
- 坐标系统、默认用户空间、设备空间。
- 页面旋转和缩放矩阵。
- 页面裁剪和可视区域。
- 打印区域与屏幕区域差异。

### 2.5 内容流协议

- 内容流词法和操作符解析。
- 操作数栈与操作符分派。
- q/Q 图形状态栈。
- cm 变换矩阵。
- w、J、j、M、d、ri、i、gs。
- m、l、c、v、y、h、re。
- S、s、f、F、f*、B、B*、b、b*、n。
- W、W* 裁剪路径。
- BT、ET。
- Tc、Tw、Tz、TL、Tf、Tr、Ts。
- Td、TD、Tm、T*。
- Tj、TJ、单引号、双引号。
- Do、BI、ID、EI。
- sh。
- CS、cs、SC、SCN、sc、scn、G、g、RG、rg、K、k。
- BMC、BDC、EMC、MP、DP。
- BX、EX 兼容区段。
- 未知操作符诊断和兼容处理。
- 内容流跨多个 Contents 数组元素的连接语义。
- 内联图像边界识别和二进制数据安全扫描。

---

## 3. 解析器与对象系统

### 3.1 Lexer

- 字节级扫描，不假定 UTF-8。
- PDF Name 的 #xx 解码。
- 数字格式、正负号、小数和指数边界。
- 字符串括号嵌套、转义、八进制转义、换行续接。
- Hex String 奇数长度和非法字符策略。
- 注释、空白、CR/LF/CRLF。
- Stream 原始字节边界。
- 位置追踪与错误恢复。
- fuzz-safe，无无限循环。

### 3.2 Parser

- 递归深度限制。
- 最大对象大小、数组长度、字典项数。
- 严格模式和宽容模式。
- 引用识别与延迟解析。
- 对象流内对象解析。
- 循环引用检测。
- 缺失对象、重复对象号和 generation 冲突处理。
- 保留原始字节范围，支持增量更新和诊断。

### 3.3 XRef 与对象解析

- xref table。
- xref stream。
- Hybrid-reference files。
- Prev 链递归和修订合并。
- Free/In-use/Compressed 条目。
- Object Stream 索引与对象偏移。
- 对象缓存和并发安全。
- 按需解析，避免无谓加载所有流。
- 损坏 xref 重建扫描。
- 修复前后差异报告。

### 3.4 对象模型与序列化

- 原生类型完整表示。
- Name/String 字节语义分离。
- 数字精度策略。
- Dictionary 顺序稳定输出策略。
- Stream Length 自动计算。
- 直接对象与间接对象转换规则。
- 引用重映射和对象回收。
- 循环引用写入保护。
- 未知键值保留。
- Canonical/compact/debug 三类序列化模式。
- 序列化 round-trip 属性测试。

---

## 4. Stream Filter 与编码体系

### 4.1 必须覆盖的过滤器

- ASCIIHexDecode。
- ASCII85Decode。
- LZWDecode。
- FlateDecode。
- RunLengthDecode。
- CCITTFaxDecode。
- JBIG2Decode。
- DCTDecode。
- JPXDecode。
- Crypt。
- Predictor：TIFF Predictor、PNG Predictors。
- DecodeParms 默认值、数组形式和过滤器链。
- 多过滤器顺序、异常参数与截断输入。
- Inline Image 的过滤器与参数解析。

### 4.2 解码器设计

- 统一 Filter 接口。
- 流式 Reader/Writer。
- 最大解压字节数、最大压缩比和超时/取消。
- 可选解码器注册机制。
- 解码失败保留原始流。
- 过滤器链错误定位。
- 编码和解码双向测试。
- 外部库依赖的许可证、CGo 和跨平台审查。

### 4.3 编码格式与外部依赖

对 JBIG2、JPEG 2000、CCITT 等复杂格式分别评估纯 Go 实现与合规第三方实现。每个适配器必须注明：

- 上游项目与固定版本。
- 许可证。
- 安全公告跟踪方式。
- 解码能力和编码能力是否对称。
- 精度、色彩和异常文件行为。
- 不可用时的降级策略。

---

## 5. 字体与文本引擎

### 5.1 字体类型

- Type 1。
- Multiple Master Type 1（适用范围单独评估）。
- TrueType。
- Type 0 Composite Fonts。
- CIDFont Type 0。
- CIDFont Type 2。
- Type 3。
- Standard 14 Fonts。
- 嵌入字体与未嵌入字体。
- 子集字体。
- OpenType 容器及其 PDF 允许的字体程序形式。

复合字形的 XY 组件偏移由整数与精确坐标展开路径共用同一变换辅助函数，确保 `SCALED_COMPONENT_OFFSET` 的完整二维矩阵应用及 `ROUND_XY_TO_GRID` 顺序一致；两种展开模式均覆盖含剪切项的回归样例。

TrueType 复合字形解析阶段即强制每个复合字形最多存在一个 `USE_MY_METRICS` 组件；该结构约束不再仅依赖度量感知展开 API 才能发现，并由底层解析器回归测试覆盖。

### 5.2 字符编码与映射

TrueType 复合字形解析要求 `WE_HAVE_INSTRUCTIONS` 仅出现在最后一个组件记录；在后续组件之前声明指令会被视为畸形字体并明确拒绝。该结构约束由复合字形解析器的负向回归测试覆盖。


当前实现进展（2026-12-28）：TrueType Unicode cmap 已提供 Format 4 与
Format 12 的基础解析和 Unicode→GID 查询。解析器对 encoding-record 子表偏移、
Format 4 的对齐字形数组偏移及终止哨兵、Format 12 的保留字段/精确分组长度/
分组数量预算/Unicode 标量范围进行校验；对应正负向测试和独立 fuzz targets
已纳入。该状态仍属于字体映射子集，不代表 Encoding CMap、ToUnicode、
CIDToGIDMap 或全部 PDF 字体编码链路已经完整支持。


- StandardEncoding。
- WinAnsiEncoding。
- MacRomanEncoding。
- PDFDocEncoding。
- MacExpertEncoding。
- Differences。
- Encoding CMap。
- ToUnicode CMap。
- Identity-H / Identity-V。
- CIDSystemInfo。
- CIDToGIDMap。
- Glyph 名称映射。
- 字符代码、CID、GID、Unicode 的独立映射。
- 缺失 ToUnicode 时的提取策略。
- 复合字符、代理字符和不可映射字符处理。

### 5.3 字体度量与文本布局

- FontMatrix、FontBBox、Widths、W、W2、DW、DW2。
- 字符间距、词间距、水平缩放、行距、基线偏移。
- 字形 advance、垂直书写和垂直度量。
- 文本矩阵、行矩阵和 CTM 合成。
- TJ 数组字距调整。
- 字体替代与字体回退策略。
- 子集字体识别和嵌入字体缓存。
- 字体损坏隔离和安全解析。

### 5.4 复杂文本

- Unicode 双向文本。
- 阿拉伯文连接与 shaping。
- Indic、东南亚文字 shaping。
- CJK 字符集、竖排和标点挤压策略。
- OpenType GSUB/GPOS。
- 组合附加符号。
- Emoji 彩色字体的支持边界。
- 文字提取顺序与视觉顺序分离。

### 5.5 文本提取

- 按内容流顺序提取。
- 按字形位置提取。
- 按行/段落聚合。
- 页面区域过滤。
- 字体与字号信息。
- 字符边界框。
- Unicode 纠错与替代策略。
- 阅读顺序启发式。
- Tagged PDF 结构顺序优先策略。
- 隐藏文字、OCR 文字层和重复文字识别。

---

## 6. 图形与渲染引擎

### 6.1 图形状态

- CTM 与矩阵运算。
- 线宽、线帽、连接、斜接限制。
- 虚线模式。
- 填充和描边规则。
- 裁剪路径与裁剪栈。
- ExtGState。
- 混合模式。
- Alpha 常量。
- AIS、TK、OP、op、OPM。
- 文本渲染模式。
- Soft Mask。
- 过印与 overprint 模拟策略。

### 6.2 路径与矢量绘制

- 直线、三次贝塞尔曲线和闭合路径。
- 非零环绕与奇偶填充。
- 描边扩展、斜接和虚线。
- 曲线平坦化误差控制。
- 裁剪和路径相交。
- 高 DPI 抗锯齿。
- 亚像素精度和边缘一致性。
- 复杂路径的性能预算。

### 6.3 XObject

- Image XObject。
- Form XObject。
- PostScript XObject 的兼容性策略。
- Form Matrix、BBox、Resources。
- Form 引用嵌套和循环保护。
- Group、Transparency Group。
- Image Mask、Soft Mask。
- Matte、Decode、Interpolate。
- Image Alternates 与高分辨率资源选择策略。

### 6.4 图像渲染

- Gray、RGB、CMYK、Indexed、Separation、DeviceN。
- ImageMask。
- Stencil Mask。
- Soft Mask。
- Decode 数组。
- BitsPerComponent。
- Image Interpolate。
- JPX、JBIG2、CCITT、DCT。
- 像素采样、缩放和重采样。
- Alpha 合成。
- 超大图像分块和内存预算。
- 图像方向、色彩配置和透明背景处理。

### 6.5 颜色管理

- DeviceGray、DeviceRGB、DeviceCMYK。
- CalGray、CalRGB、Lab。
- ICCBased。
- Indexed。
- Separation。
- DeviceN。
- Pattern ColorSpace。
- ICC Profile 解析。
- Rendering Intent。
- DefaultGray/DefaultRGB/DefaultCMYK。
- OutputIntent。
- 色域映射。
- 黑点补偿策略。
- 透明度组的色彩空间。
- 设备相关与设备无关输出差异测试。

### 6.6 Pattern 与 Shading

- Tiling Pattern：Colored / Uncolored。
- Pattern Matrix、BBox、XStep、YStep。
- Axial Shading。
- Radial Shading。
- Free-form Gouraud Triangle Mesh。
- Lattice-form Gouraud Triangle Mesh。
- Coons Patch Mesh。
- Tensor-product Patch Mesh。
- Function-based Shading。
- Function 类型 0、2、3、4。
- Function 输入输出范围和采样。
- 网格边界、插值和精度。

### 6.7 透明度与合成

- Alpha 常量和软遮罩。
- Isolated / Knockout Group。
- Blend Mode 全集。
- Soft Mask Group。
- Matte。
- Transparency Group 色彩空间。
- Backdrop 与初始 backdrop。
- 透明度扁平化（可选输出功能）。
- 透明度与剪裁、图案、文本、图像交叉测试。

### 6.8 渲染后端

- 统一 DisplayList。
- CPU 软件栅格器作为规范基准。
- 可选 GPU 后端，不能改变语义基线。
- PNG、JPEG、TIFF 等输出适配器。
- 页面缩略图。
- 指定 DPI、目标尺寸和裁剪区域。
- 旋转、背景色和透明背景。
- 多页并发渲染。
- 瓦片渲染和超大页面。
- 取消、进度、内存预算。
- 像素差异与感知差异评估。

---

## 7. 页面交互与文档高级功能

### 7.1 注释

- Text。
- Link。
- FreeText。
- Line。
- Square、Circle。
- Polygon、PolyLine。
- Highlight、Underline、Squiggly、StrikeOut。
- Stamp。
- Caret。
- Ink。
- Popup。
- FileAttachment。
- Sound、Movie、Screen、3D 的安全支持边界。
- Widget。
- Redact。
- RichMedia 的受限兼容策略。
- 注释外观流 AP。
- 注释状态、回复、作者和日期。
- QuadPoints、Border、BS、C、CA。
- 注释打印、隐藏、不可见和显示标志。
- 注释编辑、扁平化和外观生成。

### 7.2 AcroForm

- 字段树和继承属性。
- Text、Button、Checkbox、Radio、Choice、Signature。
- 字段名称、部分名称和完全限定名称。
- 值 V、默认值 DV、选项 Opt。
- Field Flags。
- Widget Annotation。
- 外观状态 AP/N/R/D。
- NeedAppearances。
- 字段格式化、校验和计算动作。
- XFA 存在检测、保留和不支持诊断。
- 表单填写、扁平化和重新生成外观。
- 字段签名锁定和权限处理。

### 7.3 数字签名

- Signature Dictionary。
- ByteRange 校验。
- Contents 中 CMS/PKCS#7 容器解析。
- Detached Signature。
- RFC 3161 时间戳。
- 证书链验证适配。
- OCSP/CRL 状态适配。
- DocMDP、FieldMDP。
- MDP 权限和增量修改检测。
- PAdES 基础能力与等级路线。
- 签名创建的确定性字节布局。
- 签名后禁止破坏原始字节范围。
- 验证结果分层：数学有效、证书可信、时间可信、文档修改状态。
- 私钥通过外部 KeyProvider/HSM 接口提供，不记录私钥。

### 7.4 加密与权限

- Standard Security Handler。
- RC4 历史文件读取兼容（按安全策略禁用新建）。
- AES-128。
- AES-256。
- PDF 2.0 安全处理器相关规则。
- User Password / Owner Password。
- Permissions。
- EncryptMetadata。
- 字符串和流加解密。
- Crypt Filter。
- 对象级密钥派生。
- 密码错误和权限拒绝。
- 加密文档增量更新。
- 不支持算法的明确拒绝和只读策略。

### 7.5 书签、链接与动作

- Outline 树。
- Named Destinations。
- Explicit Destinations。
- GoTo、GoToR、GoToE。
- URI。
- Named Actions。
- SubmitForm、ResetForm、ImportData。
- JavaScript Action 仅解析和隔离，默认不执行。
- Launch、GoToR 等外部动作默认受策略控制。
- 目标页面和坐标解析。
- 链接矩形和四边形区域。

### 7.6 可选内容与图层

- OCProperties。
- OCG。
- OCMD。
- Usage Application Dictionary。
- 默认配置和用户配置。
- 内容流 BDC/EMC 与 OC 引用。
- 图层显示/隐藏。
- 图层打印和导出策略。
- 图层状态对渲染、文本提取和扁平化的影响。

### 7.7 结构化与无障碍

- MarkInfo。
- StructTreeRoot。
- StructElem。
- ParentTree。
- RoleMap、ClassMap。
- MCID、MCR、OBJR。
- 标题、段落、列表、表格、图、公式、链接等角色。
- Alt、ActualText、Lang、Dir。
- 阅读顺序。
- Artifact 标记。
- Tagged PDF 检查。
- PDF/UA 相关规则验证。
- 结构树修复建议，不自动猜测语义并覆盖原文。

---

## 8. 文档创建、修改和写入

### 8.1 创建 API

- 新建 Document。
- 新建页面和页面树。
- 页面尺寸、方向和页面框。
- 添加文字、路径、图像、表格和链接。
- 字体嵌入和子集化。
- 页面资源管理。
- 内容流生成。
- 元数据、书签和附件。
- 注释和表单创建。
- Tagged PDF 创建路线。
- 输出 PDF 1.7 / 2.0 版本选择。

### 8.2 修改 API

- 修改元数据。
- 添加、删除、重排页面。
- 替换页面内容。
- 修改页面框和旋转。
- 添加/删除注释。
- 填写表单。
- 添加附件。
- 修改书签和链接。
- 页面旋转和裁剪。
- 图片压缩和资源去重。
- 字体子集优化。
- 页面扁平化。
- 对象清理与不可达对象回收。
- 加密/解密（遵循权限和签名限制）。

### 8.3 合并与拆分

- 多文档合并。
- 指定页范围合并。
- 页面拆分。
- 页面重排。
- 页面复制。
- 资源重映射。
- 字体、图片、Form XObject 去重。
- Names Tree、Outlines、AcroForm 冲突处理。
- 目标链接重写。
- Tagged PDF 结构树重建策略。
- 签名失效警告和保留策略。
- 加密文档权限检查。

### 8.4 Writer

- 对象编号分配。
- 对象写入顺序。
- xref table 写入。
- xref stream 写入。
- Trailer 写入。
- Stream Length 计算。
- 文件 ID。
- 完整重写。
- 增量更新。
- Revision 链。
- 线性化 PDF。
- 对象流压缩。
- Flate 压缩策略。
- 确定性输出模式。
- 写入原子性与失败清理。
- 保存后重新打开验证。
- 写入签名预留区和 ByteRange。

---

## 9. 标准配置文件与合规验证

每个配置文件应作为独立规则集，不把基础 PDF 解析能力与配置文件合规混为一谈。

### 9.1 PDF/A

- PDF/A-1a、1b。
- PDF/A-2a、2b、2u。
- PDF/A-3a、3b、3u。
- PDF/A-4、4e、4f（按对应规范版本）。
- 字体嵌入与 Unicode 映射。
- 颜色和 OutputIntent。
- XMP 元数据。
- 禁止特性检查。
- 附件规则。
- 透明度和图层限制。
- 文件标识和版本声明。
- 验证报告及定位信息。

### 9.2 PDF/X

- PDF/X-1a。
- PDF/X-3。
- PDF/X-4。
- 相关修订版本和配置文件。
- OutputIntent、色彩空间、分色和印刷要求。
- TrimBox/BleedBox。
- 字体和透明度规则。
- 印前检查报告。

### 9.3 PDF/UA

- PDF/UA-1。
- PDF/UA-2。
- Tagged PDF 完整性。
- 语言、标题、替代文本。
- 表格结构和列表语义。
- 阅读顺序与标记内容关联。
- Artifact 和装饰内容规则。
- 自动检测与人工检查项区分。

### 9.4 其他标准与扩展

- PDF/E。
- PDF/VT。
- PDF 2.0 配套标准。
- WTPDF 等新配置文件：按规范成熟度独立评估。
- ZUGFeRD / Factur-X 等嵌入式业务标准：作为上层配置和附件解析适配。
- 厂商扩展与行业私有规范单独登记。

### 9.5 验证器

- 规则注册机制。
- 版本与配置文件选择。
- 严重级别：Error、Warning、Info。
- 对象/页面/字节偏移定位。
- 机器可读 JSON 报告。
- HTML/文本报告。
- 可复现验证。
- 修复建议与自动修复分离。
- 验证器自身规则测试和已知合规样本。

---

## 10. 文本、图像和结构化提取

### 10.1 文本

- 全文提取。
- 页面级提取。
- 字符级位置。
- 字体和字号。
- 行、段落和块。
- 阅读顺序。
- 表格区域辅助识别。
- 页眉页脚识别辅助。
- 文本搜索与匹配。
- 正则与区域查询。
- Unicode 规范化选项。

### 10.2 图像

- 页面中嵌入图像提取。
- 原始压缩流提取。
- 解码后像素提取。
- 图像掩码与软掩码。
- 图像尺寸、色彩空间和位深。
- 重复图像去重。
- 页面坐标和变换信息。
- 内联图像提取。

### 10.3 结构化结果

- 页面树和页面信息。
- 文本块、字符框和图像框。
- 路径/矢量元素的可选输出。
- 注释和表单字段。
- 书签和链接。
- 结构树。
- JSON 与可扩展事件接口。

### 10.4 OCR 接口

OCR 不属于 PDF 核心协议解析器。提供独立 OCR Provider 接口：

- 页面图像输入。
- 区域裁剪。
- OCR 文字与置信度。
- 坐标映射。
- OCR 结果作为独立层或可选文字层写回。
- 不覆盖已有文本。
- 外部 OCR 引擎可选，不作为核心强依赖。

---

## 11. 公共 API 设计

### 11.1 打开与解析

```go
doc, err := pdf.OpenFile("input.pdf")
if err != nil {
    return err
}
defer doc.Close()

info := doc.Info()
pages := doc.Pages()
```

建议同时支持：

- Open(io.Reader)
- Open(io.ReaderAt, size)
- OpenFile(path)
- OpenWithOptions(reader, options)
- PasswordProvider
- Strict / Repair 模式
- 限制和诊断回调

### 11.2 渲染

```go
img, err := render.Page(ctx, doc, 0, render.Options{
    DPI: 144,
    Format: render.PNG,
})
```

### 11.3 文本提取

```go
result, err := extract.Text(ctx, doc, extract.Options{
    IncludePositions: true,
    ReadingOrder: true,
})
```

### 11.4 创建与保存

```go
doc := pdf.New()
page := doc.AddPage(pdf.PageSizeA4)
page.DrawText("Hello PDF", 72, 72, textStyle)

err := doc.SaveFile("output.pdf")
```

以上为 API 方向示意，最终签名以 API 设计评审为准。

### 11.5 API 设计要求

- context.Context 用于长耗时操作。
- Options 使用结构体，不使用大量位置参数。
- Reader/Writer 和 ReaderAt/Seeker 按能力组合。
- 错误使用可判断的类型和稳定错误码。
- 零值配置具备安全默认值。
- 文档对象并发访问规则明确。
- 不泄漏内部对象可变指针。
- 所有公共 API 提供示例和行为契约。

---

## 12. CLI 工具规划

统一入口：`go-pdf`，也可提供独立子命令。

- `info`：文档信息、版本、页数、加密和元数据。
- `validate`：PDF 语法和配置文件验证。
- `render`：页面渲染为图片。
- `text`：文本提取。
- `images`：图像提取。
- `merge`：合并。
- `split`：拆分。
- `extract`：按类型提取资源。
- `optimize`：资源去重和压缩。
- `repair`：损坏文件诊断和可选修复。
- `encrypt` / `decrypt`：受控加密操作。
- `form`：表单查看、填写和扁平化。
- `sign` / `verify-signature`：签名和验证。
- `compare`：文档结构和渲染差异比较。
- `benchmark`：基准测试。
- `version`：版本、构建信息和能力清单。

CLI 要求支持 stdin/stdout（适用时）、退出码、JSON 输出、批处理、取消和安全限制。

---

## 13. 安全、稳定性与性能

### 13.1 输入安全

- 文件大小限制。
- 最大对象数量。
- 最大递归深度。
- 最大字典/数组元素数。
- 最大 Stream 解压尺寸。
- 最大压缩比。
- 最大页面数。
- 最大图像像素数。
- 最大字体程序尺寸。
- 最大内容操作符数量。
- 循环引用和循环 Form XObject 检测。
- 超时与 context 取消。
- 外部文件和 URI 默认不访问。
- JavaScript 默认不执行。
- 路径和附件名净化。
- 加密与签名输入严格边界检查。

### 13.2 内存与并发

- 按需解析。
- Stream 零拷贝/分块读取。
- 对象缓存上限。
- 页面级并发。
- 文档级只读并发策略。
- 池化仅在基准证明有收益时使用。
- 大图像瓦片化。
- 避免无界 goroutine。
- 明确 Close 和资源生命周期。

### 13.3 性能目标

性能指标必须通过基准样本建立，不在没有测量前承诺固定倍数。

- 冷启动时间。
- 文件打开延迟。
- 首屏渲染时间。
- 页/秒。
- 像素/秒。
- 文本提取吞吐。
- 峰值内存。
- 单页和多页并发扩展性。
- 超大文件稳定性。
- 不同压缩和字体类型分组统计。

### 13.4 可观测性

- 结构化日志。
- 解析阶段耗时。
- 对象和流统计。
- 页面渲染耗时。
- 解码器耗时。
- 内存峰值。
- 诊断计数。
- 可选 trace hook。
- 不在日志中输出密码、签名私钥或敏感文档内容。

---

## 14. 测试体系与质量门禁

### 14.1 测试分层

1. 单元测试：每个对象、操作符、过滤器和规则。
2. 属性测试：序列化往返、矩阵运算、编码/解码。
3. Fuzz 测试：Lexer、Parser、XRef、Filter、CMap、内容流、图像和字体解析。
4. 集成测试：完整文档读取、提取、修改、保存、重开。
5. 规范测试：按 ISO 条款映射的正向和负向样本。
6. 回归测试：每个历史缺陷保留最小复现文件。
7. 差分测试：与多个成熟 PDF 阅读器/渲染器比较。
8. Golden Test：固定样本和渲染基准图。
9. 安全测试：恶意对象、解压炸弹、超深嵌套、循环引用。
10. 性能测试：固定硬件/环境、固定样本集和历史趋势。

### 14.2 样本库

按许可和来源建立测试样本清单：

- 自制最小 PDF。
- ISO/行业公开测试样本。
- 开源项目公开测试文件。
- PDF 版本分层样本。
- 扫描件、电子文档、印刷文件。
- 多语言、复杂字体和竖排样本。
- 表单、签名、加密、图层、透明度样本。
- 损坏与畸形样本。
- 超大文件和性能样本。

每个样本记录来源、许可、预期能力、测试类型和 SHA-256。不得提交来源不明或有版权风险的文档。

### 14.3 CI 门禁

- gofmt。
- go vet。
- golangci-lint（规则按项目实际配置）。
- go test ./...。
- race detector。
- fuzz smoke tests。
- 最低支持 Go 版本与当前稳定版本构建。
- Linux、Windows、macOS 构建。
- 依赖漏洞检查。
- 许可证扫描。
- API 文档示例编译。
- 覆盖率趋势门禁。
- Golden 渲染差异报告。

### 14.4 发布质量

任何模块不得仅因代码完成就宣布完成。必须同时满足：

- 功能实现。
- 正常输入测试。
- 畸形输入测试。
- 资源限制测试。
- 回归测试。
- API 文档。
- 已知限制。
- 性能基线（适用时）。
- 跨平台构建。

---

## 15. 分阶段实施路线图

以下阶段按依赖顺序推进。每个阶段结束都要提交代码、测试、文档和能力清单。

### Phase 0：项目治理与规范基线

- 初始化 Go module。
- 确定模块边界、包命名和 API 兼容策略。
- 建立 ADR 架构决策记录。
- 建立 PDF 1.7 / 2.0 规范条款清单。
- 建立 coverage.csv 和术语表。
- 建立样本许可政策。
- 建立 CI、lint、测试目录和安全策略。
- 交付：项目骨架、总架构文档、规范追踪模板。

### Phase 1：基础语法与对象模型

- Lexer。
- Parser。
- 原生对象类型。
- 引用和间接对象。
- Dictionary、Array、String、Name。
- Stream 边界。
- Serializer。
- 错误模型和资源预算。
- 交付：能解析和序列化基础 PDF 对象。

### Phase 2：XRef、Trailer 与完整文件打开

- xref table。
- xref stream。
- Trailer。
- Prev 修订链。
- Object Stream。
- Hybrid-reference。
- Catalog 和 Pages 树。
- 严格解析和修复模式。
- 交付：支持主流 PDF 文件结构的只读 Document API。

### Phase 3：Stream Filters

- ASCIIHex、ASCII85。
- Flate、RunLength、LZW。
- Predictor。
- DCT、CCITT。
- JBIG2、JPX。
- Crypt Filter。
- 过滤器链、预算和模糊测试。
- 交付：过滤器能力矩阵和可插拔解码器。

### Phase 4：页面、资源与内容流解释

- 页面继承和页面几何。
- Resource Dictionary。
- 内容流操作符解析。
- 图形状态栈。
- 路径、裁剪、矩阵。
- 文本操作符。
- XObject、Pattern、Shading。
- 交付：完整页面 DisplayList。

### Phase 5：字体与文本

- 字体类型和字体程序解析。
- Encoding/CMap/ToUnicode。
- CID/GID 映射。
- 字体度量。
- 文本布局和复杂文本。
- 字体回退。
- 文本提取与定位。
- 交付：多语言文本解析、提取和绘制。

### Phase 6：基础渲染器

- CPU 栅格器。
- 路径填充和描边。
- 文本绘制。
- 图像绘制。
- 裁剪、矩阵、抗锯齿。
- 页面缩放、旋转和裁剪。
- Golden Test。
- 交付：可用的 PNG 页面渲染器。

### Phase 7：高级图形与色彩

- 全部颜色空间。
- ICC 和 OutputIntent。
- Pattern 与 Shading。
- Transparency Group。
- Blend Mode 和 Soft Mask。
- Image Mask。
- 过印和印刷相关能力。
- 交付：复杂 PDF 高保真渲染能力。

### Phase 8：文档生成与修改

- Document Builder。
- 页面和资源创建。
- 文本、图像、矢量绘制。
- 完整 Writer。
- xref table / xref stream 输出。
- 增量更新。
- 对象清理和资源去重。
- 交付：可独立创建和修改 PDF。

### Phase 9：文档管理能力

- 合并、拆分、重排、复制。
- 元数据和 XMP。
- 书签、链接、Names Tree。
- 附件和 EmbeddedFiles。
- 页面标签、页面框。
- 优化和修复工具。
- 交付：完整文档管理 API。

### Phase 10：注释与表单

- 全部常见注释类型。
- 外观流解析与生成。
- AcroForm 字段树。
- Widget。
- 填写、重置、扁平化。
- XFA 检测和兼容策略。
- 交付：交互式文档处理能力。

### Phase 11：加密与数字签名

- Standard Security Handler。
- AES 系列算法。
- 权限和加解密。
- Signature Dictionary。
- ByteRange。
- CMS 验证。
- 时间戳、证书状态适配。
- 增量签名写入。
- 交付：加密与签名全生命周期能力。

### Phase 12：结构化 PDF 与高级特性

- Tagged PDF。
- Structure Tree。
- Optional Content。
- Actions 安全策略。
- RichMedia/3D 等高级对象的检测、保留和受控支持。
- 阅读顺序和无障碍辅助。
- 交付：高级文档语义和交互能力。

### Phase 13：标准配置文件与验证器

- PDF/A 全系列适用版本。
- PDF/X 相关配置文件。
- PDF/UA 相关配置文件。
- PDF 2.0 规则。
- 规则注册系统。
- 报告、诊断和自动修复边界。
- 交付：规范条款级验证报告。

### Phase 14：CLI、批处理与生态接口

- CLI 子命令。
- JSON 输出。
- 批处理和流式处理。
- 插件/Provider 接口。
- OCR 接口。
- 图像输出适配。
- 可选服务端包装。
- 交付：可供开发者和运维使用的工具链。

### Phase 15：兼容性、性能与安全收敛

- 大型真实文档测试。
- 跨平台测试。
- 差分渲染。
- 解析器 fuzz 长时间运行。
- 安全审计。
- 性能优化。
- 规范矩阵清零或明确例外。
- 发布候选版本。
- 交付：RC、兼容性报告、性能报告和安全报告。

### Phase 16：正式发布与长期维护

- v1.0 API 冻结。
- 规范覆盖声明。
- 支持矩阵。
- 迁移指南。
- 安全响应流程。
- 依赖升级政策。
- PDF 2.0 勘误跟进。
- 新标准和扩展跟进。
- 交付：稳定版及持续兼容性维护机制。

---

## 16. 里程碑与验收标准

| 里程碑 | 可验收结果 |
|---|---|
| M0 架构完成 | 规范矩阵、ADR、CI、目录骨架 |
| M1 可解析 | 基础对象、xref、trailer、页面树 |
| M2 可提取 | 文本、图片、元数据和资源 |
| M3 可渲染 | 基础页面到 PNG |
| M4 高保真渲染 | 字体、透明度、色彩、Pattern、Shading |
| M5 可生成 | 创建、修改、完整写入、增量更新 |
| M6 文档管理 | 合并、拆分、注释、表单、附件 |
| M7 安全能力 | 加密、签名、权限和验证 |
| M8 标准能力 | PDF/A、PDF/X、PDF/UA 规则集 |
| M9 发布候选 | 兼容性、差分、性能、安全报告 |
| M10 v1.0 | 公共 API 稳定、文档齐全、覆盖声明可审计 |

每个里程碑的通过条件：

1. 对应规范条目状态更新。
2. 对应测试全部通过。
3. 关键限制公开。
4. 代码评审完成。
5. 文档和示例同步。
6. 不引入未解释的安全回归。

---

## 17. 建议仓库目录

```
go-pdf/
├── README.md
├── LICENSE
├── go.mod
├── go.sum
├── Makefile
├── .golangci.yml
├── .github/
│   └── workflows/
│       ├── ci.yml
│       ├── fuzz.yml
│       └── release.yml
├── cmd/
│   └── go-pdf/
├── docs/
│   ├── DEVELOPMENT_PLAN.md
│   ├── ARCHITECTURE.md
│   ├── API_DESIGN.md
│   ├── SECURITY.md
│   ├── TESTING.md
│   ├── ROADMAP.md
│   ├── adr/
│   └── spec/
│       ├── coverage.csv
│       ├── pdf-1.7.md
│       ├── pdf-2.0.md
│       ├── filters.md
│       ├── fonts.md
│       ├── rendering.md
│       └── profiles.md
├── pdf.go
├── document.go
├── page.go
├── options.go
├── errors.go
├── render/
├── extract/
├── create/
├── validate/
├── internal/
│   ├── syntax/
│   ├── object/
│   ├── xref/
│   ├── document/
│   ├── content/
│   ├── resource/
│   ├── graphics/
│   ├── text/
│   ├── image/
│   ├── color/
│   ├── render/
│   ├── crypto/
│   ├── signature/
│   ├── forms/
│   ├── annotation/
│   ├── structure/
│   ├── writer/
│   ├── validate/
│   └── security/
├── testdata/
│   ├── minimal/
│   ├── syntax/
│   ├── xref/
│   ├── filters/
│   ├── fonts/
│   ├── rendering/
│   ├── forms/
│   ├── signatures/
│   ├── encrypted/
│   ├── malformed/
│   └── profiles/
├── test/
│   ├── integration/
│   ├── golden/
│   ├── differential/
│   └── fuzz/
└── examples/
    ├── open/
    ├── render/
    ├── extract/
    ├── create/
    └── modify/
```

目录是目标结构，不要求一次性全部创建。按阶段引入，避免空包和过早抽象。

---

## 18. 关键架构决策（初始建议）

### ADR-001：核心引擎使用纯 Go

核心协议、对象模型、内容解释和 CPU 渲染以 Go 实现。CGo 或外部命令仅允许作为可选 Provider，避免核心能力被平台依赖锁定。

### ADR-002：先建立规范对象模型，再实现渲染

不能直接从 PDF 操作符映射到图片。必须先有对象解析、资源解析、图形状态和 DisplayList，才能支持提取、渲染、修改和差分复用。

### ADR-003：严格模式与兼容模式并存

严格模式用于规范验证；兼容模式用于真实世界文件读取。兼容修复必须生成诊断，不能静默吞错。

### ADR-004：CPU 渲染器作为语义基准

GPU 后端只做加速，不拥有独立语义。所有后端共享 DisplayList 和渲染一致性测试。

### ADR-005：读、写、渲染、验证能力独立分级

一个特性可能先支持只读，再支持写入，再支持渲染或验证。能力矩阵必须细化到操作维度。

### ADR-006：安全默认值优先

不执行文档脚本、不访问外部资源、不无限解压、不无限递归；高风险能力通过显式策略启用。

### ADR-007：未知内容优先保留

对不理解但可安全保留的字典项、扩展对象和原始流采用保留/透传策略，避免简单编辑造成数据丢失。

---

## 19. 需要持续维护的项目文档

- DEVELOPMENT_PLAN.md：总开发计划。
- ARCHITECTURE.md：模块依赖和数据流。
- API_DESIGN.md：公共 API 契约。
- SECURITY.md：威胁模型和安全策略。
- TESTING.md：样本库、测试和差分策略。
- ROADMAP.md：阶段、进度和下一步。
- coverage.csv：规范逐条覆盖率。
- adr/：重要架构决策及变更理由。
- COMPATIBILITY.md：阅读器和真实样本兼容性。
- RELEASE_NOTES.md：版本变更和已知限制。

---

## 20. 实施顺序与当前下一步

不要同时启动所有子系统。推荐依赖链：

`治理/规范矩阵 → Lexer/Parser → Object/XRef → Stream Filters → Document/Page → Content Interpreter → Fonts/Text → DisplayList → Renderer → Writer → 高级功能 → 验证器 → 发布`

当前仓库刚初始化，下一步应按以下顺序推进：

1. 建立 `go.mod` 和最小项目骨架。
2. 将本计划拆成可追踪的规范覆盖表。
3. 写清架构、对象模型、错误模型和安全预算。
4. 定义最小 PDF 样本和测试框架。
5. 开始 Phase 1：Lexer、Parser 和对象模型。
6. 每个阶段完成后更新 ROADMAP 与 coverage.csv，不以文档计划代替代码验收。

**最终完成定义：** 对声明支持的 PDF 规范版本和配置文件，所有必需条款均有实现、测试、诊断和文档；所有可选能力均有明确状态；未支持能力不会被误报为支持；解析、渲染、生成、修改、验证和安全能力均有独立可复现的验收证据。


---

## 21. 性能优先与超大 PDF 内存架构（核心强制要求）

本章是全项目架构约束，优先级高于局部实现便利性。任何模块设计、代码评审和性能优化都必须遵守。超大 PDF（文件尺寸、对象数量、页面数量、单页图像尺寸均可能极大）必须在明确资源预算下可预测地运行，不允许因默认行为将整个文件、全部对象、全部解码流或全部页面位图载入内存。

### 21.1 性能设计目标

- 文件大小不应直接决定常驻内存大小；内存主要由工作集、缓存预算和当前操作决定。
- 打开文档应尽可能只读取文件结构和必要索引，不扫描/解码所有页面内容。
- 页面解析、文本提取、图像提取和渲染必须支持按页、按区域或按对象按需执行。
- 对超大 Stream、图像、字体和对象流采用流式或分块处理。
- 并发必须受统一资源调度器限制，不能让 goroutine 数量与页面数或对象数无界增长。
- 允许调用方指定内存预算；默认预算应安全且可配置，并在 API 文档中说明。
- 资源不足时返回可识别错误或按明确策略降级，不能通过 OOM、进程崩溃或静默截断来处理。
- 性能优化不得牺牲协议正确性、安全边界和可验证性。

### 21.2 I/O：禁止默认整文件载入

设计统一随机访问与顺序读取抽象：

- 优先使用 `io.ReaderAt` + 文件大小进行随机访问。
- 支持 `io.ReadSeeker`，必要时提供受限临时文件 spool。
- `io.Reader` 输入若无法随机访问，不得悄悄无限缓存到 RAM；提供显式 spool 策略，支持磁盘临时文件、最大 spool 大小和目录配置。
- 文件打开时仅读取 Header、尾部 xref/trailer 及必要的修订索引。
- xref 和对象读取采用 offset + length 定位，不复制整个文件。
- 对大文件使用固定大小缓冲区和复用缓冲池，缓冲池必须有上限。
- 不得把整个文件 mmap 作为唯一实现；mmap 作为可选优化并考虑 32 位地址空间、文件截断、平台差异和映射页驻留。
- 文件句柄、临时文件和映射生命周期由 Document.Close 统一管理。

验收：打开大型文件时，内存曲线不随文件字节数线性增长；只读取首页时，不应读取/解码所有页面的内容流。

### 21.3 延迟解析与对象缓存

- XRef 首先建立轻量索引；对象按引用首次访问时解析。
- 对象解析缓存采用可配置容量和淘汰策略（如 LRU/clock），区分强引用、弱引用和当前操作 pin。
- 页面树可按需遍历；不因获取页数而解析所有页面资源和内容。
- Stream 字典与原始数据源分离，避免读取对象时自动解码 Stream。
- 缓存对象必须估算实际占用，不能只按对象数量估算。
- 大对象、字体程序和图像像素数据使用独立缓存池和预算。
- 支持缓存淘汰、显式释放页面工作集以及文档关闭时完整释放。
- 避免全局缓存跨文档无限累积。
- 循环引用检测必须低成本且有上限。
- 对象解析过程支持并发 single-flight，避免同一对象被多个 goroutine 重复解析。

验收：打开文档、查询元数据、获取页数不触发全量对象解码；访问单页只加载其依赖对象；缓存达到预算后可淘汰非活动对象。

### 21.4 Stream 过滤器必须具备流式接口

不能将 Filter 接口设计成只接受和返回完整 `[]byte`。统一支持：

- Reader -> Reader 的流式解码接口。
- Writer -> Writer 的流式编码接口。
- 需要回看或随机访问的算法可使用有界内存缓冲或受限临时文件。
- 对 Flate、ASCIIHex、ASCII85、RunLength 等实现增量读取。
- LZW、CCITT、JBIG2、DCT、JPX 等逐个标注其内部内存特征；无法真正流式的解码器必须有输入、输出和像素预算。
- Predictor 按行处理，不缓存整个图像。
- 多层 Filter 链采用管道组合，并正确传播 Close、错误和取消。
- 解码后的长度未知时，必须限制累计输出量。
- 同时限制解压字节数、压缩比、处理时间和嵌套层数。
- 原始流可透传时优先透传，避免无意义解压再压缩。
- 解码失败不能留下半有效对象或泄漏临时资源。

### 21.5 图像：分块解码与分块渲染

- 禁止默认将超大图像完整解码为单块 RGBA。
- 评估并实现 scanline、tile、region decode；编解码格式不支持区域解码时采用有界中间缓存或受控临时文件。
- 依据目标 DPI 和页面变换决定实际采样尺寸，避免先解码原始超高分辨率再缩小。
- 图像绘制支持目标区域裁剪、缩放和分块合成。
- ImageMask、SoftMask、JPX、JBIG2 等额外缓冲单独计入预算。
- 设置最大宽、高、总像素数、每行字节数和解码输出字节数。
- 对畸形尺寸、整数溢出和乘法溢出做检查。
- 可选磁盘缓存，缓存键包含对象身份、修订和解码参数。
- 透明度与色彩转换尽量融合处理，减少中间整图副本。

验收：单张超大图像不会在无预算约束下分配数 GB 内存；低 DPI 渲染不会无必要地产生原始全分辨率位图。

### 21.6 渲染：页面瓦片与工作集

- DisplayList 可分段生成、消费和释放；避免将全书所有页面的绘制命令长期保留。
- 提供 Tile/Region 渲染 API，支持指定页面矩形、DPI 和目标尺寸。
- 对超大页面采用瓦片栅格化，瓦片之间正确处理裁剪、滤镜、透明组和重叠边缘。
- 对需要全局 backdrop 的透明度组，采用有界离屏表面、分层缓存或受控降级策略，并测试瓦片边界一致性。
- 页面位图输出可写入 io.Writer；不强迫调用方持有完整输出图片。
- 页面缓存和瓦片缓存均有独立容量、淘汰和并发预算。
- 不默认并行渲染整份文档；提供最大并发页数、最大并发瓦片数和总像素工作集限制。
- GPU 后端需限制纹理尺寸和显存，超限回退 CPU/瓦片处理。

### 21.7 文本、字体和资源的内存管理

- 字体程序按需加载、解析和缓存；字体缓存按字节预算，而非字体数量。
- CMap、ToUnicode 和字形映射使用紧凑结构，避免每个字符重复分配字符串。
- 文本提取支持事件流/回调或迭代器，允许逐页输出，不强制将整份文档文本拼接为一个大字符串。
- 页面文本块和字符位置可配置保留级别。
- 资源解析采用页面作用域缓存；文档级共享资源去重。
- 对大型结构树、Names Tree、嵌套字典使用迭代遍历或深度限制，避免递归栈增长。
- 大型附件导出到 Writer 或文件，不默认读入内存。
- 搜索索引由调用方显式构建，并提供磁盘持久化选项，不在 Open 时自动构建全文索引。

### 21.8 写入、合并与优化的低内存路径

- Writer 支持流式写出到 io.Writer。
- 大 Stream 可边编码边写入，必要时使用受限临时文件先计算长度或完成布局。
- 增量更新优先追加新对象和 xref，不重写原始文件。
- 完整重写/优化必须提供资源预算和临时磁盘预算。
- 合并文档采用逐页/逐资源迁移，不把所有输入文件的全部解码资源同时驻留内存。
- 资源去重采用哈希和分层索引；大资源哈希流式计算。
- 对象图遍历采用有界队列，避免一次性展开所有可达对象。
- 输出文件支持原子提交；失败时清理临时文件，不破坏原文件。
- 明确增量更新、签名保留和重写导致签名失效之间的关系。

### 21.9 统一资源预算与背压

设计 `ResourceBudget` / `ResourceManager`，至少管理：

- 最大文件输入字节数（可选）。
- 最大对象数量与最大解析对象字节数。
- 最大对象缓存字节数。
- 最大单个 Stream 解码输出和累计解码字节数。
- 最大图像像素数、图像解码内存和中间表面内存。
- 最大字体程序和字体缓存字节数。
- 最大页面 DisplayList 命令数/估算字节数。
- 最大输出字节数。
- 最大临时磁盘占用。
- 最大递归/嵌套深度。
- 最大并发解析、解码、渲染任务数。
- 最大运行时间或 context deadline。

要求：

- 所有预算有默认值、可配置项和禁用/无限值的显式语义。
- 资源申请必须先 reserve，失败时返回结构化 ResourceLimitError。
- 资源释放必须通过 defer/生命周期对象保证。
- 支持取消传播和生产者/消费者背压。
- 对无法精确估算的底层库内存，使用保守估算、硬输入上限和进程级隔离策略。
- 资源预算应按 Document、Operation 和全局进程分层，避免多个文档同时突破总内存预算。
- 诊断中说明触发的预算、当前用量和建议调整方式。

### 21.10 API 设计要求

增加明确的打开与操作选项，概念示意：

```go
type Limits struct {
    MaxObjectCacheBytes   int64
    MaxDecodedStreamBytes int64
    MaxImagePixels        int64
    MaxImageMemoryBytes   int64
    MaxTempDiskBytes      int64
    MaxConcurrentTasks    int
}

type OpenOptions struct {
    Limits       Limits
    Repair       bool
    Strict       bool
    TempDir      string
    SpoolPolicy  SpoolPolicy
}
```

具体字段和默认值必须通过 ADR 与基准测试确定。不能将示例数值直接作为所有环境的固定默认值。

API 还应提供：

- 逐页迭代器，避免 Pages() 必须返回全量页面对象。
- 文本和图像的流式导出。
- Region/Tile 渲染。
- 进度与诊断回调。
- context 取消。
- 显式缓存清理或工作集释放。
- 文档 Close 后所有底层资源确定释放。

### 21.11 超大 PDF 压力测试矩阵

建立独立 `test/large/` 测试集，使用合成文件和许可明确的真实文件，覆盖：

- 文件字节规模：小文件、中型文件、数 GB 级文件（受 CI 资源限制可在专用性能节点执行）。
- 页面数量：数千页、数万页合成文档。
- 对象数量：高对象密度和大量小对象。
- XRef：长 Prev 修订链、xref stream、大型 Object Stream。
- Stream：极大压缩流、高压缩比、损坏流。
- 图像：超高分辨率、多图像页面、重复图像。
- 字体：大型嵌入字体、复杂 CMap、多字体页面。
- 内容流：超长操作符序列、深层 Form XObject。
- 文档结构：大型 Names Tree、Outline、Structure Tree、附件集合。
- 并发：多文档同时打开、多页同时渲染、并发取消。
- 异常：预算耗尽、磁盘满、Reader 错误、文件截断、context 取消。

每个场景记录：

- 输入文件字节数。
- 页面数和对象数。
- 打开耗时。
- 首页面/指定页访问耗时。
- 峰值 RSS 与 Go heap。
- 分配次数和累计分配量。
- GC 次数及暂停。
- 读取字节数、解码字节数。
- 临时磁盘峰值。
- 并发数和吞吐。
- 是否按预算优雅失败。

### 21.12 性能验收门禁

- 打开文档不能默认全量解码所有页面内容。
- 只读取元数据时，不应触发页面图像解码。
- 只渲染单页时，不应将其他页面资源全部加载进内存。
- 内存峰值应由配置的工作集/资源预算控制，而不是随文件总字节数无界增长。
- 所有大规模集合遍历必须有取消和上限。
- 对每个核心路径提供 benchmark 和 pprof 分析基线。
- 每次性能优化必须有前后数据，不接受只凭主观判断。
- CI 运行稳定的小型内存回归测试；大型压力测试在专用 runner 定期运行。
- 性能回归阈值按平台和基线校准，避免噪声导致误报。
- 对不可避免的高内存算法，必须标注触发条件、内存复杂度和预算要求。

### 21.13 性能相关架构决策

- ADR-PERF-001：随机访问优先，禁止默认整文件读入内存。
- ADR-PERF-002：对象按需解析，缓存按字节预算。
- ADR-PERF-003：Filter 使用流式接口，禁止仅提供 []byte 全量接口。
- ADR-PERF-004：图像和渲染支持 Tile/Region。
- ADR-PERF-005：全局资源调度和背压，禁止无界并发。
- ADR-PERF-006：超大输入优先安全失败或磁盘 spool，不允许 OOM 作为正常失败路径。
- ADR-PERF-007：性能基准、内存基准和压力测试属于功能验收的一部分。

**本章验收定义：** 对超大文件，系统能够在明确配置的内存、临时磁盘、并发和时间预算内完成指定操作，或者返回结构化资源限制错误；不得因默认全量载入、无界解码、无界缓存或无界并发而导致内存失控。


---

## 22. 可读、可写、可编辑与修改回写能力（核心产品能力）

本项目不是只读解析器、图片渲染器或 PDF 生成器，而是完整的 PDF 文档处理引擎。必须同时规划读取、创建、编辑、修改、保存、增量更新和往返保真能力。所有读写能力按对象类型、操作类型和 PDF 特性建立覆盖矩阵，不能用“支持写 PDF”笼统代替编辑能力。

### 22.1 产品能力分层

建立以下明确能力层级，并在 API、文档、测试和兼容矩阵中逐项标识：

- Read：解析并读取对象、页面、文本、图像、字体、注释、表单、元数据和结构信息。
- Create：从空白文档创建页面、内容、资源、注释、表单和元数据。
- Edit：修改已有对象、页面内容、资源、文本绘制、图像、注释、表单和文档结构。
- Save：将修改持久化为 PDF，支持增量保存和完整重写。
- RoundTrip：未修改内容尽可能保持原始语义、对象关系和字节/视觉表现；对不能保证的范围明确说明。
- Transform：合并、拆分、抽页、重排、旋转、裁剪、压缩、优化、扁平化、添加水印等文档级操作。

能力矩阵必须细化到具体对象类型与操作，例如“读取注释”“新增注释”“修改注释”“删除注释”“复制注释”，不得仅记录一个总的支持状态。

### 22.2 双层编辑模型：语义编辑与底层对象编辑

提供两个互补层次：

1. 语义级高层 API：以 Document、Page、Text、Image、Annotation、FormField、Outline、Metadata 等概念进行操作，适合常规业务编辑。
2. PDF 对象级低层 API：允许受控访问 indirect object、dictionary、array、stream、reference、trailer 和资源图，支持高级用户实现未封装特性。

两层共享同一文档对象图和事务机制，不允许高层编辑另建一套无法回写到底层对象的影子模型。语义编辑应表达用户意图，而不是假装 PDF 内容流天然具有 Word 一样的段落模型。

### 22.3 文档对象图与修改跟踪

- 建立稳定的对象身份和间接引用管理，区分原始对象、修改对象、新对象和删除对象。
- 记录对象 dirty 状态、依赖关系、修改原因和所属事务。
- 修改对象时采用 copy-on-write，避免修改缓存中的共享对象而污染其他页面或文档。
- 维护反向引用或可重建的依赖索引，修改资源时能定位受影响的页面和 Form XObject。
- 支持对象替换、添加、删除、引用重映射和垃圾对象回收。
- 对共享字体、图像、ExtGState、ColorSpace、Pattern、XObject 等资源采用引用安全的去重与复制策略。
- 修改必须遵守对象生命周期、文档 Close 和资源预算规则。
- 不允许用户直接修改内部缓存对象而绕过 dirty tracking；低层编辑必须通过受控编辑会话或显式 mutation API。

### 22.4 编辑事务、撤销与冲突

- 提供 EditSession/Transaction：Begin、Commit、Rollback。
- 一次编辑中的多项变更应具备原子提交语义；提交失败不应留下半更新对象图。
- 支持批量修改与可选 undo/redo 命令记录；撤销记录按预算限制。
- 支持编辑前后对象快照或变更集导出，便于审计。
- 同一文档并发编辑必须明确锁粒度和冲突策略；默认禁止未协调的并发写事务。
- 读取视图应能明确看到已提交版本或当前事务视图。
- 保存期间若文档仍被修改，应检测版本冲突，禁止静默丢失更新。
- 事务 API 需支持 context 取消和资源预算。

### 22.5 文本编辑能力与边界

PDF 页面通常保存文字绘制指令、字形编码和定位信息，并不天然保存可重排的段落/字符流。因此文本编辑必须区分以下操作：

- 新增文本：选择字体、编码、字形映射、字号、矩阵、颜色、透明度和定位。
- 修改文本外观：颜色、字号、字体、字符间距、基线、变换等，在不破坏内容语义的前提下重写对应绘制指令。
- 替换文本：分析原始文本操作符、字体编码、字形宽度、ToUnicode、文字矩阵和定位；必要时重排或拆分文字片段。
- 删除文本：移除对应文字绘制操作，正确处理共享内容流和文本状态。
- 遮盖/涂黑：必须区分真正删除底层内容的 Redaction 与仅覆盖绘制的视觉遮挡；真正涂黑必须移除或净化被遮盖文本、图像、注释、隐藏层和相关可恢复内容。
- 保留布局：提供严格定位替换与允许重排两种策略；超出原空间时返回溢出/布局诊断，不可静默覆盖相邻内容。
- 对复杂脚本、Ligature、竖排、Type3、CID、缺失字体和未知编码提供能力状态及安全回退。

必须诚实说明：对任意 PDF 的“像 Word 一样自由编辑段落并自动重排”不能作为无条件保证。对于无法可靠语义化的页面，应提供定位文本叠加、局部重建或明确不支持结果，不得伪造成功。

### 22.6 图像、矢量与页面内容编辑

- 图像替换、插入、删除、裁剪、缩放、旋转、透明度和位置变换。
- 复用已有图像资源或新增 Image XObject；支持内联图像的安全转换。
- 路径、描边、填充、裁剪路径、变换矩阵和图形状态修改。
- 页面内容流可解析为操作符序列/DisplayList，并保留原始操作符和未知扩展信息。
- 编辑后可选择最小范围重写内容流，或完整规范化重写。
- Form XObject 支持独立编辑与多处引用影响分析。
- 资源名称冲突时自动分配新名称并更新引用。
- 对透明组、软蒙版、Pattern、Shading、Type3 glyph procedure 等复杂图形结构提供专门测试。
- 对不理解的合法操作符和私有扩展，默认保留原始字节/对象引用；不得因一次无关编辑而丢弃未知内容。

### 22.7 页面和文档结构编辑

支持并测试：新增、删除、复制、抽取、插入、移动和重排页面；页面旋转与 MediaBox/CropBox/BleedBox/TrimBox/ArtBox 修改；页面尺寸调整、裁剪和坐标变换；页眉页脚、水印、背景、页码和叠加/底层内容；页面资源和共享资源的克隆、重映射与引用维护；书签/Outline、Link、Named Destination、Page Label、Metadata、Attachments 管理；Catalog、Page Tree、Names Tree、结构树安全更新；合并和拆分时更新页面引用、注释目标、书签目标、表单字段和资源引用。

### 22.8 注释、表单和交互对象编辑

- Annotation：创建、读取、更新、删除、移动、外观流生成与刷新。
- AcroForm：字段创建、字段树维护、值更新、默认值、只读/必填标志、选项、外观生成、字段扁平化。
- Widget 与字段对象的引用关系必须保持正确。
- 支持按钮、复选框、单选框、文本框、列表框、组合框和签名字段的能力矩阵。
- JavaScript 动作只解析/保留，不默认执行。
- XFA 识别、保留、导出和兼容策略单独说明；不将不完整支持包装成完整编辑能力。
- Optional Content Group 图层状态和配置可读写。
- 编辑注释或表单时同步更新 appearance、资源和页面引用。

### 22.9 保存策略：增量更新与完整重写

提供两种明确保存模式：

**Incremental Save（增量保存）**
- 保留原始文件字节，追加修改/新增对象和新的 xref/trailer。
- 正确维护 Prev 链、对象 generation、xref table/xref stream 和混合引用结构。
- 不修改原始对象字节，未修改内容尽可能保持原样。
- 适用于保留既有签名修订历史、审计和快速保存等场景，但具体签名有效性必须按签名覆盖范围验证。
- 对删除对象使用正确的自由对象/引用更新策略；不能简单截断原文件。

**Full Rewrite（完整重写）**
- 重新分配对象编号或保留编号并规范化输出。
- 重建 xref、trailer、Object Stream（按选项）、资源引用和文件结构。
- 可执行对象去重、垃圾对象清理、压缩和线性化等优化。
- 提供保留未知对象/扩展的保守模式。
- 可能改变字节布局、对象顺序和签名有效性；必须在 API 和报告中明确提示。
- 支持写入 io.Writer、临时文件和原子替换路径。

保存 API 必须让调用者显式选择或清晰理解模式；默认策略由文档状态、签名和安全要求决定，不可静默采用会破坏重要属性的模式。

### 22.10 Round-trip 保真与未知特性兼容

- 建立 untouched round-trip 测试：打开并保存未修改 PDF，比较结构、对象语义、页面渲染和关键元数据。
- 对未修改对象尽可能保留原始字节，避免无关规范化。
- 对未知字典键、私有扩展、未知合法操作符、未支持 Filter 和外部关联对象采取保留/透传/拒绝修改等明确策略。
- 当编辑操作必须重写包含未知结构的对象时，提供风险诊断；安全优先时拒绝破坏性修改。
- 比较不能只依赖字节相等：分别验证语义等价、渲染相似、对象引用完整和元数据保留。
- 建立修改前后页面渲染差异测试，并允许对预期修改区域设置差异范围。
- 对无法保证保真的对象类型在覆盖矩阵标记 Partial/PassThrough/ReadOnly/Unsupported。

### 22.11 加密、权限与数字签名对写回的约束

- 加密文档写回必须正确处理对象加解密、字符串/Stream 加密边界、加密字典和权限标志。
- 未获得有效凭据或不允许修改时，必须返回明确权限错误，不得绕过限制。
- 增量更新与数字签名修订链关系必须明确；任何会改变已签名字节范围的操作都要报告签名影响。
- 签名字段填充、签名后增量更新、DocMDP/FieldMDP 权限和验证状态分别处理。
- Full Rewrite 通常会使既有签名失效，必须在执行前给出明确策略和结果说明。
- 不得声称“保留签名”而未验证 ByteRange、CMS 和修订链。
- Redaction、敏感数据清理和元数据清除必须覆盖可恢复对象、增量历史和附件；仅重写当前页面外观不构成安全擦除。

### 22.12 低内存编辑与回写

编辑能力必须继承第 21 章的内存预算：

- 采用 copy-on-write，仅保留被修改对象和必要依赖的工作集。
- 对大型内容流修改支持流式解析、流式写出或受限临时文件。
- 增量保存只写出变更对象，不将全文件复制到内存。
- 完整重写采用对象图遍历和流式输出，不把所有输出对象拼成单个大缓冲区。
- 大型图片替换/导出采用 Reader/Writer。
- Undo/Redo、变更集和对象快照均受内存/磁盘预算约束。
- 合并数个大 PDF 时按页和资源批次处理，避免所有输入对象图同时完整驻留。
- 临时文件配额、磁盘空间不足和取消必须安全清理并保证源文件不受损。

### 22.13 建议公共 API 形态

以下为方向性接口，最终签名须通过实现和 ADR 确定：

```go
doc, err := pdf.OpenReaderAt(readerAt, size, openOptions)
if err != nil { return err }
defer doc.Close()

edit, err := doc.BeginEdit(ctx)
if err != nil { return err }

page, err := edit.Page(0)
if err != nil { return err }

err = page.AddText(textOptions)
if err != nil { return err }

if err := edit.Commit(); err != nil { return err }

err = doc.Save(ctx, writer, pdf.SaveOptions{
    Mode: pdf.IncrementalSave,
})
```

建议公开能力包括 Open/Create/Close、BeginEdit/Commit/Rollback、Page/PageIterator/InsertPage/DeletePage/MovePage、AddText/ReplaceText/RemoveText、AddImage/ReplaceImage/RemoveImage、Annotation CRUD、表单字段读写、Metadata/PageBox/Rotation 修改、SaveIncremental/SaveFull/WriteTo、ChangeSet/Diagnostics/ValidationReport。所有操作均支持 context、资源预算、错误定位和可选进度回调。示例 API 不是承诺所有 PDF 都支持任意文本编辑。

### 22.14 读写覆盖矩阵与测试

为每类对象和操作维护 Read/Create/Update/Delete/IncrementalSave/FullRewrite/RoundTrip 七列能力矩阵，至少覆盖 Catalog、Trailer、Info、Metadata、Page Tree、Page Dictionary、Page Contents、Font、CMap、Encoding、ToUnicode、Image XObject、Inline Image、Mask、SoftMask、Form XObject、Pattern、Shading、ExtGState、ColorSpace、ICC Profile、Annotation、Appearance、AcroForm、Widget、Outline、Destination、Action、Name Tree、Embedded File、Portfolio、Optional Content、Tagged PDF、Structure Tree、Encryption、Signature、Permissions，以及 PDF/A、PDF/X、PDF/UA 特性。

测试必须包括每种对象新增/读取/修改/删除与保存后重开验证；增量保存和完整重写独立测试；保存前后对象引用图一致性检查；修改一个页面不意外更改其他页面的共享资源；未修改页面视觉回归；字体缺失、复杂编码、透明度和未知扩展降级；加密、权限和签名影响；事务提交、回滚、并发冲突和保存中断；大文件编辑、增量保存、完整重写的内存与临时磁盘压力测试；外部 PDF 阅读器交叉打开与渲染验证。

### 22.15 编辑能力路线图调整

- 基础解析阶段即设计对象身份、原始字节保留和 dirty tracking，不可事后补救。
- 对象模型稳定后尽早实现低层对象编辑和增量保存，验证修改回写闭环。
- 页面/内容流阶段实现页面级编辑、资源重映射和保守保存。
- 文本与图像阶段分别实现新增、替换、删除和定位编辑。
- 注释/表单阶段完成交互对象编辑闭环。
- 后续再实现复杂文本重排、结构树编辑、标准配置文件保持和高级优化。
- 每个阶段均交付“打开 -> 修改 -> 保存 -> 重新打开 -> 验证”的端到端用例。

### 22.16 编辑相关架构决策

- ADR-EDIT-001：语义编辑 API 与底层 PDF 对象编辑 API 双层共存。
- ADR-EDIT-002：对象修改采用 copy-on-write 和显式 dirty tracking。
- ADR-EDIT-003：编辑操作通过事务提交/回滚。
- ADR-EDIT-004：增量保存与完整重写是两条独立、可测试的路径。
- ADR-EDIT-005：未知合法对象和扩展默认保留，破坏性修改需诊断。
- ADR-EDIT-006：文本编辑按可验证能力分级，不承诺任意 PDF 都能像 Word 一样重排。
- ADR-EDIT-007：签名、加密、权限和 Redaction 是写回流程的强制约束。
- ADR-EDIT-008：所有编辑和保存操作受第 21 章资源预算约束。

**本章验收定义：** 不仅能读取和渲染 PDF，还必须建立完整的修改闭环：读取现有文档、按能力范围编辑对象/页面/内容、跟踪变更、选择增量或完整保存、重新打开并验证结果；对不支持或无法保真的内容明确报告，不得静默丢失数据。


---

## 23. SVG 矢量渲染与导出（正式输出后端）

SVG 是与 PNG/JPEG 并列的一等输出格式。不得采用“整页先栅格化，再将位图包进 SVG”的方式冒充矢量导出。必须建立 PDF 图形语义到 SVG 的映射后端，同时支持纯矢量输出与矢量/栅格混合输出。

### 23.1 输出格式与 API
- 支持页面导出为 SVG 1.1，评估 SVG 2 兼容能力并明确声明目标版本。
- 输出到 io.Writer，支持大页面流式序列化；提供字符串/字节便捷 API，但不能作为唯一接口。
- 支持单页、逐页和按区域导出；选项包括页面范围、DPI（仅影响栅格化部分）、裁剪区域、背景、文本/图像/字体策略、精度、压缩和资源内联/外链策略。
- 支持独立 SVG 文件，以及可选资源目录/资源回调模式。
- 正确处理 XML 转义、命名空间和安全校验；主流浏览器及 SVG 查看器兼容性纳入测试。

### 23.2 PDF 图形语义到 SVG 映射
建立独立 SVG Backend，将 DisplayList/图形状态映射为 SVG：
- Path：MoveTo、LineTo、Cubic Bezier、ClosePath。
- Stroke/Fill：线宽、线帽、连接、虚线、填充规则、颜色。
- CTM：矩阵变换、嵌套坐标系。
- Clipping：裁剪路径、非零/奇偶填充规则、嵌套裁剪。
- Text：文字定位、字形轮廓、字体样式、字距、水平/垂直缩放、文本矩阵。
- Images：Image XObject、内联图像、图像掩码和软掩码。
- Forms：Form XObject 嵌套绘制和资源作用域。
- Transparency：透明度、软蒙版、透明组和混合模式；按 SVG 支持能力映射或局部栅格化。
- Color：DeviceGray/RGB/CMYK、CalGray/CalRGB/Lab、ICCBased、Separation、DeviceN 等色彩空间转换。
- Pattern/Shading：Tiling Pattern、Axial/Radial Shading、Function-based shading；可映射时使用 pattern/gradient，不可映射时局部栅格化。
- Optional Content：按指定图层可见性配置输出，不能错误地同时绘制互斥图层。
- Annotation/Widget：按选项决定是否包含外观；明确 SVG 不等同于完整 PDF 交互语义。

### 23.3 文本与字体策略
提供三种文本导出策略：
1. PreserveText：尽量保留 SVG text 元素，适合搜索、复制和可访问性，但依赖目标环境字体和度量一致性。
2. OutlineText：将字形转换为 SVG path，最大程度保持外观，但文本不再天然可编辑/可搜索。
3. HybridText：按字体嵌入许可、字符覆盖和兼容情况选择文本或轮廓，并输出诊断。

正确处理字体编码、CID、CMap、ToUnicode、字形映射、Ligature、竖排、文本矩阵和字符定位。不得假设 Unicode 文本与 glyph 序列一一对应。字体嵌入必须遵循许可和浏览器兼容性；缺失字体、Type3 和无法映射字形需提供回退与诊断。不能默认全部轮廓化而丢失语义，也不能默认依赖系统字体造成布局漂移。

### 23.4 矢量/栅格混合输出
- 以 DisplayList 节点或隔离绘制组为单位决定是否矢量化。
- 对 SVG 无法等价表达的混合模式、透明组、软蒙版、复杂滤镜或解码限制内容，允许局部栅格化。
- 局部栅格化遵循目标 DPI、像素上限和第 21 章资源预算。
- 保持局部位图页面坐标、裁剪边界和透明通道正确。
- 避免单个复杂对象导致整页降级为位图。
- 导出报告标明矢量元素、栅格化区域、触发原因和近似级别。
- 提供 StrictVector 模式：遇到无法忠实矢量表达的内容时返回明确错误或诊断，不静默栅格化。

### 23.5 SVG 资源与结构优化
- 支持 defs/use 复用路径、渐变、裁剪和重复资源，避免重复输出巨大节点树。
- 对共享 Form XObject 和重复图像去重。
- 路径精度与数值格式可配置，兼顾体积和视觉误差。
- 可选优化：删除无用定义、合并安全的相邻路径、缩短数字表示；不得改变绘制顺序、透明度或裁剪语义。
- 支持 Data URI 内联与外部资源引用；默认安全策略避免生成任意外部资源链接。
- 外部资源提供命名、冲突处理和原子写入机制。
- 超大 SVG 使用流式输出；节点数量和输出字节数受资源预算限制。

### 23.6 安全与互操作
- 不默认输出脚本、事件处理器、外部实体、危险链接或不可信 PDF JavaScript。
- PDF URI/Launch/SubmitForm 等动作按显式策略处理，默认禁用或仅作为安全注释信息导出。
- 输出 XML 防止注入和实体扩展风险。
- 外链图像、字体和 CSS 资源默认受限。
- 对滤镜、递归 use、巨大 path、超大尺寸和高复杂度节点设置限制。
- 验证 SVG 结构完整性，支持可选 SVG 后处理/清理。

### 23.7 公共 API 方向
示意接口（最终签名以实现和 ADR 为准）：

```go
err := doc.ExportSVG(ctx, pageIndex, writer, pdf.SVGOptions{
    TextMode:  pdf.SVGTextHybrid,
    ImageMode: pdf.SVGImageEmbed,
    DPI:       144, // 仅用于需要栅格化的部分
})
```

另提供 Page.ExportSVG、逐页 SVG 导出迭代器、导出诊断报告和 StrictVector 模式。SVGOptions 复用统一 Limits/ResourceBudget，不能另起无界内存路径。

### 23.8 SVG 测试与验收
- 建立 PDF -> SVG -> 浏览器/渲染器栅格化的视觉回归链路。
- 覆盖路径、曲线、裁剪、线型、文字、字体、图像、透明度、软蒙版、渐变、Pattern、Shading、Form XObject、旋转和复杂变换。
- 覆盖混合输出和局部栅格化边界，检查拼接缝、裁剪和透明边缘。
- 对比 PDF 参考渲染与 SVG 渲染，使用像素误差、结构断言和人工样本评审。
- 检查文本可搜索性、字体回退、资源完整性和浏览器兼容性。
- 对超大页面、超长路径、大量对象和超大图像测试内存、输出体积和流式写入。
- 对恶意 XML/SVG 结构、外链和危险动作进行安全测试。
- 分别记录矢量保留率、局部栅格化比例、视觉误差、输出字节数、耗时和峰值内存。

### 23.9 SVG 架构决策
- ADR-SVG-001：SVG 是独立矢量输出后端，不是位图容器。
- ADR-SVG-002：默认混合导出，提供 StrictVector 模式。
- ADR-SVG-003：文本提供 PreserveText、OutlineText、HybridText 三种策略。
- ADR-SVG-004：复杂效果按对象/绘制组局部栅格化，不轻易整页降级。
- ADR-SVG-005：SVG 序列化流式化并受统一资源预算、安全策略约束。

**本章验收定义：** PDF 页面可导出为可独立使用的 SVG；基础矢量内容保持为矢量元素，文本策略可配置，复杂内容可按区域受控栅格化，SVG 在目标查看器中正确显示，且大页面导出不会突破资源预算。


---

## 24. 真实世界 PDF 兼容性、诊断与修复引擎

PDF 输入不仅来自规范化生成器，也来自扫描设备、办公软件、浏览器、第三方转换器和历史系统。工程目标不能局限于“正确文件可解析”，必须定义严格解析、兼容解析和受控修复三种行为。

### 24.1 三种处理模式
- **Strict Mode**：按选定 PDF 规范版本执行严格校验；遇到结构或语义错误时返回带对象号、偏移、页面和错误类别的诊断，不猜测修复。
- **Compatibility Mode**：对常见非规范写法采用有边界、可解释的兼容策略；每次容错均记录 Warning/Diagnostic，不能静默吞掉异常。
- **Repair Mode**：在原始输入只读的前提下，扫描并尝试重建可恢复结构，输出修复后的新文档及 RepairReport；不得覆盖原文件。

### 24.2 修复能力范围
- 从文件中扫描间接对象，重建损坏或缺失的 XRef 索引。
- 识别 XRef Table、XRef Stream、混合引用结构和增量修订链异常。
- 检查 Trailer、Root、Info、Encrypt、Prev、Size 等关键条目。
- 检查重复对象号、偏移越界、对象头不一致、孤立对象和无效引用。
- 检查 Stream Length、Filter 链、对象流和解压边界。
- 对页面树、父子关系、资源继承、Catalog 引用提供有限恢复策略。
- 检查损坏的 Name Tree、Outline、Annotation、AcroForm 和 Destination 引用。
- 对无法安全恢复的内容保留原始字节或标记为不可恢复，不凭空构造业务内容。

### 24.3 修复安全边界与报告
- 所有扫描、递归、对象数、解压比、扫描字节和临时文件均受 ResourceBudget 限制。
- 修复过程使用独立输出或事务临时文件；失败时原输入保持不变。
- RepairReport 记录发现的问题、采取的修复、未修复问题、受影响对象、置信等级和兼容性风险。
- 修复前后执行结构验证；可选生成对象级差异和页面渲染差异。
- 不得把“文件可以打开”作为修复成功的唯一标准。
- 加密、签名和权限相关结构不做绕过式修复；遇到签名覆盖范围或加密上下文不确定时必须停止或明确降级。

### 24.4 API 与验收
提供 ParseOptions.Mode、Validate、Diagnose、Repair 等稳定入口；错误统一包含阶段、类别、对象引用、文件偏移和可恢复性。测试语料包含真实软件生成的边缘文件、历史版本文件、截断文件、损坏 XRef、错误 Stream Length、畸形对象流和恶意高解压比样本。验收要求：严格模式可定位错误，兼容模式有诊断，修复模式不破坏原件且能解释每项改动。

### 24.5 架构决策
- ADR-COMPAT-001：严格、兼容、修复三种模式显式区分。
- ADR-COMPAT-002：容错行为必须产生可观测诊断。
- ADR-COMPAT-003：修复永不覆盖原始输入，且受资源预算约束。

## 25. 文档导入导出与格式转换适配体系

go-pdf 的核心职责是 PDF 内核，不将所有办公格式解析器耦合进 PDF 核心。通过独立适配器提供文档转换能力，允许用户只引入所需格式模块。

### 25.1 转换架构
- 定义 DocumentImporter、DocumentExporter、FormatDetector、ConversionOptions、ConversionReport 等接口。
- PDF 核心对象模型与外部格式适配层解耦；适配器可独立版本化、独立依赖。
- 评估 DOCX、XLSX、PPTX、HTML、SVG、PNG/JPEG/TIFF 等输入输出适配器。
- 外部转换程序或服务仅作为可选 Provider，不成为核心运行时的强制依赖。
- 明确每个适配器的纯 Go、CGO、外部二进制、许可证和平台支持情况。

### 25.2 中间模型与保真边界
- 以页面几何、文本片段、图像、矢量、字体、颜色、链接和元数据为共享转换语义。
- 不强求不同格式之间不存在的语义完全互转；每种格式定义能力矩阵和损失说明。
- 转换报告列出不支持元素、字体替换、布局变化、栅格化和近似处理。
- 对复杂办公布局允许适配器使用其专用布局引擎；不得将办公文档布局逻辑硬塞入 PDF Parser。
- SVG 导入应校验脚本、外链、递归引用和资源规模。

### 25.3 转换 API 与质量
支持 Reader/Writer、文件路径和流式转换入口；大文档逐页处理，资源通过统一预算控制。测试覆盖格式检测、字体缺失、表格、复杂布局、矢量图、透明度、分页、超大图片、异常输入和往返转换。验收以明确的保真等级、可解释的损失报告和资源上限为准，不承诺所有格式无损互转。

### 25.4 架构决策
- ADR-CONV-001：格式转换通过可插拔适配器实现。
- ADR-CONV-002：转换保真和损失必须可报告，不宣称普遍无损。
- ADR-CONV-003：外部程序、CGO 和商业/第三方依赖均为显式可选能力。

## 26. OCR、扫描 PDF 与可检索文本层

OCR 是扫描件处理能力，不应成为 PDF 解析核心的强制依赖。通过 Provider 接口接入本地或外部识别引擎。

### 26.1 OCR 能力
- 页面级、区域级和批量 OCR；支持逐页迭代及取消。
- 返回文本、字符/词/行/段落层级边界框、阅读顺序、语言、方向和置信度。
- 支持多语言、混合方向文本、竖排和页面旋转检测；具体语言能力由 Provider 声明。
- 可选图像预处理：方向校正、去倾斜、裁剪、降噪、对比度调整；原始图像默认不被覆盖。
- 支持 OCR 结果导出为 JSON/文本，或生成可搜索 PDF 的隐藏文本层。
- OCR 结果可用于全文搜索、文本定位、复制和辅助可访问性，但必须标识其来源及置信度。

### 26.2 OCR 与 PDF 写回
- 通过页面坐标变换把 OCR 边界框映射到 PDF 用户空间，正确处理 CropBox、Rotate 和页面矩阵。
- 生成隐藏文字层时定义字体、编码、ToUnicode、阅读顺序和文本定位策略。
- 不得将 OCR 识别结果伪装成原生文本；文档元数据或自定义标记应能区分 OCR 层。
- OCR 写回走编辑事务与增量/完整保存路径，并在重新打开后验证文本可提取、可搜索且不影响页面外观。
- Redaction 不得仅删除 OCR 隐藏层而留下图像中的敏感内容。

### 26.3 资源、隐私与验收
OCR Provider 必须声明模型/语言包体积、CPU/GPU/CGO 依赖、线程数和内存需求；页面队列、图像像素、并发数和缓存均受预算限制。测试包括倾斜扫描、多栏、低分辨率、混合语言、旋转页面、表格、噪声、坐标误差和 OCR 写回。验收同时衡量识别质量、定位误差、吞吐、峰值内存和取消响应。

### 26.4 架构决策
- ADR-OCR-001：OCR 为可插拔 Provider，核心不绑定单一引擎。
- ADR-OCR-002：OCR 文本必须可追溯地区分于原生 PDF 文本。
- ADR-OCR-003：OCR 坐标映射与写回必须复用统一页面几何系统。

## 27. HTML 与 Web 文档输出后端

HTML 是面向浏览器阅读、文本交互和 Web 集成的输出后端，与 SVG、PNG、JPEG 共享解析和 DisplayList，但不等同于 SVG 的简单包装。

### 27.1 输出模式
- Semantic HTML：优先输出可选择、可搜索、可访问的文本结构，并关联页面元素。
- Positioned HTML：在页面坐标体系下定位文字、图像和矢量元素，优先保持视觉布局。
- Hybrid HTML：语义文本与定位图形组合；复杂矢量可用 SVG 子树，必要时局部栅格化。
- 支持单页、逐页、页面区域和文档阅读包导出。
- 明确页面分页、缩放、阅读顺序、复制文本和搜索高亮能力。

### 27.2 语义与视觉边界
PDF 的绘制顺序不必然等于自然阅读顺序；Tagged PDF 结构可作为语义依据，但无标签文件需要启发式推断并标记置信度。不得将几何位置推断包装成确定的段落/标题语义。保留文本编码、链接、替代文本和结构信息的来源。

### 27.3 安全与资源
默认移除脚本、事件属性、危险 URL、Launch/SubmitForm 等动作；CSS、字体、图片资源采用安全的内联或受控资源目录策略。防止 HTML 注入、外链跟踪、路径穿越和资源耗尽。输出流、资源数、节点数和图片像素受统一预算约束。

### 27.4 验收与架构决策
测试浏览器视觉回归、文本选择、复制、搜索、阅读顺序、链接安全、字体回退、超大文档和资源加载。ADR-HTML-001：HTML 是独立输出后端；ADR-HTML-002：语义推断必须披露来源和置信度；ADR-HTML-003：输出默认安全且资源受控。

## 28. 色彩管理、印刷与 PDF 标准配置文件

屏幕渲染正确不等于印刷输出正确。建立统一色彩管理层，并把 PDF/A、PDF/X、PDF/UA 等配置文件验证作为独立能力，不将其简化为单一布尔值。

### 28.1 色彩管理
- 统一 DeviceGray、DeviceRGB、DeviceCMYK、CalGray、CalRGB、Lab、ICCBased、Indexed、Separation、DeviceN 等色彩空间模型。
- 管理 ICC Profile 的解析、缓存、嵌入、输出意图和转换。
- 定义 Rendering Intent、Black Point Compensation 和色彩转换策略。
- 正确处理专色、色彩分量、透明度与混合空间。
- 屏幕预览与印刷分色采用明确的目标配置，禁止隐式、不可追踪的颜色转换。
- ICC 数据和转换缓存均受资源预算控制。

### 28.2 印刷输出
- 支持出血框、裁切框、媒体框、成品框和艺术框的检查与设置。
- 提供分色预览/导出能力评估，保留专色名称和分量。
- 定义透明度扁平化策略、过印/陷印信息处理边界和打印输出意图。
- 支持打印参数、页面拼版等功能时，应置于独立 Print 模块，不污染 PDF 基础对象模型。

### 28.3 标准验证
- 为 PDF/A、PDF/X、PDF/UA 及适用版本建立独立规则集和验证报告。
- 分别验证语法结构、字体嵌入、色彩配置、元数据、动作限制、结构树、标记内容和输出意图。
- 验证器必须区分 Error、Warning、Info，并引用对象、页面和规则编号。
- “符合标准”必须由完整规则覆盖和测试证据支持；未实现的规则不得报告为通过。
- 创建/修改操作可提供目标配置文件约束和保存前验证。

### 28.4 验收与架构决策
使用标准测试语料、ICC Profile 样本、专色、透明度、混合色彩空间和印前文件进行验证。ADR-COLOR-001：颜色空间与转换策略统一建模；ADR-COLOR-002：印刷预览和标准验证是独立能力；ADR-COLOR-003：标准符合性报告必须可追溯到规则。

## 29. 数字签名、证书验证与长期可信性

签名能力拆分为签名创建、签名验证、修订历史分析和长期验证，避免把“存在 Signature 字段”误认为签名有效。

### 29.1 能力范围
- 支持常见 PDF 签名容器及 CMS/PKCS#7 相关数据结构。
- 评估并实现 PAdES 适用配置和版本要求。
- 支持签名字段创建、签名占位区、ByteRange 计算和签名后增量更新。
- 验证签名覆盖字节范围、摘要、证书链、签名时间和文档修订状态。
- 支持多签名和多次增量修订分析。
- 评估 TSA 时间戳、OCSP、CRL 和 LTV 验证数据。
- 解析 DocMDP、FieldMDP 和签名权限约束，并在编辑保存前给出影响分析。

### 29.2 安全与密钥边界
- 私钥操作通过 KeyProvider/Signer 接口接入；支持硬件密钥或外部密钥服务的适配，不要求核心导出私钥。
- 禁止日志记录私钥、口令、完整敏感签名材料。
- 明确证书信任根、吊销检查、时间源和离线验证策略。
- 证书链不可信、吊销状态未知、时间戳缺失等情况必须区分报告，不得简单返回有效/无效二值。
- 任何签名后修改都必须重新评估签名覆盖范围和权限，不得声称原签名仍然完整有效。

### 29.3 验收
覆盖有效/无效摘要、篡改字节、ByteRange 异常、多签名、增量修订、证书过期/吊销/未知、时间戳、权限冲突和不同阅读器互操作。ADR-SIGN-001：签名创建与验证分层；ADR-SIGN-002：密钥由外部 Provider 管理；ADR-SIGN-003：签名影响必须纳入编辑事务和保存报告。

## 30. 全文搜索、索引与文本定位

在文本提取之上提供统一搜索接口，支持原生文本和可选 OCR 文本来源。

### 30.1 搜索能力
- 字面查询、大小写选项、Unicode 规范化和可选正则查询。
- 页面范围、矩形区域、方向和文本来源过滤。
- 返回文档页码、文本片段、字符范围、词/行边界框和来源类型。
- 支持搜索命中高亮、跳转定位和区域导出。
- OCR 结果可参与搜索，但结果必须标记 OCR 来源和置信度。
- 提供逐页扫描模式，调用方可随时取消或停止迭代。

### 30.2 可选索引
- 为大型文档提供可选磁盘索引，支持构建、打开、更新和删除。
- 索引与文档版本/修订标识绑定；文档变化后通过 ChangeSet 局部失效或重建。
- 索引格式版本化，校验完整性，并限制索引大小、磁盘占用和构建并发。
- 默认不把整个文档文本永久复制进内存；索引可配置为内存、临时磁盘或持久化目录。
- 明确索引内容可能包含敏感文本，提供加密存储/安全删除的适用边界和访问控制建议。

### 30.3 验收与架构决策
测试 Unicode、连字、复杂脚本、竖排、跨行匹配、重复文本、OCR 低置信度、区域坐标和索引增量更新。ADR-SEARCH-001：搜索统一返回文本来源和几何位置；ADR-SEARCH-002：磁盘索引可选且版本化；ADR-SEARCH-003：索引生命周期绑定文档修订。

## 31. 高级页面元素编辑与编辑器能力边界

在第 22 章语义编辑和对象级编辑基础上，逐步提供编辑器使用的页面元素模型。高级编辑不应被误解为任意 PDF 都具有 Word 式段落语义。

### 31.1 页面元素模型
- 为文本片段、字形、图像、路径、Form XObject、注释和表单外观提供稳定元素标识及边界框。
- 提供按点、矩形、类型、阅读顺序和对象引用查询元素的 API。
- 记录元素来源、所属内容流、资源依赖和可编辑能力等级。
- 对共享资源建立引用关系；编辑一个实例时明确选择修改共享定义还是创建独立副本。

### 31.2 编辑操作
- 选择、移动、缩放、旋转、裁剪、删除和替换页面元素。
- 多元素分组、对齐、层级/绘制顺序调整和图层可见性控制。
- 提供文本新增、局部替换和外观覆盖；复杂重排作为独立高级能力，必须检测字体、编码、布局和阅读顺序风险。
- 提供页面元素差异、撤销/重做和事务预览。
- 对矢量路径编辑保留原始绘制语义或明确标记重建近似。

### 31.3 保真和安全
- 元素边界框属于几何近似时必须标记精度来源。
- 编辑共享 Form、字体、图像或资源字典前执行影响范围分析。
- 视觉覆盖不能冒充安全 Redaction；真正 Redaction 必须移除底层内容、相关资源和可恢复副本，并通过重新解析/文本搜索/对象扫描验证。
- 所有高级编辑仍遵循第 21 章预算和第 22 章事务/保存规则。

### 31.4 验收
覆盖选择坐标、旋转页面、共享资源、剪裁路径、透明度、文本定位、撤销回滚、保存重开和跨阅读器渲染。ADR-EDIT-009：页面元素模型作为高级编辑抽象，不替代原生对象模型；ADR-EDIT-010：高级编辑操作必须声明保真等级和影响范围。

## 32. 插件、Provider 与可选后端体系

核心保持精简、可预测；OCR、外部转换、GPU、特殊编解码和高级字体能力通过稳定接口扩展。

### 32.1 模块分层建议
- Core：PDF 语法、对象模型、页面几何、资源预算、诊断、读写和事务。
- Built-in Backends：CPU DisplayList、PNG/JPEG 输出适配、SVG 后端及基础文本提取。
- Optional Providers：OCR、HTML、GPU、特殊图像编解码、字体增强、外部文档转换、密钥/签名服务。
- Tooling：CLI、验证器、基准测试、样本集和诊断工具。

### 32.2 Provider 契约
- 接口版本化，明确能力声明、资源需求、线程安全、取消语义和错误分类。
- Provider 不得绕过统一 ResourceBudget、日志脱敏和安全策略。
- 定义注册、选择、优先级、能力协商和不可用时的回退行为。
- 核心 API 不因某个可选 Provider 缺失而无法编译或启动。
- 对动态插件加载保持谨慎；优先采用 Go 接口和显式依赖注入，避免不必要的运行时 ABI/插件机制。

### 32.3 依赖与许可证治理
维护依赖清单、许可证清单、SBOM 和版本升级策略；记录纯 Go、CGO、系统库和外部可执行程序依赖。对可选依赖进行构建标签/独立模块评估，避免默认构建引入不必要的重量级依赖。

### 32.4 架构决策
- ADR-PLUGIN-001：核心功能与可选 Provider 分层。
- ADR-PLUGIN-002：优先使用显式 Go 接口，不默认采用动态插件 ABI。
- ADR-PLUGIN-003：所有 Provider 遵循统一预算、取消、诊断和安全契约。

## 33. 跨平台、WASM 与运行时可观测性

### 33.1 平台矩阵
- 将 Linux、Windows、macOS 的 amd64/arm64 纳入 CI；其他架构按实际支持能力声明。
- 明确 32 位系统的地址空间和大文件限制，不作无法兑现的超大文件承诺。
- 评估 WASM/WASI：文件访问、随机读取、线程、临时存储、字体和图像解码能力分别列出限制。
- 纯 Go 核心优先；每个 CGO/系统库依赖必须有原因、替代方案和构建说明。
- 通过 build tags 或可选模块控制非核心平台能力。

### 33.2 可观测性
- 提供结构化日志、错误链、诊断事件和可选进度回调。
- 统计解析对象数、已读取字节、缓存命中/淘汰、解码字节、渲染像素、临时磁盘、并发任务、耗时和峰值资源。
- 指标接口可接入调用方监控系统；核心不强制绑定特定监控产品。
- 日志默认不输出文档正文、口令、私钥、敏感元数据或完整路径。
- 所有长任务支持 context 取消，取消后清理临时资源并保证文件写入原子性或报告部分输出。

### 33.3 质量门禁
- 多平台单元测试、集成测试、race detector、fuzzing、静态分析和依赖漏洞扫描。
- 建立稳定 API/ABI（Go API）兼容性检查和语义化版本策略。
- 维护 SBOM、许可证审查、依赖升级记录和安全响应流程。
- 对解析器、解码器、修复器、SVG/HTML 输出和签名模块进行专项安全测试。
- WASM 以独立构建目标和能力矩阵验收，不因无法支持某些宿主能力而拖累核心发布。

### 33.4 架构决策
- ADR-PLATFORM-001：平台能力按明确矩阵声明。
- ADR-PLATFORM-002：可观测性通过接口接入，不绑定特定供应商。
- ADR-PLATFORM-003：取消、清理、原子输出和敏感信息保护是跨模块要求。

## 34. 统一页面几何与坐标变换系统

坐标系统是渲染、编辑、搜索、高亮、OCR、SVG/HTML 和打印的共同基础，必须在早期实现并由所有模块复用。

### 34.1 坐标空间
明确区分 PDF User Space、页面空间、CropBox/MediaBox 等页面框空间、设备/像素空间、SVG viewport、HTML CSS 像素空间和 OCR 图像空间。所有坐标类型及单位应通过命名类型或明确 API 表达，避免裸 float 混用。

### 34.2 变换链
- 统一处理页面 Rotate、UserUnit、页面框偏移、缩放、DPI、设备像素比和 Y 轴方向。
- 提供正向/逆向矩阵转换、矩形四角变换和边界框重算。
- 明确裁剪、页面可视区域和超出页面边界元素的处理策略。
- 对浮点精度、舍入、奇异矩阵和极端页面尺寸设置边界。
- OCR、鼠标命中测试、搜索高亮和编辑拖动必须复用同一套转换实现。

### 34.3 验收
测试旋转 0/90/180/270 度、非零页面框原点、不同 UserUnit、负坐标、缩放、裁剪、超大页面和正逆变换误差。ADR-GEO-001：坐标空间必须显式区分；ADR-GEO-002：跨模块坐标转换由统一 Geometry 模块负责。

## 35. 统一 DisplayList / Page Scene 中间表示

DisplayList 是 PDF 页面绘制语义与各输出后端之间的共享中间表示，同时为命中测试、局部重绘和部分编辑提供基础。它不能成为全量物化所有页面的内存负担。

### 35.1 表示内容
统一描述路径、描边/填充、文本运行、字形、图像、变换、裁剪、图形状态、透明度、混合模式、色彩空间、Pattern、Shading、Form、可选内容和绘制顺序。保留源对象引用、内容流位置和诊断来源，以支持编辑映射和问题定位。

### 35.2 生产与消费
- DisplayList 按页面、分段或绘制组惰性生成，可迭代消费。
- 后端接口支持 BeginPage、Draw/Consume、EndPage 或等价流式协议；禁止要求所有后端先收集整页全部命令。
- 支持按区域/Tile 查询候选绘制节点，必要时建立受预算约束的空间索引。
- 节点可引用延迟解码资源，不强制把图像像素和字体轮廓提前载入。
- SVG、PNG/JPEG、HTML、打印、命中测试和视觉差异尽可能共享同一语义层。
- 对无法表达的 PDF 特性必须通过能力协商、诊断或受控局部栅格化处理。

### 35.3 编辑映射与生命周期
DisplayList 节点与 PDF 原始对象之间建立可选映射；中间表示不是 PDF 原始内容的替代品。编辑操作仍写入对象模型和内容流，不能只改 DisplayList 后宣称 PDF 已修改。缓存、空间索引和分段生命周期遵循统一资源预算。

### 35.4 验收与架构决策
验证同一页面经不同后端输出的一致性，覆盖绘制顺序、裁剪、透明度、字体、图像、复杂表单和局部区域。测试大页面分段消费、取消、缓存淘汰和后端背压。ADR-DL-001：DisplayList 是共享绘制中间表示；ADR-DL-002：分段惰性生成，不要求整页/整文档常驻内存；ADR-DL-003：中间表示保留到源对象的诊断/编辑映射。

## 36. 统一兼容性、差分测试与发布质量平台

测试平台必须同时验证规范符合性、真实文件兼容性、视觉结果、写回保真、安全边界和资源上限。

### 36.1 测试语料治理
- 建立按 PDF 版本、生成器、功能、损坏类型、加密状态和规模分类的样本集。
- 样本来源和许可证可追踪；敏感或受版权限制的文档不得未经授权进入公开仓库。
- 建立最小可复现样本，失败案例去敏并固定为回归测试。
- 记录样本预期结果、已知限制和参考渲染器/版本。

### 36.2 差分验证
- 与多个主流阅读器或成熟渲染器交叉打开、解析和渲染。
- 页面图像差分采用可配置阈值，并结合结构断言，避免只依赖像素比较。
- PDF -> SVG/HTML -> 浏览器渲染进行视觉与文本语义验证。
- 编辑保存后重新解析，比较对象图、文本、页面框、注释、表单、元数据和页面渲染。
- 对增量保存与完整重写分别验证签名、修订历史、未知对象保留和兼容性。
- 对修复前后输出结构差异和视觉差异报告。

### 36.3 性能、安全与可靠性
- 记录峰值 RSS、Go Heap、GC、分配次数、读取/写入字节、临时磁盘、吞吐和延迟分位数。
- 建立不同规模、页面复杂度、图像尺寸和对象数量的性能基线。
- Fuzz PDF Lexer、Parser、XRef、Filter、字体、图像、对象流、修复器、SVG/HTML 序列化和签名解析。
- 测试恶意递归、解压炸弹、整数溢出、超大尺寸、路径穿越、外链、XML/HTML 注入和资源耗尽。
- 对取消、磁盘满、Writer 失败、进程中断和并发访问进行故障注入。

### 36.4 发布门禁
每次发布必须通过：格式/规范测试、核心回归、跨平台构建、race/fuzz 基线、资源预算测试、依赖/许可证扫描、API 兼容性检查和文档更新。性能回退超过项目设定阈值必须解释并批准；不能以牺牲安全边界换取基准成绩。

### 36.5 架构决策
- ADR-QA-001：真实世界样本与规范样本并重。
- ADR-QA-002：视觉差分、结构断言和资源指标共同构成验收。
- ADR-QA-003：每个修复性 Bug 都尽量沉淀为最小回归样本。
- ADR-QA-004：发布质量门禁覆盖安全、性能、兼容性和 API 稳定性。

## 37. 总体架构分层与模块依赖约束

为避免功能增长后形成循环依赖，明确推荐分层。具体包名可在代码骨架阶段通过 ADR 固化。

### 37.1 推荐逻辑分层
1. **Foundation**：错误模型、上下文、Limits、ResourceBudget、IO 抽象、诊断和基础数值类型。
2. **Syntax**：Lexer、Parser、PDF 原始对象、间接引用、Stream、Filter、XRef、Trailer。
3. **Document Model**：Catalog、Page Tree、资源、字体、图像、注释、表单、书签、元数据、加密与签名对象。
4. **Geometry & Display**：统一坐标、图形状态、DisplayList、字体度量和绘制语义。
5. **Backends**：CPU Raster、SVG、HTML、打印等输出后端。
6. **Operations**：文本/图像提取、搜索、编辑事务、修复、验证、转换协调和 OCR 编排。
7. **Adapters**：可选 OCR、格式转换、特殊编解码、密钥服务和外部 Provider。
8. **Interfaces & Tooling**：稳定公共 API、CLI、示例、测试工具和诊断工具。

### 37.2 依赖方向
底层不得依赖上层；Syntax 不依赖 Renderer；Renderer 通过 Document Model/Display API 消费页面语义；编辑操作通过对象模型提交变更；后端不得直接修改原始 PDF 对象；适配器不得反向污染核心包。跨层能力通过窄接口、值对象和明确生命周期传递。

### 37.3 横切约束
所有长任务接受 context；所有大对象操作接受预算；所有外部输入经过长度、深度、数量和解压限制；所有修改通过事务/变更集；所有容错产生诊断；所有输出定义失败时的原子性和部分结果语义。

## 38. 更新后的分阶段实施路线图与阶段门禁

本路线图用于安排依赖顺序，不代表所有可选能力都必须进入最小核心发布。每阶段必须交付可运行代码、测试、文档和可量化验收结果。

### Phase 0：工程治理与架构基线
- 固化模块分层、包依赖规则、错误模型、日志/诊断规范、API 版本策略和 ADR 流程。
- 建立 CI、多平台构建、静态分析、race、fuzz 基础设施和样本许可证治理。
- 建立性能/内存基准框架及统一 ResourceBudget 接口。
- 阶段门禁：仓库可重复构建，架构约束和质量门禁自动执行。

### Phase 1：PDF 语法、对象模型与随机访问
- 完成 ReaderAt/流式 IO、Lexer、Parser、XRef、Trailer、对象流、Stream Filter。
- 对象身份、原始字节保留、延迟解析、引用图和诊断从第一版建立。
- 建立 Strict/Compatibility 模式的基础行为。
- 阶段门禁：标准样本解析、错误定位、资源预算、fuzz 基线通过。

### Phase 2：文档模型、页面几何与 DisplayList
- 建立 Catalog、Page Tree、字体/图像/资源模型。
- 实现统一坐标系统和分段惰性 DisplayList。
- 建立页面迭代、区域访问和基础文本/图像提取。
- 阶段门禁：坐标变换、页面遍历、共享资源和分段内存测试通过。

### Phase 3：核心渲染后端
- 实现 CPU Raster 基础能力及 PNG/JPEG 输出适配。
- 实现 SVG 矢量后端、文本模式、StrictVector 和局部栅格化。
- 以统一 DisplayList 接入后端，并建立视觉差分。
- 阶段门禁：基础图形、文字、图像和复杂页面样本跨后端验证通过。

### Phase 4：写入、编辑事务与保存闭环
- 实现 PDF 创建、对象级写入、copy-on-write、dirty tracking 和编辑事务。
- 完成页面/文本/图像/注释/表单基础编辑。
- 完成增量保存和完整重写两条路径。
- 阶段门禁：打开 -> 编辑 -> 保存 -> 重开 -> 验证端到端通过；未知对象保留和签名影响有报告。

### Phase 5：兼容性修复、验证与安全能力
- 完善兼容解析和受控 Repair Mode。
- 完善加密、权限、数字签名验证/创建、标准规则验证。
- 建立安全 fuzz、故障注入和恶意文件测试。
- 阶段门禁：修复报告、签名/权限约束、安全资源上限和跨阅读器验证通过。

### Phase 6：搜索、OCR 与 HTML
- 实现统一全文搜索、可选磁盘索引。
- 接入 OCR Provider、扫描 PDF 文字层和 OCR 搜索。
- 实现 HTML 输出及语义/视觉模式。
- 阶段门禁：搜索定位、OCR 坐标、隐藏文字层、HTML 安全与大文档处理通过。

### Phase 7：色彩、印刷与格式转换
- 完善 ICC/CMYK/专色和打印输出。
- 完成 PDF/A、PDF/X、PDF/UA 规则覆盖的分级验证。
- 通过独立适配器接入 DOCX/XLSX/PPTX/HTML/SVG/图像转换。
- 阶段门禁：能力矩阵、保真损失报告、标准测试和印刷样本通过。

### Phase 8：高级编辑、平台扩展与生态
- 增加页面元素选择/变换/分组、高级文本布局能力。
- 评估 GPU、WASM/WASI、更多图像编解码和外部 Provider。
- 完善 CLI、示例、性能调优、兼容性报告和稳定 API。
- 阶段门禁：平台矩阵、API 兼容、依赖许可证、性能与安全发布门禁通过。

### 38.1 路线图执行原则
- 不以章节完成或 API 数量作为交付标准，以可运行实现、测试证据和明确限制作为标准。
- P0 优先保障对象模型、随机访问、预算、坐标、DisplayList、写回闭环和测试平台。
- P1 完成核心渲染、基础编辑、加密/签名基础和兼容性。
- P2 扩展 OCR、搜索、HTML、色彩/印刷和转换适配器。
- P3 再投入高级编辑、GPU、WASM 和生态能力。
- 任一阶段发现底层抽象不满足后续需求时，先通过 ADR 修订设计，再扩展上层功能。

## 39. 跨章节统一验收与不可妥协的工程原则

以下要求适用于所有章节和模块，优先级高于单模块的局部便利：

1. **资源有界**：文件大小、对象数、递归深度、解压后字节、像素、节点、缓存、并发、临时磁盘和输出体积均有可配置上限。
2. **流式优先**：默认随机访问和延迟解析；不能避免的顺序流通过受控 Spool；不要求整份文档或整页资源常驻内存。
3. **失败可解释**：错误包含阶段、类别、位置/对象、资源指标和可恢复性；容错和近似处理必须可观察。
4. **修改可追踪**：所有写操作通过变更集/事务；保存策略明确；失败不破坏原件；保存后可重新解析验证。
5. **未知内容谨慎保留**：无法理解的合法对象尽可能原样保留；需要丢弃或重建时给出明确报告。
6. **安全默认拒绝**：外部动作、脚本、外链、危险 XML/HTML、资源路径和加密权限均采取安全默认策略。
7. **标准声明有证据**：PDF/A、PDF/X、PDF/UA、PAdES 等符合性必须基于规则覆盖和测试，不得仅凭有限样本宣称全面支持。
8. **后端语义一致**：Raster、SVG、HTML 和打印尽可能共享 DisplayList/Geometry；无法等价映射时显式报告或按策略局部降级。
9. **可取消与可恢复**：长任务支持 context 取消，释放临时资源；部分输出、原子提交和恢复语义有文档。
10. **可持续维护**：跨平台 CI、fuzz、差分测试、性能基线、许可证治理、SBOM 和 API 兼容检查进入日常开发。

**总体目标定义：** go-pdf 不只是 PDF Reader、Writer 或 Renderer，而是以纯 Go 核心、统一对象模型和绘制中间表示为基础，具备可控资源消耗、真实世界兼容性、可编辑写回、多后端输出、可插拔扩展和持续验证体系的 PDF 文档处理引擎。


---

## 40. Phase 0 工程骨架落地记录

本节记录仓库中的真实实现状态；状态以代码和自动化测试为准，不因规划章节存在而视为功能已实现。

### 40.1 已提交的工程基础

- Go Module：`github.com/jilieryuyi/go-pdf`，最低 Go 版本声明为 1.22。
- 根包 `pdf`：初始 Document 生命周期、ReaderAt 随机访问源、Open/OpenFile/ReadAt/Close。
- 统一错误：ErrorCode、结构化 Error、错误链和 IsCode。
- 资源预算：Limits 默认值、Budget 并发安全 Reserve/Release/Used。
- 诊断接口：Severity、Diagnostic、DiagnosticSink/DiagnosticFunc。
- 页面几何：Point、Rect、Matrix、正逆变换。
- DisplayList：页级绘制命令骨架和源对象映射字段。
- 自动化：Linux/Windows/macOS 与 Go 1.22/1.23 的测试、格式检查和 go vet 工作流。
- 开发入口：Makefile、README、架构基线和 ADR-0001。

### 40.2 当前明确未实现

- PDF Header、Lexer、Parser、XRef、Trailer、Object Stream 和间接对象解析。
- Catalog、Page Tree、页面读取和资源解析。
- Stream Filter、解密、字体、图像和内容流解释。
- PNG/JPEG/SVG/HTML 实际渲染。
- PDF 创建、对象修改、编辑事务、增量保存和完整重写。
- OCR、搜索、修复、签名和标准验证。

当前 Open/OpenFile 只建立有文件大小上限的随机访问源句柄，不代表 PDF 已完成解析。后续实现解析后，必须调整 Open 的成功条件，使非法或不支持的 PDF 返回结构化错误。

### 40.3 Phase 0 验收清单

- [x] 初始化 Go Module 和根公共包。
- [x] 建立结构化错误与诊断接口。
- [x] 建立基础资源预算接口。
- [x] 建立随机访问源生命周期。
- [x] 建立页面几何和 DisplayList 骨架。
- [x] 建立跨平台 CI、测试和静态检查入口。
- [x] 建立 README、架构说明和首个 ADR。
- [ ] 在 CI 实际运行并确认全矩阵通过。
- [ ] 补充资源预算并发、边界和溢出测试。
- [ ] 增加架构依赖检查与 fuzz 初始目标。

**阶段结论：** Phase 0 的第一批代码骨架已经进入仓库，但在 CI 首次成功运行、边界测试补齐之前，不宣称 Phase 0 全部验收完成。下一步进入 Phase 0 收尾和 Phase 1 Lexer 最小闭环。

---

## 41. Phase 1 第一批落地：PDF Lexer

### 41.1 已提交实现

新增 `internal/syntax/lexer.go`，提供字节级 `Lexer`、`Token`、`TokenKind` 和 `LexerOptions`。当前 Token 类型覆盖：

- PDF 数字（整数/实数）、Name、Literal String、Hex String。
- 数组起止符、字典起止符、普通关键字（包括 true/false/null，后续由 Parser 解释）。
- 原始 Token 字节切片、解码字节、起止偏移。

词法处理覆盖 PDF 空白与注释、Name 的 `#xx` 解码、字面字符串嵌套括号、标准反斜杠转义、最多三位八进制转义、CR/LF 行续接、十六进制字符串空白忽略及奇数半字节补零。单 Token 默认上限为 16 MiB。

新增单元测试和 Fuzz 测试种子，覆盖常见词法结构、转义、非法十六进制、截断字符串和数字语法。

### 41.2 当前边界与未完成项

- Lexer 目前接收内存字节切片，不代表整个 PDF 文件会被一次性读入；ReaderAt 分块/窗口扫描接口仍待实现。
- 普通关键字尚未解释为 PDF 对象；`n n R` 引用识别尚未实现。
- Stream 的二进制数据不能简单按普通 Token 扫描，必须由 Parser 根据字典和 Length/边界规则切换到受控原始字节读取。
- Strict/Compatibility/Repair 的恢复策略、递归深度和数组/字典条目预算将在对象 Parser 中落实。
- 代码已提交并从 GitHub 回读核对；当前环境未能连接 GitHub 进行本地 clone，因此不宣称本地 `go test` 已通过。必须以 Actions 的实际结果作为 CI 证据。

### 41.3 下一批交付

1. PDF 原生对象模型：Null、Boolean、Number、Name、String、Array、Dictionary、Reference。
2. 有界递归 Parser：最大深度、数组长度、字典条目数、字符串/Token 长度。
3. 两整数加 `R` 的间接引用识别，保留字节偏移和错误位置。
4. 严格模式下拒绝重复字典键/非法对象；兼容模式的宽容行为产生诊断，不静默吞错。
5. Parser 单元测试、边界测试和 Fuzz 入口。

**阶段状态：** Lexer 第一批代码已进入仓库；在格式检查、单元测试和 CI 矩阵实际通过前，不将该批标记为验收完成。

---

## 42. Phase 1 第二批落地：PDF 原生对象与 Parser

### 42.1 已提交实现

新增：
- `internal/syntax/object.go`：Null、Boolean、Number、Name、String、Array、Dictionary、Reference 原生对象模型。
- `internal/syntax/parser.go`：递归对象解析器及 `ParseObject` 入口。
- `internal/syntax/parser_test.go`：复合对象、间接引用、重复键、尾随内容、截断容器、深度和集合上限测试。
- `internal/syntax/parser_fuzz_test.go`：对象 Parser Fuzz 入口。

Parser 支持数组、字典、基本类型和 `object-number generation-number R` 引用；支持配置最大递归深度、数组元素数、字典条目数和 Token 大小。Name/String 使用字节语义，Dictionary key 用解码后的 Name 字节映射为 Go string。

### 42.2 当前限制

- Parser 只解析一个 PDF 原生对象，不解析 `n n obj ... endobj` 间接对象封装。
- Stream 需要独立的原始字节读取路径，不能把二进制 Stream 内容交给普通 Lexer。
- Reference 当前只保存对象号和 generation，不负责 XRef 定位或对象解析。
- 重复字典键当前采取明确报错；兼容模式下的重复键策略和诊断尚未接入。
- 当前尚未在本地执行 Go 测试；需要通过后续格式检查和 Actions 验证后再验收。

### 42.3 下一批交付

1. 间接对象封装解析（对象号、generation、obj、对象体、endobj）。
2. 原始对象字节范围与对象身份元数据。
3. Stream 字典后的 stream/EOL/data/endstream 边界识别，长度引用的延迟求值接口。
4. 解析错误统一携带阶段和字节偏移。
5. 再进入传统 XRef 表、Trailer 和 Catalog 读取闭环。

**阶段状态：** 原生对象模型与递归 Parser 已提交；未通过实际 Go 测试与 CI 前不宣称该批验收完成。

---

## 43. Phase 1 第三批落地：间接对象封装

新增 `IndirectObject` 元数据结构和 `ParseIndirectObject`，解析如下结构：

```text
object-number generation obj
  one PDF object
endobj
```

返回对象号、generation、对象体和源切片中的起止偏移。对象号 0（保留的 free object）和超范围 generation 会被拒绝；Stream 对象暂时明确报错并等待专用原始字节路径，避免将二进制流误交给 Lexer。新增间接对象正向和异常封装测试。

**当前 Phase 1 已具备：** Lexer、基础原生对象模型、受限递归 Parser、间接引用值识别、非 Stream 间接对象封装解析。

**当前仍缺少：** Stream 原始数据边界、XRef table/XRef stream、Trailer/Prev 修订链、Object Stream、对象解析器与 Document.ReaderAt 集成，以及真实 PDF 的 Catalog/Page Tree 读取。

### 43.1 Parser 资源预算补充

Parser 增加整棵对象树的 `MaxObjects` 节点预算，默认 2,000,000；每进入一个对象解析节点即计数，超过预算立即失败。该限制与最大递归深度、单数组元素数、单字典条目数和单 Token 字节数共同生效。新增精确预算边界测试。

---

## 44. Phase 1 第四批落地：有界 Stream 原始字节读取

### 44.1 已提交实现

新增 `Stream` 对象，包含原始字典、数据切片和源数据偏移。扩展 `ParserOptions.MaxStreamBytes`，默认 512 MiB。间接对象解析器识别字典后的 `stream` 关键字，要求关键字后紧跟 CR、LF 或 CRLF，然后严格按直接整数 `/Length` 读取数据。

Stream 二进制区域完全绕过普通 Lexer。数据后允许一个 CR/LF/CRLF 语法换行，再校验独立的 `endstream` token，之后继续解析 `endobj`。因此即使 Stream 数据本身包含字面文本 `endstream`，也不会被错误截断。

新增测试覆盖二进制 NUL、内嵌 endstream 字样、CRLF、声明长度错误、间接 Length 暂不支持、越界长度和关键字边界。

### 44.2 明确限制

- 当前只支持直接非负整数 `/Length`；间接 Length 引用需要对象解析器/XRef 解引用能力。
- Stream.Data 是输入缓冲区的只读别名，生命周期不得超过源缓冲区；尚未实现 ReaderAt 窗口读取、Spool 或真正的分块消费。
- 尚未应用 Flate/LZW/ASCIIHex/ASCII85/RunLength/CCITT/DCT 等 Filter，也未实现加密解码。
- Stream 长度默认上限 512 MiB；后续应与 Document Limits/Budget 统一，不应形成两套互不关联的预算。
- 尚未在本地运行仓库完整 Go 测试；需以 CI 实际结果验收。

**当前 Phase 1 已具备：** 字节级 Lexer、原生对象 Parser、间接引用值、非 Stream/Stream 间接对象封装、对象节点和 Stream 字节上限。

**下一批交付：** 修复 PDF Number/Name/字符串边界细节，完善错误位置；设计 ReaderAt 视图和对象解析器接口；随后实现传统 XRef 表及 Trailer，建立从文件偏移读取间接对象的链路。

---

## 45. Phase 1 第五批落地：传统 XRef 表

### 45.1 已提交实现

新增 `internal/syntax/xref.go`，提供 `ParseXRefTable`、`XRefTable`、`XRefEntry`、`XRefEntryKind` 和 `XRefOptions`。解析传统 `xref` 关键字、多个 subsection、对象号范围、entry 的 offset/generation/status（`n` / `f`）及 `trailer` 字典。

Entry 记录对象号、free/in-use 类型、文件偏移和 generation。Trailer 复用原生对象 Parser，`/Root` 等引用会成为 Reference。默认最多接收 2,000,000 个 entry，可由调用方调低。对越界 subsection、无效状态、generation 溢出、重复对象号、截断 entry 和非字典 Trailer 返回错误。新增单元测试和 Fuzz 入口。

### 45.2 当前限制

- 函数输入必须从传统 `xref` section 开始；尚未从 PDF 文件末尾解析 `startxref` 指针。
- 尚未实现 `/Prev` 修订链、增量更新条目合并、XRef Stream 和混合引用流。
- 当前仅建立索引数据结构，尚未通过 XRef entry 从 ReaderAt 随机读取并校验对应间接对象身份。
- 尚未解析 Catalog/Page Tree，尚未把解析链路接入根包 `Document.Open`。
- CI 工作流已有排队记录，但尚无可引用的全矩阵通过结论；当前环境无法连接 GitHub 执行本地 clone/test，因此不宣称测试通过。

### 45.3 下一批交付

1. PDF 文件尾部 `startxref` 定位及 `%%EOF` 处理。
2. 传统 XRef 与 Trailer 的文件级组合器。
3. `/Prev` 修订链解析和新旧 entry 合并策略。
4. 根据 XRef entry 经 ReaderAt 读取对象并核验对象号/generation。
5. Catalog 与 Page Tree 遍历，形成第一个真实 PDF 页面数量读取闭环。

**阶段状态：** 传统 XRef section parser 已提交；未通过实际测试和文件级集成前不标记验收完成。

---

## 46. Phase 1 第六批落地：startxref、文件级 XRef 与 /Prev 修订链

### 46.1 已提交实现

新增 `internal/syntax/xref_file.go`：
- `LocateStartXRef`：从文件尾部有界读取窗口寻找最后的 `startxref`，解析十进制偏移，验证 `%%EOF` 与文件范围。
- `ParseXRefAt`：基于 `io.ReaderAt` 从绝对偏移读取传统 XRef section，默认最大读取 16 MiB。
- `ParseXRefChain`：按 Trailer `/Prev` 从新到旧遍历修订链，检测循环和 revision 数量上限；新条目覆盖旧条目，旧 Trailer 的缺失 key 向新 Trailer 补充。
- 默认尾部窗口 1 MiB，最多 64 个 revision。
- 明确拒绝尚未支持的混合引用 `/XRefStm`。

新增测试覆盖 startxref 定位、文件级读取、增量修订覆盖与继承、/Prev 循环、偏移越界和格式错误。

### 46.2 当前边界

- 当前 `ParseXRefAt` 只支持传统 XRef table，不支持 XRef Stream。
- XRef section 最大读取窗口默认 16 MiB；更大的表可显式调高，但仍然受配置限制。
- 尚未校验 XRef entry 指向的数据是否真的对应相同对象号/generation。
- 尚未实现从 XRef entry 读取间接对象、对象缓存、间接 Length 解引用。
- 尚未把文件级 XRef 连接到 `Document.Open`，也未解析 Catalog/Page Tree。
- 当前 Number 使用 float64 表示，极大整数偏移的精确性仍需在对象模型升级为十进制整数/原始数字 token 时处理。

**下一批交付：** 实现 XRef 对象定位器（ReaderAt + entry identity check），然后接入间接对象解析与对象缓存；之后解析 Trailer Root 指向的 Catalog 和 Page Tree。

### 46.3 文件级组合入口与聚合预算

增加 `ParseXRefFile`，将尾部 startxref 定位和 /Prev 链解析组合成单一文件级 API。修订链另设 `MaxTotalEntries`（默认 2,000,000），防止每个 revision 都在局部 entry 上限内、但合并后总量随 revision 数放大的内存消耗。尾部和 section 的 ReaderAt 短读也显式检查。

---

## 47. Phase 1 第七批落地：XRef 驱动的 ObjectResolver

### 47.1 已提交实现

新增 `internal/syntax/resolver.go`：
- `NewObjectResolver`：绑定 `io.ReaderAt`、文件大小和已合并 XRef 索引；构造时复制 entry map。
- `Resolve(Reference)`：检查 XRef entry 存在、非 free、generation 一致、offset 在文件范围内；按偏移读取对象并解析。
- 对象体内的对象号/generation 必须再次与请求引用一致，防止错误 XRef 偏移静默解析成另一个对象。
- 单对象读取默认上限 16 MiB，缓存默认上限 4096 个对象；均可配置。
- 缓存以 `(object number, generation)` 为键；缓存满后仍可解析但不再增加缓存。
- `CachedObjects` 可观测当前缓存数量。

修改 `parser.go`，增加 `ParseIndirectObjectPrefix`。严格的 `ParseIndirectObject` 行为保持不变，继续拒绝尾随的非空白 token。

新增 resolver 测试：正常解析与缓存、generation 错误、对象体身份不匹配、free/missing entry、读取窗口不足、prefix parser 行为。

### 47.2 当前边界

- 单对象通过一次有界窗口读取，默认 16 MiB；超过上限的对象（尤其大型 Stream）当前会失败，而不是无界读取。
- Stream 仍要求直接整数 `/Length`；间接长度引用还未解引用。
- Resolver 尚未处理压缩对象（Object Stream）和 XRef Stream。
- 缓存对象和其中的 Stream.Data 按只读约定使用。
- 尚未接入顶层 `Document.Open`，也未解引用 Trailer `/Root` 和构建 Catalog/Page Tree。

**下一批交付：** 为 PDF 间接引用建立受控递归解析入口，并实现 Catalog 与 Page Tree 的最小可用遍历；同时处理对象解析预算、循环引用与页面树继承属性。


---

## 48. Phase 1 第八批落地：ObjectResolver 聚合缓存预算与 LRU

### 48.1 已提交实现

- `ResolverOptions` 新增 `MaxCachedBytes`，默认 64 MiB；原有 `MaxCachedObjects` 默认 4096 保留。
- 将对象缓存从“达到对象数量上限后停止缓存”改为 LRU 淘汰，同时受对象数量和估算保留字节数双重约束。
- 缓存命中会更新最近使用顺序；插入新对象前按需淘汰最久未使用的对象。
- 单个对象估算大小超过整个字节预算时，不缓存该对象，但仍正常向调用方返回解析结果。
- 新增 `CachedBytes()` 诊断接口；缓存字节数采用饱和算术估算，包含 Stream.Data 和嵌套对象内容，不宣称等同于 runtime heap 精确值。
- 新增聚合字节预算与超大单对象不缓存测试。

### 48.2 当前边界与风险

- 当前预算限制的是 Resolver 长期保留的缓存对象，不限制调用方主动保留的返回值，也不代表解析过程的瞬时分配上限。
- 每次对象解析仍按 `MaxObjectBytes` 分配读取窗口（默认 16 MiB）；后续应实现渐进式窗口读取，减少小对象解析时的瞬时分配。
- Stream 仍是对象读取窗口中的原始字节切片；大型 Stream 分块读取、间接 `/Length`、Filter 解码预算仍待实现。
- 缓存估算是可解释的工程预算，不是 Go 堆内存精确计量；后续性能阶段需要配合基准测试与 heap profile 校准。

### 48.3 下一批交付

优先实现 Resolver 的渐进式 ReaderAt 读取窗口：从小窗口开始，在对象边界未完整落入窗口时受控扩容，最终严格受 `MaxObjectBytes` 约束；同时确保 Stream 数据和绝对偏移正确。随后再接入受控间接引用解析、Catalog 与 Page Tree。


---

## 49. Phase 1 第九批落地：ObjectResolver 渐进式 ReaderAt 窗口

### 49.1 本批实现

- `ResolverOptions` 新增 `InitialReadBytes`，默认 4 KiB；非正值采用默认值，且不会超过 `MaxObjectBytes`。
- Resolver 不再对每个对象一次性分配默认 16 MiB 缓冲区，而是先读取 4 KiB；解析失败且仍有可读预算时，按 2 倍窗口扩容。
- 每次窗口均从 XRef 指定的对象绝对偏移重新读取；窗口上限同时受单对象预算和文件剩余字节数限制。
- 只有成功解析且对象号/generation 身份校验通过后才进行缓存。
- 保留 Stream 的精确 `/Length` 解析语义；扩容成功后 Stream.Data 仍指向最终读取窗口，DataOffset、IndirectObject.Offset/End 转换为文件绝对偏移。
- 增加 ReaderAt 请求大小测试，验证小对象只请求初始窗口、大对象按 4/8/16 KiB 扩容、配置最大值不被突破，以及跨偏移 Stream 数据不损坏。

### 49.2 当前边界

- 扩容过程中每次尝试都会重新分配更大的窗口；旧窗口可等待 GC 回收，尚未实现复用缓冲区或累计分配预算。
- 这是按对象边界提前停止的有界读取窗口，不是零拷贝，也不是大型 Stream 的分块消费；成功解析 Stream 时完整原始数据仍保存在最终窗口中。
- Parser 当前以普通错误表达部分截断情形，因此 Resolver 在解析失败时采用有界扩容；畸形输入最坏仍可能消耗配置的整个单对象读取预算。
- 尚未在本地执行完整 Go 测试；需要 CI 矩阵实际结果验收。

### 49.3 下一批交付

优先建立带访问预算的间接引用解析上下文：统一对象解析总量、引用深度、循环引用检测和跨对象缓存访问；随后解引用 Trailer Root，建立 Catalog 与 Page Tree 遍历，并处理 MediaBox/CropBox/Rotate 等页面树继承属性。


---

## 50. 渐进读取偏移修正与测试验收修复

- 修正 ObjectResolver 成功解析 Stream 后只转换对象范围、遗漏转换 `Stream.DataOffset` 的问题；现在 Stream 数据偏移也统一为文件绝对偏移。
- 强化偏移边界检查，防止非法数据偏移及平台 int 加法溢出。
- 修正新增测试使用 `fmt.Sprint` 却遗漏 `fmt` import 的编译问题。
- Stream 偏移测试改为直接断言返回的 `DataOffset` 等于文件绝对偏移，避免用人为补偿掩盖实现错误。
- 用户报告的“path 不存在或不是目录”尚未能从 GitHub Actions 日志确认：相关工作流目前仍排队，不能将该环境错误误判为本次代码测试结果。需要获得具体失败步骤/命令及路径才能进一步定点修复。

### 50.1 格式检查补充

- 对新增 ReaderAt 测试辅助结构执行 gofmt 字段对齐，避免格式检查先于功能测试失败。


---

## 51. CI 工作目录诊断与路径错误可观测性

- CI 在执行 Go 工具前新增 Workspace preflight，显式打印当前目录和 `GITHUB_WORKSPACE`，并检查工作区目录及仓库根目录的 `go.mod` 是否存在。
- 所有 shell 步骤显式使用 `github.workspace` 作为工作目录，避免依赖 runner 的隐式当前目录。
- 格式检查改为通过 NUL 分隔的 Git 跟踪文件列表逐个执行 gofmt，兼容含空格的文件路径，避免命令替换拆分文件名。
- 测试与 vet 步骤命名明确，并为每个矩阵任务设置 20 分钟上限。
- 此改动提升路径错误的定位能力；如果失败发生在 checkout 或 runner 启动工作目录之前，仍需查看对应 job 的原始日志，不能仅靠仓库代码修复外部执行环境。


---

## 52. ObjectResolver 并发读取优化

- 缩短 Resolver 缓存互斥锁的持有范围：缓存命中与 LRU 更新仍在锁内，XRef 校验、ReaderAt 读取和对象解析移到锁外执行。
- 不同间接对象可并发读取和解析，避免一个大 Stream 或慢 ReaderAt 阻塞所有其他对象。
- 解析完成后重新检查缓存；若并发请求已先缓存同一引用，则复用缓存中的规范结果，避免重复插入和缓存计数错误。
- XRef 在构造 Resolver 时复制，解析期间只读；ReaderAt 按接口约定支持并发 ReadAt。
- 增加并发 ReaderAt 测试，验证不同对象的底层读取确实发生重叠，并验证缓存对象数。
- 同一引用的并发首次请求仍允许重复解析；后续可按测量结果决定是否增加 per-key singleflight，避免为常见短对象引入额外同步成本。
- 本批仍需 CI / race detector 实际验证；由于当前 GitHub Actions 任务持续 queued，不能宣称测试通过。


---

## 53. Resolver 同一引用并发请求合并

- 为每个正在解析的 `(object number, generation)` 建立短生命周期 in-flight 状态。
- 首个调用负责读取与解析；同一引用的并发调用等待同一个完成信号并复用结果或错误。
- 不同引用仍可并行读取，不重新引入全局 I/O 锁。
- 成功后只执行一次缓存插入；失败时所有等待者收到同一解析错误，flight 状态随即清理，后续调用可重新尝试。
- 新增 12 个并发调用同一引用的测试，检查 ReaderAt 物理读取次数为 1、缓存对象数为 1。
- 需要在 CI 与 race detector 中验证并发同步；目前 GitHub Actions 长期 queued，尚无测试通过证据。


---

## 54. 受控递归间接引用解析

- 新增 `ReferenceResolver`，在现有随机访问 `ObjectResolver` 之上递归展开 PDF 间接引用。
- 遍历 Array、Dictionary 与 Stream 字典；返回新的复合对象，不修改 ObjectResolver 缓存中的对象图。Stream 原始数据切片保持只读共享，避免对大型二进制流进行额外复制。
- 通过当前递归路径集合检测循环引用；同一引用出现在不同分支时允许重复引用并复用底层对象缓存。
- 每次展开调用设置最大引用深度（默认 128）和引用访问次数（默认 100000），避免恶意 PDF 造成无限递归或资源耗尽。
- 新增嵌套/重复引用、循环引用、深度上限、对象访问预算与 nil 输入测试。
- 当前仍不等于完整 Document/Catalog 解析；Stream `/Length` 的间接引用尚未打通，因为解析 Stream 原始边界本身必须先解决长度解引用问题。
- CI 任务持续 queued，尚未获得 go test、race 或 vet 的实际通过结果。


---

## 55. Stream 间接 /Length 支持

- 新增 `ParseIndirectObjectPrefixWithLengthResolver`，允许 Resolver 为 Stream 的 `/Length` 间接引用提供受控解引用回调；直接 Parser API 在没有回调时仍明确拒绝无法解析的间接长度。
- ObjectResolver 通过 XRef 定位长度对象，采用渐进式 ReaderAt 窗口读取，并要求目标对象必须是非负整数标量且不超过单对象字节预算。
- 长度对象采用非递归解析路径，不通过普通 Resolve 进入同一组 in-flight 状态，避免 `/Length` 依赖形成死锁；非数值对象、代数不匹配、无效偏移及超限均拒绝。
- 新增间接长度成功解析及非数值长度拒绝测试，检查 Stream 原始数据与绝对 DataOffset。
- 仍需执行 gofmt、go test、race 与 vet 验证；当前 GitHub Actions 队列未启动，尚无 CI 验收结果。


---

## 56. XRef Stream 基础解析

- ParseXRefAt 根据 startxref 位置自动识别传统 xref 表或间接 /Type /XRef 流。
- 新增 XRef Stream /W、/Index、/Size 解析；支持默认 /Index [0 /Size]、宽度为零的默认字段语义及类型 0/1/2 记录。
- 新增无过滤及单一 /FlateDecode 流解码，解码结果受条目数量与 64 MiB 上限约束；只接受 Predictor 1，其他预测器明确拒绝。
- XRef 条目模型增加压缩对象类型及 Object Stream 编号/索引元数据，为后续 Object Stream 解码做准备。
- XRef Stream 要求直接 /Length；当前尚未实现 PNG/TIFF Predictor、多重 Filter、LZW 等其他过滤器。
- 新增基础记录与 FlateDecode 测试；尚未获得 CI 执行结果，必须在 Go 测试环境验证。


---

## 57. XRef type-2 压缩对象与 Object Stream 基础解析

- ObjectResolver 根据 XRef type-2 条目定位所属 /ObjStm，并解析指定索引处的压缩对象。
- 校验 /Type /ObjStm、/N、/First、对象流头部对象号/偏移对、偏移单调性、成员边界，以及 XRef 声明的对象号与索引一致性。
- 支持无过滤与单一 /FlateDecode；解压输出受默认 64 MiB 上限约束，可通过 ResolverOptions 调整；仅接受 Predictor 1，其他 Filter/预测器明确报错。
- 压缩成员 generation 必须为 0；压缩成员没有独立源文件字节范围，返回的 IndirectObject.Offset/End 为 -1。
- 新增未压缩/Flate 对象流读取、索引错配、非法头部、解压预算和 generation 拒绝测试。
- 当前仍不支持对象流的多重 Filter、PNG/TIFF Predictor、LZW 等过滤器；尚未接入 Document.Open/Catalog/Page Tree。
- GitHub Actions 当前仍在 queued，提交后继续观察 CI；未将未执行的本地测试标记为通过。


---

## 57. XRef type-2 压缩对象与 Object Stream 基础解析

- ObjectResolver 根据 XRef type-2 条目定位所属 /ObjStm，并解析指定索引处的压缩对象。
- 校验 /Type /ObjStm、/N、/First、对象流头部对象号/偏移对、偏移单调性、成员边界，以及 XRef 声明的对象号与索引一致性。
- 支持无过滤与单一 /FlateDecode；解压输出受默认 64 MiB 上限约束，可通过 ResolverOptions 调整；仅接受 Predictor 1，其他 Filter/预测器明确报错。
- 压缩成员 generation 必须为 0；压缩成员没有独立源文件字节范围，返回的 IndirectObject.Offset/End 为 -1。
- 新增未压缩/Flate 对象流读取、索引错配、非法头部、解压预算和 generation 拒绝测试。
- 当前仍不支持对象流的多重 Filter、PNG/TIFF Predictor、LZW 等过滤器；尚未接入 Document.Open/Catalog/Page Tree。
- GitHub Actions 当前仍在 queued，提交后继续观察 CI；未将未执行的本地测试标记为通过。


---

## 58. Hybrid-reference /XRefStm 基础合并

- ParseXRefAt 在读取传统 xref table 后识别 trailer 的 /XRefStm，按绝对文件偏移读取补充 XRef Stream。
- 将补充流中的条目合并到传统表；传统表已有对象号时保留传统条目，补充流填充缺失条目，支持 type-2 压缩对象索引。
- 对 /XRefStm 类型、整数性、文件范围、自指偏移及补充流解析错误进行校验。
- ParseXRefChain 不再把合法 /XRefStm 一律视为不支持。
- 新增 hybrid table + stream 的合并测试，验证 type-2 和 xref stream 自身条目，以及非法偏移拒绝。
- 需要后续对照更多 hybrid-reference 样本验证条目冲突优先级；当前合并策略为仅填补传统表缺失项。


---

## 59. CI 工作目录路径兼容性修正

- 移除 job 级别的默认 working-directory，避免 Runner 在启动 run step 前额外解析绝对工作目录。
- 移除 Bash 脚本中对 Windows 风格 `GITHUB_WORKSPACE` 字符串的 `cd` 和目录存在性检查；由 GitHub Actions 在 checkout 后提供的默认工作目录执行步骤。
- Workspace preflight 直接检查当前目录中的 `go.mod`，并输出 PWD、GITHUB_WORKSPACE 和 Git 仓库根目录，保留诊断信息。
- 该调整消除了 Bash 对 Windows 路径反斜杠的二次解释风险；但由于 GitHub Actions 仍全部 queued，尚不能确认用户报告的 path 错误已消除，需等待 Runner 实际执行日志。


---

## 60. Hybrid XRef supplement recursion hardening and status correction

- `/XRefStm` supplement parsing no longer calls `ParseXRefAt` recursively. The referenced bytes are read using the configured bounded section window and parsed directly with `ParseXRefStream`.
- This enforces the required supplement type at the parser boundary and prevents nested classic XRef tables from creating an attacker-controlled recursive hybrid-section chain.
- Added a regression test rejecting a classic XRef table used as an `/XRefStm` target.
- README capability inventory corrected: indirect stream length and compressed object streams are already implemented in the syntax layer; the public Document.Open path still does not initialize the PDF object model or Catalog/Page Tree.
- GitHub Actions for recent commits are still queued; no runner logs or test conclusions are available. This code and its tests have not been executed in this environment.


---

## 61. Parsed Document entry point, Catalog and Page Tree

- 新增公共 `OpenPDF` 与 `OpenPDFFile`，在保留原 `Open`/`OpenFile` 轻量随机访问语义的同时，提供明确的完整 PDF 结构初始化入口。
- `OpenPDF` 使用有界 XRef 文件解析和 `ObjectResolver`，从 Trailer `/Root` 解引用 Catalog，并校验 `/Type /Catalog` 与 `/Pages`。
- 遍历 Pages 树，按文档顺序生成叶页面索引；检测重复/循环间接引用，限制树深度、节点总数和页面数量，并在遍历中响应 Context 取消。
- 实现 `/MediaBox`、`/CropBox`、`/Rotate` 的祖先继承；CropBox 缺省时回退到 MediaBox；校验页面框坐标、正尺寸及旋转角度。
- 新增 `PageCount`、`Page(index)` 和 `PageInfo` 公共 API；增加最小 PDF 集成样本、文件所有权关闭及未解析文档拒绝访问测试。
- 当前页面模型尚未暴露/解析 Resources、Contents、Annotations、结构树与内容流操作；该阶段也尚未通过本地 Go 测试或 GitHub Actions 验证。


---

## 62. Page resource inheritance and bounded encoded content access

- 页面树遍历增加 `/Resources` 最近祖先继承，并提取 Font、XObject、ColorSpace、ExtGState、Shading、Pattern、Properties 资源名称；资源名称稳定排序。
- `PageInfo` 增加资源名称清单和内容流数量。`Page` 返回资源切片的防御性副本，避免调用方修改内部状态。
- 页面 `/Contents` 支持单个间接 Stream、Stream 引用数组、间接引用的数组对象，以及 Null/缺省内容。
- 新增 `PageContentStreamInfo` 和 `PageContentStream`，逐个暴露编码后原始内容流的长度、Filter 名称和字节副本；原始字节 API 不隐式解码或拼接；后续独立增加了带预算的 DecodePageContentStream。
- 新增测试覆盖资源继承、内容流读取和返回值防御性复制。
- 尚未运行 gofmt、go test、race、vet；GitHub Actions 目前仍需等待 Runner 启动。


---

## 63. Bounded content-stream operator parser

- 新增 `internal/content`，复用 syntax Lexer 将已解码内容流解析为有序 Operator 记录，保留操作符名称、操作数对象和源字节偏移。
- 支持 Number、Name、String、Boolean、Null、嵌套 Array 和 Dictionary 操作数；保留未知操作符，便于后续兼容扩展。
- 设置 Token 字节数、对象嵌套深度、单操作操作数数量和总操作数数量上限；拒绝悬空操作数、重复字典键和结构不完整的对象。
- 遇到 BI 内联图像时明确返回不支持错误，避免把任意二进制图像数据错误地当成普通词法 token。
- parser 核心接收已解码字节；公共 `Document.ParsePageContents` 已组合 Filter 解码、多个 Contents 流连接与操作符解析。图形状态解释和绘制仍未实现；新增单元测试覆盖基本操作、嵌套操作数、边界和拒绝路径。
- 测试仍需由可用 Go 环境执行；GitHub Actions 当前排队未启动。

---

## 64. Bounded PDF stream filter decoding

- 新增 content.Decode 与 content.Filter，按 PDF Filter 声明顺序解码，逐阶段限制输出字节预算。
- 支持 FlateDecode、ASCIIHexDecode、ASCII85Decode 及 Flate 的 TIFF Predictor 2、PNG Predictors 10–15。
- 处理 PDF ASCII85 ~> 与 ASCIIHex > 终止符，拒绝终止符后的非空白垃圾；检查非法数据、截断、超预算与不支持的 Filter。
- 新增 Document.DecodePageContentStream，解析单个流的 Filter/DecodeParms（含多过滤器数组和参数字典），每次仅解码一个页面内容流。
- 新增解码算法、预算、预测器、DecodeParms 映射和端到端页面内容流测试。
- 尚未实现 LZW、RunLength、CCITT、DCT/JPX 图像解码；所有新增测试仍待 Go Runner 实际执行。

---

## 65. Page Contents array decoding

- 新增 Document.DecodePageContents，按页面 Contents 顺序逐条解码内容流，并在流之间插入换行分隔符，避免操作符边界意外粘连。
- 总输出受调用方 maxDecodedBytes 限制；逐流解码，不将所有编码流预先合并为一个大型中间缓冲区。
- 增加整页内容解码和字节预算测试。
- 公共 `ParsePageContents` 已在后续阶段完成集成；图形状态解释与页面渲染仍待实现，测试尚待 CI Runner 执行。

---

## 66. Public page content operation API

- 新增 ContentParseOptions、ContentOperation、ContentValue 与 ContentValueKind，避免公共 API 直接暴露 internal/syntax 类型。
- 新增 Document.ParsePageContents，将页面 Contents 流逐条解码、按顺序拼接，再解析为操作符/操作数记录。
- 支持 Number、Name、String、Boolean、Null、Array、Dictionary 的递归公开表示；Name/String 保留原始字节，不假设 UTF-8。
- 对解码字节、Token 大小、嵌套深度、操作数数量、对象总数和操作总数提供预算。
- 增加端到端公共 API 测试；内联图像仍明确拒绝，尚未接入图形状态和 DisplayList。


## 67. q/Q/cm 图形状态解释

- [x] 新增页面级 `TracePageGraphicsState`，解释 `q`、`Q)、`cm)。
- [x] 输出每个受支持操作后的 CTM、字节偏移和图形状态栈深度。
- [x] 图形状态栈深度独立限额，检查 q/Q 操作数、栈下溢及 cm 六个有限数值操作数。
- [x] 增加线宽、线帽、线连接、虚线、渲染意图、平滑度和描边调整。
- [ ] 接入路径构造和 DisplayList。


## 68. 线条与渲染图形状态

- [x] 解释线宽、线帽、线连接、斜接限制（`w/J/j/M`）。
- [x] 解释虚线数组和相位（`d`），校验数组长度和非零模式。
- [x] 解释渲染意图、平滑度与描边调整（`ri/i/SA`）。
- [x] q/Q 保存和恢复完整图形状态，并复制虚线数组避免状态别名。
- [x] 解析页面 ExtGState 资源并应用 `gs`，覆盖线属性、CA/ca、BM、OP/op/OPM、AIS、TK、RI、FL、SA；未出现的键保留当前状态。
- [x] 对 Soft Mask 字典和非恒等 Transfer Function 明确报不支持，不静默忽略。
- [ ] 实现路径构造、裁剪与绘制。


---

## 69. CI 工作目录路径问题调查

- 工作流使用 `actions/checkout@v4` 默认 checkout 位置，不设置 job 或 step 级 `working-directory`，避免额外路径覆盖。
- Workspace preflight 改为检查 Runner 当前目录（`.`）、根目录 `go.mod` 和 Git 仓库根路径，同时打印 `PWD` 与 `GITHUB_WORKSPACE` 供诊断。
- 目前 GitHub Actions 最近一次有效运行仍在 queued/pending 阶段，尚未生成 job 或步骤日志；因此用户反馈的 `path 不存在或不是目录` 仍未定位到根因，不能标记为已修复。
- GitHub concurrency 每个 group 同时只保留一个 pending run；后续 push 可替换较早的 pending run，即使 `cancel-in-progress: false`。这不是 Go 测试失败证据。



## 70. ExtGState resource resolution and application

- 在页面树构建阶段保留继承后的资源字典（只读内部引用），不再只保留资源名称清单。
- 新增 `Document.PageExtGState`，按页面资源作用域解析命名 ExtGState，并校验资源类别、字典类型、数值范围、枚举值和数组结构。
- `TracePageGraphicsState` 现在解释 `gs`，应用 LW/LC/LJ/ML/D、CA/ca、BM、OP/op/OPM、AIS/TK、RI/FL/SA。
- 记录 ExtGState 实际提供的键；未提供的键不会重置当前状态，符合图形状态增量更新语义。
- 对 Soft Mask 字典和非恒等 Transfer Function 明确报错；复杂透明度组尚未实现，不会伪装成已支持。
- 增加部分键保留、Alpha 范围、线帽、Dash、Blend Mode 和 Soft Mask 拒绝测试。
- DisplayList/渲染后端尚未消费这些状态；路径、裁剪和绘制操作符仍是下一阶段工作。


---

## 71. PDF path construction, painting, and clipping trace

- 新增 `Document.TracePagePaths`，解释 `m/l/c/v/y/h/re` 路径构造操作符。
- 解释 `S/s/f/F/f*/B/B*/b/b*/n` 路径结束与绘制语义，记录描边、填充、非零/奇偶规则。
- 解释 `W/W*` 裁剪请求，并将其附着到随后结束当前路径的绘制记录；当前仅记录裁剪语义，不执行几何布尔裁剪。
- 路径坐标在构造时应用当前 CTM；q/Q/cm 状态由独立有界栈跟踪。
- 覆盖贝塞尔 c/v/y 控制点、矩形、CTM、闭合、填充描边、裁剪、错误操作数、未绘制路径和图形状态栈限制。
- 边界：尚无曲线扁平化、描边扩展、裁剪区域求交、DisplayList 绘制命令生成或栅格/SVG 后端消费。


## CI runner diagnosis and concurrency correction

- 最近多次 push 触发的 Actions run 在 job 尚处于 queued 时被后续提交取消；这与 Go 测试失败不同，不能据此判定为路径错误。
- 原工作流设置 `concurrency.cancel-in-progress: true`，连续提交会取消同一分支正在排队/执行的验证。本轮改为 `false`，保留验证队列，避免最新提交不断取消前一轮。
- Workspace preflight 仍检查 `GITHUB_WORKSPACE`、根目录 `go.mod` 和 Git 仓库根路径；必须取得真实 job 日志后才能进一步归因用户反馈的 `path 不存在或不是目录`。


## 72. Adaptive curve flattening and display-list path bridge

- geometry 新增 `FlattenCubic`，使用 De Casteljau 自适应细分，按页面空间误差控制折线近似。
- 细分深度固定上限，输出线段数量可配置；非法容差、非有限坐标和超预算均返回错误。
- `PathPaint.Flatten` 将语义路径转换为多个独立折线子路径，保留显式闭合，并对填充/裁剪路径应用 PDF 隐式闭合规则。
- display.Command 新增 Path 负载；`Document.BuildPageDisplayList` 将页面路径转换为带有轮廓、填充规则、描边/填充/裁剪语义及中心线包围盒的后端中立命令。
- 测试覆盖曲线细分顺序、线段预算、无效输入、轮廓边界、隐式闭合、显示列表语义和包围盒。
- 边界：包围盒尚未包含描边扩展；裁剪仅保留语义，不计算区域求交；尚未生成 SVG path data 或 PNG 像素。


## 73. CI workspace preflight refinement and geometry hardening

- Workspace preflight 不再将 `GITHUB_WORKSPACE` 作为文件操作的唯一路径输入，改为验证 Runner 当前目录及根目录 `go.mod`，同时保留环境变量供日志对照。
- 贝塞尔扁平化的平坦度判断改为控制点到有限线段的距离，避免共线但存在回退的曲线被错误折叠成单一直线。
- 细分预算检查采用无乘法溢出的剩余预算比较；包围盒纳入贝塞尔控制点凸包，避免仅按离散折线端点低估曲线范围。
- 最新 CI 仍未提供可读取的 Job 日志，工作目录反馈仍需真实 Runner 执行结果确认。


## 74. Polygon fill semantics and CI queue reduction

- geometry 新增 `FillRuleNonZero`、`FillRuleEvenOdd` 与 `ContainsPath`，对多个隐式闭合轮廓计算非零环绕或奇偶填充。
- 边界点按 inside 处理；拒绝非有限坐标和未知规则。
- `display.Path` 新增 `ContainsFillPoint` 与 `ContainsClipPoint`，便于后续渲染器进行像素/采样点覆盖测试。注意这里只评估单个路径，不代表已经完成多个裁剪区域的交集。
- 新增 geometry 与 display 测试，覆盖同向/反向内环、洞、边界、隐式闭合和无效坐标。
- CI Go 版本矩阵缩减为单一 Go 1.23 验证，减少当前 Runner 排队负载；不再通过每次 push 触发两个并行 Go 版本任务。
- 最新可见 Actions 状态表明 Runner 队列中积压大量 queued 运行，当前运行没有 job 日志；因此路径错误仍不能归因于 Go 测试阶段。


## 75. Bounded clipping-state intersection

- 新增 `display.ClipStack`，按顺序保存裁剪路径快照，并通过逐路径包含判断实现连续裁剪区域交集。
- 新增 `Save`/`Restore`，用于模拟 PDF 图形状态保存/恢复时的裁剪深度回退。
- 限制活动裁剪深度与保存深度；空栈表示初始无限制裁剪区域。
- 推入时深拷贝轮廓点，避免上游修改 Path 后污染已建立的裁剪状态。
- 该实现是点查询层的交集语义，不生成多边形布尔运算结果，也不生成位图裁剪蒙版。
- 新增测试覆盖连续交集、状态保存恢复、快照隔离、深度上限和无效输入。


## 76. CI pending-run cancellation and clip input validation

- 移除 CI concurrency group。GitHub 对每个 concurrency group 只保留一个 pending run，新 push 会替换旧 pending run；当前持续提交模式下，这会让验证任务长期得不到执行机会。
- 保留 push、pull_request 和 workflow_dispatch 触发方式；保留 checkout 后的 workspace/go.mod preflight。
- 修复 `ClipStack.ContainsPoint`：即使裁剪栈为空（无限制区域），NaN/Inf 查询点也必须拒绝，不能被错误视为有效覆盖。
- 新增非有限查询点测试。


## 77. Cumulative path clipping

- `W`/`W*` 裁剪区域按交集累积，并附着到后续路径的语义记录。
- `q` 保存、`Q` 恢复活动裁剪状态，历史快照与后续路径构造隔离。
- DisplayList 使用统一 flatten 容差和段数预算携带活动裁剪轮廓。
- 增加活动裁剪点查询；暂不宣称已实现多边形布尔裁剪或像素遮罩。


## 78. Stroke state and conservative bounds

- 路径解释器识别 `w/J/j/M/d`，校验线宽、线帽、线连接、斜接限制和虚线数组。
- 描边图形状态随 `q/Q` 保存恢复，虚线数组深拷贝；线宽、虚线长度和相位在绘制时按当前 CTM 的最大奇异值转换为页面空间。
- DisplayList 保留描边样式，并按半线宽及斜接限制保守扩张包围盒。
- 当前交付的是描边状态与保守 bounds，不是完整描边轮廓三角化或栅格化。


## 79. Compile regression cleanup: Document import and Object Stream fixture

- Remove the unused `context` import from `document.go`; cancellation remains handled through `OpenOptions.Context` in the existing implementation, without requiring a package-level import in this file.
- Pass the conditional `/Filter /FlateDecode` fragment to the Object Stream test fixture's `fmt.Sprintf` call. This fixes the unused local and ensures compressed fixtures actually declare their Flate filter.
- Regression reported by the full-package compiler; repository CI must confirm the complete suite after these fixes.


## 80. Document random-access boundary regression coverage

- Added a regression test for negative and beyond-source offsets, asserting the stable `ErrInvalidInput` classification.
- Added coverage for a zero-length read at the exact end of the source, preserving the `io.ReaderAt` contract.
- Reformatted `document.go` to make lifecycle locking, ownership, and EOF handling auditable; behavior is otherwise unchanged.
- Full-suite CI remains queued on the current GitHub runner and must be observed before claiming test success.


## 81. XRef stream, content budget, and nested clip regression fixes

- Corrected the XRef stream test fixture so the first free entry's generation bytes align with `/W [1 4 2]`; parser field decoding was not the source of the reported offset.
- Increased the page graphics-state trace test's aggregate decoded-byte allowance to cover both content streams. The production decoder's strict budget enforcement remains unchanged.
- Adjusted cumulative clip trace snapshots: the first clip establishes the baseline; each later clip path is recorded against the prior active clip and becomes active for subsequent paths. The clip stack remains saved/restored by `q`/`Q`.
- The reported failures are addressed in source/tests, but the complete 9-failure report must be rerun; no local full-suite execution is claimed.


## 82. Follow-up fixes from the expanded regression report

- `Document.ReadAt` now returns `(0, nil)` for a zero-length buffer after validating the offset and document lifecycle, without delegating to the underlying reader. This matches the `io.ReaderAt` zero-length contract at EOF.
- Refactored path trace snapshots so the first clip is included in its own baseline snapshot, subsequent clip paths are captured against the prior active intersection, and the new clip is appended only after the current path record is emitted.
- Improved the nested clip test's failure diagnostics to identify whether the initial clip snapshot or nested clip snapshot lost the outer clip.
- Confirmed the multi-stream page-content regression test uses an aggregate 256-byte budget. The 64-byte single-stream decode remains a separate test and is intentionally not reused for the full two-stream page.
- The latest CI run is queued; no full-suite success is claimed until the runner executes.


## 83. Correct malformed-stream and xref-stream regression fixtures

- Corrected the XRef stream test's first 7-byte record for `/W [1 4 2]`: type 0, next-free-object field 0, generation 65535. The previous byte sequence shifted the final byte of the first record into the next field, so the test was testing a malformed fixture rather than a parser defect.
- Corrected the stream-boundary negative fixture. A stream with declared `/Length 3`, payload `abc`, and the required EOL before `endstream` is valid PDF syntax; the old test incorrectly expected rejection. The replacement fixture uses a non-EOL byte immediately after the declared payload, which must be rejected.
- Re-verified that `Document.ReadAt` on the current main branch already returns `(0, nil)` for an empty buffer at EOF after validating document state and offset. The reported EOF result therefore came from a test run against a revision without that fix; verify the tested commit SHA against the current branch before attributing it to current source.


## 84. Progressive object reads may extend beyond declared EOF

- Removed the file-size clamp from the resolver's progressive ReaderAt window. Window sizes now follow the configured sequence (for example 4 KiB, 8 KiB, 16 KiB) while remaining bounded by `MaxObjectBytes`.
- A ReaderAt request may extend beyond the declared source EOF. A conforming ReaderAt returns the available bytes and `io.EOF`; the resolver first attempts to parse those returned bytes, allowing a complete final object to succeed without an unnecessary short-window retry.
- If parsing still needs bytes and the read ended at EOF, resolution fails with the parser error. The maximum object read budget remains enforced.
- Confirmed current main contains the corrected malformed-stream fixture (`abcX` after the declared payload) and the correctly aligned 7-byte XRef records. Reports still showing the old fixtures are from a revision preceding commits `d8d25c9` and `784a60a`.


## 85. Reference traversal fixtures preserve PDF token boundaries

- Updated the shared reference-resolver test fixture builder to insert a line break between independently-authored indirect objects when concatenating them into one ReaderAt source.
- Without a delimiter, the final `endobj` keyword of one fixture and the next object's number can merge into a single lexer keyword (for example, `endobj2`), causing object parsing to fail before cycle/depth/object-budget traversal is exercised.
- The fixture now represents a valid concatenated PDF object sequence, so cycle and traversal-budget tests validate the reference resolver rather than malformed lexical input.
- Reconfirmed that the current main progressive object reader requests its configured doubling windows without clamping them to the remaining file length. A report showing a final request of 12305 bytes is therefore not from this implementation revision.


## 86. Parser composite-array regression assertion

- Corrected `TestParsePrimitiveAndCompositeObjects` to compare the parsed `Kids` value against the public internal syntax type `Array`, rather than the distinct unnamed slice type `[]Object`.
- The parser already returned the expected two `Reference` values; `reflect.DeepEqual` correctly treated `syntax.Array` and `[]syntax.Object` as different types. This was a test expectation defect, not a reference-tokenization or object-decoding defect.
- No production parser behavior or public API was changed. Full test execution is still required to verify the branch after the correction.


## 87. Make indirect-reference parser regression diagnostics explicit

- Replaced the aggregate `reflect.DeepEqual` assertion for the page-tree `Kids` array with explicit length, dynamic-type, object-number, and generation checks.
- This makes a mismatch identify the exact array index and field instead of printing only the actual array. It also avoids treating an opaque aggregate comparison as evidence that the parser's reference values are wrong.
- The expected values and parser behavior remain unchanged. The targeted test and full suite must still be run in CI; no pass is claimed until the run completes.


## 88. Isolate expanded stream data from the object cache

- `ReferenceResolver` now copies `Stream.Data` when returning an expanded object graph, matching the copy semantics already used for Name and String byte slices and for Array/Dictionary containers.
- Added a regression test that resolves a stream, mutates the returned bytes, and verifies the cached `ObjectResolver` stream remains unchanged.
- Clarified that streams parsed directly may alias their source buffer, while streams returned by `ReferenceResolver` own independent data bytes.
- This protects cache integrity without changing the raw-stream parsing or zero-copy object-cache path. Full test execution remains required for the new commit.


## 89. Bound aggregate byte copies during reference expansion

- Added `ReferenceResolverOptions.MaxCopiedBytes`, defaulting to 64 MiB per `ResolveObject` call.
- The resolver accounts for bytes copied from Stream, Name, and String values and rejects expansion before a copy would exceed the aggregate budget.
- Added a regression test where individually valid referenced objects exceed the combined copy budget.
- This complements per-object read limits and reference-count/depth limits: a graph with many repeated references can no longer trigger unbounded aggregate duplication merely because each individual object is within its own limit.
- Callers processing intentionally larger graphs can raise the budget explicitly. The full suite must be run against the resulting commit before considering this change verified.


## 90. Bound total nodes visited during reference expansion

- Added `ReferenceResolverOptions.MaxNodes`, defaulting to 1,000,000 visited PDF objects per `ResolveObject` call.
- Count every visited value, including arrays, dictionaries, references, and primitive values. This complements `MaxObjects` (reference count), `MaxDepth` (nesting), and `MaxCopiedBytes` (aggregate copied payload bytes).
- Added a regression test proving a container with many primitive children is rejected when its total node count exceeds the configured budget.
- This prevents object graphs with relatively little copied byte payload but very high structural complexity from consuming unbounded traversal work and allocation.
- Full `go test ./... -json -timeout=300s` validation remains required for the resulting commits.


## 91. Add cancellation support to reference expansion

- Added `ReferenceResolver.ResolveObjectContext(ctx, obj)` and retained `ResolveObject(obj)` as a backward-compatible wrapper using `context.Background()`.
- Check cancellation before traversal, at every object-graph visit, and immediately after each indirect-object lookup. Cancellation is propagated unchanged so callers can use `errors.Is(err, context.Canceled)` and `errors.Is(err, context.DeadlineExceeded)`.
- Explicitly document the boundary: a synchronous `ReaderAt` implementation or parser call already in progress cannot be interrupted by this API; cancellation is observed immediately after it returns.
- Added regression coverage for pre-canceled contexts, nil contexts, and ensuring a pre-canceled request does not populate the object cache.
- Full suite validation is required for the resulting commit.


## 92. Add cancellation support to object resolution and bounded reads

- Added `ObjectResolver.ResolveContext(ctx, ref)`; existing `Resolve(ref)` remains a backward-compatible wrapper using `context.Background()`.
- A caller waiting for an in-flight resolution can now leave promptly when its own context is canceled, without waiting for the leader's I/O.
- The resolving caller checks cancellation before and after each synchronous `ReaderAt` call and between bounded read/parse attempts. Canceled work is not inserted into the shared object cache.
- Stream-length indirect lookups inherit the same context. Compressed-object resolution propagates it when loading the containing object stream.
- A synchronous `ReaderAt` call or parser operation already in progress cannot be forcibly interrupted; cancellation is observed at the next boundary.
- Added deterministic tests for canceling an in-flight waiter, canceling the leader during a blocked read, ensuring canceled results are not cached, and successfully retrying after cancellation.
- Validate with the full test suite and race detector.


## 93. Enforce cancellation at object-cache boundaries

- Recheck the request context after acquiring the resolver mutex and before returning a cache hit. A request canceled while waiting for the lock must not report a successful cached lookup.
- Recheck cancellation while holding the cache mutex immediately before publishing a newly resolved object. This closes the gap between the post-I/O cancellation check and cache insertion.
- Preserve already-cached entries when a canceled lookup is rejected; cancellation affects the request, not shared valid cache contents.
- Added a regression test for canceled lookups against an existing cache entry.
- Run the full suite and race detector to validate the resolver's concurrent cache behavior.


## 94. Bound concurrent source reads

- Added `ResolverOptions.MaxConcurrentReads`, defaulting to 64 simultaneous `ReaderAt` calls.
- Route normal indirect-object reads and indirect stream-length reads through a context-aware read-slot limiter.
- Requests waiting for a slot can return promptly when their context is canceled; acquired slots are released after each synchronous read.
- Keep independent object parsing concurrent while preventing unbounded overlapping source reads and their associated temporary read buffers.
- Added a regression test proving a configured limit of one serializes source reads across independent object resolutions.
- Run the full suite and race detector, including custom concurrent `ReaderAt` implementations.


## 95. Cap resolver source-read semaphore allocation

- Keep `MaxConcurrentReads` defaulting to 64 and enforce a hard maximum of 1,024 during `NewObjectResolver` construction.
- Reject excessive values with a configuration error before allocating the channel-backed read semaphore. This prevents a malformed or accidental option from triggering an oversized allocation before any PDF is parsed.
- Add regression tests for the hard-limit rejection and the default semaphore capacity.
- The limit applies to simultaneous source `ReaderAt` calls; it does not serialize parsing after a read completes.
- Run `go test ./... -json -timeout=300s`, `go test -race ./...`, and `go vet ./...` before treating this batch as validated.


## 96. Bound aggregate concurrent source-read buffer allocation

- Add ResolverOptions.MaxConcurrentReadBytes, default 64 MiB, with a hard configuration ceiling of 1 GiB.
- Reserve requested read-window bytes before allocating each ReaderAt buffer; waiters observe context cancellation and reservations are released after the synchronous read.
- Keep the existing concurrent-read count limit as a separate guard against excessive in-flight calls.
- Reject an initial read window larger than the aggregate budget at construction and reject later progressive windows that cannot fit the configured budget.
- Add regression tests for invalid configuration, cancellation while waiting for budget, correct reservation release, and oversized individual windows.
- The budget covers active source-I/O buffers, not parsed objects or caller-retained values; those remain subject to object and cache budgets.
- Run the full test suite, race detector, and vet before treating this batch as validated.


## 97. Keep source-read memory reservations through parsing

- Extend the source-read budget lease across the parser operation; do not release it immediately after ReaderAt returns.
- Copy parsed Stream.Data into an exact-length owned slice before releasing the read-window lease, preventing a small cached stream from pinning the entire progressive buffer.
- Ensure every success, parse-error, read-error, and cancellation path releases its lease exactly once.
- Add regression coverage proving the budget is zero after a completed stream-object resolution.
- Make nested indirect /Length reads fail fast when their additional window cannot fit alongside the parent lease, avoiding self-deadlock.
- Audit Stream.Data ownership: parsed stream payloads may alias the read window, so the cache's retained-byte estimate must not be mistaken for the temporary read-window budget.
- Run the full suite and race detector before treating this batch as validated.


## 98. Bound live resolver parse windows with read-slot leases

- Keep each MaxConcurrentReads slot reserved until the corresponding read window has been parsed and any retained Stream.Data has been detached.
- Make slot and byte-budget lease release idempotent so all error and cancellation paths can safely release once.
- Use non-blocking acquisition for nested indirect /Length reads across both the slot semaphore and byte budget, preventing parent-child self-deadlocks at a concurrency limit of one.
- Add regression tests proving the slot remains occupied through parsing, nested reads fail promptly when no slot is available, and repeated release does not corrupt accounting.
- Re-run the full suite and race detector.


## 99. Bound aggregate decoded object-stream memory

- Add ResolverOptions.MaxConcurrentDecodedObjectStreamBytes with a 64 MiB default and 1 GiB hard ceiling.
- Reserve the configured per-object-stream decoded-byte ceiling before /ObjStm decompression, because compressed input size cannot safely predict decoded allocation.
- Require the aggregate budget to be at least the per-stream decode limit; waiters honor context cancellation and release reservations on success and failure.
- Add tests for incompatible configuration, cancellation while waiting, and prevention of concurrent overcommit.
- Document that the budget covers decoded payload buffers, not all header/member bookkeeping allocations.
- Run the full test suite and race detector.


## 100. Coalesce concurrent object-stream decompression

- Key in-flight decoded payloads by the containing object-stream reference.
- Concurrent compressed-member resolutions share one decompression result and one aggregate memory reservation.
- Use reference-counted leases; release decoded bytes and budget only after the final member parse exits.
- Ensure cancellation and decompression errors wake all waiters and release reservations.
- Add tests proving decoded payload identity is shared and budget remains reserved until the final release.
- Run full tests and race detector.


## 101. Keep implicit decoded-stream aggregate budget compatible

- When MaxConcurrentDecodedObjectStreamBytes is omitted, default it to the larger of 64 MiB and MaxDecodedObjectStreamBytes.
- Preserve constructor rejection when callers explicitly configure an aggregate budget below the per-stream ceiling.
- Add regression tests for a 512 MiB per-stream limit with omitted aggregate setting and for explicit incompatible configuration.


## 102. Align OpenPDF object-stream budgets

- Pass the normalized document MaxDecodedBytes limit as both the per-stream decoded object-stream ceiling and aggregate concurrent decoded object-stream budget.
- Add an OpenPDF regression test to ensure the public document-opening path constructs its resolver with default limits.
- Preserve strict validation for callers that explicitly configure incompatible low-level resolver budgets.

## 103. Cap object-stream decode backing capacity

- Replace io.ReadAll over a LimitedReader for Flate /ObjStm payloads with bounded chunk accumulation.
- Grow the retained decoded slice geometrically, but never beyond MaxDecodedObjectStreamBytes.
- Reject the first decoded chunk that would exceed the configured byte ceiling and preserve empty payload behavior.
- Add tests for successful bounded growth, backing capacity, exact empty output, and budget overflow.
- The capacity guarantee applies to the retained decoded payload slice; zlib internal state and member-header bookkeeping remain separate allocations.
- Run the full test suite, race detector, and vet before treating the change as validated.

## 104. Bound object-stream member-header bookkeeping

- Reject `/N` values that cannot fit the minimum token/separator footprint inside `/First` before allocating member metadata.
- Scan header pairs incrementally and retain only the requested member number/offset and its successor offset; remove full-size number and offset arrays.
- Preserve duplicate object-number detection, strict offset ordering, bounds checks, and exact `/N` pair/trailing-token validation.
- Add regression tests for impossible large `/N` with a tiny `/First` and for extraction of a non-first member through the incremental scan.
- The duplicate-detection set remains proportional to the number of valid header entries actually scanned; `/N` and decoded-byte limits remain independent guards.
- Run the complete test suite and race detector before marking this batch validated.

## 105. Propagate cancellation through object-stream decompression

- Add context-aware object-stream decode and bounded-reader helpers while preserving existing context-free internal entry points.
- Check cancellation before decoding and before/after each bounded output read.
- Use the resolver request context for shared object-stream decode work so canceled owners exit through the existing reservation/refcount cleanup path.
- Add deterministic tests for cancellation during a bounded read and for a context canceled before decode starts.
- Document that synchronous ReaderAt/Reader calls already in progress cannot be forcibly interrupted; cancellation is observed when they return.

## 106. Account for retained backing allocations in the object cache

- Change cache size estimation for byte-backed PDF names and strings, arrays, and stream payloads to include slice capacity rather than logical length.
- Add regression tests where short values retain deliberately oversized backing arrays, including rejection of an entry whose retained capacity exceeds the entire cache budget.
- Keep cache accounting explicitly documented as an estimate: Go map bucket and runtime object overhead cannot be measured exactly through the current object model.
- Recheck LRU byte-budget behavior with the revised larger estimates and run the complete suite/race detector in CI.

## 107. Count hidden references in cached array backing storage

- Extend recursive Array cache estimation across the full slice capacity, because elements beyond the current length can remain reachable in the backing array after reslicing.
- Add a regression test with a large Name value stored beyond the shortened Array length.
- Keep the accounting conservative and document that it estimates retained allocations rather than exact runtime heap usage.
- Continue auditing temporary parse buffers and stream payload copies against aggregate memory budgets.


## 108. Verify detached Stream payload ownership and peak-memory boundaries

- Add a resolver regression test proving returned Stream.Data has exact payload capacity and remains unchanged after the source buffer is mutated.
- Keep the read-window lease active through parsing and Stream.Data detachment; release it only after the resolver no longer retains the temporary window.
- Document that the source-read window budget and retained-object/cache budget are separate accounting domains; the owned payload and parse window briefly coexist during detachment.
- Do not describe these independent budgets as a strict process-wide heap ceiling. A future document/global operation budget must account for their combined peak plus parser/runtime overhead.
- Preserve the distinction between detached raw Stream storage and future chunked Stream consumption; this batch does not claim zero-copy or bounded-memory streaming for an individual large Stream.


## 109. Verify compressed object member ownership

- Add a regression test proving Name and String byte values parsed from a shared decoded /ObjStm payload are copied into independent storage.
- Mutate the decoded source payload after member parsing and verify returned values remain unchanged.
- Document the separation between the shared decoded-payload reservation and the independently retained parsed member/cache allocations.
- Keep the decoded payload reservation alive until the last concurrent member parser releases its shared reference.
- Run the full test suite, race detector, and vet before marking the ownership and concurrency behavior validated.


## 110. Honor partial data returned by ReaderAt

- Follow the io.ReaderAt contract by parsing the bytes actually returned before deciding whether a non-EOF read error makes the request unusable.
- Accept an indirect object or indirect stream-length scalar when its complete syntax is present in the returned byte count, even if the requested read window extends beyond available data and ReaderAt reports another error.
- If parsing is incomplete, preserve and return the non-EOF source error instead of retrying with a larger window that cannot repair the failed read.
- Keep cancellation checks, read-budget lease release, object identity validation, and progressive reads unchanged.
- Add regression coverage for ordinary objects and streams whose indirect /Length object are complete in partial ReaderAt results.
- Validate with the full test suite, race detector, and vet.


## 111. Enforce the document concurrent-task budget

- Make Budget own a bounded task-slot semaphore sized from normalized Limits.MaxConcurrentTasks.
- Add context-aware AcquireTask with an idempotent release function and active-task diagnostics.
- Ensure canceled waiters do not consume or leak slots, including cancellation racing with an available slot.
- Add tests for the concurrency ceiling, waiting and release, cancellation, nil contexts, and repeated release.
- Document this as admission control for document-scoped work; it does not itself estimate or reserve task memory.


## 112. Add scoped resource-budget leases

- Add Budget.ReserveLease for temporary or retained resources whose accounting lifetime is tied to an operation.
- Return an idempotent release function so duplicate cleanup paths cannot release another operation's reservation.
- Preserve Reserve/Release for cumulative counters and existing callers.
- Cover independent concurrent leases, repeated release, invalid resource names, negative amounts, and limit rejection.
- Document that lease accounting coordinates participating modules but does not measure Go runtime overhead or automatically govern allocations.


## 113. Share document resource budgets with resolver allocations

- Add a document-wide MaxReadBytes limit for simultaneous random-access read windows.
- Allow ObjectResolver to acquire parent-budget leases for source read windows and decoded object-stream payloads while retaining its local admission limits.
- Wire OpenPDF resolver allocations into the owning Document Budget; keep temporary read bytes and decoded payload bytes as distinct resource classes.
- Hold shared decoded-payload leases until the final concurrent consumer releases the single-flight payload.
- Cover parent-budget rejection, read-window cleanup, shared decoded-payload lifetime, and document-level enforcement.


## 114. Account resolver cache entries in the document budget

- Add a parent-budget reservation callback for retained parsed-object cache entries.
- Skip optional cache admission when the parent cache budget rejects an entry; object resolution itself must remain successful.
- Release the exact cache lease on LRU eviction and release all remaining leases when the resolver/document closes.
- Keep resolver-local count/byte cache bounds as an additional limit.
- Cover eviction, parent-budget rejection, idempotent resolver close, and Document.Close cleanup.


## 115. Account page-content filter-chain intermediate buffers

- Add a budget-aware content decoder that reserves document-wide decoded-byte leases for each filter output while it remains an intermediate in a multi-filter chain.
- Keep the prior stage's lease alive while the next stage is produced, then release it as soon as the previous buffer is no longer retained.
- Account for the simultaneous compressed-filter output and PNG/TIFF Predictor output buffers; reserve predictor output capacity before allocating the predictor result.
- Release all acquired leases on unsupported filters, malformed input, budget rejection, predictor failure, and successful return.
- Wire OpenPDF page-content decoding to the owning Document Budget so concurrent page decodes share the same decoded-byte ceiling.
- Preserve ErrResourceLimit classification when the parent budget rejects an intermediate buffer.
- Keep the returned final []byte caller-owned and bounded by the API's MaxDecodedBytes argument; transient leases cover decoder-owned pipeline buffers only and do not claim to account for caller-retained output after return.
- Add tests for multi-filter overlap, Predictor overlap, parent-budget rejection, and cleanup after failure.
- Validate with the full test suite, race detector, and vet.


## 116. Reserve content decode capacity before allocation

- Move document-wide decoded-byte reservations ahead of filter output allocation, rather than accounting only after a []byte has already been produced.
- Grow Flate output incrementally, reserving each new backing array before allocation while the previous array remains leased during copying; ASCII filters reserve bounded capacities derived from encoded input.
- Keep the previous stage's lease while the next stage is allocated and decoded, then release it only after replacement succeeds.
- Continue reserving Predictor output before allocation and release the reservation on all failure paths.
- Add regression coverage proving parent-budget rejection occurs before Flate decoding begins.
- Review the conservative reservation tradeoff against concurrent small-page workloads and keep per-call output limits distinct from document-wide transient capacity.


## 117. Enforce document concurrency limits for page-content decoding

- Acquire a document-scoped task slot before entering page-content decode operations, using the existing MaxConcurrentTasks budget.
- Release the slot on every return path and ensure cancellation while waiting does not consume or leak a slot.
- Preserve the existing synchronous API as a compatibility wrapper and add Context variants for callers that need cancellation while waiting for admission.
- Acquire the slot before the Document read lock so queued tasks do not prevent Document.Close from obtaining exclusive lifecycle access.
- Document that cancellation is admission-time only: once a synchronous decode has acquired its slot and started, the operation runs to completion.
- Add tests for pre-canceled contexts, timed-out waiters, legacy API compatibility, and slot accounting after completion.


## 118. Preserve page-tree resource-limit classification

- Classify page-tree depth, node-count, and page-count exhaustion as ErrResourceLimit.
- Preserve resource-limit errors through nested /Kids traversal and the OpenPDF boundary instead of reclassifying them as malformed PDF input.
- Keep genuine page-tree structural errors classified as ErrMalformedPDF.
- Add a nested-page-tree regression fixture proving the configured recursion ceiling is surfaced as ErrResourceLimit.


## 119. Validate page-tree parent links and declared counts

- In strict mode, require each non-root page-tree node to be an indirect child reference with a /Parent reference matching the containing /Kids node.
- Reject /Parent on the root page-tree node.
- Validate that each /Pages node has a non-negative integer /Count matching its actual descendant leaf-page count.
- Preserve tolerant traversal in compatibility and repair modes while retaining all resource limits.
- Add regression tests for missing and incorrect parents and missing or incorrect counts.


## 120. Preserve parser resource-limit classification through OpenPDF

- Introduce a stable syntax-layer resource-limit sentinel for parser budgets.
- Wrap nesting, object-count, array, dictionary, and stream-byte budget errors with the sentinel.
- Map the sentinel to the public PDF `ErrResourceLimit` code at OpenPDF stage boundaries.
- Add syntax parser classification tests and retain the page-tree depth regression test.


## 121. Preserve object-stream resource-limit classification

- Report `/ObjStm` member-count and decoded-byte budget exhaustion with the syntax-layer `ErrResourceLimit` sentinel.
- Preserve the sentinel through bounded object-stream decompression and compressed-member parsing.
- Keep malformed `/N`, `/First`, member offsets, and unsupported filters classified as syntax errors rather than resource exhaustion.
- Add regression tests for member-count and decoded-byte budget exhaustion.


## 122. Preserve cross-reference resource-limit classification

- Classify classic xref table entry ceilings and xref-stream entry/decode ceilings with `syntax.ErrResourceLimit`.
- Classify aggregate entries across `/Prev` revisions and maximum revision-chain depth as resource exhaustion.
- Preserve the sentinel through `ParseXRefAt`, hybrid xref parsing, and `ParseXRefChain` wrappers.
- Add regression tests for classic tables, xref streams, aggregate revision entries, and revision-count ceilings.
- Keep malformed xref offsets, cycles, record syntax, and unsupported filters distinct from resource limits.


## 123. Complete page geometry metadata

- Preserve inherited MediaBox, CropBox, and Rotate behavior and expose a stable page display-size calculation.
- Clip effective CropBox to MediaBox; reject an empty intersection.
- Parse page-local /UserUnit (not inheritable), defaulting to 1 and enforcing finite values greater than 0 and no greater than 75000.
- Compute display dimensions in points using CropBox, UserUnit, and 90/270-degree rotation swapping.
- Add tests for CropBox intersection, UserUnit validation/defaults, page-dictionary integration, and rotated display dimensions.


## 124. Add page-to-display and page-to-device transforms

- Expose a PDF-user-space to top-left-origin display-point affine matrix.
- Correctly map all four normalized page rotations, CropBox offsets, and UserUnit scaling.
- Expose the inverse display-to-user transform where invertible.
- Compose a DPI-aware device-pixel matrix using 72 points per inch and reject invalid DPI values.
- Add corner mapping, inverse round-trip, and device-scale regression tests.


## 125. Harden affine matrix inversion

- Reject non-finite matrix inputs and non-finite inverse outputs.
- Evaluate singularity using a determinant normalized by the largest absolute linear coefficient, avoiding false rejection of uniformly small but well-conditioned transforms.
- Retain a relative conditioning threshold and reject inverse or translated-offset overflow.
- Add tests for uniformly small/large transforms, singular and ill-conditioned matrices, NaN/Inf coefficients, and overflow.
- Document that the check is a conservative floating-point validity guard, not arbitrary-precision arithmetic.


## 126. Validate page geometry and device transforms

- Add an explicit PageInfo validation boundary for finite and non-degenerate page boxes, CropBox containment, rotation, and the PDF UserUnit range.
- Reject scaled page dimensions and DPI-composed device matrices that overflow floating-point values.
- Preserve the existing DisplaySize signature; document validation requirements for caller-constructed PageInfo values.
- Add invalid geometry and transform-overflow regression tests.


## 127. Close checked page-coordinate transform boundaries

- Add a checked user-to-display transform API that validates caller-constructed page metadata and every resulting affine coefficient.
- Make the inverse display-to-user API reject invalid geometry instead of attempting to invert an unchecked matrix.
- Route DPI/device composition through the checked transform.
- Require normalized page rotations (0, 90, 180, 270) at the public validation boundary.
- Keep the legacy no-error transform method for source compatibility and document the safer alternative.
- Add round-trip and invalid-rotation regression tests.


## 128. Connect page transforms to DisplayList commands

- Preserve path contours, active clipping regions, and command bounds in PDF default user space after applying the content-stream CTM at path construction time.
- Add a page-aware DisplayList builder that attaches the checked CropBox/UserUnit/rotation transform to each command without rewriting its geometry.
- Keep the existing builder source-compatible and identity-transformed.
- Reject non-finite command transforms and add tests that prove geometry and clipping coordinates are not transformed twice.
- Document the backend contract: apply Command.Transform exactly once.

## 129. Preserve inverse-transform API compatibility

- Keep `DisplayToUserMatrix` as the legacy direct inverse operation.
- Provide `DisplayToUserMatrixChecked` for validated untrusted page geometry.
- Cover checked forward/inverse round trips at all four normalized page rotations.


## 130. Harden DisplayList stroke bounds

- Expand path bounds conservatively for stroke width and miter joins.
- Reject overflow or invalid rectangles created by stroke expansion.
- Add regression coverage using finite input coordinates and widths whose combined bounds overflow floating-point range.


## 131. Enforce aggregate DisplayList path and clipping budgets

- Apply one segment limit to the painted path and all active clipping regions rather than resetting the limit for each clip.
- Count implicit fill/clip closure edges as generated geometry.
- Return a resource-limit error when the combined flattened geometry exceeds the configured per-path budget.
- Add regression coverage where each contour fits independently but their aggregate exceeds the limit.


## 132. Bound standalone ClipStack snapshot memory

- Add a configurable aggregate retained-geometry budget to the standalone DisplayList ClipStack without changing the existing NewClipStack signature.
- Charge each contour for its copied points and one contour descriptor so empty/single-point contour collections cannot bypass the limit.
- Preserve budget state across Save/Restore and release discarded snapshot references on Restore to avoid retaining large backing arrays.
- Expose a stable resource-limit sentinel and test aggregate rejection, failed-push atomicity, empty contours, Restore reuse, and Reset reuse.
- Run the full test suite, race detector, and vet; CI results must be checked separately.


## 133. Correct DisplayList resource-limit classification

- Replace invalid `errors.Is` comparisons against the string-backed `ErrorCode` constant with the repository's `IsCode` helper.
- Apply the same correction to regression tests, preventing test code from repeating the compile-time type error.
- Preserve wrapped resource-limit classification for both primary paths and active clipping paths.
- Re-run validation in CI; local execution status must be reported separately.


## 134. Make ErrorCode compatible with errors.Is

- Implement `error` on `ErrorCode` and code matching on contextual `*Error`.
- Add regression coverage for direct, outer, and nested error-code matching with `errors.Is`.
- Retain `IsCode` for exhaustive traversal of joined error trees.
- This also makes older callers/tests that use `errors.Is(err, ErrResourceLimit)` compile and behave correctly.


## 135. Correct ClipStack restore-budget regression scenario

- Correct the geometry-budget test so the saved outer clip plus one inner clip fit the configured budget.
- Verify a third clip is rejected without mutation.
- Restore the saved state and verify the discarded inner clip's geometry budget is reusable.
- Keep the test's accounting explicit: each four-point contour costs five units including its descriptor.


## 136. Add bounded DisplayList spatial queries

- Build an immutable, page-scoped bounding-volume hierarchy over command bounds.
- Bound node allocation with a configurable ceiling and reject invalid/non-finite bounds before building.
- Query intersecting command indices in deterministic original-list order, including edge-touching bounds.
- Keep command geometry and transforms unchanged; document query coordinate space and rebuild requirements after list mutation.
- Add brute-force comparison, empty-list, invalid-input, edge-intersection, and node-budget tests.


## 137. Connect spatial queries to target-space viewports

- Add a viewport query API that accepts the backend-space rectangle and the command-to-target affine transform.
- Invert the transform, map all four viewport corners, and query their conservative command-space AABB.
- Reject singular transforms and invalid/non-finite viewports or transformed corners.
- Document conservative candidate semantics for rotation/shear and require exact backend clipping after candidate selection.
- Add rotation/translation and invalid-transform regression tests.


## 138. Bound spatial query result memory

- Add strict candidate-count limits to command-space and target-space viewport queries.
- Return a stable sentinel and no partial result when a query exceeds its cap.
- Preserve existing unbounded methods for source compatibility.
- Avoid preallocating result capacity equal to an untrusted caller-supplied limit.
- Test exact-limit success, overflow, zero-limit rejection, and transformed-query behavior.


## 139. Add bounded raster tile planning

- Partition a raster target into deterministic, non-overlapping row-major pixel tiles.
- Bound each tile's pixel area independently from the total tile-count ceiling.
- Validate dimensions and calculate tile counts without integer overflow.
- Check the tile-count ceiling before allocating the descriptor slice.
- Keep planning separate from pixel-buffer allocation and worker scheduling.
- Test edge tiles, exact limits, invalid dimensions, and overflow boundaries.


## 140. Add bounded concurrent tile rendering

- Execute tile callbacks through a fixed-size worker pool.
- Compute per-tile buffer sizes with checked integer arithmetic.
- Derive a conservative worker ceiling from the aggregate temporary-buffer budget.
- Bound worker count from the largest tile and aggregate scratch-buffer budget; see follow-up task 141 for fixed per-worker buffer reuse.
- Stop dispatch on caller cancellation or first callback error; propagate the first callback error.
- Test concurrency ceilings, buffer sizing, cancellation, error propagation, and invalid dimensions.


## 141. Reuse fixed per-worker tile buffers

- Allocate one largest-tile scratch buffer per worker after validating the aggregate budget.
- Reuse the worker-owned storage for subsequent tiles and clear each active slice before invoking the callback.
- Restrict each callback slice capacity to its exact length so a smaller edge tile cannot expose the unused scratch tail.
- Make the configured aggregate buffer budget bound actual scheduler-owned backing allocations, independent of garbage-collector timing.
- Document that callbacks must not retain worker-owned buffers.
- Test zeroing between callbacks and exact slice capacity while preserving cancellation and error behavior.


## 142. Select transformed DisplayList commands per raster tile

- Build a bounded immutable target-space BVH using each command's own affine transform.
- Query tile pixel rectangles with strict candidate-count limits and deterministic original DisplayList ordering.
- Reject invalid transformed bounds, invalid tile rectangles, integer overflow, and mismatched DisplayList snapshots.
- Preserve conservative candidate semantics; exact path, stroke, and clip visibility remains a backend responsibility.
- Test independent translations, rotation, edge-touching candidates, invalid transforms, tile bounds, and stale index/list mismatch.


## 143. Rasterize bounded antialiased path fill coverage

- Add a tile-scoped 8-bit coverage-mask primitive using regular N×N supersampling.
- Inverse-map target samples into default user space and evaluate non-zero/even-odd fill rules.
- Intersect all captured active clipping regions for each sample.
- Validate affine invertibility, tile arithmetic, destination length, sample density, and total sample-evaluation budget.
- Prepare polygon contour views once per tile to avoid per-sample temporary allocations.
- Keep stroke, color, alpha compositing, blend modes, and image sampling outside this primitive.
- Test transformed geometry, active clips, even-odd holes, exact coverage, and resource-limit failures.


## 144. Composite bounded path-fill masks into RGBA tiles

- Add a solid-color RGBA compositor that consumes the coverage mask from task 143.
- Use explicitly documented straight-alpha channel semantics and Porter-Duff source-over compositing.
- Validate exact destination sizing with overflow-safe arithmetic before modifying pixels.
- Preserve zero-coverage and zero-source-alpha destination pixels exactly.
- Keep color-space conversion, blend modes, overprint, soft masks, and image sampling outside this primitive.
- Test opaque and fractional coverage, translucent destinations, no-op pixels, and invalid buffer lengths.


## 145. Connect path fill rasterization to RGBA tile output

- Add a caller-buffer-based API that runs bounded fill-mask rasterization followed by RGBA source-over compositing.
- Validate tile pixel arithmetic and exact mask/RGBA buffer lengths before modifying either buffer.
- Preserve the RGBA destination when fill rasterization fails.
- Avoid allocating a second full-tile scratch buffer; callers own and budget mask storage.
- Test successful pixel output, invalid buffers, and failure atomicity.


## 146. Add bounded solid path-stroke rasterization

- Rasterize flattened stroked paths into 8-bit coverage masks using inverse affine mapping and bounded supersampling.
- Support Butt, Round, and ProjectingSquare caps; Miter, Round, and Bevel joins; miter limits; and active clipping intersections.
- Account for segment, join, and clip predicate work in the sample budget.
- Rasterize bounded dashed on-runs with phase, cap, join, and closed-seam handling; reject unsupported hairline semantics explicitly.
- Test caps, joins, clipping, invalid geometry, transform/buffer validation, and adversarial path-work budgets.


## 147. Connect solid stroke rasterization to RGBA tile output

- Add a caller-buffer-based stroke-mask plus RGBA source-over convenience API.
- Validate tile pixel arithmetic and exact mask/RGBA buffer lengths before rendering.
- Preserve the destination if stroke rasterization fails.
- Test visible stroke pixels and failure atomicity.


## 148. Reject overflowing derived stroke geometry

- Validate every segment delta and computed length after subtracting finite endpoint coordinates; reject overflow before normalization can produce NaN directions.
- Compute the conservative maximum cap/join expansion and validate expanded coordinates for every source point before mutating the caller's coverage mask.
- Preserve the existing bounded sample-work accounting and explicit rejection of dashed strokes.
- Add regression tests for finite endpoints with overflowing deltas and extreme miter expansion, including destination-buffer atomicity.
- Validate with the full Go test suite, race detector, and vet; report CI separately from local execution.


## 149. Correct stroke coverage fixtures and preserve boundary antialiasing

- Move the shared solid-stroke fixture centerline to the center of the asserted pixel so full-coverage assertions test the intended geometry.
- Retain a separate pixel-boundary regression asserting 50% coverage on both adjacent rows with 2x2 supersampling.
- Strengthen the miter-expansion overflow fixture so the finite expansion is large enough to overflow when added to a maximum finite coordinate.
- Preserve the production rasterizer's supersampling and alpha-compositing behavior.


## 150. Separate full-coverage and antialiased-edge stroke assertions

- Give the solid-mask and RGBA compositing fixtures a two-unit stroke so both rows of the 2x2 sample grid are strictly inside the stroke.
- Keep the one-unit, pixel-boundary fixture as the explicit 50% coverage regression.
- This isolates paint compositing and full-coverage behavior from antialiasing edge behavior without changing production rasterization.
- Verify the full suite after the fixture correction; do not infer success from source inspection.


## 151. Restrict round stroke joins to the outer sector

- Replace full-disk round-join coverage with the circular sector between the adjacent segments' outer offset normals.
- Preserve segment-body coverage on the inner side of a turn.
- Add a focused geometric regression proving the outer sector is included and the opposite, non-stroke sector is excluded.
- Keep miter and bevel join handling unchanged.


## 152. Cover round-join orientation in both turn directions

- Exercise outer-sector selection for both clockwise and counterclockwise turns.
- Assert the opposite quadrant remains outside the stroke in both orientations.
- Keep the round-join predicate independent of the rasterizer's pixel sampling so orientation errors are localized.


## 153. Preserve representable near-collinear stroke joins

- Avoid treating every turn below an arbitrary absolute cross-product threshold as exactly collinear.
- Retain joins for representable small nonzero turn angles; let geometric construction and the configured miter limit determine the resulting wedge.
- Add a focused regression for a near-collinear round join whose outer sector remains representable.


## 154. Treat closed two-point stroke contours as closed

- Preserve the closed flag for contours with two distinct points instead of silently treating them as open.
- Ensure closed two-point contours do not acquire endpoint caps for Butt, Round, or ProjectingSquare cap settings.
- Add raster-level regression coverage for all cap styles.


## 155. Verify closed-contour seam joins

- Add a raster-level regression for the join at the first vertex of a closed contour.
- Choose a sample in the outer round-join sector that neither adjacent segment body covers, proving the closing seam is included.
- Preserve open-contour cap behavior and existing closed-contour indexing.


## 156. Bound aggregate stroke-raster geometry memory

- Add an independent aggregate geometry-element budget for stroke path contours, active clip descriptors, clip contours, and their points.
- Charge empty contour descriptors so descriptor-heavy inputs cannot bypass the budget.
- Validate the complete aggregate before copying geometry or clearing the destination mask.
- Keep geometry-memory accounting independent from per-sample predicate-work accounting.
- Add regression tests for aggregate path/clip overflow, empty-contour floods, destination atomicity, and caller-raised limits.


## 157. Fix closed two-point stroke contour reversal

- Avoid emitting a duplicate reverse segment for a closed contour with exactly two distinct points.
- Treat the degenerate closed contour as one undirected stroked edge with no endpoint caps and no artificial 180-degree joins.
- Preserve cap-style independence for Butt, Round, and ProjectingSquare.
- Keep the raster-level regression that exercises all three cap styles and verify the complete test suite.


## 158. Bound closed-contour join iteration by generated segments

- Iterate closed joins by the actual generated segment count rather than raw point count.
- Ensure a closed two-point contour (represented by one undirected segment) has no synthetic joins and cannot index beyond the segment slice.
- Preserve seam joins for ordinary closed contours with three or more points.
- Keep regression coverage for the two-point cap-free contour and the multi-segment closed seam join.


## 159. Avoid eager open-join indexing on closed contours

- Select the closed-contour vertex before any open-contour `points[ji+1]` access.
- Prevent the final closed seam join from evaluating an out-of-range open-path vertex expression.
- Retain explicit seam-join and degenerate closed-contour regression tests.


## 160. Validate stroke join topology before indexing

- Centralize open and closed join geometry selection in a bounds-checked helper.
- Ensure closed joins use matching point/segment counts and never evaluate open-contour indices.
- Reject inconsistent derived geometry with an error rather than allowing a runtime panic.
- Keep closed seam and two-point contour regressions.


## 161. Separate closed and open stroke join traversal

- Use independent traversal branches for cyclic closed joins and interior open joins.
- Bound closed joins by the generated segment slice and skip the one-segment degenerate contour.
- Bound open joins before reading the interior vertex and successor segment.
- Add direct invalid-index tests for the join geometry helper.


## 162. Add Windows to the blocking validation matrix

- Run the existing Go 1.23 test and vet job on both Ubuntu and Windows.
- Keep the same workspace preflight, formatting, test, and vet steps across operating systems.
- Update the README to describe the actual CI coverage rather than implying unconfigured platform support.


## 163. Implement PDF stroke dash segmentation

- Validate even-length finite non-negative dash arrays, positive aggregate length, and finite phase.
- Normalize positive and negative phase modulo the pattern period, skipping zero-length entries safely.
- Split subpaths into on-runs while preserving continuity across vertices and merging runs across closed seams.
- Route dash-run endpoints through the configured line-cap behavior and retain joins at original vertices.
- Add focused tests for phase, zero entries, closed seams, and invalid patterns.
- The bounded segmentation helper is integrated into the public stroke mask and RGBA rasterization paths; zero-width hairlines remain unsupported.


## 164. Bound derived dash geometry and floating-point progress

- Charge generated dash points, run descriptors, and closed-seam merge copies against the stroke geometry budget.
- Reject dash intervals that cannot advance either path distance or representable coordinates.
- Verify dense patterns fail deterministically before unbounded allocation or iteration.


## 165. Integrate bounded dash segmentation into stroke rasterization

- Validate dash array parity, finite non-negative entries, positive finite period, and finite phase.
- Feed bounded on-runs into the existing stroke geometry pipeline so dash gaps remain transparent and dash endpoints use configured line caps.
- Preserve original vertices within runs for configured joins and merge closed-seam runs.
- Charge generated dash geometry against the aggregate stroke geometry budget.
- Verify both mask and RGBA tile output, invalid patterns, and dense-pattern resource rejection.

## 166. Verify dash continuity at polyline vertices and closed seams

- Assert that an on-run crossing an original polyline vertex retains that vertex so configured joins are constructed instead of replaced by artificial caps.
- Assert that a closed contour whose dash is on at both sides of its seam produces one merged open run with the expected traversal order.
- Assert that other dash runs remain open and retain cap semantics rather than being incorrectly marked as closed.
- Keep seam and vertex behavior covered at the segmentation boundary independently of pixel sampling.

## 167. Lock down dash phase boundary semantics

- Cover phase offsets at the start, inside on/off intervals, exact pattern boundaries, and positive/negative whole-period equivalents.
- Assert the generated on-interval endpoints, not merely that output is non-empty.
- Verify each independent subpath restarts from the declared dash phase rather than inheriting the previous contour's accumulated distance.

## 168. Correct closed-seam dash phase regression expectation

- Correct the seam test's expected first point to match the phase-consistent traversal around the full closed contour.
- Preserve the algorithm and the independently verified seam merge ordering; this is a test expectation correction, not a rasterization behavior change.

## 169. Verify dash lengths in user space under affine transforms

- Compare dashed raster output with explicit user-space on-runs under non-uniform scaling and shear transforms.
- Ensure dash interval lengths are not recomputed from transformed device-space segment lengths.
- Keep stroke width and cap geometry subject to the same current transformation matrix as the undashed reference geometry.

## 170. Cover combined affine transforms for dashed strokes

- Extend user-space dash equivalence coverage to a combined rotation, non-uniform scale, shear, and translation matrix.
- Compare rasterized dashed paths against explicit user-space on-runs so dash phase and stroke geometry share the same affine mapping.


## 171. Fuzz bounded stroke dash segmentation

- Add a Go fuzz target for dash phase normalization, zero/positive interval transitions, polyline vertex crossings, and closed-contour seam handling.
- Require successful outputs to contain only finite coordinates and to remain within the configured derived-geometry budget.
- Treat explicit bounded rejection as valid for inputs that cannot be represented safely; retain deterministic seed coverage in ordinary `go test ./...`.
- Run sustained fuzz campaigns separately from the default test suite and preserve any discovered regression as a named test.


## 172. Expand stroke dash fuzz topology coverage

- Generate multiple independent polylines with varied point counts, repeated vertices, open/closed topology, and signed coordinates.
- Exercise phase normalization and dash transitions across arbitrary vertex layouts while keeping pattern entries and geometry budgets bounded.
- Assert returned runs have valid topology, finite coordinates, no adjacent duplicate points, and no redundant repeated seam point for closed runs.
- Keep deterministic seed cases in the standard test suite; run a bounded 10-second fuzz campaign on Linux CI for every push and pull request.


## 173. Stroke dash phase regression coverage

- Verify zero-length path edges do not consume dash distance or shift subsequent on/off intervals.
- Verify dash phase restarts independently for each PDF subpath.
- Keep expected segment endpoints explicit so changes to dash-state transitions cannot silently alter geometry.

## 174. Dashed stroke and active clip integration

- Compare raster coverage from a dashed path with the equivalent explicit on-run contours under the same active clip.
- Assert that dash gaps remain empty and stroke samples outside the clip are rejected.
- Keep clipping after stroke geometry evaluation so dash segmentation and clip intersection remain independently testable.

## 175. Closed-contour dash seam under clipping

- Assert the exact open-run geometry when a closed-contour on-run crosses the closing seam.
- Keep seam topology and active-clip raster rejection as separate assertions so the oracle does not conflate dash segmentation with unrelated endpoint-coverage behavior.
- Verify that clipped raster output rejects samples beyond the active clip boundary.

## 176. Stroke raster traversal-cost accounting

- Include per-sample traversal of normalized path contours, active clip descriptors, and clip contour descriptors in the operation budget.
- Cover degenerate one-point path contours and empty active clips, which still incur loop and predicate-dispatch work.
- Preserve overflow-safe budget accumulation before destination mutation.

## 177. Stroke raster derived-allocation accounting

- Reserve normalized path copies, stroke-segment descriptors, and converted active-clip polygon copies against the geometry budget before allocating them.
- Use conservative upper bounds based on source contour descriptors and points so degenerate clip contours cannot bypass the allocation limit.
- Verify geometry-budget rejection preserves the destination mask for both path-derived and clip-derived allocations.


## 178. Reuse audit: penpilot-source PDF implementation

Reference implementation: [jilieryuyi/penpilot-source/pdf](https://github.com/jilieryuyi/penpilot-source/tree/master/pdf) (Apache-2.0). This audit is additive: it does not change the package layout, dependency direction, public API, or current implementation sequence of go-pdf.

### Reuse policy

- Keep go-pdf as the authoritative implementation and preserve its current layered architecture: public root package, `internal/syntax`, `internal/content`, `geometry`, and `display`.
- Reuse algorithms, tables, fixtures, and behavioral knowledge selectively. Do not import the penpilot `pdf` package or its module: its package is tightly coupled to a much larger application and its dependency graph; this would compromise the pure-Go, bounded, independently testable foundation.
- Do not wholesale transplant legacy parser/reader/writer code. The current go-pdf ReaderAt, explicit limits, immutable syntax objects, bounded decoding, and error contracts remain authoritative.
- Every copied or adapted source file must retain the applicable Apache-2.0 notices and attribution, and the repository must include the Apache-2.0 license text/notice required for redistribution. Before copying, verify file-level copyright notices and preserve provenance in the adapted file header.
- Port one capability at a time behind the existing package boundary. Add focused positive, malformed-input, resource-limit, and regression tests before marking a capability implemented.

### Reuse candidates and integration boundaries

| Existing source area | Reuse value | go-pdf integration boundary |
| --- | --- | --- |
| `CMapParser.go`, `cmap.go`, `UnicodeMap.go`, `UnicodeMapTables.go`, `cid_to_unicode.go` | CMap syntax/lookup behavior, predefined character maps, CID-to-Unicode mapping | Adapt into a future text/font resource layer; do not couple syntax parsing to font semantics. |
| `NameToUnicodeTable.go`, `FontEncodingTables.go`, `Encoding-*.go` | Glyph-name Unicode mapping and standard PDF font encoding vectors | Reuse static data and mapping rules in the future text/font layer, with provenance and table-driven tests. |
| `filter_LZWDecoder.go`, `filter_RunLengthDecoder.go`, `filter_CCITTFaxDecoder.go`, `filter_JBIG2Decoder.go`, `filter_JPXDecoder.go`, `filter_DCTDecoder.go`, `filter_decodeparms.go`, `predictor.go` | Additional stream filters and DecodeParms behavior not yet covered by the current bounded decoder | Port incrementally into `internal/content`; each decoder must enforce output budgets, cancellation where applicable, and bounded intermediate allocations. Preserve existing Flate/ASCIIHex/ASCII85/Predictor implementations unless differential tests prove a defect. |
| `ContentStreamParser.go`, `inline_image.go`, `content_processor.go`, `content_unknown_ops.go` | Inline-image boundary handling, operator semantics, unknown-operator compatibility behavior | Use as a behavioral reference for extending `internal/content`; retain the current syntax lexer/object model and operation budget. |
| `GraphicsState.go`, `content_colors.go`, `extgstate.go`, `mesh_shading.go`, `pattern_shading.go`, `cie_colors.go`, `icc.go` | PDF graphics state, color spaces, patterns, shadings, ICC behavior | Port semantic algorithms into future resource/graphics layers; bridge to the existing geometry and DisplayList rather than replacing them. |
| `Font.go`, `Font_type*.go`, `font_face.go`, `render_font.go`, `render_sfnt.go`, `render_cff.go`, `render_type1.go`, `embed_font_subset.go` | Font program parsing, glyph metrics, font fallback/subsetting and rendering behavior | Future font/text subsystem only; isolate external font dependencies behind internal interfaces and preserve deterministic behavior. |
| `image_decode_mask.go`, `image_samples.go`, `page_images.go`, `filter_*.go` | Image masks, sample unpacking, image decode and filter edge cases | Future image resource layer; decoded buffers must be charged to the shared resource budget. |
| `writer.go`, `writer_incremental.go`, `writer_stream.go`, `document_catalog_write.go`, `document_meta_write.go` | Full rewrite and incremental-update edge cases | Use as a requirements/test oracle when the object mutation and revision model is ready; do not introduce a second object model or bypass current resolver invariants. |
| `reader.go`, `trailer.go`, `PdfBlock.go`, `PdfDictionary.go`, `Xref.go` | Real-world malformed-file compatibility cases and historical parser behavior | Reference and regression-fixture source only where behavior conflicts with the stricter ReaderAt/budgeted syntax implementation. Do not transplant their unbounded or permissive parsing paths. |
| `acroform_*.go`, `annot_*.go`, `signature_*.go`, `structure_*.go`, `optional_content*.go`, `outline_*.go` | Mature feature semantics and compatibility cases for later document services | Defer until the corresponding object/resource APIs exist; reuse tests and rules incrementally, not the monolithic package structure. |

### Current overlap: do not duplicate

- go-pdf already owns the lexer, native object parser, indirect object/stream parser, classic XRef and revision-chain parser, XRef streams, object streams, ReaderAt resolver/cache, bounded Flate/ASCIIHex/ASCII85/RunLength/LZW decoding, Predictor, content operator parser, graphics-state/path semantics, geometry, DisplayList, and path rasterization.
- The source repository's corresponding implementations are useful for differential behavior and regression discovery, but are not replacements for these already-established modules.
- In particular, the source reader's stream scanning and legacy object/trailer parsing are not suitable substitutes for go-pdf's declared-length and bounded ReaderAt design.

### Next reuse work, in the existing sequence

1. LZWDecode and RunLengthDecode are now integrated in the existing content filter chain; retain the source decoders as behavioral references and differential-test edge cases rather than duplicating them.
2. Before text extraction, port the glyph-name and standard encoding tables, then CMap parsing/lookup as separate, testable increments.
3. Use source inline-image and content-processor cases when implementing the next content-stream capability; keep the existing operation representation.
4. Revisit font, image, color/shading, editing, and incremental writer candidates only when their current go-pdf layer is ready.

No source implementation is considered integrated merely because it appears in this inventory; implementation status changes only with code, tests, and verified results.

## 179. Bounded RunLengthDecode support

- Add RunLengthDecode / RL to the existing internal/content.Decode filter chain; do not introduce a parallel decoder package or alter the public API.
- Use a validation/counting pass before allocation, then reserve the exact decoded output size and perform a single bounded materialization pass. Reject missing EOD markers, truncated literal/repeat packets, platform-size overflow, and output-budget excess.
- Preserve the existing shared intermediate-buffer reservation lifecycle so chained filters release prior-stage reservations only after the next stage has been safely materialized.
- Cover literal packets, repeat packets, aliases, malformed streams, exact output limits, and reservation release with focused tests.
- Treat the reference decoder as a behavior guide, not code to copy: its append-per-byte growth and lack of an output budget are intentionally not retained.
- LZWDecode is integrated with explicit EarlyChange=0/1 handling, a fixed-size prefix/suffix dictionary, phrase scratch storage, and the existing bounded output-buffer reservation path.
- The reference implementation's unbounded bytes.Buffer.ReadFrom and additional x/image dependency were intentionally avoided; PDF LZW is implemented in the existing internal/content layer.
- Validation status: focused tests and full CI are pending for the latest commit.

## 180. Bounded PDF LZWDecode support

- Add LZWDecode / LZW to the existing internal/content filter chain without introducing an external decoder dependency or changing the package layout.
- Implement MSB-first 9-to-12-bit codes, clear/EOD handling, dictionary saturation, the KwKwK case, and PDF EarlyChange=0/1 semantics; default EarlyChange to 1 and reject other values.
- Store dictionary entries as prefix/suffix pairs and reconstruct only the active phrase in fixed scratch storage, avoiding one allocation per dictionary entry.
- Stream decoded phrases through the existing readBoundedWithBudget path so output growth is reserved before allocation and bounded by the document budget.
- Apply existing Predictor processing after LZW output, as required by PDF DecodeParms.
- Cover both EarlyChange thresholds through 12-bit dictionary saturation, standard-library interoperability for EarlyChange=0, the KwKwK case, clear-code reset, malformed/truncated streams, EOD enforcement, predictor integration, output limits, and reservation cleanup.
- Validation status: implementation and focused tests committed; wait for the push-triggered Linux/Windows CI run before marking verified.


## 181. 有边界的参考实现迁移阶段与退出条件

本阶段的目标是借鉴 penpilot-source 中对当前引擎有直接价值、且能独立验证的资料和算法；不是将参考仓库整体移植进 go-pdf。迁移工作必须服从现有架构和本计划的核心能力顺序。

### 本阶段纳入迁移范围（按依赖顺序执行）

1. **标准字体编码与 Glyph Name 数据**
   - 核对并按许可要求迁移 StandardEncoding、WinAnsiEncoding、MacRomanEncoding、MacExpertEncoding 等标准编码向量，以及确有必要的 Glyph Name 到 Unicode 数据。
   - 明确 Adobe Glyph List 名称、.suffix、uniXXXX / uXXXXX、多码点字形和别名的解析优先级；不得依赖 map 遍历顺序或让别名覆盖规范映射。
   - 数据表与解析规则分离；采用紧凑、只读的数据表示，避免初始化时构造大量重复字符串或多份反向表。
   - 测试覆盖标准编码边界、未定义槽位、别名、后缀、非法名称、多码点映射和确定性结果。

2. **CMap 基础能力与预定义映射**
   - 在字体/文本层需要时，迁移 CMap 解析与查找规则、预定义 CMap 及 CID 到 Unicode 的必要映射数据。
   - 将 CMap 语法解析与字体语义、CID/GID/Unicode 映射分离；明确 codespace、bfchar/bfrange、cidchar/cidrange、usecmap、垂直写入和继承行为的支持边界。
   - 对映射范围、递归 usecmap、输入大小和展开条目数设置明确上限；优先保留范围表达，不把大范围无条件展开成逐项 map。
   - 用规范样例、畸形输入、边界与差分测试验收；未实现的预定义 CMap 不得伪装成完整支持。

### 不纳入本阶段的整体移植承诺

- 不迁移参考仓库的完整字体渲染栈、SFNT/CFF/Type1 解析器或字体子集器；这些属于后续字体引擎建设，必须先确定独立的字体程序解析接口和资源预算。
- 不迁移完整图像、颜色、Pattern/Shading、表单、注释、签名、结构树、Reader 或 Writer 子系统。
- CCITT/JBIG2/JPX/DCT 等过滤器仅在本项目对应能力排期且许可、纯 Go、内存上限和安全边界完成评估后单独立项；不因参考实现存在就自动纳入迁移。
- 对 go-pdf 已有的解析、XRef、ReaderAt、Filter、Predictor、内容操作符、几何和 DisplayList 能力，只做差分验证与缺陷修复，不重复移植。

### 迁移实施与验收门槛

- 每次只推进一个可独立交付的子项；实施前核对源文件级版权/许可和目标代码边界，保留 Apache-2.0 归属声明。
- 迁移后的代码必须适配 go-pdf 的错误模型、不可变数据约束、纯 Go 目标、资源预算与现有包边界；不保留参考实现中无界展开、隐式全量分配或不确定行为。
- 每个子项必须具备规范/来源说明、正向测试、畸形输入测试、边界/资源测试及必要的差分测试，并通过完整测试和 CI 后才标记完成。
- 只有当第 1、2 项中确有必要的表与基础 CMap 能力完成，且许可和覆盖边界有文档记录，才关闭本迁移阶段。若某项经评估不值得迁移，应记录“不迁移及原因”，不为清单完成率而实现。
- 关闭后不再主动扫描参考仓库寻找下一批可搬运代码；参考仓库仅作为后续开发中的按需规范行为/回归样本来源。

### 迁移阶段之后的主线

迁移阶段关闭后，立即转入 go-pdf 自身的字体与文本引擎建设：先建立字体资源模型、编码链路（字符代码 -> CID/GID -> Unicode 的独立映射）、ToUnicode 与缺失映射诊断，再逐步推进字体度量、字体程序解析、文本布局和提取。后续是否借鉴参考实现，由具体缺口决定，不再以迁移作为阶段目标。


## 182. 标准 PDF 8-bit 字体编码向量

- 在独立的 `internal/font` 层纳入 Standard、WinAnsi、MacRoman、MacExpert、Expert、Symbol 与 ZapfDingbats 七种 256 槽位编码向量；不引入参考项目的字体对象模型或运行时依赖。
- 将每张向量固定为 `[256]string`，通过只读查询函数返回字形名称；空槽位和未知编码均显式返回未定义，不把缺失项猜测为 .notdef 或替代字形。
- 数据来源为 penpilot-source `pdf/FontEncodingTables.go`，保留 Apache-2.0 归属与完整许可证文本；该文件无独立文件级版权头，来源信息记录于 NOTICE。
- 本项仅迁移编码名称向量，不包含 Glyph Name 到 Unicode 的映射；AGL 数据与解析规则继续作为独立子项，避免把编码语义和 Unicode 语义混为一体。
- 参考向量中 WinAnsi 的 0x81、0x8D、0x8F、0x90、0x9D 被填为 bullet 替代符；这些位置按 PDF WinAnsi 规范恢复为空槽，避免把解码替代策略误当成编码定义。
- 验收：七种编码各 256 项由固定数组长度保证；覆盖每种编码的代表性槽位、Standard/WinAnsi 未定义槽位和未知编码；完整测试及 CI 由后续验证确认。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；GitHub Actions 平台验证仍待完成。


## 183. Adobe Glyph Name 到 Unicode 映射

- 纳入 Adobe-style Glyph Name -> Unicode 静态映射，使用按名称排序的固定数据表和二分查找，不构造全局可变 map，避免初始化分配与并发读写风险。
- 名称解析支持标准名称、点后变体后缀（如 `.alt`）、下划线复合名称、`uniXXXX...` UTF-16 序列（校验代理对）及 `uXXXXX` Unicode 标量形式。
- 复合名称逐段解析并限制总名称长度与段数；未知名称、空段、非法十六进制、孤立代理项、越界码点均明确失败，不输出 U+FFFD 伪装成功。
- 数据来源为 penpilot-source `pdf/NameToUnicodeTable.go` 的文本与 Zapf Dingbats 两张映射表；完整许可证及 NOTICE 归属沿用阶段 182 建立的 Apache-2.0 文件。
- 当前数据源按 Unicode 码点反向列出字形名，转换后按 glyph name 排序；数据中名称唯一、码点均为有效 Unicode scalar。此表不声称覆盖 Adobe Glyph List For New Fonts 的全部多码点别名；多码点序列由 `uni` 与下划线算法表达。
- 验收：标准名称、Zapf 名称、后缀、复合名称、BMP/补充平面算法名称、代理项异常和资源边界测试；完整测试与 CI 验证后标记完成。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 184. CMap 基础解析与紧凑映射模型

- 在 `internal/font` 建立独立 CMap 层，不依赖字体对象或渲染器；以 PDF 字节代码为键，明确区分 codespace、Unicode 映射和 CID 映射。
- 首批支持 codespacerange、bfchar、bfrange（顺序目标与数组目标）、cidchar、cidrange；UTF-16BE 目标校验代理项，拒绝奇数字节长度、孤立代理项及越界 CID。
- 区间映射保留为有序范围记录，不按范围长度展开 map；仅 bfrange 显式数组按 MaxArrayItems 展开。输入、条目数、源代码长度、数组长度均设上限。
- 提供 codespace 匹配、最长代码读取、Unicode 查找、CID 查找及防御性 codespace 副本；未知代码和未命中映射显式返回 false。
- usecmap 目前仅记录 BaseName，不隐式解析外部/预定义基表；递归解析、基表合并、垂直 CMap 语义和预定义 CMap 数据列为后续阶段，避免不受控递归和错误宣称完整支持。
- 迁移来源仅用于核对语法行为；实现为本项目独立代码，不复制参考仓库 CMap 对象模型。当前阶段不引入新的第三方数据集或依赖。
- 验收覆盖单/双字节 codespace、最长匹配、bfchar/bfrange、CID 映射、补充平面 Unicode、畸形代理项、重叠范围、块计数不匹配和资源上限。
- 状态：实现已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；GitHub Actions 跨平台 CI 仍待完成。


## 185. Simple Font Encoding 与 ToUnicode 解析链

- 在现有 8-bit 标准编码向量、Glyph Name -> Unicode 与 CMap 基础层之上，建立简单字体编码的组合层，不引入 PDF 字体对象或渲染器依赖。
- 以固定 256 槽位保存有效字形名称；从预定义编码复制基向量，再按 PDF Differences 的顺序覆盖连续槽位。差异运行必须检查空名称、名称长度、NUL 与 255 槽位越界；后续运行覆盖先前运行，保持输入顺序语义。
- Unicode 解析优先使用 ToUnicode CMap；只有源代码未命中时才回退到有效 Glyph Name -> Unicode。未知字形名称不得伪造 Unicode，未定义编码槽位必须明确失败。
- 构造过程复制调用方提供的 Differences 切片内容，完成后不暴露内部数组，保证并发只读安全。
- 暂不处理 Type 0/CID 字体的多字节编码链、字体字典继承、BaseEncoding 默认规则判定、字体宽度与文本布局；这些需要后续字体资源模型统一承载。
- 验收覆盖基编码、连续 Differences、覆盖顺序、槽位边界、非法名称、调用方切片变更隔离、ToUnicode 优先级及 Glyph Name 回退；完成完整测试与 Linux/Windows CI 后再标记完成。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 186. Type 0 / CID 字体多字节字符映射

- 组合 Encoding CMap 与可选 ToUnicode CMap，支持从文本字节流按 codespace 最长匹配规则读取 1–4 字节字符码。
- Encoding CMap 必须具有 codespace 和 CID 映射；缺少 CID 映射的字符码作为未映射输入停止，不伪造 CID 0。
- ToUnicode 查询使用原始源字符码，并优先保留其 Unicode 语义；严禁把 CID 数值直接当作 Unicode。
- 提供单字符读取和受 maxGlyphs 限制的前缀解码接口；结果保留源字符码、CID、Unicode 与 Unicode 是否存在的标志。
- 不负责 CIDToGIDMap、字体程序、垂直排版、WMode、预定义 CMap/UseCMap 继承及字体字典装配；这些留待字体资源与渲染层统一设计。
- 验收覆盖混合长度 codespace、CID char/range 既有映射、ToUnicode BMP/补充平面、无 ToUnicode 时不推断 Unicode、未映射码停止、输出数量限制及空输入。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 187. CIDToGIDMap 字符标识到字形索引映射

- 独立实现 CID -> GID 映射，不把 CID 与 GID 混为同一命名空间；为 PDF `/Identity` 提供显式 identity mapper。
- 支持 CIDToGIDMap 流的连续大端序 16-bit GID 表；奇数字节长度拒绝，流字节数由调用方上限约束，默认上限 16 MiB。
- 对流映射表越界 CID 返回未命中，不默认为 GID 0；identity 映射仅接受 16-bit GID 可表达的 CID。
- 映射数据构造时复制为内部 uint16 表，查询只读；不暴露底层切片。
- 本阶段不负责字体程序解析、GID 有效性校验、CIDFont 字典解析或 CIDToGIDMap stream 解压；输入应为 PDF stream filters 解码后的字节。
- 验收覆盖大端序、0/最大 GID、Identity 边界、奇数字节、空表、超限及越界 CID。
- 状态：实现与测试已提交；用户已确认 `go test ./... -json -timeout=300s` 全部通过；跨平台 CI 仍待完成。


## 188. Type 0 字体字符解析统一链路

- 新增统一解码器，将原始字符码读取、Encoding CMap 的 CID 映射、CIDToGIDMap 的 GID 映射与可选 ToUnicode 结果组合为单个字符记录。
- 保持 Code、CID、GID、Unicode 四个字段的语义独立；不通过 CID 或 GID 数值推断 Unicode。缺少 ToUnicode 项不阻止有效字形被解析。
- 当字符码没有 CID 映射或 CID 没有 GID 映射时，停止并仅返回此前完整解析的前缀；不将缺失项伪装成零号字形。
- Decode 通过 maxGlyphs 限制结果数量；单字符 Code 由 CMap 复制，避免引用调用方输入缓冲区。
- 不引入字体字典、字体程序、GID 范围校验、字宽与布局依赖；这些作为独立后续层建设。
- 验收覆盖混合长度字符码、CID/GID 非恒等映射、ToUnicode 命中与缺失、GID 缺失截断、构造参数校验和数量上限。
- 状态：实现与测试已提交；等待用户完整测试及 CI 结果。


## 189. CMap writing mode (WMode)

- Parse the PostScript CMap `/WMode 0 def` and `/WMode 1 def` declaration, retaining the PDF default of horizontal mode when the entry is absent.
- Expose read-only `WritingMode()` and `IsVertical()` accessors so Type 0 font assembly and later text layout can distinguish horizontal and vertical CMaps without inferring direction from character codes or CIDs.
- Reject values outside 0/1, non-integer values, missing `def`, and duplicate declarations instead of silently selecting an ambiguous mode.
- This stage reports writing mode only; vertical displacement metrics (`DW2`/`W2`), vertical origins, glyph positioning, and predefined CMap/UseCMap inheritance remain separate work.
- Tests cover default, explicit horizontal/vertical, malformed values/operators, duplicate declarations, and nil receiver behavior.
- Status: implementation and regression tests committed; local execution is unavailable in this GitHub-only editing session.


## 190. Predefined Type 0 identity Encoding CMaps

- Add explicit support for the built-in `Identity-H` and `Identity-V` Encoding CMaps without loading an external CMap stream.
- Both maps accept exactly two-byte big-endian character codes and map each code to the numerically identical CID using one compact range, not a 65,536-entry expansion.
- Return writing direction as separate metadata; Identity-V does not change CID values and is not a complete vertical text-layout implementation.
- Reject all other predefined names rather than silently substituting identity behavior. Custom CMap streams and other Adobe predefined CMaps remain separate work.
- Tests cover endpoints, representative CIDs, code length rejection, writing-mode distinction, unsupported names, and composition with the existing Type 0 CID/GID decoder.
- Status: source and regression tests committed. Tests have not been executed in this GitHub-only editing session.


## CID range off-by-one regression clarification

- Keep the CMap parser's standards-compliant rule: the numeric operand after a `begincidrange` interval is the CID for the first source code, not a one-based offset.
- Align the Type 0 range regression fixture with its asserted first CID (41), then assert 41/42/43 for the three consecutive source codes.
- Do not add one in `LookupCID` or while parsing the range; that would shift every valid CID range and break compatibility.
- Status: regression fixture and architecture note committed; execution remains pending local Go test access.


## 191. CIDFont horizontal width model

- Parse the CIDFont `/W` array in both standard forms: `firstCID [w1 ... wn]` and `firstCID lastCID width`.
- Parse optional `/DW`; when absent, use the PDF default width 1000.
- Preserve constant-width ranges compactly and retain explicit array widths only for the entries supplied by the file; use sorted ranges and binary search for lookup.
- Reject malformed array structure, non-integral or out-of-range CIDs, descending/overlapping intervals, negative/non-finite widths, and explicit width entry counts exceeding configurable `MaxEntries`.
- Accept already-resolved syntax objects only. PDF indirect-reference resolution, font dictionary assembly, vertical `/W2` and `/DW2`, and text positioning remain separate integration work.
- Regression tests cover both /W forms, default behavior, malformed input, overlap, integer overflow, and resource budget boundaries.
- Status: implementation, tests, and architecture documentation committed; awaiting user execution of the full Go test suite.


## 192. CIDFont vertical metrics

- Parse `/DW2` as the default vertical origin-Y and vertical displacement-Y pair; absent values use the PDF defaults `880` and `-1000`.
- Parse both `/W2` forms: `firstCID [w1y v1x v1y ...]` and `firstCID lastCID w1y v1x v1y`.
- Preserve signed finite values, exposing vertical displacement Y and vertical origin X/Y as a named metric.
- Keep constant metric ranges compact, sort for binary-search lookup, reject overlaps, malformed triples, CID overflow, and excessive explicit entries.
- Accept already-resolved syntax objects only. Indirect-reference resolution, font dictionary assembly, vertical text-matrix advancement, and integration with the content interpreter remain subsequent work.
- Regression tests cover both forms, PDF defaults, signed metrics, malformed data, overlap, overflow, and entry-budget boundaries.
- Status: implementation, tests, and architecture documentation committed; awaiting user execution of the full Go test suite.

 
## 193. Unified Type 0 font runtime model

- Introduce `CIDFontMetrics` as a single query surface for horizontal width and vertical displacement/origin, with PDF defaults when a table is absent.
- Introduce `Type0Font` to combine the Type 0 Encoding/ToUnicode character map, descendant CID metrics, and optional CIDToGIDMap.
- Preserve source code, CID, Unicode, and GID as distinct namespaces in each decoded glyph.
- Make GID optional so CIDFontType0 outline backends are not incorrectly forced through a TrueType CIDToGIDMap.
- Return both horizontal and vertical metrics per glyph; writing mode is derived from the Encoding CMap.
- Tests cover Identity-V mapping, ToUnicode, identity GID mapping, default metrics, and a font with no GID map.
- Status: runtime assembly model, tests, and architecture documentation committed. PDF font dictionary parsing and stream decoding remain subsequent integration tasks.

 
## 194. Type 0 PDF font dictionary assembly

- Parse a fully resolved Type 0 font dictionary and validate its Type/Subtype/BaseFont fields.
- Require exactly one descendant CIDFont and validate descendant Type, CIDFontType0/2 subtype, BaseFont, and CIDSystemInfo.
- Support Identity-H/V names and bounded Encoding/ToUnicode stream parsing through an explicit stream-decoder callback.
- Assemble /W, /DW, /W2, /DW2 into the unified metric model.
- Support CIDFontType2 Identity or stream CIDToGIDMap; default to Identity when omitted. Do not invent GIDs for CIDFontType0.
- Reject unresolved references and unresolved Encoding usecmap bases; stream decoding and reference expansion remain explicit document-layer responsibilities.
- Tests cover valid dictionary assembly, stream-backed CMaps and metrics, both descendant subtypes, malformed dictionaries, decoder requirements, and output budgets.
- Status: parser and tests committed; local execution of the new Go tests is pending.

 
## 195. Page Font resource to Type 0 runtime integration

- Add `Document.PageType0Font` and cancellable `PageType0FontContext` to resolve named page Font resources, including inherited resources.
- Expand indirect references throughout the selected font dictionary and descendant graph using bounded reference traversal.
- Reuse the document's existing Filter/DecodeParms parser and PDF stream decoder for Encoding, ToUnicode, and CIDToGIDMap streams.
- Charge decoded font stream buffers to the shared document decoded-byte budget and preserve resource-limit error classification.
- Add end-to-end PDF fixture coverage for indirect font/descendant/stream references, ToUnicode extraction, CIDToGIDMap lookup, and CID width.
- Status: page-resource assembly API and integration tests committed. Text-showing operator interpretation and glyph positioning remain subsequent work.


## 196. Type 0 text-showing and text-positioning interpreter

- Add a document-level \`TracePageText\` API that consumes the existing decoded page content operations and resolves selected page Type 0 font resources.
- Interpret text object boundaries, font selection, text-state parameters, text and line matrices, line movement, and string/array text-showing operators.
- Emit per-glyph source code, CID/GID, optional Unicode, font size, user-space origin, writing mode, and transformed advance.
- Apply horizontal glyph widths, character/word spacing, horizontal scaling, rise, and \`TJ\` numeric adjustments; use vertical metrics for vertical writing.
- Bound emitted glyph records and reject malformed operands, invalid state transitions, missing font selection, and undecodable character codes.
- Add end-to-end PDF tests for a Type 0 glyph, glyph positioning/advance, \`TJ\` adjustment, and glyph-event budget.
- Status: initial Type 0 extraction/layout path committed. Outline loading, painting semantics, and broad operator conformance remain future work.


### 197. Vertical Type 0 glyph placement and text-state metadata

- Extend glyph events with the actual vertical glyph origin, distinct from the text pen origin, using CIDFont \`/W2\` and \`/DW2\` origin metrics.
- Apply character spacing to vertical displacement in the PDF-defined direction; retain word spacing only for the applicable one-byte space code.
- Include the active text rendering mode in each glyph event.
- Compute transformed advances from the text matrix linear component and reject non-finite glyph coordinates before emission.
- Add real-PDF integration tests for vertical origin/advance, character spacing, horizontal scaling, and rendering-mode propagation.
- Status: implemented; full rendering/painting integration remains future work.


### 198. Text-state integration with q/Q

- Implement bounded graphics-state snapshots in the text tracer for font selection, font size, character/word spacing, horizontal scale, leading, rise, and rendering mode.
- Restore text-state parameters on \`Q\` without restoring text and text-line matrices.
- Reject invalid q/Q operands, underflow, unbalanced saves, and stack-depth overflow.
- Add integration tests proving text-state values restore while the text pen position continues forward.
- Status: implemented; graphics CTM and full painting integration remain separate follow-up work.


### 199. Text tracing with the current transformation matrix

- Interpret \`cm\` in the text tracer and keep CTM independent from text and text-line matrices.
- Save and restore CTM through the existing bounded \`q\`/\`Q\` graphics-state stack.
- Expose both user-space and CTM-transformed glyph origins and advances in each text event.
- Reject non-finite CTM concatenation and transformed glyph coordinates.
- Add integration coverage for CTM scale/translation composition and CTM restoration across \`Q\`.
- Status: implemented; raster device mapping and actual glyph painting remain separate.


### 200. Bounded SFNT directory and random-access table reader

- Parse supported single-face SFNT headers and table directory records from `io.ReaderAt`.
- Bound table count, directory bytes, and individual table reads.
- Reject unsupported flavors, TTC collections, duplicate tags, directory overlap, and out-of-file table ranges.
- Keep table payloads lazy and return caller-owned buffers from bounded reads.
- Add malformed-directory, duplicate-tag, short-read, and table-budget tests.
- Status: implemented as the SFNT directory/access foundation; table-specific parsing, checksums, TTC, and glyph outlines remain future work.


### 201. TrueType core horizontal metric tables

- Parse and validate the 54-byte `head` table, including magic, units-per-em, bounding box, and `indexToLocFormat`.
- Parse version 1.0 `maxp` glyph count and `hhea` horizontal metrics header.
- Cross-check `numberOfHMetrics` against `numGlyphs` and bound `hmtx` reads from the validated counts.
- Resolve per-GID advance widths and left side bearings, including the shared final advance width rule.
- Test malformed headers, invalid counts, truncated metric arrays, and out-of-range GIDs.
- Status: implemented; `loca` and `glyf` outline parsing remain future work.


### 202. TrueType loca glyph offset index

- Decode short `loca` offsets as unsigned 16-bit values multiplied by two and long offsets as unsigned 32-bit values.
- Derive the required boundary count from validated `maxp.numGlyphs`; use `head.indexToLocFormat` to select the representation.
- Require the companion `glyf` table and validate monotonic offsets and the final range against its declared length.
- Expose immutable half-open per-GID byte ranges; equal offsets identify empty glyphs.
- Test both formats, empty glyphs, truncated arrays, descending offsets, out-of-range offsets, and GID bounds.
- Status: implemented; simple and composite `glyf` outline decoding remains future work.


### 203. TrueType simple glyph outline decoding

- Add bounded random-access reads of SFNT table subranges so one glyph can be loaded without allocating the complete `glyf` table.
- Decode simple glyph headers, bounds, contour endpoint indices, instruction bytes, point flags and repeat runs.
- Decode X/Y short-vector and signed-word deltas, accumulate checked design-unit coordinates, and retain on-curve flags.
- Return contour boundaries and points in a stable intermediate representation; recognize empty glyph ranges.
- Enforce per-glyph byte, contour, point and instruction budgets; reject malformed flags, truncated streams, invalid endpoints and coordinate overflow.
- Keep this low-level API focused on simple glyphs; composite records are handed to the separate bounded composite parser and expansion API.
- Status: implemented with regression fixtures; composite expansion is tracked separately.


### 204. TrueType simple contour to quadratic path conversion

- Normalize each simple glyph contour into independent move/line/quadratic/close path commands.
- Apply TrueType contour start selection: first on-curve point, otherwise last on-curve point, otherwise the implied midpoint of the first and last off-curve points.
- Insert implied on-curve midpoints between consecutive off-curve points, including wraparound at the contour boundary.
- Preserve quadratic control points and half-unit implied coordinates without prematurely converting to cubic curves.
- Validate contour endpoint ordering, point assignment, empty glyphs, single-point contours, and multiple contours.
- Keep path conversion independent of SFNT loading; callers can pass simple glyphs directly or first expand composite glyphs with `ExpandTrueTypeGlyph`.
- Status: implemented with focused contour conversion regression tests; renderer integration remains future work.


### 205. TrueType composite component record decoding

- Parse component GID, continuation and instruction flags, and byte/word argument encodings.
- Distinguish signed XY offsets from unsigned parent/child point indices.
- Decode uniform scale, independent X/Y scale, and 2×2 F2Dot14 transforms.
- Validate reserved/conflicting flags, component GID bounds, truncated arguments/transforms/instructions, and trailing data.
- Bound glyph bytes, component records, and instruction bytes.
- Preserve flags and raw placement semantics for the subsequent outline-expansion stage.
- Status: component record parsing is implemented with focused tests; recursive expansion and placement are tracked in item 206.


### 206. TrueType composite outline expansion

- Add a unified `ExpandTrueTypeGlyph` entry point that dispatches simple glyphs through the existing decoder and recursively expands composite components.
- Apply component 2×2 transforms to child points, then resolve either signed XY placement or unsigned parent/child point matching.
- Respect scaled and unscaled component offset flags, optional XY grid rounding, and the currently selected unscaled default when neither offset flag is present.
- Append transformed points and contour endpoints while preserving on-curve flags and the composite glyph's declared bounding box and instructions.
- Detect active-chain cycles and enforce independent recursion-depth, total component-instance, total point, per-glyph point/contour, glyph-byte, and instruction-byte budgets.
- Reject invalid point matches and transformed coordinates outside the supported int16 design-unit representation.
- Make expanded composite output directly consumable by the existing quadratic path converter.
- Defer fractional transformed point retention, TrueType hint execution, and direct PDF renderer painting. Composite glyph trailing alignment is restricted to a single zero byte, with positive and negative fixtures.
- Add `ExpandTrueTypeGlyphWithMetrics` to resolve the unique `USE_MY_METRICS` component, including nested inheritance; retain the composite's own `hmtx` metric when no component is marked and reject multiple marked components.
- Status: metric-aware API, bounded inheritance resolver, and regression fixtures committed; local execution remains unavailable in the GitHub-only editing session.
- Status: implementation and focused fixtures committed; this change's Go test execution has not been run in the current remote-editing session.



### 207. TrueType fractional composite outline precision

- Add a separate float64 point/glyph representation; retain the existing int16 expansion API unchanged.
- Preserve fractional coordinates across nested F2Dot14 component transforms, scaled offsets, and point matching.
- Apply `ROUND_XY_TO_GRID` only to XY component placement offsets; do not round transformed outline points at each nesting level.
- Convert precise glyphs directly to the shared quadratic `TrueTypePath` representation, preserving fractional control and implied midpoint coordinates.
- Retain recursion, component, point, contour, glyph-byte, and instruction budgets; reject non-finite and excessive coordinates.
- Tests cover nested half-scale transforms, legacy integer API compatibility, fractional path controls, and budget/input failures.
- Status: implementation and regression tests committed; this GitHub-only editing session has not executed Go tests.


### 208. Integrate precise TrueType outlines with USE_MY_METRICS

- Add `ExpandTrueTypeGlyphPreciseWithMetrics` so precise composite outlines and inherited horizontal metrics are resolved through one call.
- Reuse the existing bounded metric resolver rather than duplicating component-selection logic.
- Preserve nested metric inheritance, multiple-marker rejection, missing-metric rejection, and cycle/depth limits.
- Align precise expansion total-point accounting with the established integer expansion semantics: charge decoded leaf points once and do not double-charge composite concatenation.
- Add regression coverage for nested precise outline + metric inheritance and fractional point-matching alignment.
- Status: implementation and focused regression tests committed; full-suite execution was reported passing by the user for the immediately preceding revision, not yet rerun for this change.


### 209. TrueType precise glyph to PDF user-space conversion

- Add a single conversion boundary that accepts a high-precision outline, its resolved horizontal metric, units-per-em, font size, and baseline origin.
- Apply the same `fontSize / unitsPerEm` factor to outline points, advance width, and left side bearing to prevent inconsistent text layout and painting scales.
- Translate outline points to the supplied PDF user-space baseline without mutating source glyph data.
- Keep the default y-up orientation: TrueType design coordinates and default PDF user space are both y-up; do not introduce an implicit vertical flip.
- Support signed font sizes for mirroring and zero font size for degenerate output; reject invalid units-per-em and non-finite inputs/results.
- Add regression coverage for fractional outlines, shared metric scaling, baseline translation, mirroring, zero-size output, and invalid values.
- Status: implementation and focused regression tests committed; this GitHub-only editing session has not executed Go tests.


### 210. Type 0 character to PDF TrueType glyph resolution

- Join the existing Type 0 source-code decoder, Encoding CMap, CID, and CIDToGIDMap with precise TrueType composite outline expansion.
- Convert the precise outline using the embedded font's units-per-em and the caller's PDF baseline origin.
- Preserve the PDF CIDFont /W or /DW width as the authoritative horizontal text displacement; do not substitute the embedded TrueType hmtx advance width.
- Retain the resolved TrueType left side bearing and USE_MY_METRICS component inheritance for outline-side metrics.
- Convert /W2 and /DW2 vertical advance and origin values from PDF text-space units using fontSize / 1000.
- Return the consumed source-code length when outline resolution fails after successful character decoding.
- Add tests for horizontal PDF widths differing from hmtx, vertical metrics, missing GID mappings, invalid sizes, and nil inputs.
- Status: implementation and focused tests committed; full-suite execution has not been performed in this GitHub-only editing session.


### 211. Embedded CIDFontType2 FontFile2 program integration

- Parse the descendant FontDescriptor /FontFile2 stream through the existing bounded stream decoder.
- Retain an owned copy and validate the payload as a single-face TrueType SFNT.
- Build the bounded TrueType horizontal metrics and loca indexes needed for precise glyph expansion.
- Expose the parsed program from Type0FontResource and provide a resource-level ResolveTrueTypeGlyph convenience API.
- Keep CIDFontType0, missing FontFile2, CFF/FontFile3, and TTC collection support as explicit separate boundaries; do not block text decoding when outlines are unavailable.
- Test valid embedded program indexing, ownership isolation, malformed SFNT, and SFNT directory budget enforcement.
- Status: implementation and focused tests committed; execution awaits the repository test run.


### 212. Type 0 writing-mode-specific PDF text displacement

- Apply horizontal /W and /DW metrics only in horizontal writing mode, producing displacement (w0, 0).
- Apply vertical /W2 and /DW2 metrics only in vertical writing mode, producing displacement (0, w1y) and the configured vertical origin.
- Keep both metric tables available on the decoded glyph model for inspection, but do not apply inactive writing-mode metrics to text positioning.
- Add regression assertions for zero cross-axis displacement in both writing modes.
- Status: implementation, regression tests, and architecture note committed; Go test execution is environment-dependent and must be reported separately.


### 213. Page text trace reuse and focused regression coverage

- Cache immutable Type 0 runtime fonts by resource name within one TracePageText call, avoiding repeated font dictionary/CMap/SFNT assembly across repeated Tf selections.
- Keep the cache operation-local so no document-global state or additional concurrency contract is introduced.
- Add focused horizontal and vertical glyph-position tests, including text-matrix and CTM transforms, character spacing, rise, and vertical origin.
- Add event-budget and truncated-code error tests plus an Identity-H fuzz target.
- Status: implementation and regression tests committed; local Go execution remains unavailable in this GitHub-only session.


### 214. Type 0 TrueType glyph outlines in page DisplayList

- Connect TracePageText events to the page's Type 0 FontFile2 resolver.
- Preserve quadratic TrueType outline segments in display commands instead of rasterizing or flattening them.
- Apply text matrix, horizontal scaling, vertical origin, and CTM once; retain page display transform separately.
- Retain glyph identity, Unicode, resource, and rendering-mode metadata.
- Enforce an aggregate per-page outline segment budget and add explicit display-space builder.
- Status: implementation and API committed; local Go execution unavailable in the GitHub-only session.


### 215. DisplayList glyph command contract regression coverage

- Add direct package tests for appending a text glyph command and preserving font resource, source code, CID/GID, optional Unicode, font size, writing mode, rendering mode, and fill/stroke flags.
- Verify quadratic outline control and endpoint coordinates survive the backend-neutral display model without flattening.
- Pin the segment-kind ordering to the normalized TrueType path command sequence so future enum edits cannot silently reinterpret outlines.
- Status: focused regression tests and architecture note committed; full-suite execution remains unverified in this GitHub-only editing session.


### 216. Rotated glyph horizontal-scale transform regression

- Define the transform order explicitly: glyph-local horizontal scaling precedes text-matrix and graphics-CTM composition.
- Cover a 90-degree text rotation where the local horizontal axis maps into device Y, requiring the composed `B` coefficient to carry the horizontal scale.
- Correct the transformed-point expectation to match the affine composition and retain the separate vertical-writing scale regression.
- Status: corrected focused regression and architecture contract committed; full Go test execution remains unverified in this GitHub-only editing session.


### 217. Reject text-clipping glyph modes until DisplayList models clipping

- Support direct glyph painting modes 0-3 with explicit fill/stroke flags.
- Reject modes 4-7 because their text-outline clipping effect cannot currently be represented by DisplayList; do not silently degrade their semantics.
- Reject out-of-range rendering-mode values defensively.
- Add table-driven tests for all eight PDF rendering modes and invalid values.
- Status: implementation, regression tests, and architecture boundary documentation committed; local Go execution remains unavailable in this GitHub-only session.


### 218. Preserve invisible text glyphs without outline dependencies

- Emit mode-3 glyph commands with complete text identity metadata and no painted outline.
- Avoid resolving embedded FontFile2 outlines for invisible text, preserving OCR/search text layers even when outline data is unavailable.
- Retain page transform and a zero-area origin bound without claiming visible geometry.
- Add regression coverage for metadata, source-code ownership, empty segments, paint flags, bounds, and transform.
- Status: implementation, focused tests, and architecture documentation committed; run the full Go suite after synchronization.

### 219. Convert quadratic glyph outlines for path raster backends

- Add a bounded adapter from backend-neutral quadratic `display.Glyph` commands to the existing flattened `display.Path` representation.
- Preserve fill/stroke intent and contour boundaries; leave stroke style sourced from the active PDF graphics state rather than inventing glyph-local style.
- Flatten quadratic segments with a caller-selected geometric tolerance, finite-coordinate validation, a subdivision-depth ceiling, and an aggregate output-edge budget.
- Reject malformed contour sequencing, non-finite geometry, unsupported segment kinds, and exhausted budgets instead of returning partial geometry.
- Status: implementation and focused regression tests committed; full Go suite and race/vet checks have not been run in this GitHub-only editing session.

### 220. Carry PDF stroke graphics state through glyph path conversion

- Extend the glyph-to-path adapter with an explicit options structure for tolerance, segment budget, line width, cap, join, miter limit, dash pattern, and dash phase.
- Copy stroke style into the resulting Path so existing path fill/stroke rasterizers can consume the same PDF stroke semantics as ordinary paths.
- Validate finite non-negative stroke width (zero is a valid PDF hairline), cap/join enums, miter limit, dash phase, and dash-array structure before returning a stroked path.
- Copy dash storage to prevent caller mutation from changing an emitted display path.
- Status: implementation and focused regression tests committed; run the complete Go test suite after synchronizing the branch.

### 221. Capture active PDF stroke state on text glyph events

- Enrich each Type 0 text glyph event with line width, cap, join, miter limit, dash array, and dash phase active at its text-show operator.
- Reuse the graphics-state trace so q/Q restoration and ExtGState inheritance stay consistent with ordinary path painting instead of maintaining a second independent state machine.
- Associate state snapshots by content-stream operator offset and defensively copy dash arrays per glyph event.
- Convert line width and dash metrics into page-user-space units using the same maximum CTM scale convention as ordinary path tracing.
- Preserve the captured stroke style on DisplayList Glyph commands for subsequent flattening/raster backends.
- Status: implementation and focused unit tests committed; full Go suite not run in this editing session.

- Add `Glyph.FlattenCapturedStroke` as the direct adapter from DisplayList glyph metadata to the existing path rasterizer, avoiding manual reconstruction of stroke options.

- Compatibility follow-up: the legacy `Glyph.Flatten` entry point supplies PDF default stroke parameters so pre-existing callers that only set the Stroke paint flag continue to receive a valid paintable path. Explicit options and captured-state APIs remain strict.

### 222. Implement PDF text clipping rendering modes 4–7

- Preserve BT/ET text-object identity and the ET operator offset on each emitted glyph event.
- Implement the fill/stroke paint combinations for rendering modes 4, 5, 6, and 7 while marking clipping glyphs.
- Flatten clipping glyph outlines into a deferred nonzero-winding clip path that becomes active at ET, not at the text-show operator.
- Add content-operator offsets to display commands and provide combined page display-list builders that merge path and text commands in source order.
- Carry active clip regions onto subsequent glyph/path commands and save/restore them across q/Q; ordinary path clip geometry continues to come from `TracePagePaths`.
- Add bounded clip-outline segment accounting and focused tests for ET activation, command ordering, clip lifetime, and q/Q restoration.
- Status: implementation and focused tests committed; full Go suite not run in this editing session.

### 223. Implement device-space PDF hairline strokes

- Treat a finite zero-width PDF path or captured glyph stroke as a one-target-unit hairline instead of rejecting it.
- Transform the centerline and active clip geometry into target space, then reuse the bounded stroke rasterizer with a one-unit stroke.
- Preserve PDF dash semantics by splitting dash runs in source user space before transforming hairline geometry.
- Keep negative and non-finite stroke widths invalid, and bound transformed path/clip copies with the existing stroke geometry budget.
- Add tests for target-space width, transformed clipping, user-space dash lengths, geometry-budget rejection, and invalid widths.
- Status: implementation and focused tests committed; full Go suite not run in this editing session.


### 224. Fuzz PDF hairline dash splitting and target-space conversion

- Add a Go fuzz target for the bounded hairline conversion boundary, including arbitrary short subpaths, closed contours, affine transforms, optional dash arrays/phases, and active clipping geometry.
- Assert successful conversions produce finite target-space path/clip coordinates, a one-unit stroke, and no remaining user-space dash state.
- Verify conversion preserves clip metadata and does not mutate caller-owned source geometry.
- Keep the conversion's aggregate geometry budget active during fuzzing so pathological dash expansion remains bounded.
- Status: fuzz target and architecture/development documentation committed; execution of the fuzz campaign requires a Go-enabled checkout.


### 225. Stabilize stroke join predicates for large finite coordinates

- Replace unscaled triangle cross products in stroke join hit-testing with a scale-normalized orientation sign.
- Avoid overflow in both coordinate subtraction and determinant multiplication, including opposite-sign coordinates near the finite float64 limit.
- Preserve winding-independent point-in-triangle classification and collinear boundary behavior.
- Add regression coverage for large finite triangles and extreme opposite-sign coordinates.
- Status: implementation, regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 226. Make round-join sector classification overflow-safe

- Replace squared-distance radius checks with `math.Hypot`, avoiding `Inf > Inf` false negatives for large finite coordinates.
- Normalize the point-to-vertex vector before the outer-sector cross-product sign checks, since only their signs are needed.
- Preserve the existing outer-sector semantics for clockwise, counter-clockwise, and near-collinear joins.
- Add regression tests for large finite points both outside and inside a round-join radius.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 227. Stabilize miter joins near reversing segments

- Replace determinant-division line intersection with the unit-direction bisector construction.
- Compute the miter ratio as `2 / |prev + next|`, avoiding cancellation in the line-intersection denominator near a reversal.
- Apply the miter limit before constructing the offset point; reject unrepresentable expansion and fall back to the bevel wedge.
- Use an FMA-based turn determinant for the orientation sign.
- Add regression tests for near-reversal fallback and ordinary right-angle miter coverage.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 228. Make round-cap radius checks overflow-safe

- Replace squared-distance comparisons for round start/end caps with `math.Hypot`.
- Avoid the `Inf <= Inf` false-positive that can admit points outside a cap when both squared values overflow.
- Add extreme finite-coordinate regressions for start-cap rejection, end-cap rejection, and large finite interior acceptance.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 229. Stabilize stroke-segment projection at extreme coordinates

- Normalize point-to-segment deltas before computing longitudinal projection and perpendicular distance, keeping dot/cross products bounded.
- When direct subtraction overflows for opposite-sign finite coordinates, scale coordinates before subtracting.
- Compare cap extensions and segment bounds in the same normalized coordinate scale.
- Add regressions for overflowing finite-coordinate projection and ordinary Butt/Square/Round cap boundaries.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 230. Reject invalid and degenerate stroke-segment predicates

- Validate sample coordinates, segment endpoints, segment length/direction, and radius before projection.
- Reject zero-length derived segments instead of allowing a zero-delta fast path to report coverage.
- Prevent NaN sample deltas or radii from bypassing ordered comparisons and being treated as covered geometry.
- Add regressions for NaN/Inf samples, invalid radii, zero-length segments, and the smallest representable non-zero segment.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 231. Enforce stroke contour-to-segment topology invariants

- Extract segment construction into `newStrokeSegment`, with explicit finite endpoint, delta, length, and direction validation.
- Treat a zero-length edge reaching segment construction as an invariant violation rather than silently skipping it and potentially desynchronizing contour vertices from segment indices.
- Preserve valid subnormal non-zero edges.
- Add regressions for zero-length construction and raster coverage equivalence after repeated-vertex normalization on open and closed contours.
- Status: implementation, focused regression tests, and documentation committed; the user reported the full Go test suite passed before this batch, but this batch has not been executed in a Go-enabled environment.


### 232. Reject non-finite derived stroke-join offsets

- Validate join samples, vertices, segment endpoints, directions, and positive lengths before evaluating join geometry.
- Reject bevel/miter offset vertices when finite source coordinates and radius overflow during offset construction; do not pass infinities or NaNs into triangle orientation predicates.
- Add regression coverage for overflowing offset construction and an ordinary finite bevel join.
- Status: implementation, focused regression tests, and documentation committed; the user's full-suite pass report predates this batch, and this batch has not been executed in a Go-enabled environment.


### 233. Stabilize miter ratio and bisector geometry near reversal

- Extract miter ratio and outward bisector calculation into `strokeMiterGeometry`.
- Use `math.Hypot` on the sum of adjacent unit directions; reject an exactly reversing pair with no defined bisector while preserving finite, large ratios for near-reversing directions.
- Add focused tests for right-angle geometry, near reversal, exact reversal, and finite ratio output.
- Status: implementation, focused regression tests, and documentation committed; the user's full-suite pass report predates this batch, and this batch has not been executed in a Go-enabled environment.



### 234. Bound aggregate fill-raster geometry

- Add an independent `MaxGeometryElements` budget for fill contours, active-clip descriptors, clip contours, and their source points.
- Validate aggregate geometry before allocating per-tile polygon descriptor slices or mutating the destination mask.
- Keep independent budgets for sample predicates, worst-case point visits, and retained geometry; all three costs must be bounded.
- Add exact-limit, over-limit, active-clip aggregation, point-traversal, and destination failure-atomicity regressions.
- Status: implementation, focused tests, and documentation committed. The user reported the full Go test suite passed before this batch; this batch has not been executed in a Go-enabled environment.



### 235. Reject non-finite fill geometry before rasterization

- Validate every fill and active-clip contour point for finite X/Y coordinates during the existing aggregate geometry preflight.
- Reject NaN and positive/negative infinity before clearing the destination mask or constructing polygon views.
- Add fill-contour and active-clip regressions that verify destination failure atomicity.
- Add a bounded fuzz target for finite contour geometry, optional active clips, and deterministic repeat rasterization.
- Status: implementation, regression tests, fuzz target, and documentation committed. Go execution remains pending in a Go-enabled checkout.


### 236. Ignore zero-area fill contours

- Make point-in-path skip contours with fewer than three non-collinear vertices, including collinear contours with three or more entries and contours made only from repeated vertices.
- Scale coordinate differences before cross-product tests to avoid overflow while detecting non-degenerate geometry.
- Preserve boundary-inclusive behavior for non-degenerate contours and both PDF fill rules.
- Add geometry-level tests for collinear/repeated contours and large finite non-degenerate input, plus a display raster regression.
- Status: implementation, tests, and documentation committed. The user's full-suite pass report predates this batch; Go execution remains pending.


### 237. Stabilize point-in-path orientation and ray crossings

- Replace raw determinant arithmetic with a scaled orientation-sign predicate shared by winding, even-odd crossing, and boundary tests.
- Determine even-odd ray crossings from edge orientation and Y direction instead of constructing a potentially overflowing intersection coordinate.
- Preserve boundary-inclusive behavior for both fill rules.
- Add large- and small-finite-coordinate regressions for interior and edge samples, plus an outside-point ray-crossing regression.
- Status: implementation, regression tests, and documentation committed. The user's full-suite pass report predates this batch; Go execution remains pending.


### 238. Normalize fill coordinates before orientation arithmetic

- Normalize finite coordinates before subtraction in orientation and zero-area contour predicates, avoiding overflow from opposite-sign extremes while preserving subnormal-scale geometry.
- Extend the large finite triangle regression to cover both fill rules and values at math.MaxFloat64.
- Status: implementation and regression committed; full Go suite pending user execution.


### 239. Self-intersection and scan-ray vertex semantics

- Add deterministic point-in-path regressions for a self-intersecting bow-tie contour, horizontal edges, scan rays aligned with vertices, and coincident contours with equal or opposite winding.
- Assert the distinct NonZero and EvenOdd outcomes without changing the established boundary-inclusive contract.
- Status: regression coverage committed; full Go suite pending execution in a Go-enabled checkout.


### 240. Repeated vertices and degenerate active clips in fill rasterization

- Verify that consecutive duplicate vertices and an explicit repeated closing point do not change supersampled coverage.
- Verify that a zero-area active clipping contour excludes all fill coverage, while the rasterizer continues to use the shared geometry predicate.
- Keep geometry-budget accounting based on source input size, not normalized polygon size, so adversarial input remains bounded before evaluation.
- Status: deterministic regression tests committed; full Go suite pending execution in a Go-enabled checkout.


### 241. Affine transform alignment for fill and active clips

- Add metamorphic raster tests comparing source geometry with explicitly transformed fill and clip contours under non-uniform scale, quarter-turn rotation, reflection, and shear.
- Replace per-sample inverse mapping with one-time forward transformation of fill and active-clip contours into target space. Samples and both geometry classes now share the exact same coordinate space and transformed vertex values.
- Validate all transformed coordinates before clearing the destination mask; reject affine overflow without partial writes.
- Retain invertibility validation for API compatibility and retain bounded source-geometry accounting before transformed polygon allocation.
- Add a failure-atomic regression for transform overflow.
- Status: implementation and regression coverage committed. Full Go test execution remains pending in a Go-enabled checkout.

### 242. Reject non-finite active clipping geometry in stroke rasterization

- Validate every point in every active clipping contour before polygon conversion and before destination-mask mutation.
- Return a diagnostic identifying the active clip, contour, and point for NaN or positive/negative infinity.
- Preserve failure atomicity by verifying rejected clipping geometry leaves the caller's destination bytes unchanged.
- Add table-driven regression coverage for all three non-finite classes.
- Status: implementation, regression tests, and architecture/development documentation committed; Go test execution remains unverified in this GitHub-only editing session.


### 243. Fuzz affine fill and active-clip equivalence

- Add a bounded Go fuzz target varying all six affine matrix coefficients.
- Compare rasterizing source-space fill and active-clip geometry through the transform against explicitly transformed geometry rasterized with identity.
- Compare complete output masks, not selected pixels, and skip singular or unsupported transforms.
- Retain fixed regression coverage for named transforms and failure-atomic transformed-coordinate overflow.
- Status: fuzz target and architecture documentation committed; full Go suite and a dedicated fuzz run remain pending.


### 244. Fuzz affine stroke raster determinism

- Add a bounded Go fuzz target for stroke contours under invertible affine transforms.
- Vary line caps, line joins, miter limits, optional dash patterns, and active clipping contours.
- Compare complete coverage masks across repeated rasterizations of identical inputs.
- Bound input length, tile dimensions, and supersampling; skip singular transforms.
- Status: fuzz target and architecture documentation committed; full Go suite and dedicated fuzz execution remain pending.


### 245. Restore stroke clipping polygon conversion helper

- Restore the contour-to-polygon view helper required by stroke active-clip rasterization after its former location in the fill rasterizer was removed as obsolete.
- Keep the helper owned by the stroke rasterizer so fill implementation cleanup cannot silently break stroke compilation.
- Existing active-clip coverage and non-finite-clip failure-atomic regressions exercise the call path.
- Status: compile regression fixed; user-reported full Go suite passes.


### 246. Remove stroke clip helper symbol dependency

- Inline the small contour-to-polygon conversion at the active-clip call site in RasterizePathStrokeMask.
- Remove the standalone rasterPolygonContours symbol so the stroke rasterizer no longer depends on a helper whose former fill-owned location was removed.
- Preserve the existing rule that contours with fewer than three points do not form clipping polygons.
- Status: symbol dependency removed; user-reported full Go suite passes.


### 247. Fuzz stroke dash segmentation output invariants

- Generate bounded finite polylines, closed/open topology, positive even-length dash patterns, and positive/negative phases.
- For successful segmentation, assert run/closed-flag topology agreement, at least two points per run, finite coordinates, no adjacent duplicate points, and output accounting within the supplied geometry budget.
- Treat explicit precision and budget rejections as valid defensive outcomes rather than fuzz failures.
- Status: fuzz target committed; full Go suite and dedicated dash fuzz execution await verification.


### 248. Verify periodic dash-phase equivalence

- Strengthen stroke dash fuzzing with a metamorphic invariant: adding an integer multiple of the complete dash period must preserve generated on-runs, closed flags, and every output coordinate.
- Use bounded binary-fraction dash lengths and phases so the periodic comparison does not conflate the invariant with unrelated decimal-rounding differences.
- Status: metamorphic assertion committed; full Go suite and dedicated fuzz run await verification.


### 249. Verify dash invariance under zero-length edge insertion

- Extend the bounded stroke dash fuzz target by duplicating every input vertex, thereby inserting zero-length edges without changing the represented path.
- Require exact equality of successful dash runs, closed flags, and generated coordinates between original and duplicated paths.
- Treat a new precision or budget error on the equivalent duplicated path as a regression.
- Status: metamorphic assertion committed; full Go suite and dedicated fuzz run await verification.


### 250. Support odd-length PDF stroke dash arrays

- Apply PDF's odd-length dash-array repetition semantics without allocating a duplicated pattern slice.
- Keep dash/gap parity continuous across the repeated-array boundary and normalize phase against the effective repeated period.
- Apply odd-length semantics consistently in the `d` graphics-state operator, `/D` ExtGState parser, ordinary stroke rasterization, and zero-width hairline conversion; reject effective-period overflow.
- Add graphics-state, ExtGState, geometry, raster, and hairline regressions for odd-length arrays; preserve rejection of negative, non-finite, zero-period, and overflowing patterns.
- Status: implementation and regression tests committed; execution of the Go test suite remains to be verified in the current environment.


### 251. Make dash segmentation reject malformed internal inputs safely

- Make dash-state construction return validation errors rather than discarding them.
- Validate at the segmentation boundary, including when the input has no contours, so malformed patterns cannot reach modulo-by-zero, invalid indexing, or a non-progressing all-zero state loop.
- Reuse the validated initial state by value for each subpath, retaining independent phase restart semantics.
- Add table-driven tests for empty/all-zero patterns, negative/non-finite entries, non-finite phases, and even/odd effective-period overflow; verify both empty and non-empty contour inputs fail atomically.
- Status: implementation, regression tests, and architecture/development documentation committed; Go test execution remains to be verified after this batch.


### 252. Harden dash transitions at closed seams and zero-length entries

- Add deterministic coverage for zero-length dash entries, zero-length gaps, and transitions where adjacent on-intervals must remain one run.
- Verify closed-subpath seam joining when a dash crosses the closure point, and preserve closed topology when one dash covers the complete perimeter.
- Extend dash-segmentation fuzz inputs to include zero-valued entries while maintaining a positive effective period; retain phase-periodicity and zero-length-edge metamorphic checks.
- Status: regression cases, fuzz-input expansion, and documentation committed; Go test execution remains to be verified after this batch.


### 253. Include dash metadata in stroke geometry resource budgets

- Charge dash-array entries against the stroke segmentation budget so very large arrays cannot bypass the resource limit merely because the path has few points.
- Include the pattern in both ordinary stroke and hairline aggregate accounting, while preserving exact-budget behavior for empty paths.
- Add direct segmentation, rasterizer failure-atomicity, and hairline exact/over-limit regressions.
- Status: implementation, regression tests, and documentation committed; Go test execution remains to be verified after this batch.


### 254. Fuzz zero-length dash transitions and path-equivalence invariants

- Generate valid even-length PDF dash patterns containing zero-valued dash or gap entries while ensuring the effective period remains positive.
- Require insertion of duplicate consecutive vertices to preserve successful run geometry and closed flags exactly.
- Require adding one complete effective dash period to the phase to preserve all generated runs exactly, using binary-fraction inputs to avoid unrelated decimal-rounding differences.
- Retain bounded geometry accounting and treat explicit precision/budget rejections of the original input as valid defensive outcomes.
- Status: fuzz target and deterministic zero-entry seed committed; full Go suite and dedicated dash fuzz execution await verification.


### 255. Fuzz odd-length PDF dash-array repetition

- Extend the dash segmentation fuzz generator to produce both even- and odd-length arrays, including zero-valued entries.
- Exercise the PDF rule that an odd-length dash array is logically repeated once so dash/gap parity continues across the repetition boundary.
- Reuse the existing bounded-geometry, duplicate-vertex, and one-effective-period phase-equivalence invariants for both array forms.
- Add a deterministic odd-length seed containing zero entries.
- Status: fuzz generator and seed committed; full Go suite and dedicated fuzz execution await verification.

### 256. Interpret quote text-showing operators

- Implement the single-quote (`'`) operator as a text-line advance followed by string showing.
- Implement the double-quote (`"`) operator by applying word and character spacing, advancing the text line, then showing its string.
- Validate operand count, operand types, finite spacing values, and resulting line-matrix coordinates before emitting glyph events.
- Add end-to-end Type 0 PDF regressions for line positioning and character-spacing advances.
- Status: implementation and focused tests committed; Go suite execution after this batch remains to be verified.

### 257. Parse PDF simple-font Encoding objects

- Parse predefined simple-font Encoding names for Standard, WinAnsi, MacRoman, MacExpert, Expert, Symbol, and ZapfDingbats vectors.
- Parse Encoding dictionaries with optional BaseEncoding and Differences arrays, applying sequential glyph-name assignments and numeric code resets.
- Keep subtype-specific missing-Encoding defaults supplied by the document/font layer; resolve indirect objects before calling the parser.
- Reject unsupported names, malformed object shapes, fractional/out-of-range character codes, names before the first code, and Differences runs that exceed code 255.
- Add table-driven tests for predefined names, default selection, Unicode fallback, Differences resets, and malformed arrays.
- Status: parser and focused tests committed; execution of the Go suite after this batch remains to be verified.

### 258. Parse PDF simple-font width arrays

- Parse the `/FirstChar` and `/LastChar` bounds and require `/Widths` to contain exactly one entry for each covered byte code.
- Apply the font descriptor's `/MissingWidth` to codes outside the explicit range; use zero when no descriptor default is supplied.
- Reject malformed bounds, mismatched array lengths, non-finite or negative widths, and incomplete width metadata.
- Expose immutable-by-contract width lookup, explicit-width presence, and the configured default.
- Add focused tests for range mapping, defaults, byte boundaries, and malformed inputs.
- Status: implementation and focused tests committed; execution of the Go suite after this batch remains to be verified.


### 259. Assemble resolved PDF simple-font dictionaries

- Add a document-independent SimpleFontResource model that combines validated /Subtype and /BaseFont metadata, the effective 8-bit Encoding vector, and the character-width table.
- Parse optional /Encoding through the existing predefined-name and /Differences parser; require the caller to provide the subtype-specific default when /Encoding is absent.
- Parse optional /FontDescriptor /MissingWidth together with /FirstChar, /LastChar, and /Widths; keep indirect-reference resolution in the document resource layer.
- Reject unsupported simple-font subtypes, malformed metadata, invalid descriptor shapes, and incomplete width ranges.
- Add focused tests for encoding/width composition, caller-supplied defaults, implicit widths, and malformed dictionaries.
- Status: parser and focused tests committed; Go test execution remains to be verified.


### 260. Resolve simple-font resources from pages

- Add Document.PageSimpleFont and cancellable PageSimpleFontContext APIs for named page Font resources, including inherited page resources.
- Resolve the selected font dictionary and nested Encoding and FontDescriptor references through the bounded reference resolver.
- Select StandardEncoding for Type1/Type3 and WinAnsiEncoding for TrueType by default, with Symbol and ZapfDingbats BaseFont exceptions; permit an explicit caller override.
- Preserve document task accounting, context cancellation, page-index/resource validation, and structured parse-error classification.
- Add end-to-end PDF tests for inherited resources, nested references, subtype defaults, explicit overrides, missing resources, and cancellation.
- Status: implementation and focused tests committed; Go test execution remains to be verified.


### 261. Decode simple-font character codes into glyph records

- Add a bounded-by-input-length, allocation-predictable conversion from simple-font byte codes to glyph records containing source code, byte offset, effective glyph name, Unicode mapping, and text-space width.
- Preserve the PDF mapping precedence: a matching ToUnicode CMap entry wins; otherwise use the effective simple-font encoding's glyph-name Unicode fallback.
- Keep undefined glyph names and Unicode mappings explicit rather than inventing replacement characters; absent width tables produce the documented zero-width fallback.
- Add tests for ToUnicode precedence, glyph-name fallback, undefined codes, optional tables, nil resources, and empty input.
- Status: implementation and focused tests committed; full-suite execution remains to be verified.


### 262. Trace simple-font text in page content streams

- Extend the page text interpreter to select either an assembled Type 0 font or a page-level simple-font resource while preserving existing Type 0 behavior and API compatibility.
- Emit simple-font glyph records alongside the existing Type 0 glyph field, retaining byte code, string offset, glyph name, Unicode fallback, and PDF width.
- Apply horizontal text displacement using font width, character spacing, word spacing, horizontal scaling, and the active text matrix; support the existing Tj, TJ, quote-operator, and graphics-state flow.
- Add an end-to-end PDF regression proving simple-font selection, Unicode fallback, widths, and successive glyph positions.
- Status: implementation and focused tests committed; execution of the Go test suite remains to be verified.


### 263. Parse and apply simple-font ToUnicode CMaps

- Resolve the optional simple-font /ToUnicode stream through the existing bounded font-object resolver.
- Decode its filter chain with a dedicated decoded-byte budget and parse it using the existing bounded CMap parser.
- Store the parsed map on SimpleFontResource and apply ToUnicode precedence during page text glyph decoding, retaining glyph-name fallback for unmapped codes.
- Reject malformed non-stream /ToUnicode values and malformed CMap programs with structured parse errors.
- Add a PDF-level regression for an indirect ToUnicode stream and verify both resource lookup and glyph decoding.
- Status: implementation and focused tests committed; Go suite execution after this batch remains to be verified.


### 264. Load embedded TrueType programs from simple-font descriptors

- Resolve /FontDescriptor /FontFile2 through the existing bounded indirect-object resolver and decode stream filters under a dedicated decoded-byte budget.
- Validate the decoded SFNT and construct the existing bounded TrueType metrics and loca indexes; retain the parsed program on the simple-font resource for subsequent glyph-ID and outline resolution.
- Reject /FontFile2 on non-TrueType simple fonts, non-stream values, malformed SFNT programs, and decoded payloads exceeding the configured limit.
- Add PDF-level integration tests for successful loading, malformed programs, and subtype mismatches.
- Status: implementation, integration regressions, and development-plan entry committed; new tests await execution.


### 265. Resolve embedded TrueType Unicode cmap entries to glyph IDs

- Parse supported Unicode cmap formats 4 and 12 from embedded SFNT data with strict directory, length, segment, and group bounds.
- Expose Unicode-scalar-to-GID lookup on TrueType font programs and attach the resolved GID to simple-font decoded glyphs when ToUnicode or glyph-name fallback yields one Unicode scalar.
- Preserve unmapped/multi-scalar characters as explicitly lacking a GID; do not guess from the 8-bit character code.
- Add cmap format 4/12 lookup and malformed-table regression tests.
- Status: implementation and focused tests committed; full suite awaits execution.


### 266. Resolve embedded TrueType glyph IDs into PDF-space outlines

- Add a single font-program entry point that expands a GID (including bounded composite expansion), resolves the effective horizontal metric including USE_MY_METRICS, and converts the precise quadratic outline plus metrics into PDF user-space units at a supplied baseline.
- Keep outline and advance scaling tied to unitsPerEm and font size; reject incomplete programs, invalid GIDs, malformed outlines, and non-finite transformations through existing validation paths.
- Add integration-level font-package tests covering resolved contours, baseline translation, metric scaling, and invalid GIDs.
- Status: implemented and committed; full suite awaits execution.


### 267. Render embedded TrueType simple-font outlines in page text display lists

- Extend BuildPageTextDisplayList to resolve simple-font Unicode-to-GID mappings and load outlines through the embedded TrueTypeFontProgram.GlyphToPDF entry point.
- Preserve source byte, Unicode, GID, paint mode, stroke state, clipping behavior, text/graphics transforms, and the existing PDF /Widths-based text advance.
- Keep Type 0 resolution unchanged and report unsupported simple-font cases (missing embedded program or missing GID mapping) explicitly.
- Add a two-glyph embedded TrueType PDF fixture and verify the resulting display-list outline, bounds, identity metadata, and invisible-text metadata.
- Status: implemented and committed; full test suite awaits execution.

### 268. Use retained ToUnicode mappings during simple-font text decoding

- Make `SimpleFontResource.DecodeCodes` default to the resource's parsed `/ToUnicode` CMap when no per-call override is supplied.
- Preserve explicit per-call CMap override behavior and glyph-name fallback for unmapped source bytes.
- Add regression coverage for a retained non-ASCII mapping and explicit override precedence.
- Status: implementation, regression coverage, and architecture documentation committed; execution of the Go test suite remains pending.

### 269. Reject ambiguous individual and range CMap mappings

- Validate `bfchar` sources against `bfrange` intervals and `cidchar` sources against `cidrange` intervals after compact ranges are sorted.
- Preserve compact range storage and use ordered interval lookup; do not expand potentially large ranges.
- Add positive and negative regression coverage for overlapping and adjacent non-overlapping mappings.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 270. Accept bounded zero padding in TrueType glyf records

- Permit up to three trailing zero bytes in a glyph's `loca`-bounded record, covering alignment padding after the logical simple-glyph payload.
- Continue rejecting non-zero trailing bytes and suffixes longer than three bytes.
- Add regression cases for one-, two-, and three-byte padding and malformed suffixes.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 271. Unify simple and composite glyf padding validation

- Route composite-glyph trailing bytes through the same bounded zero-padding validator as simple glyphs.
- Cover one-, two-, and three-byte zero suffixes and reject non-zero or overlong suffixes.
- Status: implementation, regression coverage, and architecture documentation committed; Go test execution remains pending.

### 272. Correct embedded simple-font TrueType glyph fixture payload

- Fix the minimal embedded TrueType SFNT fixture so its two coordinate-delta bytes match the declared point flags and its remaining `loca`-bounded bytes are zero alignment padding.
- Preserve strict rejection of non-zero trailing glyph data; do not weaken production validation to accommodate malformed test fixtures.
- Status: fixture correction committed; Go test execution remains pending.

### 273. Keep TrueType glyph padding test fixtures type-safe

- Convert the computed test glyph byte length to the `uint32` size expected by the shared loca/SFNT fixture builder.
- Preserve the explicit long-loca fixture so odd logical glyph lengths can be tested without short-loca alignment masking the case.
- Status: compile-time fixture mismatch corrected; Go test execution remains pending.


### 274. Guard SFNT table allocations against platform int overflow

- Validate the final table and subrange allocation length against the current platform's maximum `int` after applying the configured byte budget and before converting to an allocation size.
- Keep `MaxTableBytes` configurable without allowing a caller-supplied large limit to turn a 32-bit length conversion into a wrapped or negative slice allocation.
- Add focused tests for valid lengths, negative lengths, and simulated 32-bit address-space overflow.
- Status: implementation, regression tests, and architecture documentation committed; full-suite execution was not available in the editing environment.


### 275. Reject overlapping SFNT table ranges

- Validate physical table intervals after per-record file/directory bounds checks.
- Reject partial overlap and identical non-empty ranges while preserving adjacent tables and zero-length records.
- Keep tag-sorted public directory and lookup behavior unchanged by sorting a temporary copy for physical validation.
- Add regression coverage for overlap rejection and valid adjacency/empty ranges.
- Status: implementation, tests, and architecture documentation committed; runtime test execution unavailable in this editing environment.


### 276. Bound retained TrueType programs and read only required hmtx bytes

- Add SFNTOptions.MaxFontProgramBytes for the owned copy retained by ParseTrueTypeFontProgram, with a 128 MiB default and pre-copy rejection.
- Keep the whole-program budget distinct from per-table MaxTableBytes and preserve lazy, zero-copy ParseSFNT behavior.
- Read only the exact hmtx metric payload derived from validated maxp and hhea metadata through ReadTableRange.
- Add exact-limit/over-limit tests, trailing hmtx suffix coverage, and a bounded whole-program parser fuzz target.
- Status: implementation, regression tests, fuzz target, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 277. Validate glyph bounding boxes against the font-wide head bounds

- Add a bounded pass over the loca index when constructing an embedded TrueType program.
- Read only each non-empty glyph's ten-byte header; reject truncated headers, inverted glyph bounds, and glyph bounds outside the global head rectangle.
- Include composite glyph headers without requiring component expansion, and skip empty glyphs.
- Add regressions for valid containment, xMin/xMax violations, and truncated glyph headers.
- Status: implementation, integration, tests, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 278. Decode the complete TrueType maxp 1.0 profile

- Retain all fourteen maxp 1.0 resource and outline profile fields alongside numGlyphs.
- Validate maxZones as one or two, rejecting malformed profile metadata before outline processing.
- Add field-decoding assertions and malformed maxZones coverage; keep glyph-by-glyph maxima comparison as a subsequent validation step.
- Status: implementation, regression tests, and architecture documentation committed; runtime tests reported by the user as passing before this batch, not rerun in the editing environment.


### 279. Cross-validate decoded TrueType glyphs against maxp maxima

- Parse each non-empty simple glyph during embedded-font validation and compare actual points, contours, and instruction bytes with maxp 1.0 declarations.
- Parse composite component records and compare direct component count and instruction bytes with maxComponentElements and maxSizeOfInstructions.
- Reject resource-profile under-declarations before retaining an embedded font program; preserve bounded glyph and table reads.
- Keep expanded composite point/contour totals and recursive component depth as a distinct follow-up requiring component graph expansion.
- Add regressions for understated simple point/contour limits, understated composite component limits, and valid declared maxima.
- Status: implementation, integration, tests, and documentation committed; full-suite execution awaits user confirmation.


### 280. Validate recursive TrueType composite outline graphs

- Resolve component references with memoized depth-first traversal and reject cyclic composite references.
- Cross-check expanded composite point and contour totals against maxCompositePoints and maxCompositeContours.
- Verify intrinsic nested component depth against maxComponentDepth, with an independent hard recursion ceiling.
- Preserve direct component-count and instruction-byte checks from item 279; empty glyph references contribute zero outline points and contours.
- Add regressions for self-reference cycles, understated depth, and expanded point/contour maxima.
- Status: implementation, integration, regression tests, and documentation committed; full-suite execution awaits user confirmation.


### 281. Bound aggregate TrueType composite graph traversal work

- Add a font-wide component-reference budget independent of maxp's per-glyph component maximum, preventing many individually valid composite records from multiplying traversal work without bound.
- Count each component edge only when its containing composite is expanded; memoized glyphs do not repeatedly charge their already-validated outgoing edges.
- Keep the existing cycle detection, expansion-depth ceiling, and maxp point/contour/depth checks unchanged.
- Add exact-budget, over-budget, and invalid-budget regressions.
- Status: implementation and regression tests committed; runtime verification was not available in the editing environment.


### 282. Cross-check expanded TrueType outlines against glyph header bounds

- Validate simple glyph decoded points against their declared glyf header bounding box.
- Validate composite glyph points only after nested transforms and both XY and point-attachment placement have been applied.
- Reject non-finite or out-of-box points with glyph-local diagnostic context.
- Add regressions for all four bbox edges and exact-boundary acceptance.
- Keep this point-bound check distinct from curve-extrema path geometry and font-wide head-table containment.
- Status: implementation, regression tests, and documentation committed; runtime verification was not available in the editing environment.


### 283. Unify TrueType outline bounds validation across expansion APIs

- Share one point-level bounds predicate between integer and precise glyph expansion.
- Validate simple glyph points and fully assembled composite points in both expansion APIs.
- Reject inverted glyph header boxes and coordinates outside declared bounds with glyph-local diagnostics.
- Preserve precise fractional coordinates and validate them before conversion or rounding.
- Add legacy API regressions for simple and composite out-of-bounds outlines, plus shared predicate edge cases.
- Status: implementation, regression tests, and documentation committed; runtime verification not performed in this environment.


### 284. Exercise TrueType composite transform numeric behavior

- Add direct regressions for negative scale and mixed-axis shear in both integer and precise expansion placement paths.
- Add a fuzz target covering the full signed F2Dot14 coefficient range and signed design-unit point inputs; successful results must remain finite and within the precise expansion coordinate ceiling.
- Preserve the existing scaled/unscaled offset flag handling and ROUND_XY_TO_GRID semantics.
- Status: transform regression tests and fuzz seeds committed; runtime verification not performed in this environment.


### 285. Verify TrueType composite offset placement semantics

- Add integer and precise expansion regressions for SCALED_COMPONENT_OFFSET, UNSCALED_COMPONENT_OFFSET, and the neither-flag default.
- Verify that ROUND_XY_TO_GRID applies to the resolved XY offset after any requested scaling and before adding it to transformed component points.
- Add parser coverage for accepted individual offset flags and rejection of mutually conflicting flags.
- Keep point-attachment placement independent of XY offset flags.
- Status: implementation behavior covered by regression tests and documented; runtime verification not performed in this environment.


### 286. Correct TrueType transform-only placement fixtures

- Mark direct negative-scale/shear placement fixtures as XY-argument components, because those tests validate the transform matrix with an implicit zero translation rather than point attachment.
- Preserve production validation for point-matching components: when XY arguments are not selected, parent and child point indices must refer to existing outline points.
- Keep integer and precise placement tests aligned.
- Status: test-fixture correction committed; runtime verification not performed in this environment.

### 287. Verify integer TrueType point attachment after transformed components

- Add a successful integer-expansion regression matching the existing precise-path scenario: append a transformed first component, then attach a second transformed component to a point in the already assembled parent outline.
- Assert the attachment uses the global parent point index, aligns the selected child point exactly, preserves remaining transformed coordinates, and offsets contour endpoints correctly.
- Keep invalid parent/child index rejection intact; do not weaken production bounds checks.
- Status: regression test and development-plan entry committed; runtime verification reported separately.

### 288. Verify point attachment against nested composite outlines

- Add integer and precise expansion regressions where the first parent component is itself a transformed composite glyph and the following component attaches to a point in that nested, flattened outline.
- Assert the global parent point index resolves across recursive component expansion, transformed child points align as expected, and contour endpoints are rebased across both nested and sibling components.
- Keep both expansion APIs behaviorally aligned while preserving their distinct coordinate precision.
- Status: nested-composite point-attachment regressions and plan entry committed; runtime verification reported separately.

### 289. Preserve composite point indices across empty components

- Add integer and precise expansion regressions with an empty glyph inserted between a populated component and a later point-attached component.
- Verify that the empty component contributes neither outline points nor contour endpoints, so subsequent parent-point indices remain stable.
- Include a non-zero XY placement on the empty component to prove that placement does not fabricate outline geometry or shift subsequent indexing.
- Status: integer and precise empty-component regressions and development-plan entry committed; runtime verification reported separately.

### 290. Count empty references against composite expansion budgets

- Add integer and precise regressions with a three-component parent containing a zero-length empty glyph between populated references.
- Verify every component record consumes the global MaxTotalComponents budget, even when expanding that component contributes no points or contours.
- Verify the exact budget boundary succeeds and one fewer component slot fails consistently across both expansion APIs.
- Status: integer and precise component-budget regressions and plan entry committed; runtime verification reported separately.

### 291. Account for repeated nested glyph references in aggregate budgets

- Add integer and precise expansion regressions where a parent references the same composite child twice and each child references the same simple leaf.
- Verify component accounting counts every traversed component occurrence rather than deduplicating glyph IDs.
- Verify leaf points are charged for each expansion occurrence, with exact aggregate component/point limits accepted and one-below limits rejected.
- Confirm both APIs produce the expected flattened point count.
- Status: repeated-reference budget regressions and plan entry committed; runtime verification reported separately.

### 292. Lock recursive depth and per-glyph component budget boundaries

- Add integer and precise tests for a three-level glyph chain: depth 2 succeeds exactly, while depth 1 rejects the leaf expansion.
- Add integer and precise tests for a composite with two direct component records: per-glyph limit 2 succeeds exactly, while limit 1 rejects the second record.
- Keep global aggregate budgets covered separately; these tests isolate the recursion-depth and local parser component-count boundaries.
- Status: exact-boundary and one-over-limit regressions committed; runtime verification reported separately.

### 293. Reject malformed composite records consistently during expansion

- Exercise both integer and precise expansion APIs against truncated component headers, truncated word arguments, truncated transform payloads, out-of-range component GIDs, and per-glyph component-count overflow.
- Reuse one malformed-input matrix so both APIs are held to the same rejection contract.
- Keep parser failures surfaced as errors rather than allowing partial or silently accepted composite geometry.
- Status: shared malformed-record regression matrix and plan entry committed; runtime verification reported separately.

### 294. Validate composite instructions, padding, and flag combinations through expansion

- Extend the shared integer/precise malformed-record matrix with truncated instruction lengths, instruction-byte budget overflow, non-zero trailing padding, reserved component flags, conflicting transform flags, and conflicting scaled/unscaled offset flags.
- Verify both public expansion paths consistently propagate composite parser rejection for these malformed encodings.
- Preserve parser-level focused coverage while ensuring the recursive expansion entry points cannot bypass validation.
- Status: shared expansion regression matrix and plan entry committed; runtime verification reported separately.

### 295. Cross-validate TrueType metrics and loca glyph counts

- Require metric-aware integer and precise expansion entry points to verify that loca glyph count matches maxp.numGlyphs before resolving any GID.
- Share one validation helper so both APIs reject mismatched parser inputs with the same diagnostic.
- Add regressions for both public metric-aware expansion APIs.
- Status: implementation, regression tests, and documentation committed; runtime verification not performed in this editing environment.



### 296. Transform inherited TrueType horizontal phantom points

- Resolve the selected component's left and right horizontal phantom points instead of copying its raw advance and side-bearing fields.
- Carry both phantom points through nested component matrices and XY placement offsets, then derive the composite advance width and left side bearing from the transformed positions and parent glyph xMin.
- Share the resolver between integer and precise metric-aware APIs and add matching scaled-component regressions.
- Resolve point-attached USE_MY_METRICS placement from the already assembled parent points and the selected child's transformed attachment point.
- Reuse the integer and precise component placement paths so phantom-point translation matches each outline expansion mode; cover both APIs with scaled point-attachment regressions.
- Status: XY-offset and point-attachment inheritance implemented with regression coverage; runtime verification not performed in this editing environment.



### 297. Preserve caller resource budgets during TrueType metric inheritance

- Normalize glyph expansion limits once and reuse the same effective options for outline expansion and USE_MY_METRICS Phantom Point resolution.
- Pass MaxGlyphBytes, MaxPoints, MaxContours, MaxInstructionBytes, MaxComponentsPerGlyph, MaxDepth, MaxTotalComponents, and MaxTotalPoints through recursive metric and point-attachment expansion.
- Prevent the metric pass from silently replacing caller-supplied aggregate limits with global defaults when it reconstructs preceding components to calculate point-attachment offsets.
- Status: shared option normalization and complete metric-path budget propagation implemented; runtime verification pending.


### 298. Fuzz TrueType path transforms and quadratic bounds

- Generate bounded, structurally valid path contours from arbitrary IEEE-754 bit patterns, including NaNs, infinities, subnormals, and extreme finite magnitudes.
- Assert successful affine transforms preserve segment count, keep all output coordinates finite, and do not mutate the source path.
- Assert every successful bounds result is finite and ordered; keep each generated fuzz case capped at 30 segments.
- Status: fuzz target and architecture documentation committed; runtime fuzzing and full-suite verification remain to be run.


### 299. Fuzz CIDFontType2 CID-to-GID stream parsing

- Exercise arbitrary CIDToGIDMap byte streams, including empty, odd-length, and arbitrary big-endian entries.
- Verify successful entries match the source stream exactly and the first CID beyond the map is absent.
- Verify odd-length streams and one-byte-short resource budgets are rejected, and parsing never mutates caller-owned input.
- Status: fuzz target and architecture/development documentation committed; runtime fuzzing and full-suite verification remain to be run.


### 300. Correct affine cancellation regression fixture

- Correct the cancellation test input so its X and Y source coordinates exercise the intended distinct products: X = 1.0000000000000002 and Y = 1.0.
- Keep the expected result as the fused residual of 1e16 × 1.0000000000000002 − 1e16 for both transformed axes.
- Preserve the production FMA implementation and strict equality assertion; do not weaken the numerical precision requirement.
- Status: regression fixture corrected and committed; local Go test execution is unavailable in the GitHub-only editing environment.


### 301. Preserve exact cancellation across all affine coordinate terms

- Replace nested FMA evaluation with a single high-precision accumulation of both products and the translation, rounding only once when converting the complete result to float64.
- Use sufficient binary precision to cover the exponent span of products formed from finite float64 inputs, including subnormal operands and maximum finite values.
- Retain regression coverage for a nonzero product residual and add exact cancellation coverage for equal, opposite products, including a translated cancellation case.
- Status: implementation and regression tests committed; standalone Go arithmetic checks passed for residual preservation, exact cancellation, and translated cancellation. Full repository test suite remains to be run.


### 302. Parse binary inline images in page content streams

- Parse the inline image dictionary between BI and ID, retaining decoded PDF name keys and typed values while enforcing the existing object, nesting, token, and dictionary-entry budgets.
- Consume exactly one required PDF whitespace separator after ID (treat CRLF as one line ending), preserve opaque binary image bytes, and resume content tokenization after an EI marker preceded by whitespace and followed by a delimiter.
- Add a configurable per-image byte ceiling (64 MiB default), platform-overflow guards, malformed-input checks, and regression coverage for binary bytes, false EI-like sequences, empty payloads, CRLF, multiple images, and subsequent operators.
- Expose inline-image dictionary/data through ContentOperation; leave codec decoding, XObject/image resource resolution, and rendering as separate follow-up work.
- Status: parser, lexer, public API, resource guards, tests, fuzz target, and architecture/README documentation committed; full-suite verification was reported by the user for the preceding numerical fix, not yet run for this inline-image change.


### 303. Fuzz the complete content-stream parser state machine

- Add a bounded fuzz target for arbitrary content-stream bytes, covering lexer/parser transitions across operands, nested arrays and dictionaries, operators, and inline-image framing.
- Assert parsing never mutates caller-owned input and every successful result respects operation, operand, inline-image byte, and inline-image dictionary-entry budgets.
- Seed valid operator streams, nested values, empty/multiple inline images, binary payloads, malformed ID framing, and excessive nesting.
- Keep this as an adversarial parser-state target alongside the focused inline-image payload fuzzer.
- Status: fuzz target committed; runtime fuzzing and full-suite verification remain pending.


### 304. Validate inline-image dimensions and packed sample budgets

- Add an internal image metadata boundary that normalizes inline-image dictionary abbreviations and validates positive integral dimensions, supported sample depths, image-mask constraints, and recognized device/Indexed color spaces.
- Compute packed row bytes and total uncompressed sample bytes with overflow-safe arithmetic, including sub-byte sample packing.
- Enforce pixel and sample-byte ceilings before any pixel/sample allocation; explicitly distinguish sample-layout estimates from compressed input length and codec-decoder peak memory.
- Reject alias collisions, malformed Indexed parameters, unsupported color spaces, and invalid dimensions rather than guessing.
- Status: metadata validation, supported stream-filter integration, and focused regression/fuzz tests committed. JPEG/JPEG2000/JBIG2 codec decoding, XObject/resource resolution, color conversion, and pixel production remain unimplemented; runtime verification is pending.


### 305. Connect inline-image filters to bounded sample decoding

- Normalize inline-image /Filter and /DecodeParms values, including standard filter abbreviations and aligned parameter arrays.
- Reuse the existing content-stream filter pipeline for Flate, LZW, RunLength, ASCIIHex, and ASCII85 decoding rather than implementing duplicate codecs.
- Validate DecodeParms integer values and reject unknown keys, malformed arrays, and unsupported filters.
- Bound encoded input and decoded sample bytes, expose a caller reservation callback for aggregate temporary filter/predictor memory, then require the decoded result to match the dimension-derived packed sample length exactly.
- Status: filter parsing, Flate/PNG-predictor integration, output-length checks, regression tests, and a filter-parser fuzz target committed. JPEG-family/JBIG2 image codecs, color conversion, resource resolution, and runtime test execution remain pending.


### 306. Convert decoded inline-image samples to RGBA pixels

- Expand packed 1/2/4/8/16-bit samples row-by-row, respecting byte padding at each row boundary.
- Apply the image Decode array and convert DeviceGray, DeviceRGB, DeviceCMYK, and Indexed palette samples to RGBA8.
- Validate sample/spec consistency and bound the output allocation before creating the pixel buffer.
- Keep image-mask painting outside this layer because the mask's paint color comes from graphics state; reject it explicitly rather than inventing a color.
- Add regressions for Decode inversion, sub-byte packing, Indexed palettes, malformed arrays, sample lengths, and output budgets.
- Status: conversion API, regression tests, and bounded sample-conversion fuzz target committed; runtime Go verification remains pending.


### 307. Provide an end-to-end bounded Inline Image RGBA entry point

- Compose supported filter decoding, exact packed-sample validation, and RGBA8 conversion behind `DecodeInlineRGBA`.
- Keep encoded/filter scratch budgets independent from the final pixel-output budget.
- Return caller-owned pixel storage and expose both budget groups through options.
- Add an end-to-end regression covering dimensions, pixel values, and output-budget rejection.
- Status: API and regression test committed; runtime Go verification remains pending.


### 308. Add immutable display images and bounded tile rasterization

- Add a defensive-copy RGBA image object with private pixel storage and explicit dimensions.
- Allow `KindImage` display commands to carry the immutable image snapshot.
- Rasterize image pixels into caller-owned tiles using affine inverse mapping and nearest-neighbor sampling.
- Composite straight-alpha source pixels over the destination; leave pixels outside the transformed image unchanged.
- Validate dimensions, integer arithmetic, tile buffers, transform invertibility, and finite transformed coordinates before writes.
- Add ownership, transform, tile-offset, alpha, command dispatch, and fuzz regressions.
- Status: display primitive, command payload, tests, and documentation committed; PDF content-stream/resource integration and runtime Go verification remain pending.


### 309. Bound immutable RGBA image snapshot allocation

- Add `RGBAImageOptions.MaxBytes` and `NewRGBAImageWithOptions`.
- Keep `NewRGBAImage` as a convenience constructor with a 512 MiB default.
- Validate exact pixel length and integer arithmetic before copying.
- Reject snapshots above the configured copy budget before allocation.
- Add exact-budget acceptance and over-budget rejection tests.
- Status: implementation, regression test, and documentation committed; runtime Go tests and vet remain to be run.

### 310. Reject inline DecodeParms dictionaries without filters

- Treat a dictionary-valued inline-image `/DecodeParms` as invalid unless a
  corresponding `/Filter` is declared; accept both full and abbreviated keys
  through the existing normalization path.
- Return a descriptive parse error before indexing per-filter parameter
  storage, avoiding a panic on malformed content.
- Preserve null DecodeParms as a no-op when no filter exists.
- Add regression coverage for both `DecodeParms` and `DP` spellings.
- Status: implementation, regression tests, and architecture documentation
  committed; runtime Go verification remains pending.

### 311. Decode supported page Image XObject resources

- Resolve a named page `/XObject` resource and validate the indirect stream
  and `/Subtype /Image` boundary.
- Resolve only consumed metadata fields under bounded reference/node/copy
  limits; do not recursively expand unrelated soft-mask graphs.
- Reuse the existing stream filter chain and packed-sample-to-RGBA converter.
- Bound encoded bytes, decoded sample bytes, pixel count, and final RGBA bytes.
- Reject image masks, `/Mask`, `/SMask`, and unsupported codecs/color spaces
  explicitly until their graphics-state and color semantics are implemented.
- Add raw RGB, Flate, output-budget, subtype, mask, and caller-ownership tests.
- Status: decoding API, regression tests, LZW EarlyChange support, and
  architecture documentation committed; runtime Go verification remains pending.
- Remaining integration: interpret `Do` placement/CTM and emit operator-ordered
  `KindImage` commands in the page DisplayList.

### 312. Correct PNG predictor regression fixture

- Keep the three-pixel RGB image width, `/Colors 3`, and `/Columns 3` consistent; the encoded fixed-PNG-predictor row contains nine sample bytes.
- Preserve strict predictor row-length validation; do not weaken malformed-row rejection to accommodate an inconsistent fixture.
- Verify expected Sub-filter reconstruction and decoded sample length in `TestDecodeInlineSamplesFlateAndPNGDecodeParms`.
- Status: fixture and architecture note committed; user-side `go test ./...` and `go test -race ./...` rerun required. The reported `go vet ./...` passed, but it does not execute tests.

### 313. Fix inline DecodeParms validation and PNG Sub fixture

- Validate non-null `/DecodeParms` before the no-`/Filter` early return;
  dictionary and array values require a filter, while null remains a no-op.
- Preserve both full and abbreviated key coverage.
- Correct the Predictor 11 fixture to encode Sub-filter deltas, and assert
  parsed Predictor, Colors, Columns, and BitsPerComponent values directly.
- Add a null DecodeParms/no Filter acceptance regression test.
- Status: parser fix, corrected predictor fixture, regression tests, and
  architecture note committed; rerun Go tests and race tests required.

### 314. Trace image XObject placement operators

- Add an ordered trace of page-content `Do` operators with resource names,
  byte offsets, and the CTM active at each invocation.
- Interpret and validate `q`, `Q`, and `cm`; reject malformed operands,
  stack underflow, unbalanced saves, non-finite transforms, and depth overflow.
- Keep resource resolution, decoding, Form recursion, clipping, and display
  list emission explicitly out of this trace-only stage.
- Status: trace API, focused ordering/CTM tests, and architecture note committed;
  Go test and race verification pending.

### 315. Fix inline DecodeParms compile regression

- Remove the unused type-switch binding in the no-Filter DecodeParms validation
  branch; the branch only needs to discriminate the dynamic type.
- Status: source fix committed; user-reported `go test ./...`,
  `go test -race ./...`, and `go vet ./...` all pass.

### 316. Integrate Image XObjects into page DisplayLists

- Resolve each page `Do` resource subtype and decode Image XObjects into
  immutable RGBA display images.
- Map top-to-bottom sample coordinates through the PDF image unit square and
  active CTM; preserve content offsets for stable path/text/image ordering.
- Carry active clipping regions into image commands and enforce them during
  RGBA command rasterization.
- Keep Form XObject recursion and image-mask/soft-mask processing explicitly
  outside this increment.
- Status: image display-list builder, combined-list integration, clip-aware
  rasterization, and focused tests committed; user-reported full
  `go test ./...`, `go test -race ./...`, and `go vet ./...` all pass.

### 317. Parse Form XObject content streams

- Resolve named page Form XObjects and validate the required /BBox and
  optional six-number /Matrix (identity when omitted).
- Decode and parse Form streams using the bounded content filter/parser path.
- Resolve a Form's own /Resources dictionary; inherit invoking page resources
  when /Resources is absent.
- Keep nested Do execution, Form CTM composition, BBox clipping, recursion and
  cycle limits, and DisplayList emission for the next integration increment.
- Status: parsing API and focused tests committed; local Go verification pending.


### 318. Trace Form XObject invocation placement

- Add a bounded Form-local interpreter for `q`, `Q`, `cm`, and `Do`.
- Compose the invoking CTM with the Form /Matrix before interpreting operators.
- Preserve nested XObject resource names and source offsets in trace records.
- Validate operands, finite matrix arithmetic, stack underflow/unbalanced saves, and configurable graphics-state depth.
- Carry the enclosing Form's BBox and its fixed invocation-time transform on every child invocation, independent of later Form-local CTM changes.
- Validate the BBox before emitting invocation records.
- Keep resource resolution, recursive Form expansion, nested clip-stack composition, and DisplayList emission outside this trace-only increment.
- Status: implementation, focused matrix/order/state/limit/BBox regression tests, and architecture documentation committed; runtime Go verification pending.


### 319. Preserve decoded-byte budget error classification

- Distinguish decoded-output budget exhaustion from malformed stream syntax in the content decoder.
- Expose a stable sentinel for the unfiltered-stream budget path and map it to the public `ErrResourceLimit` classification.
- Add decoder-level and Form XObject regression coverage.
- Status: sentinel, public error classification, and focused regression tests committed; runtime Go verification pending.


### 320. Retain Form resource scopes and share XObject lookup

- Keep the resolved Form /Resources dictionary private on the parsed Form snapshot, including inherited page resources when /Resources is absent.
- Extract named /XObject lookup into a scope-based resolver used by page Form parsing and future nested traversal.
- Validate missing categories, invalid category types, missing names, and non-reference entries.
- Add regression coverage proving Form-local lookup does not leak page-only XObjects when the Form defines its own resource scope.
- Status: implementation, focused resource-scope tests, and architecture documentation committed; runtime Go verification pending.


### 321. Parse child Form streams from parent resource scopes

- Separate Form stream validation, dictionary parsing, content decoding, and operation conversion from page-index resource lookup.
- Add an internal child-Form parser that resolves names through the parent Form's private /Resources scope and applies PDF resource inheritance.
- Add a nested-Form fixture proving that a child Form resolves and parses through its parent's resource dictionary.
- Status: shared stream parser, child-Form parsing primitive, focused regression test, and architecture documentation committed; runtime Go verification pending.


### 322. Correct Form budget classification and matrix overflow regression

- Reject unfiltered Form streams whose already-decoded bytes exceed MaxDecodedBytes before copying.
- Preserve the resource-limit error classification at the Form parsing boundary.
- Correct the matrix regression fixture to compose a finite large caller matrix with a scale of two, producing a real floating-point overflow rather than multiplying by identity.
- Status: source and regression fixture committed; runtime Go verification pending.


### 323. Recursively trace page Form XObject trees

- Add a cancellable page-level XObject tree walker that resolves each Do through the active resource scope and recursively expands Form streams.
- Preserve invocation order, CTM, subtype, and nesting depth.
- Detect cyclic indirect Form references and bound recursion depth, total XObject count, and cumulative decoded Form bytes.
- Add a regression test where a Form resolves an Image only through its own /Resources dictionary.
- Added focused checks for both depth and total-object ceilings. An exhausted cumulative byte budget now stops before parsing another Form (zero remaining is not treated as the public API's default budget).\n- Status: implementation and focused regression tests committed; runtime Go verification pending.


### 324. Harden Form matrix finiteness checks

- Use an explicit six-coefficient finite check at Form tracing boundaries and after matrix composition.
- Strengthen the overflow regression to assert the documented malformed-PDF classification; cover positive infinity, negative infinity, and NaN.
- Status: committed; runtime Go verification pending.


### 325. Repair Form child-resource test PDF fixture

- Stop mutating serialized PDF bytes after xref offsets and startxref have been generated.
- Add a fixture helper that accepts the complete child XObject object bytes, so the child Form is present when object offsets and xref entries are built.
- Status: verified by the user-reported full `go test ./... -json -timeout=300s`, `go test -race ./...`, and `go vet ./...` passes after the fixture guard landed.


### 326. Preserve Form invocation BBox clips in recursive XObject traces

- Extend each recursive XObject invocation record with the enclosing Form's /BBox and the fixed invocation-time transform that maps the BBox into caller user space.
- Propagate the clip context independently of later Form-local CTM changes; page-root invocations carry an empty clip and identity transform.
- Reject negative decoded-byte budgets before starting page-content tracing.
- Add regression coverage for nested image clip metadata, root clip defaults, and invalid budget classification.
- Status: implementation, regression tests, and documentation committed; covered by the user-reported full test, race, and vet passes.


### 327. Preserve the complete ancestor Form clipping stack

- Add an ordered clip-stack snapshot to each recursive XObject invocation, retaining every enclosing Form `/BBox` from outermost to innermost.
- Keep the existing nearest-clip fields unchanged for source compatibility.
- Capture each clip transform at its Form invocation boundary so child-local `cm` operations cannot move ancestor clips.
- Add a two-level Form-to-Form-to-Image regression fixture with distinct matrices and BBoxes.
- Status: implementation, regression fixture, and documentation committed; covered by the user-reported full test, race, and vet passes.


### 328. Guard generated Form test fixture xref pointers

- Add a regression test that parses the generated fixture's final `startxref` value and verifies it points at the actual classic xref table.
- Keep child Form object bytes in the fixture object list before offsets and xref entries are calculated; never mutate serialized bytes after xref generation.
- Status: regression guard committed; covered by the user-reported full test, race, and vet passes.


### 329. Trace and emit Form-local vector paths

- Generalize path interpretation to accept an initial CTM and inherited clip intersection while preserving the page-path identity-state entry point.
- Add Form-local path tracing with caller CTM × Form /Matrix composition and an invocation-time /BBox clip that survives balanced q/Q operations.
- Add a path-only Form DisplayList builder with explicit boundaries: nested XObjects and text are not emitted by this API.
- Cover matrix composition, transformed BBox corners, inherited clip lifetime, DisplayList clip propagation, and non-finite matrix rejection.
- Status: implementation and regression tests committed; covered by the user-reported full test, race, and vet passes.


### 330. Recursively emit nested Form vector paths

- Add a cancellable page-level builder that expands page-invoked Form XObjects through each Form's own resource scope.
- Merge each Form's vector path commands with child Form invocations in source operator order, retaining the hierarchical list order even though byte offsets remain local to each content stream.
- Compose caller CTM, Form /Matrix, and Form-local cm state once for each level.
- Carry the complete ancestor Form /BBox clip stack into descendant path commands.
- Bound recursion depth, Form count, cumulative decoded Form bytes, and per-path flattening; detect cyclic Form references and honor context cancellation.
- Keep Image XObject and text painting explicitly outside this path-only API. Path clips established by ordinary clipping operators in an ancestor Form are not yet propagated across Do boundaries.
- Status: implementation and focused nested ordering/clip/limit tests committed; runtime Go verification pending.


### 331. Merge recursive Form paths into page Combined DisplayList

- Anchor every path emitted by a Form subtree to its root page `Do` offset while retaining stable hierarchical paint order inside the subtree.
- Include recursive Form path commands in `BuildPageCombinedDisplayList` and its display-space counterpart.
- Preserve Form BBox and Form-local active clips when replaying page-level q/Q and path clipping state, without duplicating page-path clips.
- Verify root and nested Form commands survive combined-list assembly and retain page-invocation ordering metadata.
- Keep Form-local image/text expansion and ordinary ancestor path clipping across nested Do boundaries as explicit remaining work.
- Status: implementation and focused integration regression committed; runtime Go verification pending.


### 332. Resolve duplicate Form path method declarations

- Keep the public `FormXObject.TracePaths` and `BuildPathDisplayList` declarations in `form_path_display.go` as the single API definitions.
- Retain the recursive implementation's private `tracePathsWithClips` helper for ancestor BBox clip propagation.
- Delegate the public TracePaths method to that helper with an empty inherited clip stack, so single-Form and recursive Form paths share one implementation.
- Status: duplicate declarations removed and source-level declaration count checked; Go build/test verification pending.


### 333. Normalize recursive Form test source after illegal backslash report

- Rewrote the recursive Form display test file with normalized LF line endings and trimmed trailing whitespace.
- Rechecked the package/import header and confirmed there are no backslash characters in its first 15 lines; the import declaration is plain Go syntax.
- Retained the recursive Form path and Combined DisplayList regression cases.
- Status: source normalization committed; runtime Go test, race, and vet verification pending.


### 334. Expose recursive Form paths in display space

- Add cancellable and convenience `BuildPageFormPathDisplayListForDisplay` APIs.
- Keep path contours and captured Form BBox clips in page default user space; attach the checked page User-to-Display transform exactly once to each emitted command.
- Reuse the dedicated Form display-space builder from `BuildPageCombinedDisplayListForDisplay` instead of duplicating transform attachment logic.
- Add a regression comparing user-space and display-space command geometry, transform metadata, and preserved Form clip count.
- Status: implementation and regression committed; user-side focused/full/race/vet verification pending.


### 335. Share Image XObject stream decoding across resource scopes

- Extract the bounded Image XObject stream decoder from page-resource lookup into a package-private helper that accepts an already-resolved stream and indirect reference.
- Preserve the existing subtype, mask, encoded-byte, metadata-reference, filter, sample, RGBA-output, and cancellation checks in the shared helper.
- Keep the public page decoder responsible for page resource lookup and delegate actual stream decoding to the shared path.
- Establish the reuse boundary needed for nested Form-local `/XObject` resources without weakening the existing decoder limits.
- Status: refactor committed; runtime Go focused/full/race/vet verification pending. Recursive Form image emission is still a separate next increment.

### 336. Emit images from recursive Form XObjects

- Add cancellable and convenience page APIs for recursive Form-local Image XObject DisplayList emission, plus display-space wrappers.
- Resolve child images against the active Form's own /Resources dictionary and reuse the bounded shared Image XObject stream decoder.
- Compose nested Form invocation CTMs and image pixel transforms into page user space; retain every enclosing Form /BBox clip from outermost to innermost.
- Bound Form decoding, nesting, total XObject visits, and image decoding; honor context cancellation and report unsupported XObject subtypes explicitly.
- Add regression coverage for Form-local image lookup, transformed image bounds, root BBox clipping, cancellation, and object budgets.
- Scope: this dedicated builder does not yet merge Form-local images with Form paths/text into one correctly interleaved paint stream, nor propagate ordinary Form path clipping across nested Do boundaries.
- Status: implementation, tests, and documentation committed; runtime Go verification pending.

### 337. Include recursive Form images in the page Combined DisplayList

- Invoke the bounded recursive Form image builder from both user-space and display-space combined-list APIs.
- Preserve decoded RGBA payloads, composed image transforms, and Form BBox clip snapshots through combined clip-state replay.
- Add an end-to-end regression using a Form-local XObject image and assert that the combined list contains the image command and its inherited clip.
- Keep the known ordering boundary explicit: Form path and image subtrees currently share the root page invocation offset, so their relative paint order within one Form subtree is not yet reconstructed. Form-local text and ordinary ancestor path clipping across nested invocations remain follow-up work.
- Status: implementation and regression committed; runtime Go verification pending.


### 338. Remove duplicate Form PDF test fixture declarations

- Reuse the existing package-level `formXObjectPDFForTest` and `formXObjectPDFForTestWithChildObject` helpers from `image_xobject_test.go`.
- Remove the duplicate helper implementations from `form_image_display_test.go`; keep the Form image and combined-display-list regression tests unchanged.
- This repairs the package build failure reported by the focused test, full test, race, and vet commands.
- Status: source fix committed; Go commands still require execution in a Go-enabled environment.


### 339. Preserve hierarchical paint order across recursive Form paths and images

- Add a hierarchical `PaintOrder` key to DisplayList commands while retaining `ContentOffset` as the page-stream offset used for page-level graphics-state replay.
- Record each Form-local paint operator and nested `Do` invocation offset as a traversal key, so parent commands before and after a nested Form sort around child commands correctly.
- Apply the same key scheme to Form-local Image XObjects and merge combined display lists by hierarchical paint order rather than grouping all Form paths before all Form images.
- Add regression coverage for stable lexicographic ordering across parent paths, nested Form content, and image events.
- Form-local text emission and propagation of ordinary Form-local path clips across nested XObject boundaries remain separate follow-up work.
- Status: implementation and focused regression committed; Go runtime verification must be performed in a Go-enabled environment.


### 340. Propagate ordinary Form path clipping across nested Do boundaries

- Extract Form BBox path-clip construction into a reusable checked helper.
- Replay Form-local q/Q and completed W/W* clipping paths up to each nested Do operator.
- Pass the resulting inherited clip intersection into child Form path tracing, preserving parent BBox, parent path clips, and child BBox order.
- Add a regression where a parent Form establishes a rectangular W n clip before invoking a child Form, and assert all three clip regions reach the child path command.
- Reuse the same clip-state replay for Form-local Image XObjects, including parent W/W* clips and all ancestor BBoxes; flatten inherited image clips under an aggregate segment budget.
- Add nested Form image regression coverage proving a parent W n clip reaches a descendant image.
- Form-local text still needs to consume this inherited ordinary-clip state as the recursive traversal is unified.
- Status: path and image propagation implementation and focused regressions committed; runtime Go verification pending.


### 341. Bound aggregate retained image pixels in DisplayLists

- Add `ImageXObjectOptions.MaxTotalPixelBytes` with a documented 512 MiB default, separate from the per-image `MaxPixelBytes` limit.
- Enforce the aggregate budget while emitting page-level and recursive Form image commands, reducing each image decoder's pixel allowance to the remaining budget before allocation.
- Share one aggregate budget between page images and recursive Form images in both user-space and display-space combined builders.
- Release temporary decoded pixel references after the immutable DisplayList image takes its defensive copy.
- Add a regression proving a single image that exceeds the aggregate budget fails with `ErrResourceLimit`.
- Clarify that this bounds retained RGBA payloads, not every codec temporary allocation.
- Status: source, regression, README, and architecture updates committed; Go runtime tests remain pending because this session has no network-enabled Go checkout.


### 342. Verify aggregate image budget across repeated Form invocations

- Add a regression where two Form-local `Do` operators reference the same 1×1 Image XObject.
- Assert that a 7-byte aggregate budget rejects the second retained 4-byte RGBA image with `ErrResourceLimit`.
- Assert that an 8-byte budget accepts both commands, proving exact-boundary behavior.
- Keep the test focused on retained DisplayList payload accounting; codec temporary allocations remain outside this budget's guarantee.
- Status: regression test committed; runtime Go verification pending.


### 343. Resolve fonts from Form XObject resource scopes

- Extract shared Type 0 and simple-font assembly into resource-scope helpers used by both page and Form APIs.
- Add cancellable `Document.FormType0FontContext` / `FormType0Font` and `FormSimpleFontContext` / `FormSimpleFont` APIs.
- Resolve fonts only from the parsed Form's effective `/Resources /Font` dictionary, including inherited resources when the Form omits `/Resources`.
- Bind parsed Form snapshots to their originating Document and reject attempts to resolve their indirect references through a different Document.
- Add end-to-end regressions for Form-local simple and Type 0 font dictionaries, widths, Identity CID/GID mapping, inherited resources, cancellation, missing names, and foreign-document use.
- Scope: this batch establishes safe Form-scoped font assembly; recursive Form text interpretation and glyph DisplayList emission remain follow-up work.
- Status: implementation, tests, and architecture notes committed; Go runtime verification pending because the environment cannot resolve github.com for a checkout.


### 344. Trace text operators in Form XObject streams

- Extract the page text operator interpreter into a shared operation-stream engine with injected font resolvers.
- Add `Document.TraceFormText` using Form-local Simple Font and Type 0 resource scopes.
- Compose caller CTM and Form `/Matrix` before Form-local `cm` operators; preserve local text coordinates and transformed device positions.
- Preserve page TracePageText behavior and graphics-state style attachment.
- Add regressions for Form-local simple-font glyph decoding, advances, caller transform composition, default glyph stroke state, foreign-Document rejection, and non-finite transforms.
- Correct the nested Form clip regression to inspect flattened `display.ClipRegion.Contours` and repair double-escaped newline sequences in the affected PDF fixtures.
- Scope: this batch adds direct Form glyph tracing; recursive nested Form glyph expansion and unified DisplayList text emission remain follow-up tasks.
- Status: source, tests, README, and architecture notes committed; Go runtime verification pending.


### 345. Capture Form-local line graphics state on text glyph events

- Add a bounded Form-stream graphics-state trace for q/Q, cm, w, J, j, M, and d.
- Attach the resulting stroke snapshots to TraceFormText glyph events, preserving PDF defaults and q/Q restoration.
- Add a Form fixture that exercises line width, cap, join, miter limit, dash array, and dash phase.
- Keep Form /ExtGState (gs), recursive nested Form text expansion, and glyph-outline DisplayList emission explicitly out of scope for this batch.
- Status: implementation, focused regression fixture, and documentation committed; Go runtime verification remains pending.

### 346. Harden Form PDF test dictionary construction

- Replace raw delimiter-count heuristics with a nesting-aware scan for the root Form dictionary terminator.
- Ignore dictionary delimiters inside PDF literal strings, including escaped characters and nested parentheses.
- Support both complete dictionaries and open dictionary prefixes before inserting the stream /Length entry.
- Add focused regression cases for nested dictionaries, open prefixes, and literal strings containing `>>`.
- Keep the production path-display filters for non-painting `W n` paths in both generic conversion and recursive Form event merging.
- Status: fixture helper and regression tests committed; Go runtime verification remains pending because this environment cannot run a checkout.

### 347. Complete PDF lexical boundaries in Form test dictionary helper

- Extend the nesting-aware root-dictionary scan to ignore PDF comments through end-of-line.
- Ignore hexadecimal strings so embedded angle-bracket bytes cannot affect dictionary depth.
- Preserve literal-string nesting and escaped-character handling.
- Add regressions for comment text containing a fake dictionary close and hex strings containing encoded delimiter bytes.
- Status: implementation and focused regression cases committed; runtime verification remains pending because this environment cannot resolve github.com for a Go checkout.

### 348. Emit glyph DisplayLists for Form text

- Extract the shared glyph-outline emission pipeline so page and Form text use the same TrueType outline conversion, rendering-mode handling, text clipping, and aggregate segment limits.
- Add `BuildFormTextDisplayList`, resolving fonts through the Form resource scope and using the Form's traced text events.
- Attach the transformed Form /BBox clip to emitted glyph commands, including invisible text commands that still participate in text extraction/accessibility.
- Add regression coverage for empty Form text, foreign-Form and non-finite-transform rejection, and an invisible glyph with a caller-transformed Form /BBox clip.
- Scope: this API handles text within one Form; recursive nested-Form traversal and inherited caller clipping still require integration into the combined recursive DisplayList pipeline.
- Status: code and focused tests committed; Go runtime verification remains pending.

### 353. Merge page-invoked Form text into combined DisplayLists

- Add a page-level Form text emitter that resolves each page Do invocation in its resource scope and reuses BuildFormTextDisplayList for glyph outline, rendering-mode, and Form BBox behavior.
- Assign each Form glyph a hierarchical paint key rooted at the page invocation offset, allowing Form text to interleave with page and Form path/image commands.
- Preserve Form-local glyph clipping when the combined page clip replay adds inherited page clipping; avoid replacing the Form BBox/text clip stack.
- Attach the checked page user-to-display transform in the display-space combined builder.
- Add an end-to-end regression for invisible Form text, Form BBox clip retention, and hierarchical paint keys.
- Scope: this first integration handles page-invoked Forms; recursively invoked child-Form text and inherited nested Form clip state remain follow-up work.
- Status: implementation and regression committed; runtime Go verification pending.

### 352. Validate DisplayList budgets before page tracing

- Introduce a shared option validator for flattening tolerance and per-path segment limits.
- Invoke it at both public page DisplayList entry points before page lookup, content parsing, or path tracing, avoiding expensive work and ensuring invalid caller options take precedence over document-content errors.
- Retain the lower-level validation in the synthetic-path conversion helper so internal callers cannot bypass the contract.
- Cover zero, negative, NaN, and infinite tolerances, negative segment limits, and the documented zero-as-default segment budget.
- Status: implementation and regression tests committed; runtime Go verification pending.

### 351. Harden DisplayList regression diagnostics

- Expand invalid flatten-option coverage to zero, negative, NaN, and positive/negative infinity, and assert the public error category.
- Validate negative segment budgets at the same conversion boundary.
- Guard the Bézier control-hull regression against empty command lists and nil path payloads so filtering regressions fail with actionable assertions instead of panicking.
- The current `main` implementation already validates options before filtering and retains unpainted/unclipped path geometry; this item hardens regression detection for stale or regressed implementations.
- Status: regression tests updated; runtime Go verification pending.

### 350. Validate DisplayList flatten options independently of path emission

- Validate flattening tolerance and segment limits at the DisplayList conversion boundary before iterating or filtering paths.
- Keep invalid caller options observable for empty input and clip-only paths, which otherwise emit no paint commands and could bypass per-path validation.
- Add regression coverage for empty and clip-only inputs with zero tolerance and negative segment limits.
- Preserve the existing distinction between clip-only paths and unpainted/unclipped geometry.
- Status: implementation and focused regression tests committed; runtime Go verification pending.

### 349. Correct DisplayList path filtering regression

- Narrow the clip-only suppression condition to paths explicitly marked `Clip=true` with no fill or stroke paint.
- Preserve geometry for paths whose fill/stroke flags are both unset but which are not clipping paths; this maintains the existing helper contract and ensures invalid flatten options are still validated for those paths.
- Add regression tests for unpainted/unclipped path geometry and explicit clip-only path suppression. The existing Bezier control-hull and invalid-tolerance tests exercise the reported failures directly.
- Status: source and regression tests committed; runtime test execution must be confirmed separately.


### 374. Reject unsupported PDF predictor values

Filter-chain validation now rejects predictor values outside the PDF-supported
set before decoding a stage. Zero remains the API's default (equivalent to
Predictor 1); 1, TIFF Predictor 2, and PNG Predictors 10 through 15 remain
accepted. Negative values and reserved values 3 through 9 or above 15 can no
longer silently bypass predictor processing. Regression tests cover rejected
and accepted values on LZW streams.


### 375. Reject unsupported predictor/filter combinations before decoding

- Validate predictor values and their filter-stage compatibility before decoding each stage.
- Reject TIFF/PNG predictor parameters on ASCIIHex, ASCII85, RunLength, and unsupported filters before allocating or reserving decoded output.
- Preserve Flate/LZW aliases and existing predictor value validation.
- Add regression tests proving incompatible combinations fail before malformed input is inspected or decoded-byte budget reservations occur.
- Status: implementation, regression tests, and architecture documentation committed; Go runtime verification remains pending in this session.


### 376. Validate LZW EarlyChange placement and value before decoding

- Reject an explicit EarlyChange parameter on non-LZW filter stages instead of silently ignoring it.
- Validate explicit LZW EarlyChange values as exactly 0 or 1 in the common pre-decode filter-parameter validator.
- Preserve the omitted-parameter default of 1 and both LZW aliases.
- Add regressions for all supported non-LZW filter names/aliases and negative, reserved, and oversized EarlyChange values; assert rejection precedes decoded-buffer reservations.
- Status: implementation, regression tests, and architecture documentation committed; runtime Go verification remains pending in this session.


### 377. Validate object-stream DecodeParms against Filter

- Reject /DecodeParms when an object stream has no /Filter, rather than silently ignoring a parameter dictionary.
- Reject the LZW-only /EarlyChange parameter when the supported object-stream filter is /FlateDecode.
- Keep the existing Predictor=1-only object-stream policy and perform parameter compatibility checks before opening zlib.
- Add focused regressions for both invalid dictionary combinations.
- Status: implementation, regression tests, and architecture documentation committed; Go runtime verification remains pending in this session.


### 378. Fuzz object-stream header and member parsing

- Add a bounded Go fuzz target for attacker-controlled object-stream bytes and /N, /First, and requested-index metadata.
- Seed valid single- and multi-member streams plus empty and impossible headers.
- Cap fuzz input, object count, and decoded-byte budget to focus on parser correctness and panic resistance.
- Status: fuzz target and architecture documentation committed; execute `go test ./internal/syntax -run=^$ -fuzz=FuzzParseObjectStreamDecoded` locally for extended fuzzing.


### 383. Align combined clipping replay call sites

- Remove a duplicate short declaration in the display-space combined-list builder that prevented compilation.
- Update every clipping replay call to pass the page path trace, graphics-state depth, and segment budget explicitly.
- Update focused tests to model page clipping with `PathPaint` clip events, matching the production replay contract where clip-only paths need not be visible paint commands.
- Preserve Form-local image clips while prepending replayed page clips and retain segment-budget coverage.
- Status: source and regression-test updates committed; runtime Go verification remains pending in this session.


### 384. Stabilize recursive Form traversal regressions

- Align cancellation checkpoint assertions with the current post-trace checks in recursive Form image traversal.
- Correct the nested-Do path test to count only painted paths; a clipping-only parent path is retained as graphics state, not emitted as a paint command.
- Keep explicit assertions that nested paths inherit the parent BBox and q-scoped path clip, and that Q restores the parent clip before the next invocation.
- Status: regression tests and documentation committed; runtime `go test -race ./...` verification remains pending.


### 385. Prevent stale-checkout regression reports

- Add `scripts/test-main-race.sh`, which fetches `origin/main`, creates a detached temporary worktree at the fetched commit, and runs the race suite there.
- Add `make race-main` as the supported entry point. The caller's existing worktree and uncommitted changes are preserved.
- Print the exact tested commit before running Go tests so failure reports can be tied to a reproducible source revision.
- Status: clean-worktree verification runner committed; execution still requires a Go-enabled checkout with GitHub access.


### 386. Add clean-main standard test entry point

- Add `scripts/test-main.sh` to fetch `origin/main`, create a detached temporary worktree, print the exact commit, and run `go test ./... -json -timeout=300s`.
- Add `make test-main` so standard verification does not depend on a potentially dirty or stale caller worktree.
- Preserve the caller's local changes and clean up the temporary worktree on exit.
- Status: runner and Makefile target committed; runtime test execution requires a Go-enabled checkout with GitHub access.


### 387. Fix duplicate page-clip test variable

- Rename the page-space contour fixture in `TestApplyCombinedClipStatePreservesFormImageClips` to `pageClipContour`, keeping the `PathPaint` replay event named `pageClip`.
- Preserve the regression's distinct checks for the page clip geometry and the Form-local clip stack.
- Status: compile-time name/type collision fixed and committed; Go test execution remains unverified in this session.


### 388. Make page-clip regression fixtures unambiguous

- Rename the page-space `PathPaint` fixture in `TestApplyCombinedClipStatePreservesFormImageClips` to `pageClipPaint`, distinct from the page contour fixture.
- Keep the geometry fixture and the replay event explicitly separate so stale or partially synchronized test edits cannot reintroduce a Go short-declaration/type collision.
- Status: change committed; execution of Go tests is not available through the GitHub file-editing interface and remains to be verified in a local checkout.


### 389. Replay clipping commands at the correct paint boundary

- Apply a display path's clipping region only after that path command has captured its own active clip stack, so a path is not clipped by itself.
- Preserve q/Q restoration while applying ordinary display-list clip commands to subsequent glyph, path, and image commands.
- Treat a page PathPaint trace at the same source offset as the matching display path as one event, avoiding duplicate active regions and double-counted segment budgets.
- Correct the Form-image fixture so its ordinary preceding path is not incorrectly marked as a clip; move the image after the page clip event to test the intended page/Form intersection.
- Status: implementation and focused regression updates committed; Go test execution remains pending in a Go-enabled checkout.


### 390. Preserve page-trace clip scope across q/Q

- Consume page PathPaint clip events before applying a q or Q operator at a later source offset, so clips created inside a saved graphics state are discarded by the matching restore.
- Keep same-offset clip events deferred until after their matching display command, preserving the rule that a clipping path does not clip its own paint operation.
- Add a regression with an outer page clip and a nested clip inside q/Q; verify the post-Q glyph retains only the outer clip.
- Status: implementation, focused regression, and development-plan entry committed; Go runtime verification remains pending.


### 391. Assert canonical closed-contour representation for replayed page clips

- The Form-image clip regression now expects a three-vertex triangle with `Closed: true`, matching the canonical contour representation emitted by path flattening.
- Keep the assertion that the page clip is prepended before the preserved Form-local clip, including independent point-origin checks for both regions.
- The latest CI run for the previous commit passed the other clipping regressions on Windows and Linux; this assertion correction addresses the sole remaining CI failure.
- Status: regression assertion and plan update committed; CI verification pending.


### 392. Run the Go race detector in continuous integration

- Add a Linux-only CI step for `go test -race ./... -timeout=60s` after the normal cross-platform test step.
- Keep Windows validation on the ordinary test suite; the race-detector step is explicitly scoped to Ubuntu.
- This makes race regressions observable on the exact committed `main` revision rather than relying only on developer-local output.
- Status: CI workflow and development plan updated; validation pending.



### 393. Ensure clean-main test worktrees are fully removed

- Update both `scripts/test-main.sh` and `scripts/test-main-race.sh` cleanup traps to return to the caller's repository before removing the detached worktree.
- Git cannot reliably unregister a worktree while the invoking shell's current directory is inside that worktree; previously the cleanup could fall through to deleting the temporary directory while leaving stale worktree metadata.
- Keep signal handling routed through the EXIT cleanup path and preserve the caller's uncommitted files.
- Status: both scripts and this development-plan entry committed; shell/runtime verification remains pending in a Go-enabled checkout.



### 394. Bound retained clipping snapshots during combined DisplayList replay

- Charge active page/Form clip geometry before copying it into each path, text, or image command snapshot.
- Charge graphics-state `q` stack copies against the same aggregate segment budget.
- Reject an over-budget snapshot before allocating its deep copy, rather than relying only on the final combined-list validation after memory has already been retained.
- Add regressions for repeated image snapshots, q-stack copies, and closed-contour edge accounting.
- Status: implementation, regression tests, and this plan entry committed; Go test execution remains pending in a Go-enabled checkout.


### 395. Release graphics-state clip snapshot budget on Q restore

- Treat each q-stack deep copy as live retained geometry only until its matching Q restores the saved state.
- Release the snapshot's segment charge when popping the graphics-state stack, and clear the popped backing-array slot so restored snapshots do not remain unnecessarily reachable.
- Add a regression with sequential q/Q pairs and multiple command snapshots to ensure historical stack copies do not cause false resource-limit failures.
- Preserve the aggregate budget for active geometry, live q-stack snapshots, and command-owned snapshots.
- Status: implementation, regression, and this plan entry committed; Go test execution remains pending.


### 396. Verify nested graphics-state clip snapshot budget lifecycle

- Add a nested q/q/Q/Q regression with three command-owned clip snapshots.
- Assert the exact peak retained-geometry budget is accepted and a budget one segment below the peak is rejected.
- Verify restored snapshots release only their own q-stack charge while command-owned snapshots remain charged.
- Status: regression and this plan entry committed; Go test execution remains pending.


### 397. Aggregate retained glyph and text-clip geometry under one budget

- Charge original glyph outline segments and separately retained flattened text-clipping contours to the same aggregate segment limit.
- Bound clip flattening by the remaining budget after glyph geometry has been retained.
- Add exact-limit, one-over-limit, and invalid-count regression coverage for combined retained geometry.
- Status: implementation and regression committed; Go test execution remains pending.


### 398. Charge repeated Form BBox clip snapshots to the aggregate text budget

- Revalidate Form text display lists after the Form BBox clip has been cloned onto each paint command.
- Count each command-owned BBox snapshot together with glyph segments and pre-existing active clips.
- Add exact-limit and one-under-limit coverage for repeated Form BBox snapshots.
- Status: implementation and regression committed; Go test execution remains pending.


### 399. Aggregate retained clipping snapshots across nested Form text trees

- Charge every emitted Form text command's active-clip snapshots against a tree-wide retained-geometry budget.
- Include deferred text-clip path contours as retained geometry, in addition to glyph outlines and active clip copies.
- Enforce the budget before appending each command, preventing nested Form invocations from multiplying inherited clip snapshots.
- Add regression coverage for glyph-command clip snapshots and deferred text-clip path geometry.
- Status: implementation and regression committed; Go test execution remains pending.


### 400. Include temporary inherited Form text clips in peak geometry budget

- Bound flattening of inherited Form clip state by the remaining page-wide text geometry budget instead of a fixed per-Form allowance.
- Charge each active Form's flattened working clip snapshot while its commands and nested invocations are processed.
- Keep working snapshots charged alongside emitted command-owned copies and glyph outlines, releasing the temporary charge when recursion unwinds.
- Add exact-limit, over-limit, and invalid-count coverage for the combined working/emitted snapshot budget.
- Status: implementation and regression committed; Go test execution remains pending.
