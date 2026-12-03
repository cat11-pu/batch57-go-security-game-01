# batch57-go-safety-net-08 / redis_multikey_slot_guard

模块路径：gsb/batch57-go-safety-net-08
包名：task
实现文件：redis_multikey_slot_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-08 导入实现）

## 题面

缓存侧的多键读写最近出现过半成功的情况：一次请求里的几个键落在不同槽位，服务只校验了第一个键就放行，执行到第二个键时才报错，前面的写入已经落下去，回滚无从谈起；同一批拒绝事件在审计里只剩一条，看不到被拒的键数与槽位集合，按标记划分的键空间也因此串了组。请在本工程的 gsb/batch57-go-safety-net-08 模块中修复多键槽位裁决，文件名 redis_multikey_slot_guard.go，类型 RedisMultikeySlotGuard，核心对象是键集合到槽位集合的裁决。

裁决器先收集请求里的全部键，逐键算出槽位，得到槽位集合后再决定放行还是拒绝；放行意味着执行可以开始，拒绝意味着一段都不执行。请求可以带只读标记，但只读不改变跨槽的判定。键的数量没有固定形态，可能只有一个，也可能一次带上十几个；标记写在键的内部，不同业务方用不同标记区分自己的键范围，裁决只关心最终落到的槽位。审计按每次裁决记录键数、槽位集合与结果，拒绝计数用于隔离不同键空间。单键请求与多键请求走同一条裁决路径，调用方希望同一请求无论提交多少次、并发多少路，看到的裁决都一致。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewRedisMultikeySlotGuard(maxKeys int) *RedisMultikeySlotGuard
- func (g *RedisMultikeySlotGuard) Route(keys []string, readonly bool) (RouteResult, error)
- func (g *RedisMultikeySlotGuard) RouteWithMarker(keys []string, marker string, readonly bool) (RouteResult, error)
- func (g *RedisMultikeySlotGuard) Slots(keys []string) ([]uint16, error)
- func (g *RedisMultikeySlotGuard) DistinctSlots(keys []string) (int, error)
- func (g *RedisMultikeySlotGuard) SlotOf(key string) (uint16, error)
- func (g *RedisMultikeySlotGuard) Validate(keys []string) error
- func (g *RedisMultikeySlotGuard) Audit() []AuditEntry
- func (g *RedisMultikeySlotGuard) RejectCount() int
- func (g *RedisMultikeySlotGuard) Snapshot() ([]byte, error)
- func (g *RedisMultikeySlotGuard) Restore(data []byte) error
- func (g *RedisMultikeySlotGuard) Stats() SlotGuardStats

行为与边界要求：
1. 空键、空字符串键返回 ErrEmptyKey，整次裁决作废，不留下半份审计，也不产生任何执行。
2. 先对全部键算槽位再裁决：槽位集合只有一个值时放行，出现两个及以上返回 ErrCrossSlot，并且零执行。
3. 槽位计算结果必须落在 0 到 16383，越界返回 ErrSlotOutOfRange，整批键一个都不放行。
4. 哈希标记只取第一对大括号里的内容参与算槽；前缀不同但标记相同的键视为同槽。
5. 标记内容按字节区分大小写：{Tenant} 与 {tenant} 是不同标记，必须落到不同槽，不得按大小写不敏感归并。
6. 键数量恰好达到构造上限时仍要把全部键算完再裁决；超过上限返回 ErrTooManyKeys，不得只算前一部分就下结论。
7. 只读标记为真时跨槽请求同样返回 ErrCrossSlot，不放行，也不降级成逐键执行。
8. 放行返回目标槽位与键数；拒绝返回错误并写一条审计，记录键数、槽位集合与原因，放行与拒绝都不改变任何键的归组。
9. 同一请求重复提交结果一致，审计条目不因重复提交成倍增长；并发裁决互不看见对方的半套槽位集合，计数原子累加。
10. 快照保存上限、放行与拒绝计数及审计条目；恢复校验计数与条目一致，坏数据返回 ErrInvalidSnapshot 且现场不变，恢复后 RejectCount 与 Audit 与导出前一致。
11. Stats 给出总请求、放行、跨槽拒绝、超限拒绝与按标记区分的拒绝数；同一标记下的键在统计里归入同一视图，不同标记互不混算。

验收以 RedisMultikeySlotGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
