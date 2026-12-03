# batch57-go-safety-vuln-16 / seed_energy_scheduler

模块路径：gsb/batch57-go-safety-vuln-16
包名：task
实现文件：seed_energy_scheduler.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-16 导入实现）

## 题面

模糊测试跑了几个小时，覆盖增长一直停滞，翻看调度记录才发现反复被执行的都是最早进来的那一小撮种子，后加入的几乎轮不到；有一条种子报告命中过新路径，之后却再没被执行，能量也没回升；同一份输入再送一遍，系统当成新种子又加了一份能量；衰减参数配错后能量被减成负数，调度长期空转。代码集中在模块 gsb/batch57-go-safety-vuln-16 的文件 seed_energy_scheduler.go，包名 task，类型 SeedEnergyScheduler，职责是为每条种子维护能量，按命中新覆盖补充、按未命中衰减，并以确定的顺序挑出下一条要执行的种子。

对外入口（与实现文件保持一致）：

NewSeedEnergyScheduler(cfg Config) *SeedEnergyScheduler
AddSeed(id, inputHash string) error
RecordRun(runID, seedID string, newEdges int) (int, error)
Energy(seedID string) (int, bool)
Pick() (string, error)
Retire(seedID string) error
Active() []string
SetLimits(maxEnergy, decay int) error
Validate() error
Seeds() []SeedView
Buckets() []BucketView
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() SchedulerStats

需要维持的行为与边界：

1. 构造与 SetLimits 校验：能量上限必须为正，衰减步长必须为正且不超过上限，违反分别返回 ErrEnergyLimit 与 ErrDecayRange；校验失败时配置与种子能量不变。
2. AddSeed 要求标识与输入哈希都非空；同一标识或同一输入哈希再次加入返回 ErrDuplicateSeed，不新增条目，也不改动已有种子的能量与统计；哈希按规范化后的完整串比较，不做前缀放宽。
3. 新种子以能量上限入组，状态为新入转活跃，入组序号按加入顺序单调分配；枚举种子按入组序号返回。
4. RecordRun 结算一次执行：种子未知返回 ErrSeedNotFound；命中新覆盖时按新边数补充能量并在上限处封顶，未命中新覆盖时按固定步长衰减且不低于零；两者在一次结算内完成。
5. 运行结算幂等：同一个运行标识只能结算一次，重复结算返回 ErrRunUnknown，种子能量与覆盖计数都不变；新边数为负也返回 ErrRunUnknown。
6. 能量降到零的种子自动退出调度，Active 不再包含它，Pick 也不再选中它；已退出种子仍可查询能量与历史，查询不到标识时返回不存在标记。
7. Pick 的顺序确定：能量从高到低，能量相同按入组序号从早到晚，再相同按标识字典序；没有活跃种子时返回 ErrNoActiveSeed；Pick 不消耗能量，能量只在结算时变化。
8. 每次 Pick 与结算都追加一条审计记录，记录选择顺序、结算前后能量与新边数，只追加不改写，可按顺序回放。
9. 分档视图按固定的能量边界切分（零、上限四分之一、上限二分之一、上限），返回各档成员与数量，档内按入组序号排列，空档也要给出。
10. Retire 显式让种子退出并清零能量，重复 Retire 幂等，未知标识返回 ErrSeedNotFound；已退出的种子再次报告命中新边返回 ErrRunUnknown，能量保持为零，不会自动回到活跃集合，要重新参与只能以新的输入哈希另行加入。
11. 快照保存每条种子的能量、状态、入组序号、覆盖计数、已结算运行与审计尾部；恢复非法快照返回 ErrInvalidSnapshot 且不改动现场，恢复后 Pick 顺序与中断前一致。
12. 并发调用 AddSeed、RecordRun、Pick 与 Retire 安全：结算对能量与状态的改动必须原子完成，审计与能量同进同退；Validate 只读自检，返回不一致描述而不修改任何状态。

硬性约束：能量上限与衰减步长是硬预算，任何入口都不能绕过；同一运行标识的重复结算必须幂等，调度顺序必须确定；快照恢复要完整带回能量、状态与审计尾部，损坏数据不得写入内存；种子退出后不因外部报告而复活。

验收以 SeedEnergyScheduler 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
