# batch57-go-safety-auth-18 / oidc_state_provider_pin

模块路径：gsb/batch57-go-safety-auth-18
包名：task
实现文件：oidc_state_provider_pin.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-18 导入实现）

## 题面

账号接入改版当周，值班同学收到一条异常登录记录：同一次登录发起，回调却把新会话建到了另一家身份提供方名下；另一条记录里，同一个状态串先后在两家回调中都通过校验，前一家已经建立的会话被后一家覆盖。更麻烦的是，有人把自己发起的状态串塞进受害者的回调地址，受害者的登录被直接顶掉。请在本工程的 gsb/batch57-go-safety-auth-18 模块中修复状态串的绑定与消费，文件名 oidc_state_provider_pin.go，类型 OidcStateProviderPin，核心对象是状态串绑定与浏览器会话。

状态串在发起时一次性生成，同时绑定提供方、浏览器与回调地址，并记下签发时刻；回调只认可发起时登记的那一家提供方和那一个浏览器。状态串只有一次消费机会，已经消费的串再出现按已消费拒绝；提供方或浏览器对不上时拒绝，但状态串保持未消费，不能因为一次错误回调就作废。超过存活期的状态串统一清理，判定用的 tick 由调用方传入，不读本机时钟。

两地机房轮流承担回调，重启后状态串的绑定不能丢。任何时刻都要能回答：某个状态串绑定了谁、是否已消费、何时签发。三者对不上，就会把会话建到错误的一方，或者把受害者的登录顶掉。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewOidcStateProviderPin(ttlTicks int, maxStates int) *OidcStateProviderPin
- func (p *OidcStateProviderPin) Issue(providerID, browserID, redirectURI string, tick int64) (string, error)
- func (p *OidcStateProviderPin) Consume(state, providerID, browserID string, tick int64) (Binding, error)
- func (p *OidcStateProviderPin) Peek(state string) (Binding, error)
- func (p *OidcStateProviderPin) CheckRedirect(state, redirectURI string) error
- func (p *OidcStateProviderPin) Expire(tick int64) int
- func (p *OidcStateProviderPin) RevokeBrowser(browserID string) int
- func (p *OidcStateProviderPin) Count() int
- func (p *OidcStateProviderPin) Stats() PinStats
- func (p *OidcStateProviderPin) Snapshot() ([]byte, error)
- func (p *OidcStateProviderPin) Restore(data []byte) error

行为与边界要求：
1. 未登记的状态串做消费、查看或回调地址校验，一律返回 ErrStateUnknown，不创建任何绑定。
2. 在册状态数达到 maxStates 时继续签发返回 ErrStateLimit，已签发的状态不受影响。
3. 同一提供方、浏览器与回调地址在同一 tick 内重复签发得到不同状态串，前一个仍然有效。
4. 消费时提供方与签发时登记的不一致返回 ErrProviderMismatch，该状态串保持未消费，Peek 仍返回原绑定。
5. 消费时浏览器与签发时登记的不一致返回 ErrBrowserMismatch，状态串同样保持未消费。
6. 回调地址与签发时不符返回 ErrCallbackMismatch，状态串保持未消费。
7. 有人用自己浏览器发起后把状态串塞进受害者回调：浏览器不匹配必须拒绝，该状态串保持未消费，受害者自己发起的状态串也不受影响。
8. 已消费的状态串再次消费返回 ErrStateConsumed，不能当作一次新的回调重新建立会话。
9. 过期判定在 tick 恰好等于签发时刻加存活期时生效，返回 ErrStateExpired；未到该 tick 仍可正常消费。
10. 两个回调并发消费同一状态串只能有一个成功，另一个返回 ErrStateConsumed，且只建立一个会话。
11. RevokeBrowser 清掉该浏览器名下所有未消费状态并返回条数；之后这些状态串的消费按未知处理。
12. 快照保存每个状态串的绑定、消费标记与签发时刻；恢复后过期判定与并发消费的结果和未中断时一致；非法快照恢复返回 ErrInvalidSnapshot，已有绑定不变。

硬约束：状态串一次性且同时绑定提供方、浏览器与回调地址；不匹配的回调一律拒绝且不消耗状态串；并发消费只允许一个成功；存活期与在册上限随快照原样保存。

验收以 OidcStateProviderPin 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
