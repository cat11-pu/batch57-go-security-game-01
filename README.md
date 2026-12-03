# batch57-go-game-render-04 / upload_row_band_planner

模块路径：`gsb/batch57-go-game-render-04`
包名：`task`
实现文件：`upload_row_band_planner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-04` 导入实现）

## 题面

美术组反馈：一张高分辨率贴图分块上传后，画面中间每隔一段就出现一条旧像素带，颜色和相邻行对不上，偶尔还整行缺失；把上传区域缩到两段以内又恢复正常。排查下来是行带拆分算错了段边界。请在本工程的 gsb/batch57-go-game-render-04 模块中修复，文件名 upload_row_band_planner.go，类型 UploadRowBandPlanner，核心对象是行带拆分与段边界。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewUploadRowBandPlanner(maxRows, maxBytes int) (*UploadRowBandPlanner, error)
- func (p *UploadRowBandPlanner) Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) error
- func (p *UploadRowBandPlanner) Segments() []Segment
- func (p *UploadRowBandPlanner) Next() (Segment, error)
- func (p *UploadRowBandPlanner) Commit(seq int) error
- func (p *UploadRowBandPlanner) Fail(seq int, reason string) error
- func (p *UploadRowBandPlanner) Remaining() int
- func (p *UploadRowBandPlanner) Bytes(seq int) (int, error)
- func (p *UploadRowBandPlanner) Stats() PlanStats
- func (p *UploadRowBandPlanner) Snapshot() (BandState, error)
- func (p *UploadRowBandPlanner) Restore(state BandState) error

行为与边界要求：
1. 构造参数与规划参数都要校验：每段最多行数、每段最多字节、宽度、高度、每像素字节都必须为正；违反返回 ErrInvalidLimit，宽或高为零返回 ErrEmptyRegion，校验失败时已有的段规划原样保留。
2. 只允许在行边界切段：每一段覆盖若干完整行，段与段首尾相接，互不重叠，所有段的并集恰好等于从第零行到最后一行的全部行，不能漏行也不能重复。
3. 每一段同时受两个上限约束：段内行数不超过每段最多行数，段内字节不超过每段最多字节；行长按行跨距计算，段字节要把行跨距乘以行数，再算上行内剩余的偏移部分。
4. 行跨距小于单行实际字节或为负数时，按参数不合法处理，返回 ErrInvalidLimit，不生成任何段。
5. 单行字节超过每段最多字节时，不允许把一行拆到两段里，整单拒绝并返回 ErrRowExceedsLimit，已经生成的段保持不变。
6. 总行数不能被每段最多行数整除时，最后一段允许更短，但不能补零行凑数，也不能把最后一行漏掉。
7. 段序号从零开始连续编号；按序取出下一段时返回它的行范围与字节数，全部取完后不再有段，序号不会重复或跳号。
8. 提交必须按序进行：跳号或回退返回 ErrOutOfOrder，当前段不动；重复提交已经完成的段按幂等处理，统计不重复累加。
9. 失败只对当前待提交段生效：记录失败原因，已完成的段不受影响，剩余段继续留在待提交状态，之后可以接着提交。
10. 查询段字节与统计都是只读：未知序号返回 ErrSegmentNotFound，统计里的段数、已完成段数与剩余行数在任何时刻自洽。
11. 同一组参数重复规划必须得到完全相同的分段结果，段内起始行、行数与字节偏移都确定，不随调用次数或调用顺序变化。
12. 快照保存分段表、提交进度与失败记录；恢复后段序、进度与统计一致，损坏的数据返回 ErrInvalidSnapshot 且现场不变。

硬约束：规划、提交与失败标记必须原子完成，任何时刻读到的段表要么是旧状态要么是新状态，不允许出现半更新；提交具备幂等性，同一段重复提交不重复计数；分段结果对同一输入确定，段边界只在行边界；每段受行数与字节双上限约束，超过上限的单行只能整单拒绝。

验收以 UploadRowBandPlanner 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

全部实现只依赖 Go 1.23 标准库，不访问网络、系统时钟或图形设备。
