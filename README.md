# batch57-go-game-render-03 / upload_row_alignment

模块路径：`gsb/batch57-go-game-render-03`
包名：`task`
实现文件：`upload_row_alignment.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-03` 导入实现）

## 题面

一张宽度为三百的纹理上传后整体向右下错位，画面出现斜向撕裂；同一条上传路径在另一台设备上正常，差异只在行对齐要求。排查发现缓冲只按四字节对齐，而设备要求二百五十六字节行对齐，对齐产生的填充也没有计入总字节，末行因此越过了缓冲末尾。待改模块是 `gsb/batch57-go-game-render-03`，实现文件 `upload_row_alignment.go`，包名 `task`，核心类型 `UploadRowAlignment`，负责按设备能力计算行跨距、偏移与整块上传布局。

公开入口（签名自洽即可，命名与下面一致）：

NewUploadRowAlignment(rowAlign, offsetAlign int) (*UploadRowAlignment, error)
SetDeviceLimits(rowAlign, offsetAlign int) error
AlignRowPitch(rowBytes int) (int, error)
AlignOffset(offset int) (int, error)
Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) (Plan, error)
PaddedBytes(plan Plan) (int, error)
Validate(plan Plan) error
Explain(plan Plan) string
Stats() Stats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. 行对齐与偏移对齐是两套独立限制，构造与设置都要求正数且为二的幂；非法值返回 ErrInvalidAlignment，设置失败时原有值保持不变。
2. AlignRowPitch 把行字节向上取整到行对齐的整数倍并返回对齐后的跨距；行字节小于等于零返回 ErrRowPitchTooSmall。
3. 行字节恰好是行对齐整数倍时填充为零，但仍返回对齐后的跨距，不得退回原始行字节，这是第一条容易看漏的边界。
4. AlignOffset 把偏移向上取整到偏移对齐整数倍，已对齐时原样返回；负偏移返回 ErrOffsetMisaligned，零偏移合法。
5. Plan 由宽、高、每像素字节、缓冲起点与外部行跨距算出对齐布局：每行填充、总填充、总字节、首行起点与末行末尾，总字节必须包含全部填充。
6. 外部行跨距非零时不得小于对齐后的跨距，否则返回 ErrRowPitchTooSmall；为零表示由本入口计算，不采信调用方给出的猜测值。
7. 偏移满足对齐不代表行跨距满足，两个条件分别校验；偏移对但行跨距不足时仍返回 ErrRowPitchTooSmall，这是第二条容易看漏的边界。
8. 对齐后的区域末尾超过缓冲上限返回 ErrSizeOverflow，超限时不得悄悄退回未对齐布局；对齐值超过设备限制返回 ErrDeviceLimit。
9. Validate 逐项检查行跨距倍数、偏移倍数、填充与总字节自洽、末行不越界；Explain 给出可读布局说明，相同输入文本完全一致。
10. 同一请求重复 Plan 的结果逐字段一致，不依赖调用顺序；SetDeviceLimits 只影响之后生成的计划，已生成计划保持原值。
11. 快照保存两套对齐值、设备限制与统计；恢复遇到坏数据返回 ErrInvalidSnapshot 且现有状态不变；恢复后 Align 与 Plan 的结果与导出前一致。
12. 设置限制、生成计划与快照之间必须原子：一次计划看到的是同一套限制，限制修改要么整体生效要么完全不生效；并发下统计计数不丢不重。

硬约束集中在四类：行跨距按行对齐向上取整；偏移按偏移对齐向上取整；填充字节计入总字节；对齐结果确定且可复现，同一输入在任意调用顺序下得到同一布局。

验收以 UploadRowAlignment 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

全部实现只依赖 Go 1.23 标准库，不访问网络、系统时钟或图形设备。
