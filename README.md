# batch57-go-safety-vuln-08 / advisory_alias_union

模块路径：gsb/batch57-go-safety-vuln-08
包名：task
实现文件：advisory_alias_union.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-08 导入实现）

## 题面

漏洞公告侧最近出现自相矛盾的查询结果：同一个漏洞的两个别名分别被两条公告声明，去重后并成了两组，按别名查询时一条指向甲、一条指向乙；重复合并还会把先写入的代表顶掉，旧别名再也查不到归属。更麻烦的是，去重入口与按别名查询入口读到的代表并不是同一个，谁也说不清哪个才算数。请在本工程的 gsb/batch57-go-safety-vuln-08 模块中修复别名归并，文件名 advisory_alias_union.go，类型 AdvisoryAliasUnion，核心对象是公告状态图与别名并查集。

别名集合用并查集维护，合并时按来源优先级选择确定性代表；同一别名被两条公告声明时必须暴露冲突，不能静默覆盖。公告与别名之间是多对多关系：一条公告可以带多个别名，一个别名在同一时刻只应归一个代表；来源不同的声明先暴露冲突，再谈合并。合并之后旧别名仍可查询到代表，拆分必须显式拒绝。合并要幂等，重复合并不改变代表与边集。快照保存节点、边与代表映射，恢复后查询结果与导出前一致。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewAdvisoryAliasUnion() *AdvisoryAliasUnion
- func (u *AdvisoryAliasUnion) AddAdvisory(id string) error
- func (u *AdvisoryAliasUnion) AddAlias(advisoryID, alias string) error
- func (u *AdvisoryAliasUnion) Merge(a, b string) (string, error)
- func (u *AdvisoryAliasUnion) Find(alias string) (string, bool)
- func (u *AdvisoryAliasUnion) Aliases(id string) ([]string, error)
- func (u *AdvisoryAliasUnion) Conflict(alias string) ([]string, error)
- func (u *AdvisoryAliasUnion) Split(alias string) error
- func (u *AdvisoryAliasUnion) Validate() error
- func (u *AdvisoryAliasUnion) Nodes() []string
- func (u *AdvisoryAliasUnion) Edges() [][2]string
- func (u *AdvisoryAliasUnion) Snapshot() ([]byte, error)
- func (u *AdvisoryAliasUnion) Restore(data []byte) error
- func (u *AdvisoryAliasUnion) Stats() AliasStats

行为与边界要求：
1. 空别名返回 ErrEmptyAlias，公告编号不存在返回 ErrAdvisoryNotFound；添加前别名统一去首尾空白并转小写参与比较，展示时保留原始写法。
2. 同一公告重复声明同一别名是幂等的，别名列表不出现重复项；别名已被其它公告声明时立即形成冲突，Conflict 返回双方，不静默覆盖。
3. 合并时代表按来源优先级选择，优先级相同按公告编号字典序，同一组输入无论合并先后都得到同一代表。
4. 重复合并同一对返回同一代表，边集与节点集不变，Stats 中的合并组数不重复增长。
5. 合并后旧别名仍可查询：合并前的每个别名都能 Find 到同一代表，不能只让代表本身可查。
6. 合并后新增同名别名仍按冲突处理：新公告声明一个已被占用的别名时，Conflict 列出双方，原代表不变。
7. 两个来源对同一个漏洞标识给出不同公告时，Conflict 必须同时给出两侧来源，不得按后写覆盖先写。
8. 拆分必须显式拒绝：未获允许的拆分返回 ErrSplitNotAllowed；已合并的别名不能靠新增别名悄悄分家。
9. 合并成环返回 ErrMergeCycle 且不改变任何映射；自合并按幂等成功处理，不新增边。
10. 并发合并按确定代表收敛：多路合并交错时，每个别名最终只有唯一代表，边集无重复、无悬挂；冲突计数原子累加。
11. 快照保存节点、边与代表映射；恢复时代表指向不存在的节点或边数与节点数不符返回 ErrInvalidSnapshot 且现场不变；恢复后 Find 与 Aliases 与导出前一致。

验收以 AdvisoryAliasUnion 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
