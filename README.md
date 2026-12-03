# batch57-go-safety-net-17 / sip_route_set_builder

模块路径：gsb/batch57-go-safety-net-17
包名：task
实现文件：sip_route_set_builder.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-17 导入实现）

## 题面

某运营商的话音网关上线后，跨两台边缘代理的呼叫能接通，挂断时的结束请求却总是回到错误的代理上，通话长时间停在半开状态；抓包显示回程请求的下一跳与去程不一致，重组路由时把代理顺序弄反了，入口对伪造的记录路由头也没有拦住，同一段对话反复重建时审计里还出现同一代理被记录两次。问题落在模块 `gsb/batch57-go-safety-net-17` 的文件 `sip_route_set_builder.go`，包名 `task`，核心类型 `SipRouteSetBuilder`，负责按记录路由头构建对话路由集、给出下一跳并写入审计。

公开入口（签名与实现文件一致）：

NewSipRouteSetBuilder() *SipRouteSetBuilder
Build(role string, recordRoute []string, remoteTarget string) ([]RouteEntry, error)
NextHop(routeSet []RouteEntry, target string) (string, error)
IsLoose(entry RouteEntry) bool
Normalize(entries []string) ([]RouteEntry, error)
Freeze() error
RouteSet() []RouteEntry
Entries() []string
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`RouteEntry{Host, Params, Loose}`；`Snapshot` 保存角色、条目、固定标记与目标；`Stats{Entries, Loose, Strict, Frozen, Builds}`。条目与目标都用字符串表示，查询返回只读副本。

行为要求：

1. 构建按角色决定顺序：发起侧拿到的记录路由条目逆序保存，接收侧正序保存；角色只接受两个约定取值，其他取值报 ErrInvalidRole。
2. 条目解析主机与参数，缺少主机、参数残缺或含非法字符报 ErrBadRecordRoute，整次构建失败且不改动已有路由集；远端目标为空报 ErrEmptyTarget。
3. 带 lr 参数的条目按松散路由处理，IsLoose 返回 true，NextHop 直接把它作为下一跳。
4. 不带 lr 的严格路由条目不能直接当下一跳，必须把远端目标排在其后，先经过严格条目再到目标。
5. 严格与松散混合时，NextHop 按路由集顺序走完未消费的严格条目，最后落到远端目标，不得跳过或重复经过同一代理；严格条目被本次消费后只影响这一次下一跳计算，不改动已固定的路由集。
6. 路由集为空时下一跳就是远端目标；此时目标为空仍报 ErrEmptyTarget，不得返回空下一跳。
7. 同一代理在记录路由里出现两次时只保留第一次出现的条目，后续重复被忽略，路由集长度不因重复增长。
8. Normalize 统一整理条目并保持相对顺序，不改变松散与严格的判定结果，也不改写原始参数，整理结果只用于比较，不写回内部存储。
9. 对话确认后调用 Freeze 固定路由集，固定后再构建或改动报 ErrRouteSetFrozen；目标刷新只更新远端目标，不重建路由集。
10. RouteSet 与 Entries 返回只读副本，外部修改副本不影响内部状态；未知条目查询返回零值，构建与固定后统计计数立即更新。
11. 快照保存角色、条目、松散标记、固定标记与远端目标；恢复后查询与统计一致，非法快照报 ErrInvalidSnapshot。
12. 构建、固定与恢复对路由集原子生效；并发构建同一对话只产生一份结果，每次路由选择写入审计记录。

硬约束三类：角色决定条目顺序，发起侧逆序、接收侧正序，顺序不可交换；固定后路由集不可变，目标刷新只改目标；快照恢复保留顺序与固定标记，并发操作原子。

验收以 SipRouteSetBuilder 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
