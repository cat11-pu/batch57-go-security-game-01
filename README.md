# batch57-go-game-render-09 / depth_compare_state_resolver

模块路径：gsb/batch57-go-game-render-09
包名：task
实现文件：depth_compare_state_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-09 导入实现）

## 题面

关卡里的角色明明站在房间中央，靠近镜头时却被身后远处的墙面挡住；贴着地板走时地面忽明忽暗，阴影预通道之后主通道的深度写入互相冲突，半透明水面还会把身后的物体整块抹掉。最近引擎换成反转深度约定，闪烁和遮挡更频繁。问题集中在深度比较状态的求解上，范围在模块 `gsb/batch57-go-game-render-09`，文件 `depth_compare_state_resolver.go`，核心类型 `DepthCompareStateResolver`，负责按通道角色给出比较方向、写掩码与清屏值，并判定通道切换是否需要重载深度附件。

需要落地的公开入口：

- func NewDepthCompareStateResolver(reversed bool) *DepthCompareStateResolver
- func (d *DepthCompareStateResolver) Resolve(role string) (DepthState, error)
- func (d *DepthCompareStateResolver) SetRole(passID, role string) error
- func (d *DepthCompareStateResolver) CompareFunc(passID string) (CompareFunc, error)
- func (d *DepthCompareStateResolver) WriteMask(passID string) (bool, error)
- func (d *DepthCompareStateResolver) ClearValue(passID string) (float64, error)
- func (d *DepthCompareStateResolver) Transition(fromRole, toRole string) (TransitionVerdict, error)
- func (d *DepthCompareStateResolver) NeedsReload(fromRole, toRole string) (bool, error)
- func (d *DepthCompareStateResolver) Validate(passID string) error
- func (d *DepthCompareStateResolver) Stats() DepthStats
- func (d *DepthCompareStateResolver) Snapshot() ([]byte, error) 与 Restore([]byte) error

行为与边界要求：

1. 通道角色只有清屏、预通道、主通道、透明、后处理五种；未知角色返回 ErrUnknownRole；每种角色的比较方向、写掩码与清屏值由约定唯一确定，不允许两处查询给出不同答案。
2. 常规约定下，预通道可写深度并按小于比较，主通道只读深度并按小于或相等比较，透明通道不写深度，后处理既不读也不写；清屏值为一。
3. 反转约定把预通道与主通道的比较方向翻转为大于，清屏值改为零；翻转只作用于大小关系，相等比较不跟着翻，需要小于或相等的位置在反转下仍是大于或相等，若照搬翻转会把恰好相等的面判反。
4. 透明通道或后处理请求写深度返回 ErrWriteForbidden，绑定不变；只读通道的任何写入尝试都必须被拒绝，而不是静默忽略。
5. 预通道与主通道同时要求写深度属于冲突组合，返回 ErrRoleConflict，不得私自择一。
6. 合法切换只有清屏到预通道、预通道到主通道、主通道到透明、透明到后处理；反向或跳跃返回 ErrInvalidTransition，当前绑定保持原样。
7. 预通道切主通道必须显式返回需要重载附件；清屏之后的第一次绘制同样必须重载，不能沿用清屏前留下的只读状态，否则新帧会读到上一帧的深度。
8. 同一通道重复设置相同角色视为幂等，不累加、不改清屏代次；重复查询同一角色得到逐字段相同的结果。
9. 未登记的通道编号在查询与校验时一律返回 ErrUnknownRole；编号登记后再改角色只影响该编号。
10. Stats 按角色统计绑定数量与冲突次数，顺序固定，不随调用先后漂移。
11. 快照保存约定、通道到角色的绑定与清屏代次；恢复后同一组查询与恢复前逐字段一致；结构不符的快照返回 ErrInvalidSnapshot 且现场不变；恢复同一快照两次结果相同。
12. 并发查询与绑定更新必须原子可见，任何时刻都读不到半更新的角色表。

硬约束：角色到状态的映射唯一；反转只翻大小关系、相等比较保持；只读通道禁止写深度；切换需要重载时必须显式返回；绑定更新与快照恢复原子；恢复幂等。

验收以 DepthCompareStateResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
