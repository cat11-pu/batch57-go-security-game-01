# batch57-go-safety-auth-01 / session_transfer_guard

模块路径：gsb/batch57-go-safety-auth-01
包名：task
实现文件：session_transfer_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-01 导入实现）

## 题面

上周的一次设备更换演练结束后，值班同事发现同一个登录会话在两台终端上同时保持活跃：新终端显示迁移已经确认，旧终端却还能继续接收消息、下发指令，两条请求的会话号完全相同，只是绑定的终端键不同。更麻烦的是一张已经取消的迁移单后来又出现在记录里，重新提交没有报错，反而又切换了一次；还有迁移单尚未确认就过期、源终端却已经被断开的情况。问题集中在模块 gsb/batch57-go-safety-auth-01 的文件 session_transfer_guard.go，类型 SessionTransferGuard，核心对象是会话设备迁移单 SessionTransfer 与绑定宿主 AttachmentHost，负责迁移单的签发、确认、取消、过期判定与快照恢复。

需要落地的公开入口：

func NewSessionTransferGuard(maxTransfers, cooldownTicks int) *SessionTransferGuard
func (g *SessionTransferGuard) Open(sessionID, user, deviceKey string, tick int64) (Attachment, error)
func (g *SessionTransferGuard) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error)
func (g *SessionTransferGuard) Confirm(slipID, toProof string, tick int64) (Attachment, error)
func (g *SessionTransferGuard) Cancel(slipID string, tick int64) error
func (g *SessionTransferGuard) Touch(sessionID, deviceKey string, generation, tick int64) (Attachment, error)
func (g *SessionTransferGuard) Revoke(sessionID string) error
func (g *SessionTransferGuard) AttachmentOf(sessionID string) (Attachment, bool)
func (g *SessionTransferGuard) SlipOf(slipID string) (Slip, bool)
func (g *SessionTransferGuard) Expire(tick int64) int
func (g *SessionTransferGuard) Snapshot() ([]byte, error)
func (g *SessionTransferGuard) Restore(data []byte) error
func (g *SessionTransferGuard) Stats() GuardStats

会话在任一时刻只允许一个绑定宿主持有。行为与边界：

1. 打开会话时校验会话号、使用者与终端键均非空；重复打开同一会话返回已有绑定，不新建第二条记录，初始代际为一。
2. 发起迁移要求来源终端键与会话当前宿主一致，不一致返回 ErrDeviceMismatch；会话不存在返回 ErrSessionNotFound。
3. 同一会话只允许一张待确认迁移单；重复发起不新建单据，直接返回既有待确认单，内部计数保持不变。
4. 待确认单超过按逻辑 tick 计算的存活窗口后再确认返回 ErrSlipExpired；过期只影响单据，不影响当前宿主。
5. 确认必须出示目标终端键作为凭据，凭据与单据记录的目标键不符返回 ErrDeviceMismatch；正确时在同一个原子步骤里关闭来源宿主、开启目标宿主并把代际加一。
6. 确认成功后，携带旧代际或来源终端键的请求一律返回 ErrDeviceMismatch，只有目标终端键配新代际才放行。
7. 取消只对仍待确认的单据生效，取消后会话继续由来源宿主持有、代际不变；对已确认或已取消的单据再确认返回 ErrSlipConsumed。
8. 已经取消的单据号再次出现时，无论再次确认还是再次发起，都只能得到已终结错误，不会重新变成待确认。
9. 确认请求与来源终端正在提交的请求在同一逻辑 tick 内到达时，各请求按自身开始时的 tick 与代际判定归属，切换之后到达的请求一律拒绝。
10. 会话在窗口内发起迁移的次数达到构造时给定的上限返回 ErrTransferLimit，两次发起之间未满冷却 tick 返回 ErrCooldownActive；上限非正表示不允许迁移。
11. 撤销之后会话不再有绑定宿主；快照保存每个会话的宿主、代际、迁移次数与单据状态，坏快照返回 ErrInvalidSnapshot 且不改动现场，恢复后判定与中断前一致；统计按会话、待确认单与过期单汇总。

硬约束按三类处理：确认动作对宿主与代际的切换必须原子完成，并发读取只能看到切换前或切换后的完整状态；快照恢复要完整保留代际、计数和单据终结标记，损坏数据不得写入内存；迁移次数上限与冷却窗口是硬预算，任何入口都不能绕过。第 8、9 条按上述口径处理，不得靠清空迁移计数或放宽待确认判定来回避。

验收以 SessionTransferGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
