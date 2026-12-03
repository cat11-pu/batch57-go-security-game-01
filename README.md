# batch57-go-safety-auth-13 / grant_cancel_tombstone

模块路径：gsb/batch57-go-safety-auth-13
包名：task
实现文件：grant_cancel_tombstone.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-13 导入实现）

## 题面

值班同学在风控后台取消一笔高风险的改绑操作，页面已经显示已取消，十分钟后系统仍收到该操作凭据完成改绑的回执；同一时刻另一路请求也在消费这张凭据，两边的日志都写着成功。还有一次取消之后，用同一个操作编号重新发起挑战，系统又签发了一张新凭据，取消等于没做。代码在模块 `gsb/batch57-go-safety-auth-13` 的文件 `grant_cancel_tombstone.go`，包名 `task`，核心类型 `GrantCancelTombstone`，负责挑战签发、凭据核销与取消墓碑之间的一致性。

对外入口（与实现文件保持一致）：

NewGrantCancelTombstone(grantTicks int) *GrantCancelTombstone
BeginChallenge(sessionID, user, operation, digest string, tick int) (string, error)
Approve(challengeID, proof string, tick int) (Grant, error)
Consume(grantID, operation string, tick int) error
CancelOperation(operationID string, tick int) error
GrantOf(grantID string) (Grant, bool)
TombstoneOf(operationID string) (bool, error)
Expire(tick int)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GrantStats

需要维持的行为与边界：

1. 挑战按会话、用户、操作编号与摘要登记，四项任一为空整笔拒绝且不改状态；审批引用未登记的挑战编号返回 ErrChallengeNotFound，同一挑战只允许审批一次，二次审批同样按未登记处理。
2. 审批要求证明与登记摘要一致：证明不符时不消耗挑战也不签发凭据，挑战仍可再次审批；通过后签发与操作编号绑定的凭据，有效 tick 数按构造参数给出，同一挑战不会签出第二张凭据。
3. 取消操作把墓碑登记与关联凭据作废合并为一个原子步骤，任一步失败都不留下半截状态；取消未登记的操作编号返回 ErrOperationNotFound，已取消的操作再次取消不重复作废。
4. 同一操作重复取消按幂等处理，第二次返回与第一次相同的结果，不新增墓碑，也不改变凭据状态。
5. 消费先查墓碑再核销：操作已取消时返回 ErrOperationCancelled，凭据保持未消费；墓碑判定优先于过期判定，取消记录存在时不再看凭据是否过期。
6. 同一 tick 上取消与消费并发时只允许一个生效，以先到者为准：消费先成功，取消返回 ErrGrantConsumed 且不写墓碑；取消先成功，消费返回 ErrOperationCancelled；并发结束后不允许同时存在成功消费与有效墓碑。
7. 凭据只能核销一次，重复消费返回 ErrGrantConsumed；消费时操作编号与凭据绑定不符直接拒绝，凭据不因此作废，也不消耗其有效 tick 数。
8. 超过有效 tick 数仍未消费的凭据，消费返回 ErrGrantExpired；有效 tick 数按边界计算，恰好落在边界上的 tick 仍可消费，越过一个 tick 才判过期；过期只影响凭据，不写墓碑，也不改变操作状态。
9. 取消之后用同一操作编号重新发起挑战必须被墓碑拒绝，返回 ErrOperationCancelled，用户或摘要换成别的值也照样被拒，墓碑只认操作编号；墓碑保留到会话结束，TombstoneOf 对未登记操作返回未找到，Expire 只清理过期的挑战与凭据，不清理墓碑。
10. 快照保存墓碑、挑战、凭据状态与剩余有效 tick 数，恢复后取消与消费的判定一致，非法快照返回 ErrInvalidSnapshot 且原状态不变；Stats 给出挑战、签发、消费、取消与过期计数，计数只增不减，恢复后继续累加。

硬性约束：取消（写墓碑与凭据作废）和消费（查墓碑与核销）都必须在同一临界区内原子完成；同一操作编号的取消与消费只允许一个生效；重复取消与重复消费都按幂等处理；墓碑与凭据状态必须随快照完整往返。

验收以 GrantCancelTombstone 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
