# batch57-go-safety-net-11 / nfs_slot_reply_cache

模块路径：gsb/batch57-go-safety-net-11
包名：task
实现文件：nfs_slot_reply_cache.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-11 导入实现）

## 题面

文件服务侧报了一起重复执行：同一次复合请求在网络抖动后被原样重放了两次，业务两次都真的执行了，第二次本应命中回复缓存拿到同一份结果，实际却什么都没命中。继续排查：执行中的同槽同序号请求还被并发执行第二遍；有的回复在操作未完成时就被写进缓存，失败的中间结果也被当成成功回放；缓存因空间不足淘汰旧回复后，同一序号的旧请求又被当成新请求完整执行了一遍。请在本工程的 gsb/batch57-go-safety-net-11 模块中修复槽位序号与回复缓存，文件名 nfs_slot_reply_cache.go，类型 NfsSlotReplyCache，核心对象是槽位序号与回复缓存。

每个会话有固定数量的槽位，每槽记录最近完成的序号与对应回复。新请求开始时序号必须等于上次完成序号加一；同一槽位同一序号的重复请求在完成后直接返回缓存回复，绝不再次执行操作；槽位执行中，同槽同序号请求返回占用错误，不能开第二份执行。槽位完成后才允许写缓存，缓存与槽位序号对应；缓存里找不到旧回复时，重放必须失败，不得回落执行。快照保存每槽的期望序号、执行中的请求与缓存内容，恢复后命中判定与未中断时一致。

一次请求执行两次，意味着同一份副作用落了两遍；回复缓存存在的全部意义，就是把第二次变成一次只读回放。系统对外只承诺：同一槽位同一序号至多执行一次，执行结果只以缓存形式对外复用。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewNfsSlotReplyCache(slotCount, cacheSize int) *NfsSlotReplyCache
- func (c *NfsSlotReplyCache) Begin(slot int, seq uint32) (token string, err error)
- func (c *NfsSlotReplyCache) Complete(slot int, seq uint32, reply []byte) error
- func (c *NfsSlotReplyCache) Replay(slot int, seq uint32) (reply []byte, hit bool, err error)
- func (c *NfsSlotReplyCache) ReplyOf(slot int, seq uint32) ([]byte, bool)
- func (c *NfsSlotReplyCache) SlotState(slot int) SlotState
- func (c *NfsSlotReplyCache) HighestSlot() int
- func (c *NfsSlotReplyCache) InFlight() int
- func (c *NfsSlotReplyCache) ClearSlot(slot int) error
- func (c *NfsSlotReplyCache) Snapshot() ([]byte, error)
- func (c *NfsSlotReplyCache) Restore(data []byte) error
- func (c *NfsSlotReplyCache) Stats() CacheStats

行为与边界要求：
1. 槽号越界返回 ErrBadSlot，槽位与缓存都不改动。
2. 序号必须等于上次完成序号加一，否则返回 ErrBadSequence；槽位首次使用从 1 开始。
3. 槽位空闲时 Begin 转入执行中并返回凭据；同一槽位已有执行中的请求时再次 Begin 返回 ErrSlotBusy。
4. 执行中的同槽同序号请求返回 ErrSlotBusy，绝不并发执行第二份。
5. Complete 必须匹配执行中的槽位与序号，否则返回 ErrBadSequence 且不推进序号。
6. 只有 Complete 成功后才写缓存；未完成或失败的结果不进入缓存。
7. 完成之后同槽同序号 Replay 返回缓存回复与命中标记，执行计数保持不变。
8. 缓存因空间不足淘汰旧回复后，旧序号 Replay 返回 ErrReplyEvicted，不得回落执行。
9. 槽位完成后 Begin 同序号、或 Begin 值不大于已完成序号，一律返回 ErrBadSequence；重复 Complete 同样返回 ErrBadSequence。
10. ClearSlot 只清空空闲槽位，执行中槽位返回 ErrSlotBusy；HighestSlot 返回已完成的最高槽号，InFlight 返回正在执行的数量。
11. 快照保存每槽的期望序号、执行中请求与全部缓存回复；恢复后命中判定、占用判定与未中断时一致，缓存缺失的旧序号仍返回 ErrReplyEvicted。

硬约束：序号严格连续，同一槽位同一序号至多执行一次；Begin 的占用判定与状态切换在同一原子步骤内完成，并发请求只允许一个进入执行；重放只读缓存，命中不产生副作用，缓存缺失时不得回落到执行；缓存只在 Complete 成功后写入，与槽位序号一一对应；快照保存期望序号、执行中请求与缓存内容，恢复后不得把旧请求当成新请求。

验收以 NfsSlotReplyCache 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
