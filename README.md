# batch57-go-game-render-01 / texture_upload_layout

模块路径：`gsb/batch57-go-game-render-01`
包名：`task`
实现文件：`texture_upload_layout.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-01` 导入实现）

## 题面

美术同事反馈，一组界面贴图上传之后整张图逐行斜移：第一行错开几个像素，最右一列被挤到下一行的开头；同一张图换一台机器偏移量还不一样，越靠后的行错得越多；换了一组尺寸更严重，末尾一行直接越界，缓冲里原有的填充数据也被覆盖成花屏。回滚到上一个构建偶尔能恢复，说明问题出在上传前的布局计算。问题集中在模块 gsb/batch57-go-game-render-01 的文件 texture_upload_layout.go，类型 TextureUploadLayout，核心对象是上传布局与行跨距，负责格式登记、行布局计算、偏移与总字节校验、填充字节统计与快照恢复。

公开入口：

func NewTextureUploadLayout() *TextureUploadLayout
func (l *TextureUploadLayout) RegisterFormat(name string, bytesPerPixel, rowAlign int) error
func (l *TextureUploadLayout) Plan(format string, width, height, bufferOffset, rowPitch int) (UploadPlan, error)
func (l *TextureUploadLayout) RowOffsets(plan UploadPlan) ([]int, error)
func (l *TextureUploadLayout) RequiredBytes(plan UploadPlan) (int, error)
func (l *TextureUploadLayout) LastRowEnd(plan UploadPlan) (int, error)
func (l *TextureUploadLayout) PaddingBytes(plan UploadPlan) (int, error)
func (l *TextureUploadLayout) Validate(plan UploadPlan) error
func (l *TextureUploadLayout) Stats() UploadStats
func (l *TextureUploadLayout) Snapshot() ([]byte, error)
func (l *TextureUploadLayout) Restore(data []byte) error

行为与边界：

1. 格式未登记返回 ErrUnknownFormat；每像素字节与行对齐必须为正，否则登记被拒绝。
2. 宽高为零或负返回 ErrInvalidSize；行跨距小于行字节，即小于宽乘每像素字节，返回 ErrRowPitchTooSmall。
3. 行跨距可以大于行字节，差额是行间填充；填充不属于图像但要计入总字节，上传不得写这些字节，也不得把下一行数据写进去。
4. 缓冲区偏移必须是该格式登记时给定对齐值的整数倍，否则返回 ErrMisalignedOffset；三字节格式按其对齐值判定，不按四字节统一处理。
5. 每行起点是偏移加行号乘行跨距，首行不加填充；末行结尾是偏移加行跨距乘行数减一再加行字节。
6. RequiredBytes 等于末行结尾，包含全部行间填充；按宽乘高估算在跨距大于行字节时必然偏小，两者相差的正是行间填充乘行数减一，不允许采用。
7. LastRowEnd 与 RequiredBytes 对同一布局给出相同末行位置；行号越界返回 ErrInvalidSize。
8. 所有偏移与乘积用六十四位计算，任何一步超过上限返回 ErrSizeOverflow，不返回被截断的结果。
9. RowOffsets 逐行给出源偏移，顺序固定，相邻两行的偏移相差一个行跨距；同一布局重复调用得到完全相同的序列。
10. 行跨距比行字节多三个字节时仍按填充逐行推进，填充字节保持原值；偏移即便是二百五十六的倍数，只要不是格式对齐的倍数同样拒绝。
11. 快照保存已登记格式与布局摘要，坏快照返回 ErrInvalidSnapshot 且现场不变；恢复后对同一布局算出的偏移与总字节不变；统计按格式与拒绝原因汇总。

硬约束按三类处理：总字节计算是六十四位硬上限，溢出必须拒绝而不是截断；布局校验不产生任何写入，填充字节在上传前后逐字节不变，同一布局在任何调用顺序下都得到同样的结果；快照恢复要保留格式登记与布局摘要，坏数据不得改动现场。第 3、4 条按上述口径处理。

验收以 TextureUploadLayout 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行

```bash
go test ./...
```

全部实现只依赖 Go 1.23 标准库，不访问网络、系统时钟或图形设备。
