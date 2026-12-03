# batch57-go-safety-vuln-17 / coverage_novelty_index

模块路径：gsb/batch57-go-safety-vuln-17
包名：task
实现文件：coverage_novelty_index.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-17 导入实现）

## 题面

漏洞扫描器把一批种子并发投放到目标程序上，两个种子几乎同时命中同一条新边，首中计数却变成两次，新增覆盖率被抬高；更麻烦的是，重置之后旧代次的结果还在往新集合里写，审计记录里分不清哪条边真正首次命中，有的边在重置前后各命中一次，被重复算进新增。问题落在模块 `gsb/batch57-go-safety-vuln-17` 的文件 `coverage_novelty_index.go`，包名 `task`，核心类型 `CoverageNoveltyIndex`，负责覆盖边的首中判定与代次隔离。

公开入口（签名与实现文件一致）：

NewCoverageNoveltyIndex() *CoverageNoveltyIndex
Record(seedID string, edges []string) (NoveltyResult, error)
Seen(edge string) bool
Novelty(seedID string) int
Reset() (uint64, error)
Generation() uint64
Seeds() []string
SeenCount() int
Buckets() []Bucket
Active() int
Validate() error
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`NoveltyResult{SeedID, Novel, Seen}`；`Bucket{Key, Seen, Novel}`；`Snapshot` 保存覆盖集合、种子记录、已见计数与代次；`Stats{Seeds, Edges, Novel, Seen, Generation}`。边与种子用字符串表示，代次用无符号整数表示，查询返回只读副本。

行为要求：

1. 第一次命中的边计为新增，Record 返回本批新增数；同一条边再次命中新增为零，只增加已见计数。
2. 同一批边里出现重复条目报 ErrDuplicateEdge，整批不落库，覆盖集合保持原样。
3. 边列表为空报 ErrEmptyEdges；未知种子查询报 ErrSeedNotFound，不得静默返回零。
4. 覆盖集合跨轮保留，普通上报不清空历史，Seen 对历史边返回 true，SeenCount 只增不减，历史边再次出现只累加已见，不产生新的首中。
5. 首中判定必须原子：同一轮两个种子并发上报同一条新边时只有一个记为首中，另一个只增加已见计数，新增总数不超过边的总数。
6. Reset 清空覆盖集合并产生新代次，返回新代次号；重置期间仍在执行的上报报 ErrResetBusy，不得半清半留。
7. 旧代次的上报在新代次下报 ErrStaleGeneration，不写入新集合，也不影响新代次的计数。
8. 同一代次内种子首次上报才登记，重复上报只累加已见；Novelty 按种子返回该代次内的新增数，旧代次查询返回零。
9. Buckets 按边前缀给出分桶的已见与首中计数，结果只读，查询不改变覆盖集合与代次，分桶结果只用于核对，不参与首中判定。
10. Validate 核对首中总数、已见计数与集合大小一致，发现悬挂或越界返回错误，修复前不给出成功。
11. 快照保存覆盖集合、种子记录、已见计数与代次；恢复后查询一致，非法快照报 ErrInvalidSnapshot，重复恢复幂等，恢复后代次查询与快照一致。
12. 上报与重置原子生效；并发上报按边串行判定，任何时刻首中总数不超过集合大小，首中判定写入审计记录。

硬约束三类：首中判定原子，同边只出一个首次，新增数可核对；覆盖集合跨轮保留，重置换代次，旧代次上报被拒；快照恢复保留集合与代次，重复恢复幂等。

 本题只做本地状态机，不依赖网络、真实时钟或外部服务。验收以 CoverageNoveltyIndex 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
