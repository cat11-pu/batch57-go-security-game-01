# batch57-go-game-dev-12 / haul_reassign_desk

模块路径：gsb/batch57-go-game-dev-12
包名：task
实现文件：haul_reassign_desk.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-12 导入实现）

## 题面

调度室收到投诉：一辆车在路段中途被改派给另一辆车，原车的货厢里还有货没卸就开走了，货被拉到两个地方；还有一次改派把已经跑完的段一起清零，剩余时限也重新计时；同一张改派指令被提交两次，两个司机同时收到任务，谁都认为自己该拉。代码集中在模块 gsb/batch57-go-game-dev-12 的文件 haul_reassign_desk.go，包名 task，核心类型 HaulReassignDesk，职责是接收运输任务的改派，校验段边界、货厢、资质与载重，并在同一个 tick 内完成载具绑定的切换。

对外入口（与实现文件保持一致）：

NewHaulReassignDesk() *HaulReassignDesk
RegisterVehicle(plate, cargoClass string, loadLimit int) error
OpenTask(taskID, cargoClass string, cargo int, segments int, deadline int64) error
ArriveBoundary(taskID string, segment int, tick int64) error
UnloadConfirm(taskID string, tick int64) error
RequestReassign(taskID, newVehicle, requestID string, tick int64) (ReassignOrder, error)
ApproveReassign(requestID string, tick int64) (TaskView, error)
TaskView(taskID string) (TaskView, error)
VehicleTasks(plate string) []TaskView
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 载具按车牌登记，重复登记同一车牌幂等；货类为空或载重上限非正时拒绝登记。
2. 开任务登记货类、货量、总段数与剩余时限，货量与剩余时限都必须为正；任务号重复返回 HRD_TASK_BOUND。
3. 只有按段号递增到达段边界后，任务才处于可改派状态；不在段边界发起改派、跳段或重复到达同一段都返回 HRD_NOT_BOUNDARY。
4. 改派前原载具必须完成卸货确认且货厢为空；货厢仍有货返回 HRD_CARGO_REMAIN，确认动作本身不改变任务进度。
5. 新载具的货类资质必须覆盖任务货类，缺失或不覆盖返回 HRD_PERMIT_MISS，任务保持原绑定。
6. 新载具载重上限不得低于剩余货量；恰好等于时允许改派，超出 1 单位返回 HRD_LOAD_LIMIT。
7. 改派成功后保留已完成段与剩余时限，不重置任务进度，也不重新计时。
8. 改派把原载具解除绑定与新载具绑定放在同一 tick 内原子完成，外部读到的永远是改派前或改派后的完整状态。
9. 同一请求号重复提交返回首次结果，不重复切换绑定，也不改变任何载具的状态。
10. 同一请求号用于不同任务时返回 HRD_DUPLICATE_REQUEST；请求号与任务不匹配时不产生切换。
11. 改派成功后原载具不能再读取该任务，查询返回空视图；新载具查询显示剩余货量与剩余时限。
12. 快照保存已完成段、剩余时限、请求号与载具绑定；恢复损坏的快照被拒绝，原状态保持不变，恢复后的任务视图与中断前逐字段一致。

硬性约束：改派与载具绑定切换在同一 tick 内全有或全无，不存在两边都绑着或都不绑的中间状态；同一请求号幂等，重复提交只认首次结果；改派只在段边界发生，进度与时序不允许被重置；载重与资质是硬门槛，恰好等于上限允许，超过一个单位即拒绝；快照必须带回已完成段、剩余时限与请求号，恢复后继续改派的结果与未中断时一致。

验收以 HaulReassignDesk 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

在模块根目录执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./...
```

用例位于 tests/ 目录，只依赖标准库，不访问网络、文件或系统时钟。
