# batch57-go-safety-auth-07 / rotation_idempotency_barrier

模块路径：gsb/batch57-go-safety-auth-07
包名：task
实现文件：rotation_idempotency_barrier.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-07 导入实现）

## 题面

凭证轮换在高峰期出了故障：同一条服务凭证被两个流程同时轮换，两边都拿到了已推进的结果，事后却只留下一条新代，另一条被写进了分支代际，导致部分节点用分支代际签名被拒，还有节点拿旧代继续通过。更隐蔽的是，同一请求在推进后被重放，返回的代际和第一次不同；凭证吊销之后，轮换入口仍然能把状态改回活跃。请在本工程的 gsb/batch57-go-safety-auth-07 模块中修复轮换的代际推进与请求去重，文件名 rotation_idempotency_barrier.go，类型 RotationIdempotencyBarrier，核心对象是轮换水位 RotationWatermark 与轮换请求号 RotationRequestID。

同一凭证的轮换用请求号去重：首个提交者推进代际并返回新代，后到者请求号相同则返回同一结果，请求号不同返回冲突且不推进；代际推进与请求号登记在同一原子步骤；分支代际永不被承认；快照保存请求号与代际映射；吊销后轮换返回终结错误。

对外接口至少包含：
- func NewRotationIdempotencyBarrier(bridgeTicks int) *RotationIdempotencyBarrier
- func (b *RotationIdempotencyBarrier) Register(credentialID, user string, tick int64) error
- func (b *RotationIdempotencyBarrier) Rotate(credentialID, requestID string, tick int64) (Generation, error)
- func (b *RotationIdempotencyBarrier) Authorize(credentialID string, generation Generation, requestStart, tick int64) error
- func (b *RotationIdempotencyBarrier) Revoke(credentialID string, tick int64) error
- func (b *RotationIdempotencyBarrier) GenerationOf(credentialID string) (Generation, bool)
- func (b *RotationIdempotencyBarrier) Attempts(credentialID string) ([]Attempt, error)
- func (b *RotationIdempotencyBarrier) Expire(tick int64) int
- func (b *RotationIdempotencyBarrier) Snapshot() ([]byte, error)
- func (b *RotationIdempotencyBarrier) Restore(data []byte) error
- func (b *RotationIdempotencyBarrier) Stats() BarrierStats

行为与边界：
1. Register 要求凭证标识非空，否则 ErrCredentialNotFound；重复登记以最后一次用户为准，不推进代际。
2. Rotate 要求请求号非空；未知凭证返回 ErrCredentialNotFound，空请求号拒绝且不改动代际。
3. 同一请求号首次到达时推进代际并登记映射，两步在同一原子步骤完成，并发读看不到只推进未登记的中间态。
4. 请求号相同且凭证与代际未变时重放，返回与首次完全相同的代际，不再次推进，也不新增分支记录；同一请求号被另一个凭证使用时返回 ErrRequestReplayed。
5. 两个不同请求号并发到达时只有一个能推进：胜者返回新代，败者返回 ErrRotationConflict，代际只前进一级，败者的请求号不得留下推进痕迹。
6. 冲突请求不得改写代际，也不得把冲突结果记成幂等成功；冲突之后查询代际仍是胜者推进的那一代。
7. 分支代际永不成立：任何入口都不接受未由唯一胜者产生的代际；冲突方换请求号再次提交属于新的轮换请求，只能基于当前最新代际重新判定，不能把上一次失败的结果当作已推进。
8. 吊销后的轮换返回 ErrCredentialRevoked，任何请求号都不例外；重复吊销幂等成功且不刷新吊销时间。
9. 吊销后 Authorize 一律返回 ErrCredentialRevoked；未吊销时旧代授权按 ErrGenerationStale 处理，已签发也不能继续使用。
10. Authorize 校验代际必须等于当前代际，落后或超前返回 ErrGenerationStale；请求开始时间早于当前轮换水位且代际已过期的请求按失效处理。
11. Attempts 按接收顺序返回每次轮换的请求号、请求者、时刻与结果，结果只有已提交、冲突、幂等返回三种；未知凭证返回 ErrCredentialNotFound。
12. 快照保存凭证、当前代际、请求号到代际的映射、吊销标记与轮换记录；重启恢复后代际与映射逐条一致，已吊销凭证保持吊销；坏快照返回 ErrInvalidSnapshot 且不改动现场；统计按已提交、冲突、幂等返回与已吊销计数。

硬约束有三类：代际推进与请求号登记原子，任何查询都看不到半步结果；不同请求号并发只允许一个推进，同请求号重放返回首次结果，整体幂等；吊销是终结状态，恢复不得撤销吊销。第 5、6、7、12 条不得用分支代际或回退代际来回避。

验收以 RotationIdempotencyBarrier 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
