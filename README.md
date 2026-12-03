# batch57-go-game-other-17 / tutorial_hint_priority

模块路径：gsb/batch57-go-game-other-17
包名：task
实现文件：tutorial_hint_priority.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-17 导入实现）

## 题面

新手引导上线后，测试同学报了两个互相矛盾的现象：低优先级的操作小贴士一出现，正在播放的剧情提示就被顶掉；两条同一优先级的提示先后到达时，画面又在两条之间来回闪，玩家根本读不完。回看录像还能看到，被顶掉的剧情提示此后再没出现过。请在本工程的 gsb/batch57-go-game-other-17 模块中修复教学提示的展示调度，文件名 tutorial_hint_priority.go，类型 TutorialHintPriority，核心对象是教学提示与待展示集合。

一条提示要经历候选、待展示、展示中、已关闭或被抢占这几种状态；展示侧只有空、单条、抢占、关闭、取下一条这几种过程。同一时刻最多只能有一条提示处于展示中；待展示集合里的候选按优先级从高到低排列，同优先级按提示编号从小到大排列，这个顺序与谁先到达无关，也不允许因为一次刷新就整体重排。

关卡策划会在同一段流程里挂十几条提示，运营也会临时补几条。任何时刻界面都要能回答三件事：当前展示的是哪一条、还有哪些在等待、哪些是被抢占后回来的。三者对不上，玩家看到的就会是重复提示，或者一条永远等不到的提示。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewTutorialHintPriority(maxHints int) *TutorialHintPriority
- func (t *TutorialHintPriority) Register(id string, priority int) error
- func (t *TutorialHintPriority) Offer(id string) error
- func (t *TutorialHintPriority) Show() (string, error)
- func (t *TutorialHintPriority) Visible() (string, bool)
- func (t *TutorialHintPriority) Close(id string) error
- func (t *TutorialHintPriority) Withdraw(id string) error
- func (t *TutorialHintPriority) Pending() []string
- func (t *TutorialHintPriority) Preempted() []string
- func (t *TutorialHintPriority) Stats() HintStats
- func (t *TutorialHintPriority) Snapshot() ([]byte, error)
- func (t *TutorialHintPriority) Restore(data []byte) error

行为与边界要求：
1. 未注册的提示执行 Offer、Close、Withdraw 一律返回 ErrHintUnknown，当前展示与集合都不改动。
2. 重复登记同一编号返回 ErrHintExists；已登记条数达到 maxHints 时继续登记返回 ErrHintLimit，且不写入。
3. 优先级只接受 0 到 100 的整数，越界或为负返回 ErrPriorityInvalid，登记不生效。
4. 集合为空时 Show 返回空编号与 ErrHintNotPending；有候选时 Show 返回排序第一的编号并使其进入展示。
5. Pending 按优先级从高到低、同优先级按编号升序返回全部待展示编号，不按到达先后。
6. 只有严格更高的优先级可以抢占当前展示；等于或更低的候选只能进入待展示集合。
7. 同一优先级的后到候选不得替换当前展示，只能等待，画面不允许在两条之间来回切换。
8. 被抢占的提示不是关闭，它回到待展示集合并保持原有的相对次序；高优先级提示关闭后，它必须重新成为下一条展示，不能丢失。
9. Close 只对当前展示的提示有效；关闭后按排序取下一条，而不是按到达时间。
10. Withdraw 只对尚未展示的候选有效；对展示中的提示调用返回 ErrHintNotPending，展示不变。
11. 同一提示在同一时刻重复 Offer 视为重复提交，不产生第二份候选，也不改变它已有的位置。
12. 快照保存登记表、优先级、待展示顺序、当前展示与被抢占标记；恢复后继续 Offer 与 Close 的结果要和未中断时一致；非法快照恢复返回 ErrInvalidSnapshot，当前状态不变。

硬约束：同一时刻最多一条展示；只有严格更高优先级可抢占；同优先级不抢占并按编号稳定排序；被抢占的提示保留在待展示集合；所有变更一次性完成，Visible 与 Pending 读不到半更新状态。

验收以 TutorialHintPriority 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
