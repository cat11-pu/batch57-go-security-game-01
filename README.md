# batch57-go-game-render-14 / tile_layer_composer

模块路径：gsb/batch57-go-game-render-14
包名：task
实现文件：tile_layer_composer.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-14 导入实现）

## 题面

地图编辑器的美术同事发现，地表层和装饰层各自拼接之后，装饰层的边缘被地表盖住了；另一处装饰本应压在地表上，却在某一个格子上透出了底下的草地。回看合成结果，透明格子被当成了不透明，邻接掩码在查询时把相邻图层也算了进去，层序调整之后重叠区域没有重新合成。请在本工程的 gsb/batch57-go-game-render-14 模块中修复图层合成，文件名 tile_layer_composer.go，类型 TileLayerComposer，核心对象是图层合成与层序可见性。

每一层独立维护自己的邻接掩码，查询时可以指定只看某一层。合成按层序从下往上取舍：上层格子不透明就压住下层，上层格子透明就让下层透出来。格子内容变化只影响所在层与相邻八格的掩码，不需要整图重算；调整层序只重算相邻两层重叠的矩形。

美术同事需要问清楚：某个坐标最终显示哪一层的图块、某一层在某坐标是否有图块、某个矩形导出的图块表是否与画面一致。三者必须同源，不能各算各的。导出结果还要能被逐格核对，边界差一格都会在拼接处露出缝。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewTileLayerComposer(layerCount int) (*TileLayerComposer, error)
- func (c *TileLayerComposer) SetCell(layer, x, y, variant int, opaque bool) error
- func (c *TileLayerComposer) ClearCell(layer, x, y int) error
- func (c *TileLayerComposer) LayerMask(layer, x, y int) (uint8, error)
- func (c *TileLayerComposer) ComposeAt(x, y int) (ComposedTile, error)
- func (c *TileLayerComposer) ComposeRect(x0, y0, x1, y1 int) ([][]ComposedTile, error)
- func (c *TileLayerComposer) MoveLayer(from, to int) error
- func (c *TileLayerComposer) RecomputeRect(x0, y0, x1, y1 int) (int, error)
- func (c *TileLayerComposer) Visible(layer, x, y int) bool
- func (c *TileLayerComposer) Snapshot() ([]byte, error)
- func (c *TileLayerComposer) Restore(data []byte) error
- func (c *TileLayerComposer) Stats() ComposerStats

行为与边界要求：
1. 层号越界返回 ErrLayerOutOfRange；坐标为负或超出地图范围返回 ErrOutOfBounds，两者都不改动任何层。
2. 图块编号为负或超出允许范围返回 ErrInvalidCell，原有格子保持原样。
3. 合成从最底层开始逐层向上，某一层格子不透明就取该层图块并停止；透明格子跳过，继续看下一层。
4. 上层格子被标记为不透明时，即使图块本身带透明像素也按不透明处理，不再透出下层，这一条最容易被误解。
5. 邻接掩码只统计同一层的相邻八格，跨层的格子不参与；查询时可以按层过滤，各层掩码互不影响。
6. 矩形导出使用半开区间，右边界与下边界不含在内；右边界恰好等于地图宽度时不越界，最后一列包含在结果里。
7. 层序调整只重算相邻两层重叠的矩形，重算格数等于重叠面积，多算的格子会被统计出来。
8. 起止层相同返回 ErrLayerOrderConflict；层号越界同样返回该错误，层序保持不变。
9. 所有层都为空或都透明的坐标返回空图块，不返回错误。
10. 同一坐标的合成结果只由层序与不透明位决定，重复查询得到完全相同的图块与层号，换一台机器也一样。
11. 格子写入与掩码更新在同一步内原子完成，读不到掩码已更新而格子尚未写入的中间状态。
12. 快照保存层序、每层每个格子的图块与不透明位；恢复后合成结果与快照前逐格一致，快照损坏返回 ErrInvalidSnapshot。

硬约束：层序唯一决定合成先后，透明格绝不遮挡下层；邻接查询严格按层过滤；矩形导出一律按半开区间；重复合成必须给出逐格相同的结果，统计的重算格数与面积对得上。

验收以 TileLayerComposer 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
