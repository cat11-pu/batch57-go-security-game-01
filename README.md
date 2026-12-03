# batch57-go-game-render-10 / depth_convention_migration

模块路径：gsb/batch57-go-game-render-10
包名：task
实现文件：depth_convention_migration.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-10 导入实现）

## 题面

切换反转深度之后画面全乱了：缓存深度贴图与阴影比较沿用旧约定，阴影整片发黑又整片消失；阴影贴图里存的是线性距离，却被当成裁剪空间深度直接重映射；已经销毁的渲染环节仍被缓存贴图引用，迁移前没有补登记；一部分环节迁移完成、另一部分失败，场景停在半新半旧。请在本工程的 gsb/batch57-go-game-render-10 模块中修复深度约定迁移，文件名 depth_convention_migration.go，类型 DepthConventionMigration，核心对象是深度约定迁移与使用方依赖。

迁移从待开始走到逐使用方改写，再进入校验，最终要么已生效，要么整体回到旧约定；使用方本身只有旧约定、新约定与不支持三种状态。迁移必须按依赖顺序推进，缓存贴图要么按旧约定重映射，要么明确标记失效。半新半旧的场景比完全不迁移更危险：一部分环节按反转深度比较，另一部分还按普通深度采样，画面上的错误会被误判成模型或贴图的问题。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewDepthConventionMigration(from, to string, maxError float64) *DepthConventionMigration
- func (m *DepthConventionMigration) RegisterConsumer(id, kind string, dependsOn []string) error
- func (m *DepthConventionMigration) Consumers() []ConsumerInfo
- func (m *DepthConventionMigration) Plan() ([]string, error)
- func (m *DepthConventionMigration) ApplyNext() (string, error)
- func (m *DepthConventionMigration) Rollback() error
- func (m *DepthConventionMigration) Status() MigrationStatus
- func (m *DepthConventionMigration) RebuildLinearDepth(id string, values []float64) ([]float64, error)
- func (m *DepthConventionMigration) Validate() error
- func (m *DepthConventionMigration) Snapshot() ([]byte, error)
- func (m *DepthConventionMigration) Restore(data []byte) error
- func (m *DepthConventionMigration) Stats() MigrationStats

行为与边界要求：
1. 使用方编号唯一；重复登记同一编号与同一类别按幂等处理，返回成功且原登记不变；同编号换类别返回 ErrUnknownConsumer。
2. 依赖引用未登记的编号返回 ErrUnknownConsumer；依赖成环时 Plan 返回 ErrDependencyCycle，迁移不得开始。
3. Plan 按依赖顺序给出改写次序，被依赖者排在前面，同层按编号字典序，保证每次给出的顺序一致。
4. ApplyNext 每次只改写一个使用方；全部改写完成之前 Validate 返回 ErrMigrationIncomplete。
5. 类别不受支持的使用方在轮到它时返回 ErrUnsupportedConsumer，此前已改写的使用方必须能整体回到旧约定。
6. Rollback 是全量回滚：所有使用方回到旧约定，缓存贴图恢复旧标记，不留半新半旧。
7. 缓存深度贴图必须按旧约定重映射或标记失效；存线性距离的阴影贴图不能套用深度重映射，要按线性距离单独换算，否则返回 ErrLinearDepthMismatch。
8. 已经销毁但仍被缓存贴图引用的使用方，要在迁移前按引用关系补登记，补登记之后照常参与依赖排序与改写。
9. 重建出的线性深度与参考值的误差不得超过构造参数给出的上限，超过上限返回 ErrLinearDepthMismatch。
10. 迁移只允许整体向前推进或整体回滚；已生效之后再调用 ApplyNext 返回空标识，不改变任何使用方状态。
11. 迁移期间任一使用方改写失败，后续调用 ApplyNext 一律拒绝，必须先显式回滚才能重新规划。
12. 快照保存迁移阶段、已改写使用方与缓存贴图标记；恢复后从同一阶段继续，损坏快照返回 ErrInvalidSnapshot。

硬约束：全量迁移或全量回滚，不留下半新半旧的场景；按依赖顺序改写使用方；缓存贴图重映射或标记失效；线性深度重建误差不超过给定上限；快照恢复前后迁移阶段连续。

验收以 DepthConventionMigration 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
