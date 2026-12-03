# batch57-go-safety-vuln-15 / layer_graph_snapshot

模块路径：gsb/batch57-go-safety-vuln-15
包名：task
实现文件：layer_graph_snapshot.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-15 导入实现）

## 题面

镜像扫描任务保存分析进度后继续跑，新追加的一层挂到了已经过期的父节点上，后续的包归属全部算到了旧层；同一轮新增文件里，有的层被识别成新代次，有的还留在旧代次，链路查询给出的顺序时对时错。还有两处更隐蔽：恢复之后立刻读归属结果，读到的还是保存之前算出的旧值；跨代次的追加没有报错，父指针被悄悄改到了最近的同层节点。问题集中在模块 gsb/batch57-go-safety-vuln-15 的文件 layer_graph_snapshot.go，包名 task，核心类型 LayerGraphSnapshot，职责是按代次维护镜像层图、让追加层绑定当前代次，并在快照恢复后让旧父指针与归属结果一起失效。

对外入口（与实现文件保持一致）：

NewLayerGraphSnapshot() *LayerGraphSnapshot
AddLayer(id, parent string) error
AppendLayer(id, parent string) error
Origin(pkg string) (string, error)
Chain(id string) ([]string, error)
Generation() int
InvalidateCache() error
Validate() error
ListLayers() []string
Snapshot() Snapshot
Restore(s Snapshot) error
Stats() GraphStats

需要维持的行为与边界：

1. 层按标识唯一登记，父层不存在返回 ErrLayerNotFound；同一标识重复登记被拒绝，原节点与父边保持不变。
2. 每次追加层都必须绑定当前代次，追加成功后代次单调加一，旧代次整体成为历史，不允许回退或复位。
3. 跨代次追加一律拒绝：父节点属于旧代次时返回 ErrParentGeneration，不做静默改写，也不挂到别的父节点上。
4. 携带旧代次的追加或查询返回 ErrStaleGeneration；恢复后旧代次的父指针不能再被新层引用，用旧父节点标识追加同样返回 ErrParentGeneration。
5. 恢复后归属结果整体失效，立刻读取返回 ErrCacheStale 并按当前层图重算，不得返回保存前的旧值；重算结果与逐层解析一致。
6. 代次不匹配的整体操作返回 ErrGenerationMismatch，例如对旧代次节点做成组归属求解；拒绝时层图与缓存都不改动。
7. 追加使父子边成环返回 ErrCycle，图保持调用前的形状，代次也不递增。
8. Chain 从底到顶解析，顺序固定；同一层图重复解析结果一致，不随登记顺序变化。
9. Validate 检查父子边、代次与缓存标记是否自洽，父边指向未来代次或归属结果早于当前代次都视为不自洽，返回 ErrGenerationMismatch。
10. 快照保存层节点、父边、白化标记、归属结果与当前代次；恢复非法快照返回 ErrInvalidSnapshot，现场不变。
11. 代次变更写入审计记录，记录按发生顺序追加，保留最近若干条，超出上限时丢弃最旧的一条。
12. 统计给出层数、代次数、缓存命中与失效次数；ListLayers 按标识升序返回，同一状态重复查询顺序不变。

硬性约束按四类处理：追加与代次递增必须同时生效，失败时不留下半个节点或半个新代次；旧代次父指针与归属结果在恢复后必须一起失效，读到的任何结果都不能来自旧代次；代次单调且跨代次追加一律拒绝，不允许静默修正；审计记录条数受上限约束，超出只丢最旧一条。第 4、5 条按上述口径处理。

验收以 LayerGraphSnapshot 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
