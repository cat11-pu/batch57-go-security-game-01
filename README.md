# batch57-go-game-render-08 / depth_range_viewport_guard

模块路径：gsb/batch57-go-game-render-08
包名：task
实现文件：depth_range_viewport_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-08 导入实现）

## 题面

多个视口共用一张深度附件后，远处物体开始互相穿透：靠近相机的一段被压进零点九到一这个很窄的窗口深度区间，前后表面交替胜出，画面出现闪烁的条纹；有的视口把下界写得比上界还大也被接受，反转约定下近处反而映射到更远的位置。渲染组希望深度区间在写入前就被拦住，请在本工程的 gsb/batch57-go-game-render-08 模块中修复视口深度范围校验，文件名 depth_range_viewport_guard.go，类型 DepthRangeViewportGuard，核心对象是视口深度范围与窗口深度映射。

校验器为每个视口保存最小与最大窗口深度，按通道约定把裁剪空间深度映射到窗口深度；视口在未配置、已配置、活动与禁用之间流转，范围只有合法与非法两种结果。共享同一深度附件的视口各自声明写区间，重叠声明不允许同时生效。调用方希望映射是确定性的：同一个视口、同一个裁剪空间深度，任何时候算出的窗口深度都相同。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewDepthRangeViewportGuard(convention DepthConvention) *DepthRangeViewportGuard
- func (g *DepthRangeViewportGuard) AddViewport(id string, minDepth, maxDepth float64) error
- func (g *DepthRangeViewportGuard) UpdateViewport(id string, minDepth, maxDepth float64) error
- func (g *DepthRangeViewportGuard) RemoveViewport(id string) error
- func (g *DepthRangeViewportGuard) MapDepth(viewportID string, ndcDepth float64) (float64, error)
- func (g *DepthRangeViewportGuard) WindowRange(viewportID string) (float64, float64, error)
- func (g *DepthRangeViewportGuard) Overlaps(a, b string) (bool, error)
- func (g *DepthRangeViewportGuard) Validate(viewportID string) error
- func (g *DepthRangeViewportGuard) ClearDepth(viewportID string) error
- func (g *DepthRangeViewportGuard) Snapshot() ([]byte, error)
- func (g *DepthRangeViewportGuard) Restore(data []byte) error
- func (g *DepthRangeViewportGuard) Stats() ViewportStats

行为与边界要求：
1. 未登记的视口返回 ErrUnknownViewport，重复添加同一标识返回 ErrDuplicateViewport，原区间保持不变。
2. 最小深度必须严格小于最大深度，否则返回 ErrInvalidRange；两个端点还必须落在约定值域 0 到 1 内，越界返回 ErrRangeOutOfDomain。
3. 最小等于最大是合法退化，全部深度写入同一个窗口深度，不得按非法范围拒绝；退化视口仍占用一个点区间。
4. 标准约定下裁剪空间近端映射到最小值、远端映射到最大值；反转约定下方向翻转，近端得到最大值、远端得到最小值。
5. 反转约定下声明零点九到一的范围同样合法，翻转后近端得到一、远端得到零点九，不得先把端点对调再按非法拒绝。
6. 窗口深度区间只决定写入的深度值，裁剪空间里的裁剪判断仍按原始深度是否落在约定范围内进行，不随窗口区间缩放或平移。
7. 两个视口共享同一深度附件且写区间重叠时返回 ErrViewportOverlap，两个视口都不进入写入，已生效的旧区间不受影响。
8. 映射输入落在裁剪约定范围之外返回 ErrDepthOutOfDomain；端点值按端点规则处理，不因舍入误差被拒绝。
9. 清除视口深度后该视口不再占用写区间，重叠判定与统计同步更新；重复清除是幂等的，不报错也不重复计数。
10. 并发添加、更新、移除与映射，要么看到更新前的完整区间，要么看到更新后的完整区间；共享附件的占用判定在并发下不出现两个视口同时通过。
11. 快照保存约定、全部视口区间与附件占用；恢复校验区间合法且占用一致，坏数据返回 ErrInvalidSnapshot 且现场不变；恢复后同一裁剪深度的映射结果与导出前逐点相同。

验收以 DepthRangeViewportGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
