# batch57-go-game-other-04 / locale_region_overlay

模块路径：gsb/batch57-go-game-other-04
包名：task
实现文件：locale_region_overlay.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-04 导入实现）

## 题面

本地化同事反馈：某地区包只改了三句提示，上线后其他没有被改写的词条却一起变成空白，界面大面积缺字；把地区包撤掉以后，有些键又读出旧译文，和基础语言目录对不上。请在本工程的 gsb/batch57-go-game-other-04 模块中修复地区覆盖，文件名 locale_region_overlay.go，类型 LocaleRegionOverlay，核心对象是语言目录与地区覆盖条目。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewLocaleRegionOverlay() *LocaleRegionOverlay
- func (o *LocaleRegionOverlay) LoadBase(tag string, entries map[string]string) error
- func (o *LocaleRegionOverlay) ApplyRegion(region, baseTag string, entries map[string]string, revision int) error
- func (o *LocaleRegionOverlay) RemoveRegion(region string) error
- func (o *LocaleRegionOverlay) Lookup(region, key string) (string, string, error)
- func (o *LocaleRegionOverlay) Overridden(region string) ([]string, error)
- func (o *LocaleRegionOverlay) Revision(region string) (int, error)
- func (o *LocaleRegionOverlay) SetRevisionFloor(region string, rev int) error
- func (o *LocaleRegionOverlay) HasRegion(region string) bool
- func (o *LocaleRegionOverlay) Snapshot() (CatalogState, error)
- func (o *LocaleRegionOverlay) Restore(s CatalogState) error
- func (o *LocaleRegionOverlay) Stats() CatalogStats

行为与边界要求：
1. 地区代号格式不合法返回 ErrRegionInvalid；基础语言目录尚未装载时应用覆盖返回 ErrBaseMissing；一个地区只能绑定一个基础语言，绑定另一个基础语言返回 ErrRegionExists；基础语言重复装载时整表替换，引用它的地区在下一次查询即读到新值。
2. 覆盖包必须是非空且键都非空的映射，否则整包拒绝并返回 ErrPackageInvalid，已有覆盖保持原样，不能退化成部分合并。
3. 查询先看本地区覆盖，再回退基础语言目录；未覆盖的键必须读出基础值，并且来源标明为基础。
4. 查询未知地区返回 ErrRegionInvalid；基础目录没有该键且本地区也未覆盖时返回 ErrKeyMissing；查询结果的来源只可能是本地区或基础，不会出现第三种来源。
5. 每个覆盖包带单调修订号：修订号非正按整包无效处理；低修订覆盖高修订返回 ErrRevisionStale 且旧包不变，同一修订重复提交按幂等处理，内容保持不变。
6. 同一语言的两个地区各自覆盖同一个键时，读写互不影响，各自读出自己的值，撤销其中一个也不改动另一个。
7. 撤销地区包后，基础目录里本来不存在的键仍然算缺键，不能凭空读出空串或旧覆盖值。
8. 撤销成功后，该地区全部键立即回退基础值；撤销未知地区返回 ErrRegionInvalid，其他地区不受影响。
9. 覆盖只作用于本地区标记，同语言其他地区与基础目录都不受影响，被覆盖键的清单按字典序返回。
10. 修订水位只升不降，低于水位的覆盖包一律拒绝；设置水位本身不得改变已有覆盖内容，也不得清掉已生效的包。
11. 整包替换必须一次判定内完成：要么整包生效，要么保留旧包，不允许出现一半键已换、一半键还是旧值的状态。
12. 快照保存基础目录、覆盖包与修订水位；恢复后三者一致，恢复后继续提交更高的包按恢复后的水位判断，损坏数据返回 ErrInvalidSnapshot 且现场不变。

硬约束：未覆盖键必须回退基础值；修订号单调且低修订拒绝；整包替换原子生效，并发读写不得读到半替换的包；快照恢复保留覆盖内容与水位；同一语言下不同地区相互隔离，读写互不串值。

验收以 LocaleRegionOverlay 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
