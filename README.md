# batch57-go-safety-net-07 / redis_redirect_classifier

模块路径：gsb/batch57-go-safety-net-07
包名：task
实现文件：redis_redirect_classifier.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-07 导入实现）

## 题面

缓存代理的安全重定向分类出了偏差：永久迁移被当成一次性跳转处理，槽的归属一直停在旧节点，新写入反复被转回来，迁移后的访问控制被绕过；另一些现场反过来，把一次性跳转当成永久迁移，后续请求绕过跳转标记直奔旧节点，标记也没人清理，连接上残留的标记还互相干扰；映射版本只跟着生效的永久迁移走，可现场版本号却在乱跳。范围在模块 `gsb/batch57-go-safety-net-07` 的文件 `redis_redirect_classifier.go`，包名 `task`，核心类型 `RedisRedirectClassifier`。

需要落地的公开入口：

NewRedisRedirectClassifier(slotCount int) (*RedisRedirectClassifier, error)
ApplyMoved(slot int, node string, mapVersion uint64) error
BeginAsk(slot int, node string, tick int64) (AskToken, error)
ConsumeAsk(token AskToken, conn string) error
MarkAsking(conn string) error
IsAsking(conn string) bool
ClearAsk(conn string) error
SlotOwner(slot int) (string, bool)
Version() uint64
AuditCounters() RedirectCounters
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() RedirectStats

行为与边界：

1. 槽数在构造时必须大于零，否则直接失败；槽位编号从零到槽数减一，越界报槽越界，映射与版本都不动，构造后槽数不可变。
2. 收到永久迁移时按槽写入新归属并提升映射版本；版本必须高于当前版本才生效，节点名为空整笔拒绝。
3. 相同永久迁移重复到达幂等：归属不变、版本不变，只按一次计；同版本换节点按冲突拒绝，保留原归属。
4. 一次性跳转只对当前请求有效：登记时给出令牌与目标节点，不回写槽归属，也不改映射版本；槽从未有归属时登记成功，但查到归属仍为空。
5. 使用一次性跳转前连接必须先置跳转标记；未置标记就使用，报需要标记；标记重复置位不报错，清理对未标记连接为空操作。
6. 同一令牌只能用一次，第二次使用报已用，即使目标节点与第一次相同，令牌用后即废；换连接使用报未知令牌。
7. 一次性跳转不改变槽归属，使用前后查到的归属与版本必须一致。
8. 令牌按逻辑帧判定过期，登记当帧可用，超过期限帧即过期，过期后使用报未知令牌，过期令牌不计入使用项。
9. 携带旧映射版本的永久迁移不得回退映射，只按版本更高者生效；旧版本到达只记一次陈旧计数，不改归属。
10. 两类重定向分别计数，永久迁移按生效、重复与陈旧分列，一次性跳转按登记、使用与过期分列。
11. 跳转链形成环时拒绝并报环，同一链内目标重复即视为环，环判定只看本次链，不污染槽归属，环外节点不受影响。
12. 快照保住槽归属、版本、令牌状态、连接标记与全部计数；恢复后行为与中断前一致，非法快照报无效。

硬约束：永久迁移幂等且只进不退；一次性跳转不回写映射、令牌一次有效；连接标记按连接隔离；两类计数分开；快照恢复保留版本与令牌。

验收以 RedisRedirectClassifier 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
