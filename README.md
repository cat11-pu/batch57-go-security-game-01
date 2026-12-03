# batch57-go-safety-vuln-14 / squashed_layer_guard

模块路径：gsb/batch57-go-safety-vuln-14
包名：task
实现文件：squashed_layer_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-14 导入实现）

## 题面

漏洞排查的同事反馈了一件怪事：同一份构件在发布前被压成单层后，扫描结论仍写着“该问题由第 3 层引入”，可这个镜像根本不存在第 3 层；换一份包清单再扫，层号又变成另一套；更糟的是压扁之后包清单被整份丢掉，已知问题一条也匹配不到，只能人工翻文件。请在本工程的 gsb/batch57-go-safety-vuln-14 模块修复归属判定，文件名 squashed_layer_guard.go，类型 SquashedLayerGuard，核心对象是镜像层图与压扁历史。

镜像分两类：保留层历史的常规镜像，和发布前压成单层的镜像。前者每个包都能指到具体层，后者只剩一份包清单，层边界已经不存在。归属必须如实反映：能算的给层号，算不了的明说未知，绝不能拿凑出来的层号交差。

对外入口（签名与实现文件保持一致）：

NewSquashedLayerGuard(cfg GuardConfig) *SquashedLayerGuard
AddImage(id string, squashed bool) error
AddPackage(imageID, name, version string) error
AddLayerMark(imageID string, marks []int) error
Origin(imageID, pkg string) (OriginView, error)
Match(imageID, advisory string) ([]Hit, error)
History(imageID string) ([]int, error)
ListLayers(imageID string) ([]int, error)
Packages(imageID string) ([]PackageView, error)
SetPolicy(p AttributionPolicy) error
Validate() error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GuardStats

需要维持的行为与边界：

1. 镜像标识非空且唯一；同一标识以相同压扁标记重复登记按幂等成功处理，标记不同返回 ErrMarkConflict，原记录保持不变。
2. 压扁标记登记后不可改写；对压扁镜像提交层标记返回 ErrMarkConflict，压扁镜像的层数恒为零，不因后续加包而出现层号。
3. 包按镜像登记：同名同版本重复登记幂等，同名不同版本各记一条；未登记镜像返回 ErrImageNotFound，镜像内查不到该包返回 ErrPackageNotFound。
4. 只有保留层历史的镜像才允许归属：Origin 返回包所在层号，层号必须落在该镜像实际存在的层范围内。
5. 压扁镜像的 Origin 一律返回 ErrOriginUnavailable，不返回层号，也不把未知写成 0、首层或末层。
6. 压扁标记为 false 却没有任何层历史时，按压扁处理：Origin 返回 ErrHistoryLost，归属记为未知，不得因为声明未压扁就给出层号。
7. 层标记只能按严格递增的层号整组提交一次；同一镜像提交第二组不同标记返回 ErrMarkConflict；层号重复或倒序同样拒绝。
8. Match 只依赖包清单，与层历史无关：压扁镜像照样返回命中的包记录，命中项层号标为未知；归属与匹配严格分离，Match 不因归属失败而中断，Origin 不因匹配为空而改判。
9. 策略分严格与宽松两档，只影响 Validate 的报告方式：严格档遇到声明未压扁却缺历史的镜像返回 ErrHistoryLost，宽松档只在统计里计数；任何一档都不改变运行期归属结论，非法策略返回 ErrPolicyDenied。
10. Validate 只做一致性巡检不改状态，按镜像标识顺序检查包归属、层号范围与标记次序，返回首个错误；同一状态下重复调用结论一致。
11. 快照保存压扁标记、层标记、包清单、策略与统计；恢复非法快照返回 ErrInvalidSnapshot 且原状态不变，恢复后归属与匹配结论与中断前一致。
12. 同一镜像的登记、加包与加标记原子生效，不同镜像互不阻塞；Match 输出按包名与版本排序，重复执行顺序一致；Stats 统计镜像数、压扁镜像数、归属拒绝次数、匹配命中数与未知归属数，重复查询不改变计数。

硬性约束：压扁与缺历史镜像必须拒绝归属，拒绝结果不能被写成业务层号；归属与匹配两条路径互不影响；压扁标记与层标记的冲突判定必须确定，同一输入重复执行结论一致；快照要完整带回标记、清单与策略，恢复后与中断前一致。

验收以 SquashedLayerGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
