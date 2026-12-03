# batch57-go-game-render-16 / render_target_format_negotiator

模块路径：gsb/batch57-go-game-render-16
包名：task
实现文件：render_target_format_negotiator.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-16 导入实现）

## 题面

新机型上线后画面全黑，日志里创建渲染目标直接失败；换回旧机型一切正常。进一步看，协商只看格式名不看用途，选中了只能采样、不能当附件的格式；另一处无候选时静默回退到不兼容格式，报错也被吞掉。范围在模块 `gsb/batch57-go-game-render-16` 的文件 `render_target_format_negotiator.go`，包名 `task`，核心类型 `RenderTargetFormatNegotiator`，负责登记格式能力、收集请求、筛选候选、排序选取、解释原因、快照恢复与统计。

需要落地的公开入口：

NewRenderTargetFormatNegotiator() *RenderTargetFormatNegotiator
RegisterFormat(name string, channels, bits int, colorSpace string, usages ...string) error
Negotiate(req FormatRequest) (FormatChoice, error)
Candidates(req FormatRequest) ([]FormatChoice, error)
Select(req FormatRequest) (string, error)
Explain(format string) (FormatView, error)
Supports(format, usage string) bool
RemoveFormat(name string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() NegotiatorStats

行为与边界：

1. 格式登记以名称唯一：同名同参数重复登记幂等成功，同名不同参数报格式冲突；通道数与位宽必须为正，用途至少一项。
2. 用途分开登记：颜色附件、深度附件、采样、存储、解析五种用途各自独立，可采样不代表能当附件，缺少附件用途的格式即便其他用途全部满足也不得被选为渲染目标。
3. 请求包含通道、位宽、色彩空间、采样数与用途集合；用途集合为空、采样数为零、位宽为负或通道数为零都报无效请求。
4. 候选筛选以用途集合全部满足为准：缺任意一项即排除，部分满足的格式不进入候选；未登记的用途按不支持处理。
5. 无候选时返回明确错误并按用途逐项列出缺失能力，不得静默回退到不兼容格式，也不得返回空选择冒充成功。
6. 候选排序确定：先按保真度降序，保真度相同按登记顺序升序；保真度由位宽、采样数与色彩空间匹配度合成，同分必须给出唯一结果，不随请求到来的先后变化。
7. 色彩空间必须匹配：请求 sRGB 时线性格式不作为候选；色彩空间未登记的格式不参与协商。
8. 深度格式的模板分量单独登记：缺模板时仍可用于纯深度，但不能用于需要模板测试的请求，两者互不替代。
9. Negotiate 与 Select 结果一致：Select 只返回格式名，Negotiate 返回完整选择；同一请求连续协商两次结果相同。
10. 能力表创建后不可变：已登记格式不能修改，只能移除后重新登记；移除只影响后续协商，已给出的选择不变，同名再登记时旧用途集合不保留。
11. 解释接口按格式给出通道、位宽、色彩空间与已登记用途，未登记格式报未知格式。
12. 统计给出协商次数、无候选次数与各类拒绝计数，计数只增不减；快照保住格式登记、用途集合与统计，恢复后协商结果与未中断时一致。

硬约束：候选筛选与排序在同一临界区内原子完成，读不到半步状态；同一请求幂等，重复协商返回同一格式；能力表创建后不可变；快照必须保住用途登记。

验收以 RenderTargetFormatNegotiator 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
