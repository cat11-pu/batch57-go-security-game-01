# batch57-go-safety-auth-16 / oidc_issuer_fallback_guard

模块路径：gsb/batch57-go-safety-auth-16
包名：task
实现文件：oidc_issuer_fallback_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-16 导入实现）

## 题面

线上登录串了身份：一批用户明明从甲提供方跳转回来，系统却按当前选中的乙提供方接了会话；更糟的是同一串回调参数被两家提供方各用了一次，两边都生成了会话。追查发现，回调没有携带签发方标识时，组件没有拒绝而是回退到了当前选中的提供方；状态串也没有与发起时的提供方绑死，回调地址只做了前缀比较。范围在模块 `gsb/batch57-go-safety-auth-16` 的文件 `oidc_issuer_fallback_guard.go`，包名 `task`，核心类型 `OidcIssuerFallbackGuard`，负责登记提供方、发起授权、接收回调、兑换令牌、过期清理、快照恢复与统计。

需要落地的公开入口：

NewOidcIssuerFallbackGuard(maxPending, skewTicks int) *OidcIssuerFallbackGuard
RegisterProvider(id, tokenOrigin string, callbacks []string) error
Begin(providerID, state, redirectURI string, tick int64) error
Callback(state, iss, code, redirectURI string, tick int64) error
Exchange(state, code string, tick int64) (Grant, error)
Expire(tick int64) int
Pending(state string) (PendingView, error)
DisableProvider(id string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GuardStats

行为与边界：

1. 提供方登记以 id 唯一，令牌端点来源必须是绝对地址；同 id 重复登记整笔拒绝且保留原记录；回调地址列表按提供方各自保存，空列表拒绝登记。
2. 发起授权时提供方、状态串与回调地址绑定在一起：状态串全局唯一，重复发起同一状态串报已存在；未登记或已停用的提供方不能发起。
3. 待完成记录数受构造参数上限约束：达到上限后新的发起被拒并报上限错；过期记录先清理再判定上限，清理不触碰已消费状态。
4. 回调必须携带签发方标识：缺失时失败关闭并报签发方缺失，不得回退到当前选中的提供方，待完成记录保持原样。
5. 签发方必须属于本次发起登记的提供方：发起在甲、回调签发方为乙时报签发方不匹配，记录仍为待完成且不被消费。
6. 签发方按原样精确比较：末尾多一个斜杠、大小写不同都判不匹配，不做规范化后放过。
7. 同一状态串只允许一次成功回调：两家提供方并发回调同一状态串时只有先到的一次成功，后到报状态已用，会话数不增加。
8. 回调地址按提供方精确匹配：地址只登记在乙却用甲的状态串回调时报地址不匹配；比较含协议与主机大小写，路径末尾斜杠不忽略。
9. 状态串在有效期内可回调，超过发起 tick 加偏斜量判过期并报状态过期；过期状态不能再被兑换。
10. 兑换令牌时令牌端点来源必须与该提供方记录一致，不一致拒绝兑换；兑换成功后状态串转已消费，重复兑换报状态已用。
11. 停用提供方不改变已消费记录；停用后的未完成发起被回调时报提供方未知。
12. 统计给出各提供方的发起数、成功回调数、拒绝数与过期数，计数只增不减；快照保住待完成记录、已消费状态、已停用提供方与全部计数，恢复后并发判定与未中断时一致。

硬约束：状态串消费与待完成记录移出在同一临界区内原子完成，读不到半更新状态；回调与兑换按状态串幂等，重复提交返回同一结论；待完成上限取构造参数且固定；快照必须保住已消费状态。

验收以 OidcIssuerFallbackGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
