# batch57-go-game-render-02 / upload_row_repack

模块路径：gsb/batch57-go-game-render-02
包名：task
实现文件：upload_row_repack.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-02 导入实现）

## 题面

游戏内小地图的贴图最近总是斜成平行四边形，边缘还拖出一条彩色杂边；同一块缓冲在某些尺寸下更是被自身覆盖成一团乱码，重启后偶尔又恢复正常。美术侧反馈，源图行跨距和目标缓冲行跨距明明不同，程序却按整块拷贝，行尾填充也被反复写花。请在本工程的 gsb/batch57-go-game-render-02 模块中修复上传前的行重排，文件名 upload_row_repack.go，类型 UploadRowRepack，核心对象是行重排计划与源目标跨距。

行重排按计划逐行走：计划记录源偏移、源跨距、目标偏移、目标跨距、有效行字节与行数；重排器负责判定重叠、给出拷贝方向，并在执行后汇总统计。行数或行字节为零的计划必须直接拒绝，重排只允许写目标区，源缓冲一个字节都不能动。调用方希望同一份计划无论执行多少次，结果都逐字节相同。目标行尾填充属于画布原有内容，重排不得把它当作可写区域；计划校验与执行分离，校验不通过的计划不能进入重排。重排失败时目标缓冲保持调用前的状态，不留下半行数据。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewUploadRowRepack() *UploadRowRepack
- func (u *UploadRowRepack) Plan(srcOffset, srcPitch, dstOffset, dstPitch, rowBytes, rows int) (RepackPlan, error)
- func (u *UploadRowRepack) Overlaps(plan RepackPlan) bool
- func (u *UploadRowRepack) Direction(plan RepackPlan) Direction
- func (u *UploadRowRepack) Validate(plan RepackPlan) error
- func (u *UploadRowRepack) Repack(src, dst []byte, plan RepackPlan) error
- func (u *UploadRowRepack) RowMap(plan RepackPlan) []RowSpan
- func (u *UploadRowRepack) Bytes(plan RepackPlan) int
- func (u *UploadRowRepack) Stats() RepackStats
- func (u *UploadRowRepack) Snapshot() ([]byte, error)
- func (u *UploadRowRepack) Restore(data []byte) error

行为与边界要求：
1. 行数为零、行字节为零或偏移为负的计划返回 ErrInvalidPlan 或 ErrRowBytesZero，不触碰缓冲。
2. 行跨距小于行字节返回 ErrRowPitchTooSmall；缓冲长度不足以容纳末行时返回 ErrBufferTooSmall。
3. 逐行只拷贝有效行字节，目标行尾的填充字节保持原值，不得清零，也不得把上一行数据写进去。
4. 源区与目标区不重叠时，正向或反向拷贝结果逐字节一致，选择哪一侧都不改变结果。
5. 源与目标在同一缓冲且目标偏移大于源偏移时，必须从最后一行向前拷贝，否则首行会覆盖尚未读取的源数据。
6. 源与目标在同一缓冲且目标偏移小于源偏移时，从第一行向后拷贝，顺序反过来同样会覆盖。
7. 重叠但无法判定归属的计划返回 ErrOverlapAmbiguous，目标缓冲保持原样，一个字节都不写。
8. 行字节等于行跨距时没有填充，仍要走同一套逐行路径，不能因为无填充就退化成整块拷贝而忽略重叠判断。
9. 重排完成后源缓冲的字节不变，源区校验值与调用前一致，重排只写目标区。
10. RowMap 返回的行顺序确定，Bytes 反映实际有效拷贝量；同一计划重复执行得到逐字节相同的结果。
11. 快照保存计划字段与判定的方向；恢复后重放同一计划与逐行参考实现逐字节一致，无效快照返回 ErrInvalidSnapshot 且现场不变。

验收以 UploadRowRepack 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
