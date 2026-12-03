# batch57-go-game-render-05 / upload_buffer_bounds

模块路径：gsb/batch57-go-game-render-05
包名：task
实现文件：upload_buffer_bounds.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-05 导入实现）

## 题面

一次纹理上传把相邻资源写坏了：调用方按宽乘高申请了缓冲，上传却带着行跨距，最后一行越过了缓冲末尾，把后面那块资源的前几个字节覆盖掉；另一路在末尾只剩半行数据时也被当成完整行接受，越界位置落到了未分配区域。更隐蔽的一次是行跨距乘行数超过了六十四位范围，结果被当成正常长度比较，越界判断整体失效。待改的包是 gsb/batch57-go-game-render-05，文件名 upload_buffer_bounds.go，主类型 UploadBufferBounds，职责是登记上传缓冲长度，按偏移、行跨距、行数与行字节计算末行结束位置并做边界校验。

对外接口至少包含以下这些，签名需保持自洽：
- func NewUploadBufferBounds() *UploadBufferBounds
- func (u *UploadBufferBounds) SetBuffer(id string, length int64) error
- func (u *UploadBufferBounds) Plan(width, height, bytesPerPixel int, bufferOffset, rowPitch int64) (UploadPlan, error)
- func (u *UploadBufferBounds) FinalRowEnd(plan UploadPlan) (int64, error)
- func (u *UploadBufferBounds) RequiredBytes(plan UploadPlan) (int64, error)
- func (u *UploadBufferBounds) Shortfall(plan UploadPlan) (int64, error)
- func (u *UploadBufferBounds) Validate(plan UploadPlan) error
- func (u *UploadBufferBounds) Fits(plan UploadPlan) bool
- func (u *UploadBufferBounds) Stats() BoundsStats
- func (u *UploadBufferBounds) Snapshot() ([]byte, error)
- func (u *UploadBufferBounds) Restore(data []byte) error

行为与边界要求：
1. 宽度、高度与每像素字节必须为正，否则返回 ErrInvalidSize；行字节按宽乘每像素字节用六十四位计算，不允许先截断再相乘。
2. 行跨距小于行字节返回 ErrRowPitchTooSmall；行跨距为零或为负同样拒绝，不进入后续比较。
3. 末行结束位置等于偏移加行跨距乘行数减一再加行字节；所需字节从缓冲起点算到末行结束，中间的空隙也计入，末行之前的各行不单独校验。
4. 缓冲长度小于末行结束位置返回 ErrBufferTooSmall，缺口查询给出末行结束与缓冲长度之差，少一个字节就报一个字节。
5. 缓冲长度恰好等于末行结束位置是合法边界，适配判断为真；不能因为总长小于行跨距乘行数就拒绝，末行之后本来就没有内容。
6. 行跨距乘行数可能超出六十四位范围，必须先做乘法溢出检查再与缓冲长度比较；溢出返回 ErrSizeOverflow，不得当成正常长度放行。
7. 偏移不是行字节整数倍返回 ErrMisalignedOffset；偏移为负返回 ErrInvalidSize；未登记的缓冲编号返回 ErrUnknownBuffer。
8. 边界校验与适配判断必须给出一致结论：适配为真时校验不报错，适配为假时校验给出具体原因，不允许一个说行一个说不行。
9. 规划只做计算不改动已登记缓冲；同一组参数重复规划得到相同结果，中间不缓存半算结果。
10. 快照保存缓冲编号与长度；恢复后同一规划的校验结论与导出前一致，坏数据返回 ErrInvalidSnapshot 且现场不变。
11. 并发登记与规划按调用顺序串行化，单次规划全有或全无，读取方要么看到旧长度要么看到新长度，不能看到半更新的缓冲表。

不可让步：缓冲长度不小于末行结束位置；行跨距不小于行字节；乘法溢出单独返回错误；缺口字节可查询；登记、规划与恢复都要一次性完成，并发读取不能看见半套缓冲表。

验收以 UploadBufferBounds 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
