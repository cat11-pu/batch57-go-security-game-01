# batch57-go-safety-net-14 / nfs_reply_eviction

模块路径：gsb/batch57-go-safety-net-14
包名：task
实现文件：nfs_reply_eviction.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-14 导入实现）

## 题面

文件共享安全网关的回复缓存设了条数上限之后，现场出现了重放执行：请求方因为网络抖动重发了一个旧序号的请求，网关没认出它是旧请求，直接当成新请求又执行了一遍，同一个目录项被删了两次。另一些时候，缓存里明明还有空位，旧序号却命中了上一轮会话留下的回复，请求方拿到的是早已过期的结果，重放防护被绕过。请在本工程的 gsb/batch57-go-safety-net-14 模块中修复回复缓存的淘汰与命中，文件名 nfs_reply_eviction.go，类型 NfsReplyEviction，核心对象是会话回复缓存条数上限与淘汰水位。

缓存按槽位与序号存放回复，条数上限固定。满员时淘汰最早完成的那一条，并把它的序号记进淘汰水位。被淘汰过的序号再次到达，一律按专门的错误拒绝，绝不能重新执行；同一槽位来了新序号并写入完成之后，旧条目才可以淘汰。每条缓存都带会话代际，代际不符不命中。

值守同事需要能查到：当前缓存里有多少条、淘汰水位到了哪个序号、某个序号是不是已经被淘汰。这三个答案必须与实际缓存一致，否则一次网络重发就会被误判成新请求，重复动作还会再发生一遍。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewNfsReplyEviction(cacheSize int) (*NfsReplyEviction, error)
- func (c *NfsReplyEviction) Put(slot int, seq uint64, reply []byte, epoch uint64) error
- func (c *NfsReplyEviction) Get(slot int, seq uint64, epoch uint64) ([]byte, bool, error)
- func (c *NfsReplyEviction) Evicted(seq uint64) bool
- func (c *NfsReplyEviction) Watermark() uint64
- func (c *NfsReplyEviction) Entries() []CacheEntry
- func (c *NfsReplyEviction) Size() int
- func (c *NfsReplyEviction) Evict(slot int, seq uint64) error
- func (c *NfsReplyEviction) Clear() error
- func (c *NfsReplyEviction) Snapshot() ([]byte, error)
- func (c *NfsReplyEviction) Restore(data []byte) error
- func (c *NfsReplyEviction) Stats() CacheStats

行为与边界要求：
1. 条数上限小于一时构造失败；槽位越界返回 ErrBadSlot，缓存内容与淘汰水位都不改动。
2. 缓存未满时写入直接成功；同一槽位同一序号同一代际重复写入按幂等覆盖处理，条数不增加。
3. 缓存满员时淘汰最早完成的那一条，被淘汰的序号进入淘汰水位，水位只增不减。
4. 被淘汰的序号再次到达返回 ErrEvicted，不重新执行也不写回缓存，即使该槽位此刻空闲也一样。
5. 同一槽位来了新序号并写入完成之后，旧序号才可以淘汰；旧条目在淘汰之前仍然可以命中。
6. 同一槽位同一序号但会话代际不同，返回 ErrEpochMismatch，既不命中旧回复，也不覆盖旧条目。
7. 命中只返回保存时的回复内容，命中本身不改变完成先后，也不移动淘汰水位。
8. 缓存满员、淘汰与拒绝都留一条审计记录，记录里带槽位、序号与代际；审计记录不占用缓存条数。
9. 淘汰之后条数严格等于上限减一，直到下一次写入才回到上限。
10. 条目状态与淘汰水位在同一步内原子更新，并发读写看不到半淘汰的条目，也不会两条同时被淘汰。
11. 快照保存缓存顺序、每条条目的槽位序号代际与淘汰水位；恢复后 Watermark 与 Entries 必须与快照时一致。
12. 快照条数超过上限、水位与缓存内容对不上、条目不完整，一律返回 ErrInvalidSnapshot，恢复失败不改动现有缓存。

硬约束：条数上限固定，淘汰只按完成先后进行；淘汰过的序号永久拒绝，绝不重新执行；代际不符一律不命中；快照必须同时保住缓存内容与淘汰水位，恢复后重放判断与中断前完全相同。

验收以 NfsReplyEviction 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
