# batch57-go-safety-auth-09 / credential_deadline_sentry

模块路径：gsb/batch57-go-safety-auth-09
包名：task
实现文件：credential_deadline_sentry.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-09 导入实现）

## 题面

值班时发现一组认证凭据明明已经过了绝对到期时刻，轮换入口还是给它签发了新一代，并且把可用时间往后延了一截；另一个凭据在到期后仍有已经发起的请求被放行，理由是请求发起于到期之前。边界也很模糊：到期 tick 与轮换 tick 恰好相等时，轮换居然成功。待改的包是 `gsb/batch57-go-safety-auth-09`，实现文件 `credential_deadline_sentry.go`，包名 `task`，主类型 `CredentialDeadlineSentry`，负责签发登记、轮换、代际判定、绝对到期与快照。

对外接口：

NewCredentialDeadlineSentry(bridgeTicks int) *CredentialDeadlineSentry
Register(credentialID, user string, issuedTick, deadlineTick int) error
Rotate(credentialID, requestID string, tick int) (Generation, error)
Authorize(credentialID string, generation int, requestStart, tick int) error
Revoke(credentialID string, tick int) error
Expire(tick int) int
DeadlineOf(credentialID string) (int, error)
GenerationOf(credentialID string) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() CredentialStats

行为与边界：

1. 登记要求标识与使用者非空，签发 tick 与到期 tick 都不为负，且到期不早于签发；到期早于签发或为负返回 ErrDeadlineInvalid。
2. 到期边界按 tick 相等即到期：任何判定都使用当前 tick 大于等于到期 tick 即视为到期，不是严格大于。
3. 轮换只允许在到期前提交：未知凭据返回 ErrCredentialNotFound，提交 tick 大于等于到期 tick 返回 ErrCredentialExpired，提交 tick 早于签发 tick 返回 ErrDeadlineInvalid。
4. 到期 tick 与轮换 tick 恰好相等时，轮换必须失败并返回 ErrCredentialExpired，不能因为还没超过而放行。
5. 轮换成功后启用新一代并让旧代立即失效；新一代沿用原绝对到期 tick，任何轮换都不能把它往后推；用旧代授权返回 ErrGenerationStale。
6. 同一请求号重复提交轮换是幂等的，返回第一次生成的同一代；不同请求号在同一 tick 上竞争时只有一个成功，另一个返回 ErrRotationConflict。
7. 授权同时检查代际与到期：代际低于当前代返回 ErrGenerationStale，代际高于当前代同样返回该错误；当前 tick 达到到期 tick 时返回 ErrCredentialExpired。
8. 到期后已经发起的请求也必须被拒：即使请求发起 tick 早于到期 tick，只要授权时刻达到到期 tick，就返回 ErrCredentialExpired。
9. 撤销在给定 tick 生效，撤销后该凭据全部代立即失效，授权与轮换都返回 ErrCredentialExpired；重复撤销保持幂等。
10. 到期清理以到期判定为权威：删除到期 tick 加桥接窗口之后的凭据元数据并返回条数，窗口内的凭据仍可查询到期 tick；清理后查询返回 ErrCredentialNotFound。
11. 到期判定与新代写入必须在同一临界区内完成，并发授权不得看到已到期但仍能授权，或者旧代已失效但新代未就绪的中间态。
12. 快照保存签发与到期 tick、当前代、轮换请求号与撤销标记；坏快照返回 ErrInvalidSnapshot 且现有状态不变；恢复后的到期判定、代际与统计与导出前一致；统计分别记录活跃凭据数、到期数、成功轮换数与按原因归类的拒绝数。

硬约束有三类：到期判定与轮换提交必须原子，不能分割成两步；代际失效必须立即对所有代生效，新代不得延长绝对到期；快照恢复要完整保留 tick 与请求号，坏数据不改动现有状态。

验收以 CredentialDeadlineSentry 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```


