# batch57-go-safety-auth-06 / rotation_watermark_gate

模块路径：gsb/batch57-go-safety-auth-06
包名：task
实现文件：rotation_watermark_gate.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-06 导入实现）

## 题面

运维在凭据轮换后的第二天收到异常告警：一批在轮换前发出的请求仍拿着上一代凭据通过校验，轮换之后新发起的请求也有不少继续使用旧代被放行，宽限窗口看起来永远不会关闭。审计记录显示，轮换明明已经提交，旧代却像没有上限一样被反复使用，同一个轮换请求号被重复提交时代号还继续递增。值班同学先后调整过两次宽限参数，现象毫无变化，最后只能把桥接整体关掉。待修的是本工程的 gsb/batch57-go-safety-auth-06 模块，实现文件 rotation_watermark_gate.go，类型 RotationWatermarkGate，包名 task，职责是按代号推进凭据轮换，并只为轮换前已经发起的请求保留可桥接的宽限。

对外接口如下，签名需要自洽：

- func NewRotationWatermarkGate(bridgeTicks int64, maxBridge int) *RotationWatermarkGate
- func (g *RotationWatermarkGate) Register(credentialID, user string, tick int64) (Generation, error)
- func (g *RotationWatermarkGate) Rotate(credentialID, requestID string, tick int64) (Generation, error)
- func (g *RotationWatermarkGate) Authorize(credentialID string, generation Generation, requestStart, tick int64) error
- func (g *RotationWatermarkGate) BridgeUsed(credentialID string) (int, error)
- func (g *RotationWatermarkGate) Revoke(credentialID string, tick int64) error
- func (g *RotationWatermarkGate) Expire(tick int64) int
- func (g *RotationWatermarkGate) GenerationOf(credentialID string) (Generation, error)
- func (g *RotationWatermarkGate) Snapshot() ([]byte, error)
- func (g *RotationWatermarkGate) Restore(data []byte) error
- func (g *RotationWatermarkGate) Stats() RotationStats

行为与边界：

1. 注册新凭据从第一代开始；重复注册同一凭据号返回 ErrRotationConflict，且不覆盖已有代号。
2. 轮换按请求号提交，同一个请求号重复提交返回同一代号且不再递增；请求号为空返回 ErrRotationConflict。
3. 轮换只对已注册凭据生效，未知凭据返回 ErrCredentialNotFound，代号与水位都不变化。
4. 轮换提交后新发起的请求必须携带新代，仍携带旧代一律返回 ErrGenerationStale。
5. 宽限按会话独立计算，桥接次数也按会话分别累计；某个会话用满 maxBridge 后，该会话其余的旧代请求返回 ErrBridgeExhausted。
6. 宽限截止之后，开始时刻不早于轮换时刻的旧代请求返回 ErrBridgeClosed；桥接次数查询给出该会话已经用掉的次数。
7. 请求在轮换之前已经开始、到达时刻却晚于宽限截止时，只要该会话还有桥接余量，仍然允许桥接一次，不能因为到达晚就整类拒绝。
8. 轮换与绝对到期落在同一时刻时按到期优先：凭据直接进入到期状态，轮换请求返回 ErrCredentialExpired，代号不再递增。
9. 绝对到期后任何代号的请求都返回 ErrCredentialExpired；吊销之后同样不再接受请求，但已完成的轮换记录保留。
10. 快照保存每条凭据的代际、轮换时刻、各会话宽限截止与桥接计数；恢复遇到坏数据返回 ErrInvalidSnapshot，现有状态保持不变。
11. 统计给出凭据数、各代请求数与桥接总数；并发轮换同一凭据时只有一个请求号生效，其余按幂等返回同一代号。

不可让步：轮换提交、判定与桥接计数必须在同一把闸门下原子完成，并发请求不能看到只推进了一半的代际；同一请求号重复提交结果一致，代号不得二次上涨；宽限按会话隔离，不能用一个全局计数代替；快照与恢复要保留代际、轮换时刻和每个会话的截止，恢复后的判定结果与导出前一致。

验收以 RotationWatermarkGate 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
