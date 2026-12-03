# batch57-go-safety-other-02 / tenant_cache_epoch_guard

模块路径：`gsb/batch57-go-safety-other-02`
包名：`task`
实现文件：`tenant_cache_epoch_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-other-02` 导入实现）

## 题面

共享缓存升级到一个新代际后，旧代际里没完成的回填照样提交成功，新代际马上读到了旧内容；并发提升时冒出两个同号代际；回放较早的快照后当前代际变小；同一个回填凭据重复提交，写入次数被加了两遍。代码集中在模块 gsb/batch57-go-safety-other-02 的文件 tenant_cache_epoch_guard.go，包名 task，核心类型 TenantCacheEpochGuard，职责是按租户维护单调代际、用凭据约束回填提交，并在提升后隔离旧条目。

对外入口（与实现文件保持一致）：

NewTenantCacheEpochGuard(cfg Config) *TenantCacheEpochGuard
AcquireFillCredential(tenant, namespace, key string, epoch uint64) (Credential, error)
Commit(credential Credential, payload []byte) error
Get(tenant, namespace, key string) ([]byte, bool, error)
BumpEpoch(tenant string) (uint64, error)
Quarantine(tenant string) (int, error)
ReleaseCredential(credential Credential) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats(tenant string) Stats
AuditEvents(tenant string) []Event

需要维持的行为与边界：

1. 每个租户维护独立的单调代际，初始为一；命名空间与键只在所属租户内可见，跨租户访问返回 ErrTenantMismatch。
2. 回填先取凭据，凭据记录租户、命名空间、键与取用时的代际；传入代际不是当前代际时返回 ErrEpochStale。
3. 提交时凭据代际必须等于当前代际，代际提升之后旧凭据再提交返回 ErrCredentialRevoked，不能写入。
4. 代际提升与提交原子互斥：一次提交要么整条生效并计数，要么完全无效，读到的内容不能是半截。
5. 代际提升后旧代际条目转入隔离，保留条数与摘要可查，但读取一律按未命中处理，隔离计数加一；隔离条目不再参与任何提交合并，也不能被新凭据覆盖。
6. 同一凭据重复提交幂等：第二次及以后返回已提交标记，写入次数与条目数不变，不重复计数。
7. 代际到达最大值后再次提升返回 ErrEpochExhausted，必须拒绝而不是回绕到小值。
8. 旧代际凭据在新代际下释放只作废凭据本身，不得影响新代际新取的凭据，也不得改动隔离条目。
9. 凭据不存在返回 ErrCredentialNotFound，键不存在读取返回 ErrKeyNotFound；释放已作废凭据给出可识别状态且不重复计数。
10. 并发提升同一租户只能得到一个递增代际，不能出现两个同号代际；并发提交由代际校验裁决，先到者生效。
11. 快照保存各租户代际、条目、隔离条目、凭据与审计事件；恢复低代际快照返回 ErrInvalidSnapshot，当前代际不变，恢复本身不得让代际回退。
12. 审计事件按发生顺序记录提升、作废、隔离与提交，同一输入重复执行顺序稳定；统计中的提交、作废、隔离与未命中次数与事件一致。

硬性约束：提升与提交对代际和条目的改动必须原子，任何时刻读到的代际与条目都不能是半截状态；代际只增不减，达到上限只能拒绝；同一凭据的提交幂等，重复提交不重复计数；快照必须带回代际、条目与隔离状态，恢复后的行为与中断前一致。

验收以 TenantCacheEpochGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
