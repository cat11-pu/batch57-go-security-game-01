# batch57-go-safety-vuln-03 / license_exception_scope

模块路径：gsb/batch57-go-safety-vuln-03
包名：task
实现文件：license_exception_scope.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-03 导入实现）

## 题面

供应链安全审查里，一份组件清单写着“(MIT AND GPL-2.0-only) WITH Classpath-exception-2.0”，义务汇总却把 MIT 侧的署名义务一起删掉；另一份“MIT WITH X AND GPL”里，未知例外被静默忽略，整个组合被当成无义务。例外从紧邻项扩散到了整棵表达式，未知例外也没有失败关闭，许可证义务被整段漏掉，合规结论因此失真。待改模块是 `gsb/batch57-go-safety-vuln-03`，实现文件 `license_exception_scope.go`，包名 `task`，核心类型 `LicenseExceptionScope`，负责许可证表达式里 WITH 例外的作用域裁决。

公开入口（签名自洽即可，命名与下面一致）：

NewLicenseExceptionScope(maxExceptions int) *LicenseExceptionScope
RegisterException(name string, removes []string) error
Parse(expression string) (Term, error)
Normalize(term Term) (Term, error)
Obligations(term Term) ([]string, error)
Apply(term Term, exception string) (Term, error)
Explain(term Term) string
Exceptions() []string
Validate(term Term) error
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() Stats

行为与边界：

1. 表达式支持许可证项、AND、OR、括号与 WITH；空表达式返回 ErrEmptyTerm，括号不配对、运算符缺项、WITH 后缺例外名返回 ErrBadExpression。
2. WITH 只绑定紧邻的那一个许可证项，绑定关系在解析结果里显式记录，Explain 必须标出每个例外的归属项与作用域。
3. AND 或 OR 组合中的例外不向外扩散：(MIT AND GPL-2.0-only) WITH Classpath-exception-2.0 只能删除 GPL 侧义务，MIT 侧原样保留，这是第一条容易看漏的边界。
4. MIT WITH X AND GPL 里，X 只作用于 MIT，不能越过 AND 作用到 GPL，这是第二条容易看漏的边界；对整棵组合直接套用例外返回 ErrExceptionScope。
5. 例外只能删除既定义务，不能新增义务；同一声明可以列出多个删除项，但只删除属于紧邻许可证项的义务，未列出的义务保持原样；删除项不属于紧邻项时返回 ErrExceptionScope，整次应用不改原树。
6. 未知例外一律失败关闭并返回 ErrUnknownException，不得静默忽略，也不得保留原义务放行；解析阶段未知例外只记录位置，应用到该项时才失败。
7. RegisterException 要求例外名非空、删除项非空且不重复；重复注册同一例外返回 ErrDuplicateException，例外表超过上限返回 ErrExceptionBudget。
8. Normalize 幂等且结构稳定：同一表达式重复归一化结果一致，组合内各项保持原始出现顺序，WITH 绑定与例外归属不因归一化改变。
9. Obligations 返回扣除例外删除项后的义务，去重并按名称升序；AND 组合合并各分支义务，OR 组合保留分支并在 Explain 中标明选择关系。
10. Validate 检查例外绑定项存在、删除项属于该项、未知例外被拒；校验失败不改动原表达式，Exceptions 返回已登记例外名的稳定列表。
11. 快照保存例外表、绑定关系、义务集合与归一化标记；恢复遇到坏数据返回 ErrInvalidSnapshot 且现有状态不变；恢复后 Explain 与义务清单与导出前一致。
12. 注册、解析、应用与快照之间必须原子：一次解析看到完整例外表，例外表上限只拒新登记；重复归一化与应用幂等，作用域命中次数写入审计计数且不丢不重。

硬约束集中在四类：归一化幂等且顺序稳定；例外表有上限且只拒新登记；快照恢复保留例外与许可证项的绑定关系；例外作用域写入审计记录并可从统计复核。

验收以 LicenseExceptionScope 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
