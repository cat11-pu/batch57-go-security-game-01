# batch57-go-game-dev-15 / haul_claim_board

模块路径：gsb/batch57-go-game-dev-15
包名：task
实现文件：haul_claim_board.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-15 导入实现）

## 题面

运输调度上线后收到两起投诉：两辆车几乎同时点接单，同一项运输任务被两辆车各拉了一趟，收货点收到两份货；另一次任务被认领后车一直没来，任务却一直挂着，别的车谁也接不了；还有司机网络抖动时连点接单，一次任务生成了两个占用；有人把同一辆车同时塞进两个任务，调度上根本看不出来。请在本工程的 gsb/batch57-go-game-dev-15 模块修复认领租约，文件名 haul_claim_board.go，类型 HaulClaimBoard，核心对象是认领租约与任务板。

任务在可认领、已认领、已起运、已交付或已中止之间推进，任务与载具之间靠租约绑定。同一任务同一时刻只能有一个有效租约；未起运的租约到期自动失效，任务回到可认领；起运后租约转为占用，直到交付或中止才结束。认领与租约写入必须同时发生，任何时候都不能出现任务状态与租约对不上。

对外入口（签名与实现文件保持一致）：

NewHaulClaimBoard(cfg BoardConfig) *HaulClaimBoard
PostTask(task TaskSpec) error
Claim(taskID, vehicleID, requestID string, tick int) (Lease, error)
StartHaul(taskID, vehicleID string, tick int) error
Deliver(taskID, vehicleID string, tick int) error
Abort(taskID, vehicleID string, tick int) error
ExpireLeases(tick int) []string
LeaseOf(taskID string) (Lease, bool)
TasksOf(vehicleID string) ([]string, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() BoardStats

需要维持的行为与边界：

1. 任务号唯一，重复登记返回 HCB_TASK_STATE；任务起终点必填，缺失视为非法，任务板保持不变。
2. 任务只能按可认领、已认领、已起运、已交付或已中止推进，再到可认领；不允许跳步，未认领直接起运返回 HCB_TASK_STATE。
3. 同一任务同一时刻只能有一个有效租约，已有有效租约时另一载具认领返回 HCB_ALREADY_CLAIMED；并发认领同一任务也只有一个成功。
4. 同一载具同一时刻只能持有一个有效租约，已持有其他任务返回 HCB_VEHICLE_BUSY；对同一任务重复认领不算占用第二个。
5. 认领时写入租约与置任务状态在同一 tick 内原子完成，读不到任务已认领而租约不存在，或租约存在而任务仍可认领。
6. 同一请求号重复认领返回首次租约，不新增租约，任务板上的租约数保持为一。
7. 请求号已用于其他任务返回 HCB_DUPLICATE_CLAIM；空请求号或空载具视为非法，返回 HCB_TASK_STATE。
8. 租约带到期 tick：未起运时只有 tick 严格大于到期才失效，到期当 tick 仍可起运，到期后的下一 tick 起运返回 HCB_LEASE_EXPIRED。
9. ExpireLeases 释放所有过期未起运的租约，任务回到可认领，返回被释放任务号并按任务号排序，重复调用幂等。
10. 起运后租约转为占用，不再自动过期，只能由交付或中止结束；交付要求任务已起运，中止可在已认领或已起运执行。
11. 交付与中止只能由持有载具发起，非持有载具返回 HCB_NOT_OWNER；中止后任务可再次认领，交付后任务终止，再认领按状态返回 HCB_TASK_STATE。
12. 快照保存任务状态、租约到期 tick、持有载具与请求号索引，恢复非法快照时保持原状，恢复后过期判定与未中断一致；Stats 统计登记、认领、重复认领、起运、交付、中止与过期释放次数，查询不改变计数。

硬性约束：单任务单租约、单载具单租约，认领与状态变更在同一 tick 内原子完成，并发认领不产生第二个租约；重复请求号必须幂等，返回首次租约而不是新建；到期判定以 tick 严格大于到期为准，边界当 tick 仍可起运；快照必须带回到期 tick 与持有载具，恢复后判定一致。

验收以 HaulClaimBoard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
