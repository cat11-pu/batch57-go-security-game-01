# batch57-go-safety-vuln-01 / license_or_branch_resolver

模块路径：gsb/batch57-go-safety-vuln-01
包名：task
实现文件：license_or_branch_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-01 导入实现）

## 题面

软件成分清单里同一个组件被写成 MIT 或 GPL 的双许可，合规报告把两侧义务叠加成两份，交付说明里同时列出互相冲突的要求；已经被明令拒绝的分支仍然出现在结论里；同一组件经多条依赖路径到达时，前一条路径的义务被后一条覆盖。代码集中在模块 gsb/batch57-go-safety-vuln-01 的文件 license_or_branch_resolver.go，包名 task，核心类型 LicenseOrBranchResolver，职责是把许可表达式解析成与或树、在策略允许的分支中选择限制最少的一支，并按依赖边把义务合并成可解释的结论。

对外入口（与实现文件保持一致）：

NewLicenseOrBranchResolver(maxDepth, maxNodes int) *LicenseOrBranchResolver
AddComponent(id, expression string) error
AddDependency(parent, child string) error
Resolve(id string) (Resolution, error)
Explain(id string) (Explanation, error)
SetPolicy(allow, deny []string) error
Validate(expression string) error
Components() []string
Edges() []Edge
Terms() []string
Snapshot() ([]byte, error) 与 Restore([]byte) error

需要维持的行为与边界：

1. 组件按标识唯一登记，重复登记返回 ErrBadExpression 且原表达式保持不变；表达式只接受许可标识、括号与 AND、OR 两种连接，空表达式、括号不配对、运算符缺操作数一律返回 ErrBadExpression。
2. Validate 只校验表达式结构，不写入任何组件；校验通过后给出可读的分支结构说明，深度与节点数同时计入上限。
3. 表达式深度超过构造时给出的上限返回 ErrDepthExceeded，节点总数超过上限返回 ErrNodeBudget，超限的表达式不得登记。
4. OR 节点只在策略允许的分支中选择限制最少的一支，义务只取该支，不能把两侧义务相加；限制程度的比较次序在进程内固定。
5. AND 节点合并两侧义务集合，取并集去重，输出顺序固定，不随遍历顺序变化。
6. 依赖边自底向上传播义务：子组件的结果先定论，父组件再合并；同一组件被多条路径到达时义务取并集而不是覆盖，每条路径上的选支各自独立。
7. 策略由允许与拒绝两组许可标识构成，两组都为空返回 ErrPolicyEmpty；同一许可同时出现在两边时按拒绝处理，拒绝优先。
8. 所有分支都被策略拒绝时返回 ErrNoAllowedBranch，不给出半截义务集合；只要存在一个可用分支就返回该分支结果，不让整棵树失败。
9. OR 一侧是未知许可、另一侧在策略内时，必须选已知可用分支，未知分支不参与比较，也不阻断另一侧。
10. AND 节点下嵌套 OR 时，一侧选支只影响自己那一侧，不能改写另一侧已经确定的义务。
11. 依赖图出现环返回 ErrCycle，引用未登记组件返回 ErrUnknownComponent；结果确定：同一输入重复计算得到的义务集合与顺序一致。
12. Explain 给出逐节点的选择记录，包括每个 OR 节点选中的分支、被拒分支与拒绝原因，顺序固定；快照保存组件、依赖边、策略与已定论结果，恢复非法快照返回 ErrInvalidSnapshot，恢复后的选支与恢复前一致。

硬性约束：选支与义务合并必须确定，同一输入重复计算的结果与顺序完全一致；表达式深度与节点数受上限约束，超限直接拒绝；每次解析要么完整定论要么整体失败，不能返回半截义务；快照必须带回组件、依赖边、策略与选支结果，恢复后与中断前一致。

验收以 LicenseOrBranchResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
