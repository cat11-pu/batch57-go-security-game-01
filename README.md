# batch57-go-game-render-11 / autotile_neighbor_mask

模块路径：gsb/batch57-go-game-render-11
包名：task
实现文件：autotile_neighbor_mask.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-11 导入实现）

## 题面

关卡组验收新地图时发现：草地和沙地在内部拼得严丝合缝，一到地图边缘就断接，四个转角永远缺一块。翻规则表才看清，越界判定先出了问题——最后一行、最后一列被当成第零行回绕，边缘反而连到了另一侧；八邻模式下单个对角邻也会单独生效，转角拼成错误变体；同一掩码命中两条同优先级规则时取到了后注册的那条；改一格之后只重算自身，周围八格留在旧变体上。请在本工程的 gsb/batch57-go-game-render-11 模块中修复邻接掩码查表与变体解析，文件名 autotile_neighbor_mask.go，类型 AutotileNeighborMask，核心对象是邻接掩码与图块规则表。

每格只有几种状态：空、地形甲、地形乙，变更后重新计算掩码。八邻或四邻模式下掩码位与方向一一对应；掩码到规则表里查变体，同一掩码命中多条规则时先比优先级再比声明顺序，唯一确定一条；越界方向按构造时选定的策略处理，空地、同层、指定地形三者选其一，不得隐式回绕。快照保存模式、越界策略、全部格子与规则表，恢复后同一布局算出的掩码与变体必须逐格一致。

地图边缘不接壤不是素材问题，而是掩码把越界当成了另一侧；转角缺块也不是缺图，而是对角位在不该生效时生效了。系统只承诺：给定同样的布局、模式、越界策略与规则表，任何一格的掩码与变体都唯一且确定。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewAutotileNeighborMask(mode, borderPolicy string) (*AutotileNeighborMask, error)
- func (m *AutotileNeighborMask) SetGround(x, y int, ground string) error
- func (m *AutotileNeighborMask) ClearCell(x, y int) error
- func (m *AutotileNeighborMask) MaskAt(x, y int) (uint32, error)
- func (m *AutotileNeighborMask) Neighbors(x, y int) []Point
- func (m *AutotileNeighborMask) AddRule(mask uint32, ground, variant string, priority int) (int, error)
- func (m *AutotileNeighborMask) RemoveRule(ruleID int) error
- func (m *AutotileNeighborMask) Resolve(x, y int) (Variant, error)
- func (m *AutotileNeighborMask) RecomputeAround(x, y int) []Point
- func (m *AutotileNeighborMask) Snapshot() ([]byte, error)
- func (m *AutotileNeighborMask) Restore(data []byte) error
- func (m *AutotileNeighborMask) Stats() MaskStats

行为与边界要求：
1. 非法模式返回 ErrInvalidMode，非法越界策略返回 ErrInvalidPolicy，构造失败不留半成品。
2. 未知地形返回 ErrUnknownGround，格子保持原状，也不触发重算。
3. 越界坐标返回 ErrOutOfBounds，不改动任何格子的掩码。
4. 越界方向按构造时选定策略处理：空地策略不置位，同层策略视为相同地形，指定地形策略按指定地形比较。
5. 最后一行与最后一列的越界按半开区间处理，只走选定策略，不得回绕到第零行或第零列。
6. 八邻模式下对角位只在两个相邻正交位都存在时才参与掩码，只有一个对角邻时不置位。
7. 四邻模式只认四个正交方向，与八邻模式共用同一套方向。
8. 同一掩码命中多条规则时先比优先级，再比声明顺序，取先注册的那条；同掩码、同地形、同优先级重复注册返回 ErrRuleConflict，不覆盖已有。
9. 规则保留加入时的声明序号，RemoveRule 之后其余规则相对顺序不变，同优先级解析结果不受影响。
10. 改一格后 RecomputeAround 返回完整九宫坐标并含自身，范围外坐标被裁掉；重算对外只在校验完成后一次性可见。
11. 快照保存模式、越界策略、全部格子与规则表；恢复后逐格结果一致，重复恢复同一份快照结果不变。

硬约束：掩码位与方向一一对应，不得私自增删方向；同一掩码按优先级再按声明顺序唯一解析，结果可重复；越界策略必须在构造时显式选择，越界不得回绕；重算范围必须覆盖九宫，结果对外整批可见；快照必须保存格子与规则表，恢复后逐格结果与未中断时一致。

验收以 AutotileNeighborMask 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
