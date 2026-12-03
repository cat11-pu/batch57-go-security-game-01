# batch57-go-safety-auth-04 / session_attachment_cutover

模块路径：gsb/batch57-go-safety-auth-04
包名：task
实现文件：session_attachment_cutover.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-04 导入实现）

## 题面

值班同学半夜收到告警：一位用户的手机丢失后已经在管理端撤销了登录会话，可挂起的“换绑到新设备”确认单仍在几分钟后把会话搬到了另一台设备；更离谱的是，那台新设备的设备键先前已被吊销，迁移仍然被接受。回放时间线还发现，撤销与确认落在同一逻辑 tick 时，确认反而赢了，会话没有终结，绑定记录也留了下来。请在本工程的 gsb/batch57-go-safety-auth-04 模块中修复会话换绑的终结语义，文件名 session_attachment_cutover.go，类型 SessionAttachmentCutover，核心对象是会话设备迁移单与终结墓碑。

会话在活跃与已终结之间流转，迁移单在待确认、已确认、已取消与已失效之间流转，设备键在有效与已吊销之间流转，绑定在有效与不可用之间流转。撤销会话要写终结代际并登记墓碑，同一步让该会话所有待确认断言失效；吊销设备键要以它作源或目标的断言一起拒绝；终结过的会话号永久保留，重新建立必须签发新会话号。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewSessionAttachmentCutover() *SessionAttachmentCutover
- func (c *SessionAttachmentCutover) Open(sessionID, user, deviceKey string, tick int64) error
- func (c *SessionAttachmentCutover) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error)
- func (c *SessionAttachmentCutover) Confirm(slipID, toProof string, tick int64) (Attachment, error)
- func (c *SessionAttachmentCutover) Cancel(slipID string, tick int64) error
- func (c *SessionAttachmentCutover) RevokeSession(sessionID string, tick int64) error
- func (c *SessionAttachmentCutover) RevokeDevice(deviceKey string, tick int64) error
- func (c *SessionAttachmentCutover) Touch(sessionID, deviceKey string, generation int64, tick int64) error
- func (c *SessionAttachmentCutover) AttachmentOf(sessionID string) (Attachment, error)
- func (c *SessionAttachmentCutover) SlipOf(slipID string) (Slip, error)
- func (c *SessionAttachmentCutover) Expire(tick int64) []string
- func (c *SessionAttachmentCutover) Stats() CutoverStats
- func (c *SessionAttachmentCutover) Snapshot() ([]byte, error)
- func (c *SessionAttachmentCutover) Restore(data []byte) error

行为与边界：

1. Open 为会话登记用户与初始设备键；同一会话号只允许建立一次，已终结的会话号再次 Open 返回 ErrSessionTerminated，不能复活旧会话。
2. Begin 生成待确认迁移单：源键必须是会话当前绑定的设备键，否则返回 ErrDeviceMismatch；源键或目标键已吊销返回 ErrDeviceRevoked。
3. 同一会话同时只保留一张待确认迁移单，重复 Begin 返回 ErrSlipConsumed，先前的单保持原样。
4. Confirm 校验目标设备键与证明：单已过期返回 ErrSlipExpired，单已确认或已取消返回 ErrSlipConsumed，会话已终结返回 ErrSessionTerminated。
5. 撤销会话在同一原子步骤里写终结代际、登记墓碑并让该会话所有待确认断言失效，之后 Confirm 该会话的单一律返回 ErrSessionTerminated。
6. 撤销与确认落在同一 tick 时以撤销为准：会话终结，确认方收到 ErrSessionTerminated，不产生新绑定。
7. 吊销设备键后，以它为源或为目标的迁移断言都拒绝；已确认但尚未使用的绑定也立即不可用，不能凭旧证明继续使用。
8. 绑定被使用时要核对会话、设备与代际：代际不符返回 ErrDeviceMismatch，会话已终结返回 ErrSessionTerminated，核对不通过不改变绑定状态。
9. Touch 以代际推进会话活跃时间；对已终结会话 Touch 返回 ErrSessionTerminated，墓碑不因触碰而消失。
10. 迁移单有存活窗口，tick 与创建 tick 的差达到窗口长度后 Confirm 返回 ErrSlipExpired，Cancel 仍可回收该单。
11. 终结会话号与墓碑永久保留，重新建立同一会话号返回 ErrSessionTerminated；签发新会话号不受旧墓碑影响。
12. 快照保存会话、迁移单、绑定、终结代际与墓碑；Restore 遇到非法快照返回 ErrInvalidSnapshot 且现场保持原样，恢复后撤销优先与墓碑语义与中断前一致。

硬约束有四类：撤销会话与断言失效必须发生在同一原子步骤，不允许出现会话已终结但断言仍可确认的窗口；撤销与确认同 tick 到达时撤销优先，确认方只能拿到终结错误；吊销设备键立即阻断相关断言与未使用的绑定；快照必须保留终结代际与墓碑，恢复后不得复用旧会话号。

验收以 SessionAttachmentCutover 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```


