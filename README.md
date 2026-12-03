# batch57-go-safety-auth-08 / bridge_quota_guard

模块路径：gsb/batch57-go-safety-auth-08
包名：task
实现文件：bridge_quota_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-08 导入实现）

## 题面

换证窗口里，值班同事发现一条高频会话把桥接额度用光后，其他会话的旧代请求也一起被拒；另有一次额度恰好用尽的那次请求被判失败，下一次反而通过；并发压测里还出现过实际放行次数超过上限的情况，轮换之后旧代额度也没有回到满额。现在重做落在 gsb/batch57-go-safety-auth-08 的 bridge_quota_guard.go，类型 BridgeQuotaGuard（包名 task），核心对象是轮换水位与桥接额度。

对外方法按下面的签名来：

- func NewBridgeQuotaGuard(bridgeTicks, maxBridgePerSession int) (*BridgeQuotaGuard, error)
- func (g *BridgeQuotaGuard) Register(credentialID, sessionID string, tick int) error
- func (g *BridgeQuotaGuard) Rotate(credentialID, requestID string, tick int) (Generation, error)
- func (g *BridgeQuotaGuard) Authorize(credentialID string, gen Generation, requestStart, tick int) error
- func (g *BridgeQuotaGuard) Remaining(credentialID string) (int, error)
- func (g *BridgeQuotaGuard) Revoke(credentialID string, tick int) error
- func (g *BridgeQuotaGuard) Expire(tick int) (int, error)
- func (g *BridgeQuotaGuard) Snapshot() ([]byte, error)
- func (g *BridgeQuotaGuard) Restore(data []byte) error
- func (g *BridgeQuotaGuard) Stats() GuardStats

行为与边界要求：

1. 构造时桥接窗口与每会话额度上限都必须为正，任一非正返回 ErrQuotaInvalid；构造成功后每个会话都是满额。
2. 登记把凭据绑定到一个会话，凭据标识或会话为空返回 ErrQuotaInvalid；同一凭据重复登记同一会话幂等成功，改绑另一个会话返回 ErrQuotaInvalid。
3. 轮换产生新的一代，新代立即可以放行，旧代只在窗口内且额度未耗尽时可被放行；轮换把该会话额度重置为新上限，并写一条事件记录。
4. 额度按会话隔离：一个会话把额度用光，另一个会话的旧代仍然可以桥接，两边互不影响。
5. 每次用旧代放行核销该会话一个额度，额度恰好用尽的那一次请求应当成功，下一次才返回 ErrBridgeExhausted。
6. 两个会话并发各自核销额度时互不干扰；同一个会话的核销与判定在同一临界区完成，不允许先判断再扣减，压测下实际放行次数不得超过上限。
7. 额度耗尽后旧代立即关闭，即使桥接窗口还没过，带旧代的放行返回 ErrBridgeExhausted；窗口已过的旧代返回 ErrGenerationStale，这两种拒绝要能区分。
8. 新代放行不占旧代额度；窗口未过但已撤销的凭据一律返回 ErrCredentialRevoked，撤销只冻结额度，不清零剩余额度。
9. Expire 清理窗口已过的旧代记录并返回清理条数，重复调用结果为零；tick 必须单调不减，倒退返回 ErrTickRegression。
10. 未知凭据返回 ErrCredentialNotFound；Remaining 返回该会话剩余额度，未知凭据同样返回 ErrCredentialNotFound。
11. 快照保存每会话剩余额度、当前代数、轮换水位与撤销标记；恢复后 Remaining 与 Authorize 的结果与中断前一致，坏快照返回 ErrInvalidSnapshot 且现场不变。
12. Stats 汇总会话数、放行次数、拒绝次数与清理条数，计数只在实际放行或拒绝发生后增加。

硬约束有四类：额度核销与放行判定必须原子，并发下总放行次数不得超过该会话上限；额度只能按会话隔离，任何路径都不得跨会话借用或共享；轮换重置额度与旧代关闭要么同时生效要么都不生效，不能出现新代已生效、旧代额度还没重置的中间状态；快照恢复要保留剩余额度、代数与撤销标记，坏数据不改动现场。第 5、6 条按上述口径处理，不得用先扣后判或事后回补来凑数。

验收以 BridgeQuotaGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
