# batch57-go-game-render-13 / tile_rule_conflict_resolver

模块路径：gsb/batch57-go-game-render-13
包名：task
实现文件：tile_rule_conflict_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-13 导入实现）

## 题面

关卡里的转角图块每一帧都在两个变体之间闪，玩家截图对比发现同一块地形上一帧是外角、下一帧变成内角；美术排查说两套地形规则同时命中，谁生效取决于加载顺序；停用其中一条规则后画面没有任何变化，删掉规则后缓存还在返回已经删掉的变体。代码在模块 `gsb/batch57-go-game-render-13` 的文件 `tile_rule_conflict_resolver.go`，包名 `task`，核心类型 `TileRuleConflictResolver`，负责按优先级、特化程度与声明顺序唯一裁决图块规则，并给出可查的命中链。

对外入口（与实现文件保持一致）：

NewTileRuleConflictResolver(defaultVariant string) *TileRuleConflictResolver
AddRule(id, mask, terrain, variant string, priority, specificity int) error
DisableRule(id string) error
EnableRule(id string) error
RemoveRule(id string) error
Resolve(mask, terrain string) (string, error)
Explain(mask, terrain string) ([]string, error)
Candidates(mask, terrain string) ([]string, error)
Invalidate(terrain string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() ResolverStats

需要维持的行为与边界：

1. 规则标识唯一，重复登记返回 ErrDuplicateRule；掩码、地形、变体任一为空整笔拒绝；已停用的规则仍占用标识，不能用同一标识重新登记；优先级与特化程度按整数比较，允许取负值。
2. 裁决排序键固定且完整：优先级高者优先；优先级相同比较特化程度，高者优先；两者都相同比较声明顺序，先声明者优先，三者构成全序。
3. 两条规则优先级与特化都相同时按声明顺序裁决，而不是按规则标识的字典序，重复查询给出同一个胜者。
4. 同一掩码与地形命中多条规则时结果唯一，相同输入重复查询给出相同的变体与相同的命中链，不受内部存储顺序与哈希分布影响。
5. 无规则命中时回退到默认变体；默认变体在构造时确定，运行期不可改；默认变体为空时返回 ErrDefaultMissing，不得用空串冒充结果。
6. 停用的规则立即不参与匹配：停用唯一命中的规则后查询返回默认变体；对未登记标识停用或启用返回 ErrUnknownRule；重新启用后按原声明顺序重新参与裁决，位置不因停用而改变。
7. 增加或删除规则只让相关地形的缓存结果失效，其它地形的缓存不受影响；删除规则后，之前缓存的命中链必须一并失效，不能继续返回已删除规则的变体。
8. Explain 返回按排序键排好的完整候选链，被压住的规则也出现在链里且顺序与裁决顺序一致，Resolve 取链首；Candidates 只返回参与匹配的规则标识；地形未登记返回 ErrUnknownTerrain；候选链为空时 Explain 返回 ErrNoMatch，此时 Resolve 仍按默认变体回退。
9. 删除后重新登记同一标识，需要重新提供全部字段，并按新的声明顺序参与比较，旧位置不保留；删除不存在的规则返回 ErrUnknownRule，不改动任何缓存版本。
10. 快照保存规则表、声明顺序、启用状态、默认变体与缓存版本，恢复后 Resolve 与 Explain 一致，非法快照返回 ErrInvalidSnapshot 且原状态不变。
11. Stats 给出查询次数、命中次数、回退次数与缓存失效次数，计数只增不减，恢复后继续累加，重复查询只累加查询次数。

硬性约束：规则表的增删停用与缓存失效必须原子生效，查询不能看到半更新的规则表；排序键必须完整确定，同一输入的命中链与变体不随内部顺序变化；停用与删除立即生效；规则表、声明顺序与缓存版本必须随快照完整往返。

验收以 TileRuleConflictResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
