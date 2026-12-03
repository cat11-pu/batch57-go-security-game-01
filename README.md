# batch57-go-safety-net-09 / redis_slotmap_version

模块路径：gsb/batch57-go-safety-net-09
包名：task
实现文件：redis_slotmap_version.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-09 导入实现）

## 题面

安全审计发现缓存集群的槽映射被旧表回刷：回刷用的是上周的旧表，版本号比线上低，结果一组已经迁走的槽又回到了旧节点，请求绕过迁移后的访问控制落到旧节点；同时整表刷新只带了部分槽就提交，居然也生效了，未带到的槽被留成空归属，请求可以被引到未受保护的槽。还有两个小问题：查询未知槽时返回了空节点而不是未分配，重定向计数没有上限，个别请求一路跟着跳转，把延迟拖垮。待改的包是 `gsb/batch57-go-safety-net-09`，实现文件 `redis_slotmap_version.go`，包名 `task`，主类型 `RedisSlotmapVersion`，负责槽归属表、单调版本、整表刷新和重定向控制。

对外接口：

NewRedisSlotmapVersion(slotCount, maxRedirects int) *RedisSlotmapVersion
LoadFull(owners []string, version int) error
ApplyMoved(slot int, node string, version int) error
OwnerOf(slot int) (string, error)
Version() int
Unassigned() []int
SlotCount() int
BeginRequest() int
ChargeRedirect(req int) error
ReleaseRequest(req int) error
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() SlotmapStats

行为与边界：

1. 构造时槽数必须为正，非正按 16384 处理；重定向预算为负按 0 处理；槽号从 0 到槽数减一，越界访问一律返回 ErrSlotOutOfRange。
2. 整表刷新必须覆盖全部槽，长度不符、任一项为空或版本非正返回 ErrMapIncomplete，旧表保持原样；刷新成功后版本等于提交版本。
3. 版本只升不降：提交版本低于当前版本返回 ErrVersionStale；版本相等时只允许整表一致或同槽同值的幂等提交。
4. 相同版本但同一槽归属不同时，拒绝整次更新并返回 ErrVersionStale，不能按后到者覆盖已有归属。
5. 单槽更新携带版本：版本低于当前返回 ErrVersionStale；版本等于当前时只允许同槽同值的幂等提交，不同值返回 ErrVersionStale；版本高于当前时只改该槽并把版本推进到提交版本。
6. 未加载或从未分配的槽查询返回 ErrSlotUnassigned，不返回空节点；全部槽都有归属时未分配列表为空，列表按槽号升序给出。
7. 每个请求有独立的重定向预算，开始请求返回请求号；每次跳转消耗一次，预算用尽后再遇到一次跳转必须失败并返回 ErrRedirectBudget，不能放行最后一次。
8. 请求释放后计数归零，再次计费返回 ErrSlotUnassigned；同一请求重复释放保持幂等，不影响其他请求的计数。
9. 未知请求号计费或释放返回 ErrSlotUnassigned，不得隐式创建请求，也不得把计数记到别的请求上。
10. 整表刷新必须原子生效，并发查询只能看到旧表或新表的完整状态，不能看到部分槽已换、部分槽还是旧值；同版本并发刷新只有一个成功，其余返回 ErrVersionStale。
11. 快照保存版本、全表归属、统计与拒绝计数；坏快照返回 ErrInvalidSnapshot 且现有映射不变；恢复后归属、版本与未分配列表与导出前一致。
12. 统计给出槽总数、已分配数、未分配数、当前版本、版本拒绝次数与预算拒绝次数；版本拒绝按发生顺序累计，只增不减。

硬约束有三类：版本单调与整表覆盖是硬门槛，低版本和缺槽一律拒绝；整表刷新与单槽更新必须原子，查询不能看到半张表；重定向预算是硬上限，用尽即失败，快照恢复要完整保留版本与全表。

验收以 RedisSlotmapVersion 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
