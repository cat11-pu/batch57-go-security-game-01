# batch57-go-game-other-01 / locale_fallback_catalog

模块路径：`gsb/batch57-go-game-other-01`
包名：`task`
实现文件：`locale_fallback_catalog.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-01` 导入实现）

## 题面

游戏内切换到繁体中文后，整屏界面文本回退到默认语言，中间层级明明登记了词条却一条都没命中；剧情对话、道具描述和按键提示里的空白译文被当成有效值显示成空行；默认语言没有登记仍然可以查询；某些语言标记的回退指向自己，查询一直不结束。代码集中在模块 gsb/batch57-go-game-other-01 的文件 locale_fallback_catalog.go，包名 task，核心类型 LocaleFallbackCatalog，职责是维护游戏内多语言词条目录、按语言标记逐级回退查找，并记录每个键实际命中的层级。

对外入口（与实现文件保持一致）：

NewLocaleCatalog(defaultTag string, maxDepth int) *LocaleFallbackCatalog
Register(tag string, entries map[string]string) error
SetFallback(tag, next string) error
SetDefault(tag string) error
Resolve(tag, key string) (string, error)
HitLevel(tag, key string) (string, error)
Missing(tag string) []string
Disable(tag string) error
Enable(tag string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error

需要维持的行为与边界：

1. 语言标记按连字符分段并逐级截断：完整标记、去掉最右一段、直到基础语言，最后才落到默认语言；空标记、空段或非法字符返回 ErrTagInvalid。
2. 每一级只查自己登记的词条表，命中即停止，不向更低层级借键，也不合并其他层级的内容。
3. 中间层级只覆盖部分键时，缺失的键继续向下一级下探，不能跳过仍有词条的中间层级直接落到默认语言。
4. 词条值为空串或纯空白时按缺失处理，不产出译文；查询遇到这种值返回 ErrEmptyValue 并继续向下一级回退。
5. 空值词条与键根本不存在都算缺失，两者都要把命中层级记为缺失，不能记成命中了空值那一级。
6. 默认语言必须在目录生效前显式登记且唯一，未登记时目录不能生效，返回 ErrDefaultMissing；SetDefault 指向未登记标记返回 ErrTagUnregistered。
7. 可以为标记设置显式下一级，显式链与截断链合计深度受构造时的上限约束，超过上限返回 ErrDepthExceeded，不能无限下探。
8. 显式下一级出现自引用或与已有链条成环时返回 ErrCycle，目录拒绝该次设置并保持原状态。
9. 停用的语言标记不参与命中，查询时整级跳过；重新启用后按原表参与，命中层级随之更新。
10. 每个键记录实际命中的层级；所有层级都没有可用词条时返回 ErrKeyMissing，并把该键记入缺键集合，Missing 按固定顺序给出。
11. 查询结果确定：同一目录、同一标记与键的命中层级稳定，登记顺序不影响命中结果。
12. 快照保存目录、默认语言、显式链条、停用标记、命中层级与缺键集合；恢复非法快照返回 ErrInvalidSnapshot，当前目录与命中记录不变。

硬性约束：每一级词条表与命中层级必须确定，同一目录同一查询重复执行结果一致；回退深度受上限约束，超限拒绝而不是继续下探；默认语言与显式链条的变更必须整体生效，不能出现一半标记已生效一半未生效；快照必须带回目录、链条与命中层级，恢复后与中断前一致。

验收以 LocaleFallbackCatalog 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
