# batch57-go-safety-auth-14 / recovery_code_fallback

模块路径：gsb/batch57-go-safety-auth-14
包名：task
实现文件：recovery_code_fallback.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-14 导入实现）

## 题面

认证兜底流程出了权限问题：用户凭恢复码换到的强化凭据，被拿去执行了授权类别之外的操作，一路放行；更糟的是，凭据消费之后，后续普通请求被当成已获得会话级授权，不再走原有认证。排查发现，兜底签发没有限定操作类别，消费阶段也没核对挑战登记的类别。问题落在模块 `gsb/batch57-go-safety-auth-14`，文件名 `recovery_code_fallback.go`，核心类型 `RecoveryCodeFallback`，负责恢复码核销、兜底凭据签发与类别校验。

恢复码从未用走到已核销，凭据从兜底签发走到已消费或已过期；类别只有白名单内允许与白名单外拒绝两种结果。兜底凭据只证明这一次操作，不是会话级授权。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewRecoveryCodeFallback(codesPerUser, grantTicks int, classes []string) *RecoveryCodeFallback
- func (r *RecoveryCodeFallback) AllowClass(class string) error
- func (r *RecoveryCodeFallback) Issue(user string, tick int64) ([]Code, error)
- func (r *RecoveryCodeFallback) BeginChallenge(sessionID, user, operation, digest string, tick int64) error
- func (r *RecoveryCodeFallback) Redeem(challengeID, code string, tick int64) (Grant, error)
- func (r *RecoveryCodeFallback) Consume(grantID, operation, digest string, tick int64) error
- func (r *RecoveryCodeFallback) ClassOf(grantID string) (string, error)
- func (r *RecoveryCodeFallback) AuditTrail() []Event
- func (r *RecoveryCodeFallback) Expire(tick int64)
- func (r *RecoveryCodeFallback) Snapshot() (Snapshot, error)
- func (r *RecoveryCodeFallback) Restore(Snapshot) error
- func (r *RecoveryCodeFallback) Stats() Stats

行为与边界要求：
1. 构造参数要求每用户码数至少为 1、凭据有效刻数大于 0、初始类别非空，否则签发与核销返回 ErrStateInvalid；类别按名称精确比较。
2. 签发为每个用户生成不超过配置数量的恢复码，同一用户再次签发时超出上限的旧码作废；码不可重复，签发结果返回给调用方，内部只保存摘要。
3. 挑战登记绑定会话、用户、操作类别、操作摘要与登记时刻；同一会话重复登记以最后一次为准，未知会话在核销时按无效请求处理。
4. 核销要求恢复码属于该用户、未被核销且在有效期内，否则分别返回 ErrCodeInvalid 与 ErrCodeUsed；核销成功后该码立即作废。
5. 核销与签发兜底凭据在同一原子步骤完成：核销成功必然得到凭据，核销失败不产生凭据，同一码并发核销只能成功一次。
6. 兜底凭据在签发时固化操作类别与摘要，并带兜底标记；类别不在当前白名单内时核销返回 ErrOperationNotAllowed。
7. 消费要求操作类别与凭据签发时固化的类别一致，不一致返回 ErrClassMismatch；操作摘要与挑战登记不一致同样返回 ErrClassMismatch。
8. 消费时再次核对白名单：构造之后追加的类别只对之后签发的凭据有效，已签发凭据的类别保持不变，不因白名单扩充而获得新类别。
9. 凭据只能消费一次，重复消费返回 ErrGrantConsumed；超过有效刻数返回 ErrGrantExpired，过期后不再产生任何放行结果。
10. 兜底凭据消费成功只表示这一次操作通过，不生成会话级授权标记，后续普通请求仍按原有认证结果处理。
11. 兜底签发、白名单拒绝与越权消费都写审计事件，事件只追加不修改，按发生顺序返回；查询类别时未知凭据返回 ErrGrantNotFound。
12. 快照保存恢复码状态、凭据类别与兜底标记、挑战登记与有效刻；恢复时校验凭据与核销记录是否自洽，损坏或矛盾返回 ErrInvalidSnapshot 且现场不变；核销、消费与恢复并发执行时按用户串行，不得重复签发。

硬约束：兜底凭据只限白名单类别，类别必须与挑战登记一致；核销与签发原子完成，同一恢复码只成功一次；兜底消费不产生会话级授权；兜底签发与拒绝写入审计，快照恢复前后类别与状态连续。

验收以 RecoveryCodeFallback 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
