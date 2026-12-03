# batch57-go-safety-vuln-12 / whiteout_origin_resolver

模块路径：gsb/batch57-go-safety-vuln-12
包名：task
实现文件：whiteout_origin_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-12 导入实现）

## 题面

镜像扫描报告在一个已经瘦身的运行镜像里仍然列出旧版漏洞包，运维按报告去修却找不到对应文件；另一台机器上同一份清单又显示该包不存在。追下去发现是上层用白化条目遮掉了下层文件，清单工具只看层里的文件记录，没有把白化与不透明目录算进可见性。问题落在模块 `gsb/batch57-go-safety-vuln-12` 的文件 `whiteout_origin_resolver.go`，包名 `task`，核心类型 `WhiteoutOriginResolver`，负责按层序解析白化后的可见性。

公开入口（签名与实现文件一致）：

NewWhiteoutOriginResolver() *WhiteoutOriginResolver
AddLayer(id, parent string) error
AddFile(layerID, path string) error
AddWhiteout(layerID, path string) error
AddOpaque(layerID, dir string) error
Resolve(finalLayer string) (View, error)
Visible(path string) bool
PackageState(pkg string) (PackageStatus, error)
Validate() error
ListLayers() []string
Packages() []string
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`View` 是路径到层号的只读映射；`PackageStatus` 取值 Complete、Partial、Absent；`Snapshot` 保存层图、文件、白化、不透明与解析结果；`Stats{Planes, Files, Whiteouts, Opaques, Hidden, Dangling, Resolves, PartialPackages}`。路径一律用斜杠分段，视图字段只读。

行为要求：

1. AddLayer 的 id 必须唯一，父层为空表示根层；重复 id、自引用或成环报 ErrLayerOrder，父层不存在报 ErrLayerNotFound。
2. 路径必须规范化：以斜杠分段、不以斜杠结尾、不含点段与空段，否则报 ErrPathNotFound；同一层同一路径重复添加幂等。
3. AddWhiteout 只作用于更低层，同层与更高层文件不受影响；对同层路径设置白化报 ErrWhiteoutScope；白化不存在的下层路径允许，但计入悬空计数。
4. 白化目录只隐藏该目录条目本身，不隐藏其下文件；要遮住整棵子树必须使用不透明目录，两者张冠李戴会得到与预期相反的结果。
5. AddOpaque 遮住更低层的整棵子树，包括嵌套目录；目录自身的下层条目不可见，同层文件不受影响；对文件路径设置不透明报 ErrOpaqueScope。
6. 路径解析自最终层向根层逐层下降，最近的上层文件覆盖同名下层文件；白化命中即不可见，不透明目录之下的下层路径一律不可见。
7. Resolve 按给定最终层计算可见视图，最终层必须存在且祖先链完整，否则报 ErrLayerOrder；同一层图多次解析结果一致，解析幂等。
8. 包以其根前缀（两段路径）标识，包是否存活按该前缀下全部文件判定：全部可见为 Complete，全部不可见为 Absent，部分被遮返回 Partial 与 ErrPackagePartial。
9. Validate 只读检查层序、白化作用域与不透明作用域，发现越界白化报 ErrWhiteoutScope、越界不透明报 ErrOpaqueScope、层序问题报 ErrLayerOrder，不修改任何状态。
10. 快照保存层图、文件、白化、不透明与解析缓存；恢复时引用不存在的层或路径报 ErrInvalidSnapshot，恢复幂等且统计计数与解析结果一致。
11. 添加层、文件、白化与不透明对后续解析原子生效，解析过程中不出现半更新的可见视图；并发下白化只向下生效，不误伤同层与更高层文件。

硬约束三类：白化与不透明只作用于更低层，层序解析必须确定且幂等；同一层图重复解析结果一致，覆盖关系按最近上层胜出；快照恢复保留层图与解析缓存，非法快照拒绝且恢复幂等。

验收以 WhiteoutOriginResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
