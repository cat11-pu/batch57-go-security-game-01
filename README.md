# batch57-go-safety-other-05 / cache_snapshot_epoch_guard

模块路径：gsb/batch57-go-safety-other-05
包名：task
实现文件：cache_snapshot_epoch_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-05 导入实现）

## 题面

缓存快照恢复之后，几个空间里本该失效的旧条目重新被读到：同一键在代际提升前写入的旧值盖过了新值，被隔离的空间恢复后又查得到内容，最严重的一次是把一周前的快照直接还原，有效代际被整体拉回三代之前，新写入的条目全部失去归属。待改的包是 gsb/batch57-go-safety-other-05，文件名 cache_snapshot_epoch_guard.go，主类型 CacheSnapshotEpochGuard，职责是按空间维护有效代际、缓存条目与隔离集合，并让快照携带快照代际参与恢复裁决。

对外接口至少包含以下这些，签名需保持自洽：
- func NewCacheSnapshotEpochGuard() *CacheSnapshotEpochGuard
- func (g *CacheSnapshotEpochGuard) AcquireFillCredential(tenant string) (FillCredential, error)
- func (g *CacheSnapshotEpochGuard) Commit(tenant, key string, value []byte, cred FillCredential) error
- func (g *CacheSnapshotEpochGuard) Get(tenant, key string) ([]byte, error)
- func (g *CacheSnapshotEpochGuard) BumpEpoch(tenant string) (uint64, error)
- func (g *CacheSnapshotEpochGuard) Snapshot() (string, error)
- func (g *CacheSnapshotEpochGuard) Restore(snapshotID string) error
- func (g *CacheSnapshotEpochGuard) AdoptEpoch(snapshotID, proof string) error
- func (g *CacheSnapshotEpochGuard) Quarantine(tenant string) error
- func (g *CacheSnapshotEpochGuard) Stats() GuardStats
- func (g *CacheSnapshotEpochGuard) AuditEvents() []AuditEvent

行为与边界要求：
1. 写入必须携带填充凭据，凭据绑定的空间与目标空间不一致时返回 ErrTenantMismatch，条目一字不写；凭据代际落后于当前有效代际同样拒绝，且不改变任何已有条目。
2. 代际达到上限后再提升返回 ErrEpochExhausted，有效代际停在原值；提升成功后该空间此前写入的条目全部不可读，读取返回未命中而不是旧值。
3. 条目可见性只按有效代际判定：写入时的代际与当前代际相同才可见，代际一旦前移，旧条目立即转入隔离集合，不允许被同一键的新写入复用。
4. 恢复代际低于当前有效代际的快照返回 ErrSnapshotRegression，拒绝后读取行为与恢复前逐键一致，代际与隔离集合都不动。
5. 恢复代际高于当前有效代际的快照返回 ErrAdoptionRequired，未经显式采纳不得把这种快照写进现场；只有 AdoptEpoch 携带正确凭证采纳之后，同一快照才允许恢复。
6. 采纳之后恢复该快照，快照里属于旧代际的条目全部隔离，读取一律未命中；只有与快照代际一致的条目可读，隔离集合按空间合并而不是覆盖。
7. 同一快照连续恢复两次，第二次返回与第一次一致的结果，条目数、代际与隔离集合计数都不变，不产生重复快照编号。
8. 恢复过程全有或全无：快照内容损坏或中途校验失败返回 ErrSnapshotCorrupt，现场必须保持恢复前的代际、条目与隔离集合，不能留下半套条目。
9. 同一快照正在恢复时再次进入返回 ErrRestoreInProgress，后到的调用不等待、不改状态；恢复与快照采集互斥，采集只能看到完整状态。
10. 未知快照编号返回 ErrInvalidSnapshot；同一编号对应不同内容时返回 ErrSnapshotIDConflict，冲突判定先于内容写入。
11. 隔离入口把该空间下全部条目置为隔离，重复隔离幂等且计数不变；隔离状态必须进入快照，恢复后仍为隔离。

不可让步：恢复后的有效代际不得低于恢复前的当前代际；快照必须保留隔离集合与快照代际；重复恢复幂等；快照采集、采纳与恢复都要一次性完成，并发读取不能看见半套状态。

验收以 CacheSnapshotEpochGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
