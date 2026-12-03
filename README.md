# batch57-go-safety-vuln-02 / copyleft_path_obligation

模块路径：gsb/batch57-go-safety-vuln-02
包名：task
实现文件：copyleft_path_obligation.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-02 导入实现）

## 题面

一家做嵌入式中间件的团队在对外分发前做许可合规排查，结果对不上：根组件并没有直接引入强 copyleft 的库，可间接依赖里已经有人把带源码提供义务的组件带了进来，排查结论却只把义务挂在直接父级，根组件一条分发义务都没触发。更麻烦的是同一个组件经两条路径进入依赖图，一条路径被判成强 copyleft、另一条被判成弱 copyleft，两条记录被并成一条，来源路径也一起丢了。现在要在 gsb/batch57-go-safety-vuln-02 的 copyleft_path_obligation.go 里，以类型 CopyleftPathObligation（包名 task）重做这张按路径累计的许可义务图。

对外方法按下面的签名来：

AddComponent(id string, license string, kind string) error
AddEdge(parent string, child string) error
Evaluate(root string) error
Triggers(root string) ([]string, error)
Explain(pathID string) (PathReport, error)
SetLimits(maxDepth int, maxPaths int) error
ValidateGraph() error
Components() []string
Edges() [][2]string
Policy(componentID string) (string, error)
Stats() Stats
Reset()
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. AddComponent 登记组件标识、许可标识与类别（强 copyleft、弱 copyleft、普通）；类别取值非法返回 ErrInvalidKind，许可标识不认识返回 ErrUnknownLicense，同一标识重复登记以最后一次为准。
2. AddEdge 建立父子依赖；任一端不存在返回 ErrUnknownNode；加边后形成环返回 ErrCycle，失败时不得留下半条边。
3. Evaluate 从根按路径展开，每条路径独立累计义务；强 copyleft 节点把源码提供义务向该路径上所有上游分发根传播，根由此进入已触发状态；弱 copyleft 只到库边界，不向根传播。
4. Triggers 返回该根被触发的组件集合，按标识稳定排序；根未触发返回空集合而不是错误；根不存在返回 ErrNoRoot。
5. Explain 按路径给出义务来源：节点序列、首个强 copyleft 节点、累计到的义务、是否触发根；路径编号不存在返回错误。
6. 同一组件经多条路径到达时，每条路径各自保留来源；按组件聚合时不得丢掉任意一条路径的出处。
7. 同一组件一条路径上是强 copyleft、另一条路径上是弱 copyleft 时，两条路径各自按自己的类别判定：强的那条触发根义务，弱的那条只在库边界记录，不得因为同一组件只有一个类别而合并或覆盖。
8. SetLimits 设定深度上限与路径条数上限；展开超过深度上限返回 ErrDepthExceeded，路径条数超过预算返回 ErrPathBudget。
9. 一条路径因超深被拒绝时，其他合法路径仍要完整产出结论：Evaluate 用 ErrDepthExceeded 指出被拒路径，但合法路径的累计结果必须保留，Triggers 仍能取到。
10. 对同一根重复 Evaluate 结果不变，审计里同一路径的来源只记一次，不重复累加。
11. Snapshot 保存组件、边、类别、许可、每条路径来源与根的触发状态；Restore 后 Explain 与 Triggers 逐条可比对；快照损坏返回 ErrInvalidSnapshot，且不改动当前状态。
12. ValidateGraph 检查未知节点、环与非法类别，只报告不修改已有结论。

硬约束：深度与路径条数都有硬上限，超限必须给确定错误码，不能静默截断后继续算；同一次评估里对同一路径重复展开只记一次来源，重复调用结果幂等；快照必须带每条路径的来源，恢复后逐条一致；AddEdge 与 Evaluate 并发时不得读到半条边，同一根的并发评估按串行化处理，结果一致。

验收以 CopyleftPathObligation 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
