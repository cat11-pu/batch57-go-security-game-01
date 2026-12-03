# batch57-go-safety-other-04 / cache_barrier_order_guard

模块路径：gsb/batch57-go-safety-other-04
包名：task
实现文件：cache_barrier_order_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-04 导入实现）

## 题面

权限缓存节点升级后，多租户的鉴权配置读取开始间歇性回退到旧值：运营刚给某租户的权限前缀下发了一条序号为 5 的失效屏障，一条迟到的序号 3 屏障又把水位盖了回去，紧接着写入的新权限配置在读取时被判成过期，整段前缀一直读不到内容，鉴权服务只能按旧策略放行。另有两个租户反馈，自己的权限键被别家前缀的屏障误伤；重放同一屏障后，屏障之后写入的条目也一起消失。请在本工程的 gsb/batch57-go-safety-other-04 模块中修复权限缓存的失效水位裁决，文件名 cache_barrier_order_guard.go，类型 CacheBarrierOrderGuard，核心对象是租户权限缓存代际、缓存条目与失效屏障。

每个租户的每个键前缀各自维护一条单调水位：屏障带序号，条目带写入序号，只有写入序号不大于屏障序号且键真正命中该前缀的条目才失效。同一前缀上低序号屏障不得覆盖高序号，相同序号重复下发保持幂等；屏障之后的写入必须继续可见。失效判定同时看租户、前缀和写入序号，审计记录按租户留痕，查询与统计都不得改动现场。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewCacheBarrierOrderGuard() *CacheBarrierOrderGuard
- func (g *CacheBarrierOrderGuard) Write(tenant, key string, seq uint64, payload string) error
- func (g *CacheBarrierOrderGuard) Get(tenant, key string) (string, error)
- func (g *CacheBarrierOrderGuard) InvalidatePrefix(tenant, prefix string, seq uint64) (Barrier, error)
- func (g *CacheBarrierOrderGuard) Barrier(tenant, prefix string) (Barrier, error)
- func (g *CacheBarrierOrderGuard) ReplayBarrier(barrierID string) error
- func (g *CacheBarrierOrderGuard) ListStale(tenant, prefix string) ([]string, error)
- func (g *CacheBarrierOrderGuard) AuditEvents(tenant string) []AuditEvent
- func (g *CacheBarrierOrderGuard) Stats() BarrierStats
- func (g *CacheBarrierOrderGuard) Snapshot() ([]byte, error)
- func (g *CacheBarrierOrderGuard) Restore(data []byte) error

行为与边界：

1. 屏障按租户加前缀分别维护，序号只增不减；低于当前水位的屏障被拒并返回 ErrBarrierRegression，原水位与条目保持不动。
2. 同一前缀先下发序号 5 再下发序号 3，水位停在 5；相同序号重复下发视为幂等，不重复产生审计记录。
3. Write 携带写入序号，写入序号小于等于该前缀当前水位的条目不接受，返回 ErrStaleWrite，已有条目不被覆盖。
4. 屏障只让写入序号不大于屏障序号且前缀命中的条目失效；屏障之后写入的条目在 Get 时照常命中，不能被旧屏障连带清掉。
5. 前缀按分隔边界匹配：前缀 a 不能命中键 ab，只有完整的一段前缀命中才算命中，相邻键必须原样保留。
6. 两个不同前缀使用相同序号时各自维护水位，互不覆盖；查询一个前缀的水位不受另一个前缀影响。
7. 失效判定同时校验租户、前缀与写入序号；跨租户的同名前缀互不影响，租户不匹配返回 ErrTenantMismatch。
8. 前缀为空或含非法分隔符返回 ErrPrefixInvalid；有效条目不存在时 Get 返回 ErrKeyNotFound，不用空串冒充命中。
9. ReplayBarrier 按屏障标识重放，只作用于原租户与原前缀；重放不抬高水位，也不清掉屏障之后写入的条目。
10. 屏障标识未知返回 ErrBarrierNotFound；同一屏障重复重放结果一致，审计只追加一条。
11. ListStale 列出某前缀下已被屏障判失效的键，按稳定顺序返回，不修改任何条目与水位。
12. 快照保存各前缀水位、条目内容与写入序号；恢复时逐项校验，非法快照返回 ErrInvalidSnapshot 且现场不变；恢复后同一屏障重放仍保持幂等。

硬约束有四类：屏障水位按租户与前缀单调推进，低序号永远不能覆盖高序号；写入、失效判定与审计记录在同一步内原子完成，读不到半截状态；同一屏障按标识重放幂等，顺序与次数都不改变结果；快照必须保留各前缀水位与条目写入序号，恢复后裁决与中断前一致。

验收以 CacheBarrierOrderGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
