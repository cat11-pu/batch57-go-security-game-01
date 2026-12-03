# batch57-go-safety-auth-05 / subject_bound_transfer

模块路径：gsb/batch57-go-safety-auth-05
包名：task
实现文件：subject_bound_transfer.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-05 导入实现）

## 题面

近一周的换绑记录里出现了几起会话被搬走的事故：使用方在自助入口点确认之后，会话主体变成了另一个账号，原账号的设备却还在继续收到消息；追查发现目标设备早已登记在别人名下，换绑单在签发时没有比对目标设备的归属，确认时也只校验了单据本身。待改的包是 gsb/batch57-go-safety-auth-05，文件名 subject_bound_transfer.go，主类型 SubjectBoundTransfer，职责是登记设备归属、签发换绑单、在确认时保证会话主体前后一致。

对外接口至少包含以下这些，签名需保持自洽：
- func NewSubjectBoundTransfer() *SubjectBoundTransfer
- func (t *SubjectBoundTransfer) RegisterDevice(deviceKey, user string) error
- func (t *SubjectBoundTransfer) Open(sessionID, user, deviceKey string, tick int64) error
- func (t *SubjectBoundTransfer) Begin(sessionID, fromKey, toKey string, tick int64) (TransferSlip, error)
- func (t *SubjectBoundTransfer) Confirm(slipID, toProof string, tick int64) (Attachment, error)
- func (t *SubjectBoundTransfer) Cancel(slipID string, tick int64) error
- func (t *SubjectBoundTransfer) OwnerOf(deviceKey string) (string, error)
- func (t *SubjectBoundTransfer) SubjectOf(sessionID string) (string, error)
- func (t *SubjectBoundTransfer) Expire(tick int64) int
- func (t *SubjectBoundTransfer) Snapshot() ([]byte, error)
- func (t *SubjectBoundTransfer) Restore(data []byte) error
- func (t *SubjectBoundTransfer) Stats() TransferStats

行为与边界要求：
1. 登记设备归属时，同一键重复登记同一用户幂等，登记内容包含设备键与用户两项；同一设备先后登记给两个用户时以最后一次登记为准，此前的归属不再生效。
2. 未登记的设备参与签发或确认返回 ErrDeviceUnknown；会话编号不存在返回 ErrSessionNotFound，两种拒绝都不改动任何归属。
3. 签发换绑单要求源设备键与会话当前绑定的设备一致，不一致返回 ErrDeviceMismatch，单据不生成；单据同时绑定源用户、源设备、目标设备与签发 tick。
4. 确认时校验目标设备归属与源用户一致，目标设备属于其他用户返回 ErrSubjectMismatch，并且源绑定保持原样，不能被解除。
5. 目标设备同时登记给两个用户时按最后一次登记的归属裁决，只要仍属于他人就拒绝，不得因为历史上登记过源用户而放行。
6. 跨用户被拒之后，同一张换绑单再次确认仍返回 ErrSubjectMismatch，失败不会把单据消耗掉，也不会改动任何归属。
7. 换绑单只能确认一次，成功后再次确认返回 ErrSlipConsumed；确认前被取消的单据再确认同样返回 ErrSlipConsumed。
8. 单据按逻辑 tick 过期，超过期限确认返回 ErrSlipExpired；过期清理只处理到期单据并返回条数，不影响未到期单据。
9. 换绑成功后会话主体仍为源用户，目标设备归属源用户并与会话绑定，源设备解除绑定；目标用户名下其他会话与绑定保持原样，任何会话在任一时刻只绑定一个设备。
10. 快照保存设备归属、会话主体与单据状态；恢复后归属查询与会话主体与导出前一致，坏数据返回 ErrInvalidSnapshot 且现场不变。
11. 同一会话同时发起两笔换绑时按到达顺序串行化，先到者生效，后到者因源设备已解绑返回 ErrDeviceMismatch，任何时刻会话只属于一个主体。

不可让步：换绑校验目标设备所属用户；用户主体换绑前后一致；跨用户拒绝时源绑定保持；快照必须保存设备归属；单据签发、确认与归属变更都要一次性完成，并发确认不能看见半个结果。

验收以 SubjectBoundTransfer 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
