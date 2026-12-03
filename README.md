# batch57-go-safety-vuln-05 / obligation_snapshot_recalc

模块路径：gsb/batch57-go-safety-vuln-05
包名：task
实现文件：obligation_snapshot_recalc.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-05 导入实现）

## 题面

一批组件在加了新的依赖边之后，合规导出仍然给出旧的许可证义务清单：新引入的传染性许可证没有出现在结果里，已经删掉的边对应的义务却还挂在结论上；更隐蔽的是，读取旧代次的结果没有报错，而是静默返回了一份看似有效的旧结论，交付方据此放行，旧结论一旦被导出，后续再核对时依赖图代次已经对不上。问题落在 gsb/batch57-go-safety-vuln-05 的 obligation_snapshot_recalc.go，包名 task，核心类型 ObligationSnapshotRecalc，负责依赖图代次、按代次缓存义务结果与受影响子树的定向重算。

公开接口按下面签名：
- func NewObligationSnapshotRecalc(maxComponents, maxEdges int) *ObligationSnapshotRecalc
- func (o *ObligationSnapshotRecalc) AddComponent(id, license string) error
- func (o *ObligationSnapshotRecalc) AddEdge(parent, child string) error
- func (o *ObligationSnapshotRecalc) RemoveEdge(parent, child string) error
- func (o *ObligationSnapshotRecalc) Resolve(id string, generation uint64) (ObligationView, error)
- func (o *ObligationSnapshotRecalc) Recalculate(affected []string) (int, error)
- func (o *ObligationSnapshotRecalc) Generation() uint64
- func (o *ObligationSnapshotRecalc) CacheState(id string) (CacheEntryView, error)
- func (o *ObligationSnapshotRecalc) Invalidate(id string) error
- func (o *ObligationSnapshotRecalc) SetPolicyVersion(v int) error
- func (o *ObligationSnapshotRecalc) Components() []string
- func (o *ObligationSnapshotRecalc) Edges() []EdgeView
- func (o *ObligationSnapshotRecalc) Snapshot() ([]byte, error)
- func (o *ObligationSnapshotRecalc) Restore(data []byte) error
- func (o *ObligationSnapshotRecalc) Stats() Stats

行为与边界：
1. 组件标识非空且唯一；以同一许可证重复登记幂等，以不同许可证登记会使该组件及其祖先的缓存失效，登记本身不改变现有义务结果，只在新代次生效；未知组件查询返回 ErrUnknownComponent。
2. 增加或删除一条边成功后代次加一；边已存在时重复添加幂等且代次不变；删除不存在的边返回 ErrEdgeNotFound，代次与缓存都不变。
3. 加边前先做环检测，形成环时返回 ErrCycle，边不写入、代次不变、任何缓存都不失效。
4. 代次单调递增；对小于当前代次的 Resolve 返回 ErrStaleGeneration，不能把旧代次结果当有效结论返回；代次大于当前值返回 ErrGenerationMismatch。
5. 失效结果不得按有效返回：缓存处于失效状态时 Resolve 返回 ErrStaleGeneration，直到重算完成并提交；Invalidate 只把指定组件标为失效并累加失效计数，不改变代次，重复失效幂等。
6. 重算只从受影响组件向上的祖先闭包传播，闭包按依赖方向一次算全，不遗漏兄弟分支；未受影响的子树继续命中缓存，命中计数不下降、结果逐条不变。
7. 同一时刻只允许一个重算进行，重算进行中再次请求返回 ErrRecalcBusy；重算成功后一次性提交新代次、新缓存键与义务集合，读取方看不到半份结果。
8. 缓存键由代次与策略版本共同组成；策略版本变化但依赖图未变时，所有结果按新策略版本失效并需要重算，不能沿用旧键。
9. 删除边之后读取旧代次：代次已经加一，旧代次一律返回 ErrStaleGeneration，必须按新代次重算后才能拿到结论。
10. 义务结果按许可证名升序去重；同一组件经多条依赖路径到达同一义务时只保留一条，结果与遍历顺序无关。
11. 快照保存代次、策略版本、组件、边、缓存键、义务集合与命中计数；Restore 之后代次与缓存一致，对当前代次可正常 Resolve，对快照里的旧代次按失效规则返回，损坏快照返回 ErrInvalidSnapshot。
12. 组件数与边数超过构造上限时整次操作拒绝，代次、边集与缓存都不变，上限只约束新增、不回收已有组件与边；重算请求里出现未知组件时整体拒绝，不跳过、不部分生效。

验收以 ObligationSnapshotRecalc 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
