# batch57-go-safety-sys-05 / cgroup_delegation_events

模块路径：gsb/batch57-go-safety-sys-05
包名：task
实现文件：cgroup_delegation_events.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-05 导入实现）

## 题面

容器沙箱里，子组活动状态由内核事件驱动空闲回收：一个子组在同一逻辑 tick 内先停后启，订阅方只看到最早那条“归零”，最后一次“有活动”丢了，回收器随即把仍在工作的子组当成空闲清掉；订阅进程重启后，旧事件又被重复计数，节点彻底终结的那条事件也在合并里消失；同一进程里两个订阅方各看各的进度，统计口径对不上。问题落在 gsb/batch57-go-safety-sys-05 的 cgroup_delegation_events.go，包名 task，核心类型 DelegationEventCursor，负责按逻辑 tick 合并事件、维护每个订阅的游标与变迁计数，并保证快照恢复后行为一致。

公开接口按下面签名：
- func NewDelegationEventCursor(retainTicks int) *DelegationEventCursor
- func (d *DelegationEventCursor) SetActive(path string, active bool, tick int64) error
- func (d *DelegationEventCursor) Subscribe(sub string, cursor uint64) error
- func (d *DelegationEventCursor) Poll(sub string, max int) ([]SubtreeEvent, error)
- func (d *DelegationEventCursor) Ack(sub string, cursor uint64) error
- func (d *DelegationEventCursor) Cursor(sub string) (uint64, bool)
- func (d *DelegationEventCursor) GetNode(path string) (NodeView, error)
- func (d *DelegationEventCursor) Pending(sub string) (int, bool)
- func (d *DelegationEventCursor) Snapshot() Snapshot
- func (d *DelegationEventCursor) Restore(s Snapshot) error
- func (d *DelegationEventCursor) Stats() Stats

行为与边界：
1. 路径未登记返回 ErrNodeNotFound；tick 小于零或相对上一 tick 回退返回 ErrInvalidTick，且任何状态与计数都不变。
2. 同一 tick 内对同一路径多次 SetActive 只合并成一条事件，保留最终活动值，同时把变迁次数累加；例如从有活动到归零再回到有活动，必须报最终值 1、变迁计数 2，而不是只报第一次的 0。
3. 不同 tick 各产生一条事件，事件序号从 1 起单调递增；同一条合并事件重复读取时可以重复拿到相同内容，但全局变迁计数与未确认条数只记一次。
4. 节点从有活动变为归零时产生终结事件；终结事件至少投递一次，即使与同一 tick 的其他变化合并，也必须保留终结标记与最后一次变化所在的 tick，直到被确认。
5. Subscribe 为订阅方登记初始游标；订阅标识重复时按同一订阅处理，不新建第二份游标；未登记的订阅在轮询时返回 ErrSubUnknown。
6. Poll 从订阅游标之后取事件，最多 max 条，按序号升序返回；读取本身不推进游标，只有确认才推进，重复轮询同一段不重复计数。
7. Ack 只接受不小于当前游标且不超过最新事件序号的值；回退或越过最新序号都视为游标位置不合法，返回 ErrCursorAhead，游标保持原值，不能跳过中间事件。
8. 保留窗口按最新 tick 往前 retainTicks 个 tick 维护；游标落后于窗口下界时 Poll 返回 ErrCursorExpired，明确要求按全量重读重建，不能返回空结果冒充已经追平。
9. 订阅方重启后用旧游标重新 Subscribe：游标仍在窗口内则继续读取，落后于窗口下界则返回 ErrCursorExpired，不能静默从最新位置重新开始。
10. Pending 返回该订阅尚未确认的事件条数；订阅不存在时第二返回值为假，已确认到最新序号时返回零。
11. 快照保存事件窗口、每个订阅的游标、变迁计数与保留 tick；Restore 之后 Cursor、Pending 与 Poll 的可读范围与快照前一致，新事件序号接着递增不回绕，非法快照返回 ErrInvalidSnapshot 且不改现状。
12. 硬约束：同一 tick 的合并与变迁计数必须原子完成，读取方不能看到半条合并事件；游标只增不减；快照恢复后事件窗口与游标同属一个时刻；保存快照与读写互斥，合并、投递与确认对同一订阅串行可见。

验收以 DelegationEventCursor 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
