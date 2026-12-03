# batch57-go-safety-auth-10 / bridge_pass_registry

模块路径：gsb/batch57-go-safety-auth-10
包名：task
实现文件：bridge_pass_registry.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-10 导入实现）

## 题面

轮换窗口里出现了越权放行：给凭据甲签发的桥接通行凭据，被拿去放行了凭据乙名下的旧代请求；同一用户名下另一条凭据也照样能用；同一枚通行凭据被核销了两次仍然返回成功；凭据已经吊销，手里的通行凭据还能继续放行。身份校验只核对了代际，没有核对通行凭据的归属。请在本工程的 gsb/batch57-go-safety-auth-10 模块中修复桥接通行凭据的归属校验，文件名 bridge_pass_registry.go，类型 BridgePassRegistry，核心对象是轮换水位与桥接通行凭据归属。

凭据从旧代走到新代，也可能被吊销；通行凭据从已签发进入核销中，最终落到已核销或已失效；授权时先匹配通行凭据，再核对它与请求方是否同源。归属、代际与吊销状态三件事只要有一项不符，就必须拒绝放行。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewBridgePassRegistry(bridgeTicks int64) *BridgePassRegistry
- func (r *BridgePassRegistry) Register(credentialID, user string, tick int64) error
- func (r *BridgePassRegistry) Rotate(credentialID, requestID string, tick int64) (Generation, error)
- func (r *BridgePassRegistry) IssuePass(credentialID string, requestStart, tick int64) (BridgePass, error)
- func (r *BridgePassRegistry) Authorize(credentialID string, generation Generation, passID string, requestStart, tick int64) error
- func (r *BridgePassRegistry) Revoke(credentialID string, tick int64) error
- func (r *BridgePassRegistry) PassOf(passID string) (BridgePass, error)
- func (r *BridgePassRegistry) Expire(tick int64) int
- func (r *BridgePassRegistry) Snapshot() ([]byte, error)
- func (r *BridgePassRegistry) Restore(data []byte) error
- func (r *BridgePassRegistry) Stats() PassStats

行为与边界要求：
1. 凭据编号唯一；同一凭据重复登记同一用户按幂等处理，返回成功且原有轮换状态不变。
2. 对未登记凭据发起轮换或签发通行凭据返回 ErrCredentialNotFound；轮换结果给出递增的代。
3. 轮换窗口取构造参数给出的宽度：窗口内旧代仍可签发通行凭据，窗口外旧代签发返回 ErrGenerationStale。
4. 签发通行凭据时绑定凭据、用户、旧代与请求起始时刻，调用方拿到的只是一枚凭据标识，归属信息由登记处保存。
5. 授权要求通行凭据属于请求所用的凭据与用户；凭据甲名下的通行凭据放行凭据乙的请求返回 ErrPassOwnerMismatch。
6. 同一用户名下的两条凭据之间同样不能互用通行凭据，归属按凭据判定，不按用户判定。
7. 通行凭据只能核销一次；第二次授权返回 ErrPassConsumed，且第一次放行的结果不受影响。
8. 代际不符返回 ErrGenerationStale：通行凭据记录的是旧代，而请求已经要求新代时不得放行。
9. 吊销立即生效：吊销之后授权返回 ErrCredentialRevoked，即使通行凭据尚未核销、也未到期。
10. 凭据吊销之后才送达的通行凭据，必须返回吊销错误，而不是通行凭据不存在或已核销之类的错误。
11. 过期清理按逻辑 tick 扫描；被清理的通行凭据再被使用按不存在处理，返回 ErrPassNotFound。
12. 快照保存凭据、用户、代、通行凭据归属与核销状态；恢复时交叉校验，损坏或互相矛盾返回 ErrInvalidSnapshot，现场不变。

硬约束：通行凭据绑定凭据与用户，跨凭据或跨用户一律拒绝；同一通行凭据只核销一次；归属或代际不符即拒绝；吊销立即失效其名下所有通行凭据；快照恢复前后归属与核销状态连续。

验收以 BridgePassRegistry 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
