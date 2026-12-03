# batch57-go-game-render-06 / depth_convention_plan

模块路径：gsb/batch57-go-game-render-06
包名：task
实现文件：depth_convention_plan.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-06 导入实现）

## 题面

把渲染管线切到反转深度之后，整个画面被近平面挡掉，清屏值还是按零到一的旧习惯写的，深度比较方向也没有跟着翻转；后处理通道在反转深度之后读取深度，雾效与边缘检测前后颠倒。定位时还发现同一个通道先声明了零到一、随后又声明反转，两份声明同时生效，没有任何冲突提示。待修的是本工程的 gsb/batch57-go-game-render-06 模块，实现文件 depth_convention_plan.go，类型 DepthConventionPlan，包名 task，职责是让每个渲染通道显式声明深度约定，并由约定唯一推导清屏值、比较方向与裁剪范围。

对外接口如下，签名需要自洽：

- func NewDepthConventionPlan() *DepthConventionPlan
- func (p *DepthConventionPlan) DeclarePass(passID string, convention Convention, clearValue float64) error
- func (p *DepthConventionPlan) SetConvention(passID string, convention Convention) error
- func (p *DepthConventionPlan) ClearValue(passID string) (float64, error)
- func (p *DepthConventionPlan) CompareFunc(passID string) (CompareMode, error)
- func (p *DepthConventionPlan) RemapDepth(from, to Convention, value float64) (float64, error)
- func (p *DepthConventionPlan) RemapBuffer(from, to Convention, values []float64) ([]float64, error)
- func (p *DepthConventionPlan) Validate(passID string) error
- func (p *DepthConventionPlan) Conflicts() []Conflict
- func (p *DepthConventionPlan) Snapshot() ([]byte, error)
- func (p *DepthConventionPlan) Restore(data []byte) error
- func (p *DepthConventionPlan) Stats() DepthStats

行为与边界：

1. 约定只接受零到一、负一到一与反转三种；未知通道返回 ErrUnknownPass，未知约定返回 ErrInvalidConvention。
2. 清屏值由约定和远平面唯一决定：零到一与负一到一取远值，反转取零；调用方传入不一致的清屏值返回 ErrClearValueMismatch，声明整条不落地。
3. 比较方向随约定翻转：零到一与负一到一用小于等于，反转为大于等于；比较方向查询与所声明的约定一致。
4. 清屏值不是可以随手传的常量，反转通道传零以外的值同样拒绝，负一到一传零也拒绝，只有与约定推导值一致才被接受。
5. 同一通道重复声明相同约定与清屏值视为幂等，不产生冲突；重复声明不同约定返回 ErrConventionConflict，原声明保持不变。
6. 修改通道约定只能走显式设置入口，设置之后清屏值与比较方向一起重算并记录来源，不允许只改其中一项。
7. 同一帧内跨约定采样必须先重映射：重映射把源约定的深度按比例映射到目标约定的同一位置，端点误差不超过一个量化级。
8. 后处理读到的是经过视口映射的窗口深度，重映射前要先把窗口深度还原成规范深度，再换到目标约定，不能直接把窗口值当作规范值使用。
9. 缓冲区重映射逐元素进行，任一元素落在约定范围之外返回 ErrRemapRange，整批不改写；空缓冲区返回空结果而不是错误。
10. 校验入口检查每个通道的约定、清屏值与比较方向是否自洽；冲突列表按通道号升序给出，未声明的通道不进入列表。
11. 快照保存每个通道的约定、清屏值与来源；恢复坏数据返回 ErrInvalidSnapshot 且现有状态不变，恢复后的清屏值与比较方向与导出前一致。

不可让步：同一帧内跨约定读取必须显式重映射，不能把一种约定的深度直接喂给另一种约定的比较方向；清屏值与比较方向只能由约定推导，通道声明冲突时整条声明拒绝；快照与恢复要保留每个通道的约定和清屏值，恢复后逐通道校验必须通过。

验收以 DepthConventionPlan 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
