# batch57-go-game-render-17 / format_fallback_chain

模块路径：gsb/batch57-go-game-render-17
包名：task
实现文件：format_fallback_chain.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-17 导入实现）

## 题面

一款夜景关卡在低端显卡上自动降级，画面从高精度格式回退到低位深格式后出现一圈圈色带，天空渐变断层明显；配置里写着预算还够，实际精度差却被低估，回退链把每一档的精度差当成独立损失，没有沿着链累计。问题落在模块 `gsb/batch57-go-game-render-17` 的文件 `format_fallback_chain.go`，包名 `task`，核心类型 `FormatFallbackChain`，负责按保真度预算逐级回退并给出选择理由。

公开入口（签名与实现文件一致）：

NewFormatFallbackChain(budget Budget) *FormatFallbackChain
AddCandidate(format string, spec FormatSpec) error
SetBudget(budget Budget) error
TryFormat(format string) (FormatSpec, error)
NextFallback(current string) (string, error)
Select(req Request) (Choice, error)
Deviation(format string) (int, error)
Explain() []Reason
Reset() error
Stats() Stats
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error

视图：`Budget{ChannelBits, Float, Alpha, SRGB}`；`FormatSpec{Name, Bits, Float, Alpha, SRGB, Bandwidth}`；`Request{NeedsAlpha, NeedsSRGB, TargetBits}`；`Choice{Format, Deviation, Bandwidth, Reason}`；`Reason{Format, Code, Delta}`；`Stats{Candidates, Selected, Rejected, Resets}`。位深与带宽用整数表示，查询返回只读副本。

行为要求：

1. 注册候选时格式名不能为空，重复注册同名格式报 ErrUnknownFormat；查询未注册格式的偏差同样报 ErrUnknownFormat。
2. 预算的每通道位数必须为正，全零或负值报 ErrInvalidBudget；调整预算只影响后续选择，不追溯已经给出的结果。
3. 选择按候选注册顺序逐级尝试，偏差单调累计，一旦累计超过预算立即报 ErrBudgetExceeded，不得先接受再补算，候选尝试顺序固定，不从链尾倒着挑。
4. 没有任何候选时选择报 ErrEmptyChain；候选全部被预算排除时报 ErrNoCandidate，两者不能混用，两种拒绝要给出可区分的理由。
5. 比较偏差时先把整型与浮点的标称位数折算成有效精度再累计，不能拿两种格式的位数直接相减或直接比较。
6. 请求需要 alpha 混合时，候选缺 alpha 才把差额计入偏差；纯不透明目标缺 alpha 不计偏差，也不因此拒绝。
7. 请求声明需要 sRGB 而候选不具备时，按通道折算把差额计入偏差，不能当作无影响跳过。
8. 两个候选都在预算内时选择带宽更小者；带宽相同按注册顺序取先注册的，保证同一输入每次选择结果一致；被排除的候选在理由里带出名字，便于画面调参核对。
9. TryFormat 只核对单个格式是否在预算内并返回其累计偏差，不改变当前选择，也不消耗候选。
10. NextFallback 按注册顺序给出当前格式的下一档，链尾返回空格式并报 ErrNoCandidate，不得回绕到链首。
11. Explain 返回最近一次选择的理由与逐项偏差，可重复查询，重置前一直可查；Reset 清空选择与计数但保留候选与预算。
12. 选择、重置与快照恢复原子生效；快照保存候选、预算、最近选择与偏差，恢复后逐项一致，非法快照报 ErrInvalidSnapshot，恢复不改变候选的注册顺序。

硬约束三类：偏差单调累计且超预算立即拒绝；同一输入的选择与理由确定，不受注册之外的因素影响；快照恢复保留候选、预算与偏差，重复恢复幂等。

 本题只做本地状态机，不依赖网络、真实时钟或外部服务。验收以 FormatFallbackChain 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
