# batch57-go-safety-auth-12 / stepup_digest_seal

模块路径：gsb/batch57-go-safety-auth-12
包名：task
实现文件：stepup_digest_seal.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-12 导入实现）

## 题面

值班同事遇到一件麻烦事：用户在挑战页看到的收款金额是 1280，最终提交时改成了 128，强化凭据照样通过；把字段顺序换一下重新提交，又被判成另一笔操作；还有一次凭据已经因为摘要不符被拒，隔几秒再交一次居然成功了。代码集中在模块 gsb/batch57-go-safety-auth-12 的文件 stepup_digest_seal.go，包名 task，核心类型 StepupDigestSeal，职责是在挑战阶段固定操作类别与载荷摘要，签发绑定摘要的凭据，并在消费时重算摘要逐字段比对。

对外入口（与实现文件保持一致）：

NewStepupDigestSeal(grantTicks int) *StepupDigestSeal
BeginChallenge(sessionID, user, operation string, payload Payload, tick int64) (Challenge, error)
Approve(challengeID, proof string, tick int64) (Grant, error)
Consume(grantID string, payload Payload, tick int64) error
PayloadOf(challengeID string) (Canonical, error)
Cancel(grantID string, tick int64) error
Expire(tick int64)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 发起挑战必须给出会话、用户、操作类别与载荷；载荷为空或关键字段缺失返回 ErrPayloadInvalid，未知挑战返回 ErrChallengeNotFound。
2. 挑战阶段把载荷按规范序列固定下来：字段顺序、空白与数字格式先归一，再算摘要，摘要覆盖操作类别与全部关键字段。
3. 同样的字段集合按不同顺序书写时归一为同一载荷，摘要相同，不因书写顺序不同被当成两笔操作。
4. 数字格式差异（多余的小数零、前导正号）归一后比较，语义相同即视为同一载荷。
5. 证明不符返回 ErrProofRejected，挑战保持未通过，凭据不签发，挑战上的摘要不被改写。
6. 签发的凭据携带挑战时的摘要与操作类别；凭据只在有效 tick 内可消费，超出返回 ErrGrantExpired。
7. 消费时重算摘要并逐字段比对；金额、收款方、操作类别任一不符返回 ErrDigestMismatch，凭据同时作废。
8. 摘要不符被拒之后，同一凭据再次提交也必须拒绝，返回 ErrGrantConsumed，不能因为第一次被拒就恢复可用。
9. 同一凭据只能成功消费一次；重复消费返回 ErrGrantConsumed，第二次不产生任何副作用。
10. 同一操作编号更换载荷需要重新挑战；拿旧凭据去消费新载荷返回 ErrDigestMismatch，旧挑战不自动更新。
11. 取消与过期把凭据置为不可用；对已取消凭据消费返回 ErrGrantConsumed，对已过期凭据消费返回 ErrGrantExpired，状态不回退。
12. 快照保存挑战的原始载荷、归一结果、摘要与凭据状态；恢复非法快照返回 ErrInvalidSnapshot，恢复后已消费的凭据不能复活。

硬性约束：摘要计算、逐字段比对与凭据作废必须在同一次消费里原子完成，不存在比对失败但凭据仍可用的中间状态；摘要覆盖操作类别与载荷关键字段，不包含会话与用户，同一语义载荷在任何会话下归一结果一致；凭据只能消费一次，重复提交的结果必须一致；载荷归一结果与字段书写顺序无关，同一语义载荷摘要必须相同；快照保存摘要原文与归一结果，恢复后重算的摘要必须与快照一致。

验收以 StepupDigestSeal 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
