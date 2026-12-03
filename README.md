# batch57-go-game-dev-13 / delivery_window_gate

模块路径：gsb/batch57-go-game-dev-13
包名：task
实现文件：delivery_window_gate.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-13 导入实现）

## 题面

赛季限时交付玩法上线后，玩家提前半小时站在交付点门口一直等到窗口关闭也没能交上；有人把同一张确认码连续提交两次，结算里给了两份交付奖励；还有一次宽限只剩一拍时明明能交，下一拍却被判超时。代码在模块 `gsb/batch57-go-game-dev-13` 的文件 `delivery_window_gate.go`，包名 `task`，核心类型 `DeliveryWindowGate`，负责按逻辑 tick 管理交付窗口、核销确认码并维护每个任务的交付状态。

对外入口（与实现文件保持一致）：

NewDeliveryWindowGate() *DeliveryWindowGate
OpenTask(taskID string, openTick, closeTick, graceTicks int) error
AttachCode(taskID, code, haulID, seal string) error
Arrive(taskID string, tick int) error
TickWindow(tick int)
SubmitCode(taskID, code string, tick int) (DeliveryResult, error)
DeliveryState(taskID string) (DeliveryState, error)
GraceLeft(taskID string) (int, error)
FailTask(taskID string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GateStats

需要维持的行为与边界：

1. 任务编号唯一，窗口开启 tick 必须早于关闭 tick，宽限非负；重复开同一编号保留原窗口并拒绝，非法参数整笔不改；宽限为零表示没有宽限段，关闭 tick 之后立即判超时。
2. 到达早于开启 tick 进入等待，不消耗确认码、不计交付；到达 tick 恰好等于开启 tick 按窗口内处理，不进入等待；等待中的任务继续推进 tick 不改变已记录的到达 tick。
3. 窗口按逻辑 tick 推进，不读系统时钟：TickWindow 收到小于当前 tick 的值不改变任何状态，重复推进同一 tick 按幂等处理。
4. 窗口内提交与任务、交付点、货封都匹配且未使用的确认码即交付成功；核销与交付状态在同一个 tick 内原子完成，不会出现码已核销而任务仍未交付的中间状态。
5. 提前到达且窗口未开就提交，返回 DWG_TOO_EARLY，任务保持等待，确认码不消耗。
6. 确认码一次性：同一任务重复提交同一张码按幂等返回首次交付结果，不产生第二次交付；已核销的码被其他任务使用返回 DWG_CODE_USED；核销时记录使用 tick 与使用任务，供事后查询。
7. 超过关闭 tick 进入宽限：宽限剩余恰好 1 tick 时仍允许交付，再推进一 tick 后提交返回 DWG_WINDOW_CLOSED。
8. 确认码与任务、交付点、货封三者绑定：码不符返回 DWG_CODE_MISMATCH，交付点未知返回 DWG_HAUL_UNKNOWN，货封不符返回 DWG_SEAL_MISMATCH，三者任一不符都不消耗确认码。
9. 交付状态按未到窗、等待、窗口内、已交付、已失败推进；已交付或已失败的任务不再接受提交，FailTask 只对未结束任务生效，重复调用按幂等处理，未到达的任务不能直接判失败。
10. 宽限耗尽自动判失败，任务转已失败且 GraceLeft 返回 0；已交付任务与尚未到达的任务查询 GraceLeft 同样返回 0，不返回负数。
11. 快照保存窗口起止、宽限、当前 tick、到达 tick、确认码状态与任务状态，恢复后提交判定与 GraceLeft 一致，非法快照整体拒绝且当前状态不变。
12. Stats 给出任务数、等待数、窗口内数、交付数、失败数与被拒提交数，计数只增不减，恢复后继续累加，重复提交不重复计数。

硬性约束：确认码核销与交付状态迁移必须在一个 tick 内原子完成，读不到只核销一半的状态；窗口推进只认逻辑 tick，同一 tick 重复推进结果一致；确认码一次性与重复提交都按幂等处理；窗口进度、宽限剩余与码状态必须随快照完整带回。

验收以 DeliveryWindowGate 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```


