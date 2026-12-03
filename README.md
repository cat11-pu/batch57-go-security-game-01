# batch57-go-safety-vuln-13 / multistage_copy_origin

模块路径：gsb/batch57-go-safety-vuln-13
包名：task
实现文件：multistage_copy_origin.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-13 导入实现）

## 题面

告警显示，最终镜像里的漏洞包明明来自构建阶段，归属却记到了最终阶段头上；反过来，只在构建阶段出现过、根本没进最终镜像的包，也出现在最终清单里。安全人员沿着复制记录往回查，发现复制边没有保留来源阶段，同一路径被复制多次时还取了第一次的结果。问题落在模块 `gsb/batch57-go-safety-vuln-13`，文件名 `multistage_copy_origin.go`，核心类型 `MultistageCopyOrigin`，负责阶段、文件与跨阶段来源边的登记和归属回溯。

阶段从构建走到最终，文件可能是本地新增、跨阶段复制或被覆盖；包则可能只在构建阶段、已进入最终阶段或未进入。归属必须沿来源边回溯到真正引入该文件的阶段，来源边只能指向已存在的阶段。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewMultistageCopyOrigin(maxStages int) *MultistageCopyOrigin
- func (o *MultistageCopyOrigin) AddStage(id string) error
- func (o *MultistageCopyOrigin) AddFile(stageID, path, pkg string) error
- func (o *MultistageCopyOrigin) CopyFile(fromStage, toStage, path string) error
- func (o *MultistageCopyOrigin) Origin(stageID, path string) (OriginEdge, error)
- func (o *MultistageCopyOrigin) Packages(stageID string) ([]string, error)
- func (o *MultistageCopyOrigin) Unreachable(stageID string) ([]string, error)
- func (o *MultistageCopyOrigin) Stages() []string
- func (o *MultistageCopyOrigin) ListLayers() []string
- func (o *MultistageCopyOrigin) Validate() error
- func (o *MultistageCopyOrigin) AuditEvents() []AuditEvent
- func (o *MultistageCopyOrigin) Snapshot() (Snapshot, error)
- func (o *MultistageCopyOrigin) Restore(Snapshot) error
- func (o *MultistageCopyOrigin) Stats() Stats

行为与边界要求：
1. 阶段编号唯一且非空；重复添加同一编号幂等；阶段数超过构造上限返回 ErrTooManyStages，已有阶段不变。
2. 文件登记要求阶段存在，否则返回 ErrStageNotFound；路径统一规整后比较；同一路径重复登记以最后一次为准，包名与来源一起更新。
3. 跨阶段复制拒绝复制到自身，返回 ErrCopySelf；来源或目标阶段缺失返回 ErrStageNotFound；来源阶段没有该路径返回 ErrSourcePathMissing。
4. 复制成功后，目标阶段该文件保留来源阶段与来源路径，形成一条来源边；来源边只能指向已存在的阶段。
5. 归属查询对本地文件返回本地标记，对复制文件返回直接来源阶段与来源路径；路径不存在返回 ErrPackageNotFound。
6. 同一路径复制两次以第二次为准，归属指向第二个来源，第一次的来源边不再作为该路径的归属。
7. 先复制再在目标阶段本地登记同一路径时，归属改为本地新增，原先的复制来源清除，旧来源不得残留。
8. 来源阶段本身也是复制来的，归属仍沿来源边继续回溯到真正引入该文件的阶段，交付来源链按从近到远返回。
9. 查询某阶段的包清单时，只包含该阶段实际可达的文件与复制进来的文件；只存在于构建阶段、未通过复制边进入的包不出现在清单里，而由不可达查询列出。
10. 校验会检查所有来源边：指向不存在的阶段返回 ErrStageNotFound，同一路径出现互相矛盾的来源返回 ErrAmbiguousOrigin，阶段数超限返回 ErrTooManyStages。
11. 跨阶段复制与本地覆盖都追加审计事件，事件只追加不修改，按发生顺序返回；登记、复制、覆盖与快照并发执行时对同一阶段串行生效。
12. 快照保存阶段、文件、来源边与审计；恢复时校验来源边与文件是否自洽，损坏或矛盾返回 ErrInvalidSnapshot 且现场不变，重复恢复幂等。

硬约束：来源边必须指向已存在的阶段，归属沿来源边回溯到真正引入阶段；同一路径以最后一次复制或本地登记为准；阶段数有上限；跨阶段来源写入审计；快照恢复前后来源边与归属连续。

验收以 MultistageCopyOrigin 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
