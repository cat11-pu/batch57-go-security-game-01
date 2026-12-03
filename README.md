# batch57-go-safety-auth-11 / operation_grant_issuer

模块路径：gsb/batch57-go-safety-auth-11
包名：task
实现文件：operation_grant_issuer.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-11 导入实现）

## 题面

值班室排查时发现，同一次高风险操作在记录里出现了两条执行记录，两条都声称自己拿着刚刚签发的那份强化结果。追下去发现三处问题：强化凭据签发后，核销与消费者登记没有落在同一个原子步骤里，两个操作同时拿同一份凭据来消费，两边都被放行；已经消费过的凭据被再次提交，业务又被执行了一遍；凭据还被当成了本次会话的长期授权，后面几个操作一并免检。请在本工程的 gsb/batch57-go-safety-auth-11 模块中修复操作强化凭据的签发与核销，文件名 operation_grant_issuer.go，类型 OperationGrantIssuer，核心对象是操作强化凭据与消费核销记录。

凭据只有几个阶段：挑战通过之后才签发凭据；凭据从已签发进入核销中，最后落到已消费或已过期；对应的高风险操作从待执行进入执行中，再落到已完成。凭据只绑定一次具体操作和一个消费者，消费必须在同一个原子步骤里既把凭据核销、又登记消费者，成功之后凭据立即失效，重复提交不得让操作再执行一次。快照要同时保存核销状态与已登记的消费者，恢复后未消费的凭据按原 tick 过期，已消费的凭据不能被复活。

同一份强化结果被消费两次，等于一次确认放行了两个操作；凭据被当成会话级授权，等于一次强化换来整段会话免检。系统对外只承诺一件事：一份凭据至多驱动一次操作，驱动的必须是签发时绑定的那个操作和那个消费者。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewOperationGrantIssuer(grantTicks int64) *OperationGrantIssuer
- func (s *OperationGrantIssuer) BeginChallenge(sessionID, user, operation, digest string, tick int64) (Challenge, error)
- func (s *OperationGrantIssuer) Approve(challengeID, proof string, tick int64) (Grant, error)
- func (s *OperationGrantIssuer) Consume(grantID, operation, consumer string, tick int64) error
- func (s *OperationGrantIssuer) ConsumedBy(grantID string) (string, error)
- func (s *OperationGrantIssuer) Cancel(grantID string, tick int64) error
- func (s *OperationGrantIssuer) Expire(tick int64)
- func (s *OperationGrantIssuer) Snapshot() ([]byte, error)
- func (s *OperationGrantIssuer) Restore(data []byte) error
- func (s *OperationGrantIssuer) Stats() IssuerStats

行为与边界要求：
1. 未登记的挑战或凭据返回 ErrChallengeNotFound，状态不改动。
2. 证明校验不通过返回 ErrProofRejected，挑战保持未通过，可再次提交新证明。
3. 同一挑战重复批准返回 ErrChallengeNotFound，首次签发的凭据保持原状。
4. 操作与凭据绑定值不一致返回 ErrOperationMismatch，凭据不被核销。
5. 消费者与首次登记不一致返回 ErrConsumerMismatch，凭据保持原状，不换人。
6. 已消费凭据再次消费返回 ErrGrantConsumed，对应操作不得再执行。
7. 超过有效期后消费返回 ErrGrantExpired，凭据保持失效。
8. 两个消费者同一 tick 同时消费同一份凭据，只有一个成功，另一个返回 ErrGrantConsumed 而不是 ErrGrantExpired。
9. 消费请求在过期前发起、核销落在同一 tick 的，按发起时刻判定：发起时未过期就允许完成核销。
10. 核销与消费者登记在同一原子步骤内完成，外部读不到已核销但消费者为空、或登记了消费者但仍可消费的中间态。
11. Cancel 只对未消费且未过期的凭据生效；已消费凭据取消返回 ErrGrantConsumed，取消后不能复活。
12. 快照保存凭据状态、核销记录、消费者与签发 tick；恢复后已消费凭据仍拒绝，未消费凭据按原 tick 判过期。

硬约束：核销与消费者登记必须在同一 tick 内原子完成，并发消费只允许一个成功；凭据消费成功即失效，任何路径都不得让同一凭据驱动第二次操作；凭据只绑定单次操作与单一消费者，不得下沉为会话级授权；快照必须保存核销状态与消费者，恢复后不得出现可复活的已消费凭据。

验收以 OperationGrantIssuer 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
