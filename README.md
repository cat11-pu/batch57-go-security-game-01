# batch57-go-safety-auth-03 / initiator_proof_transfer

模块路径：gsb/batch57-go-safety-auth-03
包名：task
实现文件：initiator_proof_transfer.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-03 导入实现）

## 题面

身份系统的日常巡检里发现一起越权换绑：调用方只拿到一个会话号，没持有源设备的任何证明，就把会话从原设备换绑到了自己的设备上。事后回看，发起换绑的入口只校验了会话是否存在，确认环节也没有再核对源设备是否仍握着这个会话；更隐蔽的一例是，源设备在待确认期间已经撤销了换绑，目标设备随后仍然确认成功。现在重做落在 gsb/batch57-go-safety-auth-03 的 initiator_proof_transfer.go，类型 InitiatorProofTransfer（包名 task）。

对外方法按下面的签名来：

NewInitiatorProofTransfer() *InitiatorProofTransfer
Open(sessionID string, user string, deviceKey string, tick int64) error
Begin(sessionID string, sourceProof string, toKey string, tick int64) (Slip, error)
Confirm(slipID string, sourceProof string, toProof string, tick int64) (Attachment, error)
Cancel(slipID string, sourceProof string, tick int64) error
Touch(sessionID string, deviceKey string, generation int, tick int64) error
AttachmentOf(sessionID string) (Attachment, bool)
SlipOf(slipID string) (Slip, bool)
Expire(tick int64) int
Stats() Stats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. Open 登记会话与当前持有的设备键；会话不存在返回 ErrSessionNotFound，同一会话换一个设备键重开返回 ErrDeviceMismatch。
2. Begin 必须出示源设备证明：证明与会话当前设备不匹配返回 ErrInitiatorMismatch；只给会话号不给证明同样拒绝，且不生成换绑单。
3. Begin 成功后生成待确认换绑单，记录发起设备、目标设备、代际与创建时刻；同一会话用相同证明和相同目标重复 Begin 返回原来那张单，不重复生成；换绑单本身不携带会话内容，只记录发起关系与当前状态。
4. Confirm 必须同时出示源设备证明与目标设备证明；源证明无效返回 ErrInitiatorMismatch，目标证明无效返回 ErrDeviceMismatch，目标证明不能替代源证明。
5. 只知会话号、没有源设备证明的取消请求必须拒绝并返回 ErrCancelDenied，且不得改变换绑单状态。
6. 源设备在确认前撤销后，目标设备再拿目标证明来确认必须失败并返回 ErrSlipConsumed，换绑单进入终态，不能被复活。
7. 源设备可以单方面撤销待确认的换绑；非源设备即使拿着会话号也一律返回 ErrCancelDenied。
8. 换绑单超过 Expire 指定时刻即过期：对过期单 Confirm 或 Cancel 返回 ErrSlipExpired，过期单不产生任何附加关系；Expire 返回本次过期的换绑单数量，已终态的单不重复计数。
9. 合法确认后会话的当前设备切到目标设备，AttachmentOf 返回新的附加关系；旧设备再 Touch 该会话返回 ErrDeviceMismatch，再发起换绑也按非源设备处理。
10. Touch 只允许设备代际递增，代际回退返回 ErrDeviceMismatch，且不修改当前代际。
11. 换绑单被确认或撤销后标记为已消费，再次 Confirm 返回 ErrSlipConsumed；撤销后的确认同样返回该错误。
12. Snapshot 保存会话、当前设备、待确认单与发起方证明状态；Restore 后 Confirm 与 Cancel 的判定与之前一致；恢复后同一条换绑单不能既处于待确认又处于已消费；快照损坏返回 ErrInvalidSnapshot。

硬约束：发起、确认、撤销三个动作的状态迁移必须原子，任一步失败都不留下半张换绑单；同一证明重复确认或重复撤销按幂等处理，只消费一次；换绑单从发起到确认始终绑定同一会话与同一对设备；快照保留发起方与源设备证明状态，恢复后逐项可比对。

验收以 InitiatorProofTransfer 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
