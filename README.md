# batch57-go-safety-vuln-11 / image_layer_origin

模块路径：gsb/batch57-go-safety-vuln-11
包名：task
实现文件：image_layer_origin.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-11 导入实现）

## 题面

构建流水线把新镜像推到预发环境后，一条高危包告警把整改请求派给了业务团队，可那个包从基础层就带进来了，业务代码根本没有引用它；另一个镜像里，同一个路径先后被基础层和业务层写过，结论却落在基础层，版本还是旧的；还有一个镜像的上层把某个路径白化了，查询仍然能看见旧包。代码集中在模块 gsb/batch57-go-safety-vuln-11 的文件 image_layer_origin.go，包名 task，核心类型 ImageLayerOrigin，职责是把镜像按层链展开，为每个包给出带证据的归属层，让修复请求落到真正引入该包的层上。

对外入口（与实现文件保持一致）：

NewImageLayerOrigin(maxLayers int) *ImageLayerOrigin
AddLayer(id, parent string, files []FileEntry) error
AddPackage(layerID, name, version string, paths []string) error
Origin(pkg string) (OriginReport, error)
ListPathsFor(layerID string) ([]string, error)
ListLayers() []PlaneView
Packages() []PackageView
Chain(finalLayer string) ([]string, error)
SetBase(layerID string) error
Validate() error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 层按标识登记，父层必须已存在且登记顺序在父层之后；顺序不合法返回 ErrLayerOrder，未知层返回 ErrLayerNotFound。
2. 层数超过构造时的上限返回 ErrTooManyLayers，超出部分不登记，已登记的层不受影响。
3. 每个文件在层内记录新增、覆盖或白化三种状态之一；同一层内同一路径重复登记且状态冲突返回 ErrPathConflict。
4. 包归属取包内文件最早引入的那一层；同一路径被上层覆盖时，归属取覆盖层，结论里必须带证据层。
5. 基础层与业务层分别记录，归属结论要明确写出依据的是哪一层；没有证据层的结论一律不输出。
6. 同一包在多层出现时，版本以最终层为准，归属层按证据规则给出，版本与归属不混成一句话。
7. 路径被上层白化后，该路径上的包不可见，查询返回 ErrPackageNotFound；白化只影响最终视图，不删除历史记录。
8. 父层缺失或层链断开时返回 ErrHistoryIncomplete，不猜归属，也不默认归到最终层。
9. 同一路径在基础层与业务层各写一次时，归属取业务层，证据层记为业务层，基础层的旧版本不能覆盖结论。
10. 一个包的文件分散在多层时，以这些文件中最早引入的那一层作为归属，其余文件作为佐证一并列出，不能只取最后一个文件所在的层。
11. 归属结论写入审计记录，只追加不修改，每条包含包名、证据层与判定理由；重复计算同一包给出相同记录。
12. 快照保存层链、文件状态、包版本与审计记录；恢复非法快照返回 ErrInvalidSnapshot，层链不完整时拒绝恢复并保持原状。

硬性约束：层序固定且不可重排，任何操作都不能把父层挪到子层之后；归属必须携带证据层，无证据即未知；层数有上限，超限的层不能挤进链里；注册层、写包与计算归属在同一临界区内完成，读到的层链与归属不能是半截状态；审计记录只追加，快照与恢复必须和归属结论一致。

验收以 ImageLayerOrigin 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
