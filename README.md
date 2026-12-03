# batch57-go-game-av-07 / bus_drain_planner

模块路径：gsb/batch57-go-game-av-07
包名：task
实现文件：bus_drain_planner.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-07 导入实现）

## 题面

总线进入退役排空后，到期仍有声部挂在上面，没人认领；有的现场把剩余声部直接扔掉；备用总线已经退役，整体迁移却照样执行，声部全落到已退役目标上，整段声音消失；还有的期限按墙钟推进，同一份现场换台机器，排空结果就不一样；回收事件和排空事件混在一起，事后分不清哪条总线在什么帧做了什么。范围在模块 `gsb/batch57-go-game-av-07` 的文件 `bus_drain_planner.go`，包名 `task`，核心类型 `BusDrainPlanner`，负责登记总线与备用、受理删除、按逻辑帧排空、到期整体迁移与回收。

需要落地的公开入口：

NewBusDrainPlanner(cfg Config) *BusDrainPlanner
Register(name, fallback string) error
RequestRemove(name string, tick int) error
Tick(tick int) ([]DrainEvent, error)
SetDeadline(name string, ticks int) error
Bind(name, voiceID string) error
Unbind(name, voiceID string) error
State(name string) (DrainState, error)
Bindings(name string) int
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() DrainStats

行为与边界：

1. 总线名唯一，登记时给出备用总线名；总线名为空、备用不存在、备用等于自身都整笔拒绝，登记后备用关系不能再改。
2. 删除请求只在总线活跃时接受，活跃转退役中并登记排空期限；已退役中重复请求不重置期限，已回收总线请求报总线不存在。
3. 绑定要求总线活跃或退役中；同一总线内声部编号唯一，重复绑定幂等、不重复计数，声部编号为空整笔拒绝。
4. 解绑只对已绑定声部有效，未绑定报声部未找到，解绑后绑定数减一；对已回收总线解绑同样报未找到。
5. 退役中的总线每帧检查剩余绑定，仍有绑定保持退役中，绑定清零转排空中并准备回收，回收当帧生成事件，事件写明总线名、帧号与剩余绑定数。
6. 排空期限到达仍有绑定且备用可用时，把剩余声部整体迁到备用，全部成功后才回收原总线，事件按声部编号升序。
7. 期限最后一帧有绑定刚好释放时，先按释放处理，绑定清零即回收，不再执行整体迁移。
8. 备用总线在迁移开始时可用、提交前退役时，整体迁移回退原总线并保持退役中，报备用不可用。
9. 整体迁移要么全部成功要么全部保持原状，中途任一目标失败，原绑定一个不动，备用侧也不留半份。
10. 期限按逻辑帧推进，同一帧号只处理一次，更早或重复帧号不推进、不改状态；期限为零或负数报期限非法，期限只在退役中可设。
11. 已回收总线不能再绑定、不能再请求删除，对已回收总线操作报总线不存在，查询状态仍可读；活跃总线的期限设置不影响当前状态。
12. 快照保住总线状态、期限、绑定名单与迁移计划；恢复后继续推进结果与中断前一致，非法快照报无效。

硬约束：排空期限按逻辑帧计；整体迁移原子完成，全成或全保；备用不可用保持退役中并记录原因；快照保留期限与迁移计划；帧序确定，同一帧只推进一次。

验收以 BusDrainPlanner 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
