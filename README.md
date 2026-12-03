# batch57-go-safety-auth-15 / fallback_deadline_revoker

模块路径：gsb/batch57-go-safety-auth-15
包名：task
实现文件：fallback_deadline_revoker.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-15 导入实现）

## 题面

值班同事发现一条越权路径：修改绑定手机这类高风险操作，过了截止时刻之后，用恢复码兜底换来的凭据仍然能把操作做完；有时凭据自己的有效窗口还没到，操作其实早就截止，凭据照样被接受；截止前一刻与截止同一 tick 的两笔提交并发时，两笔都成功；截止后剩下的凭据也没有作废，隔天还能继续使用。请在本工程的 gsb/batch57-go-safety-auth-15 模块修复，文件名 fallback_deadline_revoker.go，类型 FallbackDeadlineRevoker，核心对象是操作强化凭据与操作截止时刻。

每笔高风险操作都有截止 tick，挑战与凭据都要记录这个截止。凭据能活多久，取它自己的窗口与操作截止中更早的那个；消费时既看凭据是否过期，也看操作是否截止。两处只要一处不满足就必须拒绝，并且拒绝要落到明确的错误上，不能悄悄放过。

对外入口（签名与实现文件保持一致）：

NewFallbackDeadlineRevoker(codesPerUser, grantTicks int) (*FallbackDeadlineRevoker, error)
Issue(user string, tick int) ([]Code, error)
BeginChallenge(sessionID, user, operation, digest string, deadline, tick int) (string, error)
Redeem(challengeID, code string, tick int) (Grant, error)
Consume(grantID, operation, digest string, tick int) error
Cancel(grantID string, tick int) error
DeadlineOf(grantID string) (int, error)
Expire(tick int)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() RevokerStats

需要维持的行为与边界：

1. 构造参数非法返回 ErrDeadlineInvalid：恢复码数量与凭据窗口都必须为正。
2. Issue 为用户签发固定数量的恢复码，码互不重复；同一用户重复签发使此前未核销的码全部作废，已核销的码再次出现返回 ErrCodeUsed，码用尽后兑换返回 ErrCodeInvalid。
3. BeginChallenge 记录用户、操作、摘要与截止 tick；截止早于当前 tick 返回 ErrDeadlineInvalid，等于当前 tick 时操作在本 tick 即截止。
4. 同一会话重复发起完全相同的挑战返回原挑战标识，不重复占用凭据；参数不同返回 ErrDeadlineInvalid。
5. Redeem 同时校验码有效、未核销与挑战未截止：码错误返回 ErrCodeInvalid，已核销返回 ErrCodeUsed，操作已截止返回 ErrOperationClosed。
6. 凭据存活期取自身窗口与操作截止的较早者：DeadlineOf 返回的截止不晚于该操作截止，签发时即按较早者固定，不随后续操作延长。
7. 操作截止后凭据立即作废：Consume 在 tick 大于等于截止时返回 ErrOperationClosed，即使凭据自身窗口尚未到。
8. 截止边界按 tick 相等即截止，只有 tick 严格小于截止才可能消费成功；同一 tick 上截止与消费并发时只有一个生效，凭据要么被消费要么作废，不会既消费又保留。
9. 已消费凭据再次 Consume 返回 ErrGrantConsumed；凭据自身窗口到期返回 ErrGrantExpired；操作名或摘要与签发时不符一律拒绝，凭据不被消费。
10. Cancel 只能取消未消费凭据，已消费返回 ErrGrantConsumed；取消后凭据立即失效，DeadlineOf 仍能回答但任何消费都被拒绝。
11. Expire 清理所有窗口到期或操作已截止的未消费凭据，重复调用幂等；快照保存挑战、凭据窗口、操作截止与消费作废标记，恢复非法快照返回 ErrInvalidSnapshot，恢复后截止判定与中断前一致。
12. Stats 按签发、核销、挑战、成功消费、各原因拒绝与清理分别计数，重复查询不改计数；已截止但未清理的凭据不允许被重新激活。

硬性约束：凭据有效期绝不能晚于操作截止；截止边界按 tick 相等即截止，消费与截止必须原子判定，并发下不出现两笔都成功；恢复码与凭据的核销必须幂等，重复兑换不产生第二份凭据；快照必须带回截止与窗口，恢复后判定与中断前一致。

验收以 FallbackDeadlineRevoker 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
