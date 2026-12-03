# batch57-go-game-other-10 / ime_switch_migrator

模块路径：gsb/batch57-go-game-other-10
包名：task
实现文件：ime_switch_migrator.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-10 导入实现）

## 题面

玩家在输入框打到一半切了输入法，半句拼音被新实例当成一次新的组字又提交了一遍，聊天框里出现两份同样的文本；更奇怪的是，切回去之后旧实例的组字号还能把残留内容提交出去，输入法日志里两个代际都显示提交成功，现场复现很稳定。问题落在模块 `gsb/batch57-go-game-other-10` 的文件 `ime_switch_migrator.go`，包名 `task`，核心类型 `ImeSwitchMigrator`，负责输入法代际切换与未提交组字缓冲的结转。

公开入口（签名与实现文件一致）：

NewImeSwitchMigrator() *ImeSwitchMigrator
NewGeneration(imeID string) int
Switch(owner, imeID string) (MigrateReport, error)
Append(genID int, text string) error
Commit(genID int) (string, error)
Active(owner string) (int, error)
Drop(genID int) int
Carry(genID int, text string) error
History(owner string) []string
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`MigrateReport{From, To, Carried, Dropped}`；`Snapshot{Generations, Owners, History, Watermark}`；`Stats{Generations, Active, Stale, Carried}`。代际号是不重复的整数，失效水位记录已经作废的最大代际号。

行为要求：

1. 新代际号全局单调递增，归属到指定输入法实例；未知代际在追加、提交与结转时一律报 ErrGenerationUnknown。
2. 切换把 owner 的当前代际换成新代际，旧代际立即失效，切换单步原子生效；同一 owner 并发切换串行执行，冲突报 ErrSwitchBusy，切换失败时保留原代际。
3. 旧代际的组字号一律拒绝：追加、提交与结转传入已失效代际都报 ErrGenerationStale，失效水位随切换前移。
4. 切换时旧代际未提交的组字文本按固定结转规则并入新代际，结转只发生一次，报告里给出结转字符数。
5. 结转后旧组字号再提交必须失败，报 ErrGenerationStale，且同一文本不得在新代际重复出现。
6. 同一 owner 快速切换两次，只有最后一次的代际可以提交，Active 返回最后代际，前一次代际全部失效。
7. 提交返回当前组字文本并清空缓冲，空缓冲报 ErrCompositionEmpty；重复提交不产出第二份文本，历史只记一次。
8. 结转文本受上限约束，超过上限报 ErrCarryLimit；同一代际重复结转同一文本幂等，不累加字符数。
9. 丢弃组字返回被丢弃的字符数，已失效代际返回零且不改任何状态；丢弃不写历史，也不推进失效水位。
10. 候选页随代际重置：切换后新代际没有旧候选，历史只保留已提交文本，按提交顺序返回。
11. 快照保存代际号、失效水位、各代际组字缓冲与结转标记、owner 当前代际和历史；恢复后查询与计数一致，失效水位不回退，非法快照报 ErrInvalidSnapshot，重复恢复幂等。
12. 代际切换、结转、提交与恢复对同一 owner 原子生效；已提交文本不因设备切换而改写，设备切换只影响后续输入。

硬约束三类：代际切换原子生效，旧代际在切换后不可再写；结转只发生一次且不超过上限；快照保留代际、结转缓冲与失效水位，重复恢复幂等。

 并发、恢复与重复提交的行为需要保持确定。 并发、恢复与重复提交的行为需要保持确定。验收以 ImeSwitchMigrator 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
