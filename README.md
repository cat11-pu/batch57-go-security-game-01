# batch57-go-game-av-09 / bus_generation_snapshot

模块路径：gsb/batch57-go-game-av-09
包名：task
实现文件：bus_generation_snapshot.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-09 导入实现）

## 题面

做过场动画的音频最近在恢复进度后出怪声：几条早就回收的总线又变回可写，挂在旧句柄上的语音重新出声；退役中的总线排空期限被一并清空，正在淡出的音效被硬切；同一份记录连读两次，绑定关系还会悄悄变化；更邪门的是，同一条已经从场景里移除的总线，恢复后又能被旧音频组件写进去。范围在模块 `gsb/batch57-go-game-av-09`，文件 `bus_generation_snapshot.go`，核心类型 `BusGenerationSnapshot`，负责总线的创建、回收、句柄代际校验，以及整份快照的生成、校验与恢复。

需要落地的公开入口：

- func NewBusGenerationSnapshot(maxBuses int, drainTicks int64) *BusGenerationSnapshot
- func (b *BusGenerationSnapshot) Create(name string) (Handle, error)
- func (b *BusGenerationSnapshot) Recycle(name string) error
- func (b *BusGenerationSnapshot) Bind(h Handle, voiceID string) error
- func (b *BusGenerationSnapshot) Unbind(h Handle, voiceID string) error
- func (b *BusGenerationSnapshot) State(name string) (BusState, error)
- func (b *BusGenerationSnapshot) Generation(name string) (int, error)
- func (b *BusGenerationSnapshot) Capture() (GenSnapshot, error)
- func (b *BusGenerationSnapshot) Validate(s GenSnapshot) error
- func (b *BusGenerationSnapshot) Restore(s GenSnapshot) error
- func (b *BusGenerationSnapshot) Stats() BusStats

行为与边界要求：

1. 总线名在同一代际内唯一，活跃同名创建被拒绝；活跃与退役中的总线合计不得超过构造给出的上限，回收完成才释放名额。
2. 回收只对活跃总线有效：置为退役中并记下排空期限，到期转为已回收；对退役中重复回收被拒绝，对已回收再回收返回 ErrBusRetired。
3. 回收后允许以同名重新创建，新总线代际递增；旧记录保留为已回收，与新记录并存，历史不被覆盖；同名重建发生在快照之前还是之后，恢复结果必须区分。
4. 句柄携带创建时的代际：绑定与解绑按句柄代际校验，与当前代际不符返回 ErrStaleHandle；总线不存在返回 ErrBusNotFound。
5. 已回收总线不可写，任何绑定与解绑返回 ErrBusRetired；退役中仍可写，但写入不得延后排空期限。
6. 同一语音只能绑在一条总线上，重复绑到第二条返回 ErrVoiceBound；解绑后才能改绑，语音编号为空同样拒绝。
7. Capture 保存全部总线记录的名字、代际、状态、排空期限与绑定，以及当前代际计数与配置。
8. Validate 拒绝结构不完整、代际倒退或缺少排空期限的快照，返回 ErrSnapshotInvalid。
9. 恢复只允许同代际回放：快照代际高于当前返回 ErrGenerationRegression；快照里已回收的总线恢复后仍是已回收，不因快照存在而复活。
10. 快照生成之后又被回收的总线，用旧快照恢复时按已回收处理，不能复活；旧句柄恢复后写入仍返回 ErrStaleHandle。
11. 同一份快照恢复两次必须幂等：第二次不改变绑定、代际、状态与排空期限，也不得抹掉第一次恢复之后新绑的语音。
12. 恢复不得清空退役中的排空期限，也不得缩短；恢复后已绑定语音仍指向原总线，未在快照中的新总线不被回退，恢复只覆盖快照里出现过的记录。

硬约束：恢复只允许同代际回放，已回收状态不可逆；句柄写入始终按代际校验；重复恢复幂等；名额上限固定；恢复原子，读不到半更新状态。

验收以 BusGenerationSnapshot 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
