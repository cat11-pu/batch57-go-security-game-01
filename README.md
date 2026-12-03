# batch57-go-safety-other-06 / tenant_cache_suspension_guard

模块路径：gsb/batch57-go-safety-other-06
包名：task
实现文件：tenant_cache_suspension_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-06 导入实现）

## 题面

租户被停用之后，缓存里的私有条目仍然能被读出来：同一个键换个入口就命中了旧值；更严重的是，某个租户作为来源提供给其他租户的共享条目没有跟着撤回，别的租户继续读到已停用来源的数据；等到恢复时，旧代际的条目又直接复活，而停用期间做的快照一恢复就把停用状态抹掉了；停用期间还有写入落到旧代际，恢复后新旧条目混在一起。问题落在 gsb/batch57-go-safety-other-06 的 tenant_cache_suspension_guard.go，包名 task，核心类型 TenantCacheSuspensionGuard，负责租户停用屏障、私有条目隔离、共享条目撤回与代际提升。

公开接口按下面签名：
- func NewTenantCacheSuspensionGuard() *TenantCacheSuspensionGuard
- func (g *TenantCacheSuspensionGuard) Suspend(tenant string) (SuspensionMark, error)
- func (g *TenantCacheSuspensionGuard) Resume(tenant string) (uint64, error)
- func (g *TenantCacheSuspensionGuard) Get(tenant, key string) (string, error)
- func (g *TenantCacheSuspensionGuard) Write(tenant, key, value string) error
- func (g *TenantCacheSuspensionGuard) WithdrawShared(sourceTenant string) (int, error)
- func (g *TenantCacheSuspensionGuard) Status(tenant string) (TenantStatus, error)
- func (g *TenantCacheSuspensionGuard) Snapshot() ([]byte, error)
- func (g *TenantCacheSuspensionGuard) Restore(data []byte) error
- func (g *TenantCacheSuspensionGuard) AuditEvents() []AuditEvent
- func (g *TenantCacheSuspensionGuard) Stats() Stats

行为与边界：
1. 停用与读写原子互斥：Suspend 返回后，该租户的 Get 与 Write 一律返回 ErrTenantSuspended，不区分键是否存在，也不泄露条目值。
2. 停用只影响本租户的私有条目与以它为来源的共享条目；其他租户的私有条目照常读写，互不影响。
3. 停用把本租户私有条目转入隔离而不是删除；隔离条目不可读、不可写、不计入可读条目数，显式恢复前保持隔离。
4. 共享条目的来源集合中只要有一个来源租户处于停用，整条共享条目对所有租户撤回；读取共享条目时按来源逐一校验，其他来源仍然有效也不改变整体不可读的结论。
5. 重复停用返回 ErrAlreadySuspended；未知租户返回 ErrTenantNotFound；停用状态单调保持，直到显式恢复，停用印记一旦落下，后续读写都不再触碰条目内容。
6. 停用与恢复并发时只允许一个终态：另一个必须返回 ErrResumeConflict，不能出现既停用又恢复的中间状态。
7. Resume 提升租户代际并返回新代际；恢复后旧代际的条目一律不可见，Get 旧键返回 ErrKeyNotFound，旧条目不得复活，同一键的新写入也不能被旧代际的读请求看到。
8. 恢复后写入落在新代际；携带旧代际标记的写入返回 ErrEpochStale，且不落任何条目。
9. 对未处于停用状态的租户调用 Resume 返回 ErrResumeConflict，代际不变；恢复完成后状态按启用处理，恢复不清理其他租户的条目，也不改动它们的代际。
10. WithdrawShared 撤回指定来源租户的全部共享条目并返回条数；来源未知返回 ErrSharedSourceInvalid；重复撤回幂等并返回零。
11. 快照保存停用印记、每租户代际、条目隔离状态、共享来源与审计序号；恢复快照不得解除停用，停用状态以当前印记为准，快照中属于停用租户的条目也不得变为可读，停用期间与停用前生成的快照在这一点上一致。
12. 审计事件按发生顺序追加，记录停用、恢复、撤回与拒绝的租户、代际和结果；非法快照返回 ErrInvalidSnapshot 且现状不变。

验收以 TenantCacheSuspensionGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
