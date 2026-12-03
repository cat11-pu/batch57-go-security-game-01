# batch57-go-safety-net-10 / redis_ask_token_lease

模块路径：gsb/batch57-go-safety-net-10
包名：task
实现文件：redis_ask_token_lease.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-10 导入实现）

## 题面

集群重分片之后，跳转凭据开始乱飞：连接断开前签发的跳转凭据，断开后仍被接受，请求被送到了早已迁走的旧目标；同一枚凭据后来又在另一条连接上被消费成功；到期时刻再等一个 tick 居然还能用；令牌表满时还把未到期的条目挤掉了。请在本工程的 gsb/batch57-go-safety-net-10 模块中修复跳转凭据的租约绑定，文件名 redis_ask_token_lease.go，类型 RedisAskTokenLease，核心对象是槽位到目标节点、连接与到期 tick 的绑定。

凭据从已签发走到已消费、已过期或随连接断开而消失；连接只有在线与断开两种；目标从待跳转走到已跳转。签发、消费、断开清理与到期清理都要留下审计记录，任何一条失效路径都不能静默处理，也不能让旧连接借着相同的连接标识重新拿到凭据。重分片的跳转窗口很短，凭据离开原连接就该失效，审计里要能看出是哪一条路径让它失效的。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewRedisAskTokenLease(maxTokens int, ttlTicks int64) *RedisAskTokenLease
- func (l *RedisAskTokenLease) Issue(slot int, node, conn string, tick int64) (string, error)
- func (l *RedisAskTokenLease) Consume(token, conn string, tick int64) error
- func (l *RedisAskTokenLease) RevokeConn(conn string) int
- func (l *RedisAskTokenLease) Expire(tick int64) int
- func (l *RedisAskTokenLease) Peek(token string) (TokenView, error)
- func (l *RedisAskTokenLease) BindTarget(token, node string) error
- func (l *RedisAskTokenLease) ListByConn(conn string) []string
- func (l *RedisAskTokenLease) Usage() LeaseUsage
- func (l *RedisAskTokenLease) Snapshot() ([]byte, error)
- func (l *RedisAskTokenLease) Restore(data []byte) error
- func (l *RedisAskTokenLease) Stats() LeaseStats

行为与边界要求：
1. 签发时记录槽位、目标、连接与到期 tick，到期 tick 为签发 tick 加上构造参数给出的租约长度。
2. 消费必须来自签发时绑定的连接；跨连接返回 ErrConnMismatch，凭据保持未核销，也不写核销记录。
3. 消费成功后凭据即刻作废，核销记录保留到清理为止；同一凭据二次消费返回 ErrTokenUsed。
4. 到期判定的边界要卡死：在到期 tick 当刻仍可消费，从下一个 tick 起返回 ErrTokenExpired。
5. 连接断开时清空该连接名下全部未消费凭据；断开之后再消费返回 ErrTokenUnknown，并写入审计。
6. 表满时新签发返回 ErrTokenLimit，绝不挤掉任何未到期凭据；已消费与已过期的条目可以被回收腾位。
7. 未知或已被清理的凭据一律返回 ErrTokenUnknown，不区分是被清理还是从未存在。
8. BindTarget 只对未消费、未过期的凭据生效；改绑到同一目标按幂等处理，改绑与拒绝都写审计。
9. Expire 按 tick 清理过期凭据并返回清理数量，未到期凭据不受影响；边界 tick 上的凭据留到下一个 tick 再清。
10. 快照保存凭据与连接的绑定及到期 tick；恢复之后原连接签发的凭据一律作废，即使连接标识完全相同。
11. 快照损坏或被截断返回 ErrInvalidSnapshot，现场保持不变，已签发凭据不受牵连。
12. Usage 与 ListByConn 是只读视图，不改变任何凭据状态，也不触发清理，更不会顺手续期。

硬约束：凭据绑定连接，跨连接一律拒绝；连接断开清空其名下凭据；到期按逻辑 tick 判定；表满拒绝新签发而不淘汰未到期项；恢复快照后旧连接凭据全部作废。

验收以 RedisAskTokenLease 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
