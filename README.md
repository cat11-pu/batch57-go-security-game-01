# batch57-go-game-render-18 / render_target_view_compat

模块路径：gsb/batch57-go-game-render-18
包名：task
实现文件：render_target_view_compat.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-18 导入实现）

## 题面

渲染组这周被一张全黑的截图卡住：同一张目标先被当作颜色视图写入，又被当作深度视图采样，采样结果整块全黑，帧率却完全正常；把两个视图拆开重绑后画面恢复。另一种情况是同一资源挂了两个写视图，后一个把前一个的写入直接覆盖，问题只在特定关卡出现。请在本工程的 gsb/batch57-go-game-render-18 模块中修复目标视图的兼容校验，文件名 render_target_view_compat.go，类型 RenderTargetViewCompat，核心对象是目标视图兼容与格式族。

资源带着基础格式和用途掩码创建；视图声明自己的目标格式与用途。创建视图时要校验三件事：视图格式与基础格式是否属于同一兼容族；用途位在当前资源的掩码里是否被允许；深度与模板的分量声明是否与资源一致。同一资源可以挂多个只读视图，但同一时刻只允许一个写视图。绑定冲突要返回错误，并指出与之冲突的那个视图。

美术在编辑器里反复改绑定，管线又会在不同关卡之间切换。任何时刻都要能回答：某个视图是否兼容、这个资源上有哪些视图、当前哪一个在写。答案不一致，画面就会全黑，或者后一个写入把前一个覆盖掉。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewRenderTargetViewCompat() *RenderTargetViewCompat
- func (r *RenderTargetViewCompat) CreateResource(id, baseFormat string, usageMask uint32) error
- func (r *RenderTargetViewCompat) CreateView(viewID, resourceID, format string, usage uint32) error
- func (r *RenderTargetViewCompat) Bind(viewID string, slot int) error
- func (r *RenderTargetViewCompat) Unbind(viewID string) error
- func (r *RenderTargetViewCompat) Validate(viewID string) error
- func (r *RenderTargetViewCompat) Conflicts(resourceID string) []string
- func (r *RenderTargetViewCompat) Views(resourceID string) []string
- func (r *RenderTargetViewCompat) ReadOnlyViews(resourceID string) []string
- func (r *RenderTargetViewCompat) Stats() ViewStats
- func (r *RenderTargetViewCompat) Snapshot() ([]byte, error)
- func (r *RenderTargetViewCompat) Restore(data []byte) error

行为与边界要求：
1. 未登记的资源或视图返回 ErrUnknownResource 或 ErrUnknownView，已有绑定不受影响。
2. 视图格式与资源基础格式不属于同一兼容族时返回 ErrFormatFamilyMismatch，资源与已有视图都不变。
3. 视图声明的用途位未被资源掩码允许时返回 ErrUsageNotAllowed。
4. 带深度或模板用途的视图，其分量声明必须与资源一致，否则返回 ErrAspectMismatch；颜色资源上创建深度视图按族不符拒绝。
5. 同一资源同一时刻只允许一个写视图，第二个写视图绑定返回 ErrWriteConflict，Conflicts 给出先绑定的那个视图。
6. 只读视图可以有多个同时存在，彼此不冲突，Conflicts 为空。
7. sRGB 与线性视图共享同一块存储并做自动转换，一个在写时另一个不能同时读，必须按写冲突拒绝。
8. 深度的只读视图可以与写视图并存，判断冲突时只看写与读的配对，模板分量单独匹配。
9. 解绑不存在的绑定返回成功但不改变任何状态；解绑后该视图不再参与冲突计算。
10. 同一视图重复绑定到同一槽位视为重复提交，不产生第二条绑定记录。
11. 同一资源上并发绑定两个写视图只能有一个成功，另一个必须拿到 ErrWriteConflict。
12. 快照保存资源格式、用途掩码、视图声明与绑定关系；恢复后冲突判定与未中断时一致；非法快照恢复返回 ErrInvalidSnapshot，绑定关系不变。

硬约束：视图格式必须属于基础格式的兼容族；用途位必须允许；同一资源写视图互斥；只读视图之间共享读；并发绑定只允许一个写生效。

验收以 RenderTargetViewCompat 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
