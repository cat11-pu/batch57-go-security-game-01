# batch57-go-game-render-07 / reverse_z_depth_remap

模块路径：gsb/batch57-go-game-render-07
包名：task
实现文件：reverse_z_depth_remap.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-07 导入实现）

## 题面

渲染管线的后处理按反转深度计算雾效，近处发白远处发黑，景深也整个反了；把端点值送进去，回来偏了一个量化级，画面边缘出现一圈错位；有的像素深度是非数值，输出被原样带进下一级，整片出现亮点；同一份缓冲连送两遍，第一遍的输出把输入改了，第二遍结果又不一样；排查时把同一个值正反各转一次，误差越积越大，位深换成二十四位后格点又对不上。范围在模块 `gsb/batch57-go-game-render-07` 的文件 `reverse_z_depth_remap.go`，包名 `task`，核心类型 `ReverseZDepthRemap`，负责双向深度重映射、值域转换、按位深量化与批量处理。

需要落地的公开入口：

NewReverseZDepthRemap(bits int) (*ReverseZDepthRemap, error)
ToReversed(value float64) (float64, error)
FromReversed(value float64) (float64, error)
ZeroOneToMinusOne(value float64) (float64, error)
MinusOneToZeroOne(value float64) (float64, error)
Remap(value float64, from, to Convention) (float64, error)
RemapBuffer(values []float64, from, to Convention) ([]float64, error)
Quantize(value float64) float64
EndpointCheck() (bool, error)
Stats() RemapStats
Snapshot() ([]byte, error) 与 Restore([]byte) error

行为与边界：

1. 位深只接受十六、二十四、三十二，其它值报非法位深，构造失败；位深在构造后固定，不能中途更换，量化格点为二的位深次方减一，构造时一次算定。
2. 四个端点必须精确映射：ToReversed(0) 返回一，FromReversed(1) 返回零，ToReversed(1) 与 FromReversed(0) 都返回零，误差为零，端点检查逐项列出偏差。
3. 二十四位深度存放在三十二位字里时低八位清零后再量化，否则格点判断会偏一格；高八位非零视为脏数据，返回 ErrDirtyWord 并拒绝该值，低八位非零只清零、不改高位。
4. 反转与普通互转按一减原值计算；先反转再普通两次后与原值差不超过一个量化级，反向顺序也一样。
5. 零到一与负一到一互转要保住端点，中间值按线性缩放，端点之外的值先钳位再换算。
6. 非数值输入不能原样传播，固定输出远平面，反转约定下为一、普通约定下为零，并在统计里单独计数；正无穷与负无穷同样输出远平面，但三者各自计数，非数值计数与正常处理计数分开。
7. 越界值按钳位处理，小于零记零，大于一记一，负一到一的值域同样钳位，不扩散也不取模。
8. 量化取最接近的格点，正好落在两格中间时向上取，负零归零，结果不得超出零到一。
9. 批量重映射不改输入切片，返回与输入等长、同序的新切片，返回结果与输入不共享底层数据；空输入报缓冲为空。
10. 批量中单个非数值元素只影响自身输出与计数，不中断其余元素；出现非法约定或脏数据时整批拒绝，不部分写回输入，也不修改输入切片。
11. 约定只接受反转与普通两种，未知约定报非法约定，不改任何输出；同一批里约定必须一致。
12. 快照保住位深、各类计数与最近一次错误；快照里的位深必须与构造时一致，否则返回 ErrSnapshotBitDepth 并按非法快照处理；恢复后继续重映射结果一致，重复恢复幂等。

硬约束：四个端点精确映射且误差为零；非数值、正无穷、负无穷固定输出远平面但分开计数；批量处理不修改输入，同一输入重复处理结果确定；正反两次误差不超过一个量化级；方向切换与批量映射原子生效；快照恢复保留位深与计数，跨位深恢复拒绝。

验收以 ReverseZDepthRemap 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
