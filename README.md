# batch57-go-safety-auth-17 / oauth_exchange_origin_owner

模块路径：gsb/batch57-go-safety-auth-17
包名：task
实现文件：oauth_exchange_origin_owner.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-17 导入实现）

## 题面

一次联调事故里，兑换请求被送到了另一家提供方的令牌端点，那个端点只按路径判断请求归属，居然完成了兑换，取回了不属于自己的授权；同一主机前缀、不同域名的来源也被当成同源放过；提供方轮换来源之后，早已发起的授权请求自己改用了新来源；旧来源在重叠时段结束后仍然可用，重叠结束当刻到达的请求也照样通过。代码集中在模块 gsb/batch57-go-safety-auth-17 的文件 oauth_exchange_origin_owner.go，包名 task，类型 OAuthExchangeOriginOwner，职责是按提供方登记令牌端点的归属来源，在发起时锁定来源快照，并在兑换时做精确比对。

对外入口（与实现文件保持一致）：

NewOAuthExchangeOriginOwner(overlapTicks int64) *OAuthExchangeOriginOwner
RegisterOrigin(providerID, origin string, notAfter int64) error
RotateOrigin(providerID, oldOrigin, newOrigin string, overlapUntil int64) error
Begin(providerID string, tick int64) (Exchange, error)
Redeem(providerID, origin, code string, tick int64) (Grant, error)
Expire(tick int64) int
DisableProvider(providerID string) error
GetOrigin(providerID string) (OriginView, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() OwnerStats

需要维持的行为与边界：

1. 来源解析只取协议、主机与端口三段：协议与主机统一小写，缺省端口按协议补全，路径与查询串不参与归属比较；解析失败的来源一律按不归属处理，返回 ErrOriginNotOwned。
2. RegisterOrigin 要求提供方与来源都合法；同一提供方重复登记完全相同的来源返回 ErrOriginAmbiguous，不重复登记；登记后来源生效，tick 超过 notAfter 后来源停用。
3. 来源轮换要求旧来源与当前生效来源精确一致，不一致返回 ErrOriginNotOwned；轮换后新来源立即生效，旧来源只在 overlapUntil 之前继续可用，重叠期内两者都接受。
4. 重叠时段的结束当刻，旧来源立即不可用，结束之后再拿旧来源兑换返回 ErrOriginExpired；只看逻辑 tick，不看请求到达的先后。
5. Begin 在发起时锁定该提供方当前生效来源的快照；来源轮换后，已发起的请求仍按发起时的快照兑换，成功与否不受新来源影响。
6. Redeem 的来源必须命中该提供方当前可用来源，或命中本次发起锁定的来源快照；只按路径判断、只按主机前缀判断的一律拒绝，主机前缀相同但域名不同的来源返回 ErrOriginNotOwned。
7. 拿别家提供方的来源来兑换返回 ErrOriginNotOwned，且被冒充一方的授权码状态不发生任何变化；未登记提供方返回 ErrProviderUnknown。
8. 授权码只有兑换成功时才转为已消费；未知授权码返回 ErrStateUnknown，已消费的授权码再次兑换返回 ErrExchangeDenied，来源不匹配、过期、停用都不得消耗授权码。
9. 提供方停用后其所有兑换返回 ErrProviderDisabled，已发起的请求也不能再兑换；重复停用幂等。
10. Expire 按逻辑 tick 扫描登记来源与发起快照，返回本次受影响的提供方数量；过期只影响来源的可用性，不改变任何授权码状态。
11. 快照保存每个提供方的当前来源、重叠来源与结束 tick、停用标记、发起快照与授权码状态；恢复非法快照返回 ErrInvalidSnapshot 且不改动现场，恢复后的归属判定与中断前一致。
12. 并发调用 Begin、Redeem 与 RotateOrigin 安全：轮换与停用对来源的改动原子生效，兑换按自己拿到的来源快照判定，不会读到半轮换状态；同一来源的重复请求结果确定。

硬性约束：来源比较按协议、主机与端口精确进行，默认端口写法差异在规范化后视为同源；不匹配的兑换不得改变授权码状态；重叠时段是硬边界，结束当刻起旧来源不可用；发起快照一旦锁定，后续轮换不得影响它；快照必须完整带回归属来源与发起快照。

验收以 OAuthExchangeOriginOwner 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
