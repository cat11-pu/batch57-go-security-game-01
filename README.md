# batch57-go-safety-net-03 / mqtt_publish_alias_resolver

模块路径：gsb/batch57-go-safety-net-03
包名：task
实现文件：mqtt_publish_alias_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-03 导入实现）

## 题面

一条只带别名、不带主题的发布，在别名尚未绑定当前连接时没有被断开，而是退回上一次用过的旧主题，下游收到一条本不该出现的消息，未授权主题因此被写入；同一段时间里，主题为空却带着别名的发布被当成正常发布放行，别名表也没有清空。入站解析只区分了“有主题”和“有别名”，没有把三种发布形态分开处理，失败关闭的安全边界形同虚设。待改模块是 `gsb/batch57-go-safety-net-03`，实现文件 `mqtt_publish_alias_resolver.go`，包名 `task`，核心类型 `MqttPublishAliasResolver`，负责入站别名绑定、解析与失败清理。

公开入口（签名自洽即可，命名与下面一致）：

NewMqttPublishAliasResolver(maxAlias int) *MqttPublishAliasResolver
BindInbound(topic string, alias int, epoch uint64) error
Resolve(pub Publish, epoch uint64) (Resolved, error)
ResolveOnlyAlias(alias int, epoch uint64) (Resolved, error)
ResolveWithTopic(topic string, alias int, epoch uint64) (Resolved, error)
MarkClosed(epoch uint64) error
IsClosed(epoch uint64) bool
AuditCounters() AuditCounters
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() Stats

行为与边界：

1. 发布形态分三种：无别名、主题加别名、仅别名；无别名必须携带主题并直接按主题放行，不读写别名表；主题与别名都为空按协议错误拒绝。
2. BindInbound 要求主题非空、别名落在 1 到上限之间、代际有效；同一主题同一别名重复绑定幂等，同一别名改绑到新主题时替换旧项，绑定成功后才可见。
3. 别名 0 与超过上限一律按越界拒绝，返回 ErrAliasOutOfRange，入站表与出站表保持原样；代际不匹配返回 ErrEpochMismatch，旧代际的绑定不得命中。
4. 主题加别名先校验别名范围与主题非空，再一次性写入；主题为空但带别名的发布按 ErrTopicEmpty 拒绝，不得降级成仅别名发布，这是本次要重点守住的边界。
5. 仅别名发布必须命中当前代际的入站表；未命中返回 ErrAliasUnbound，并把该连接的入站表与出站表全部清空、连接标记为已关闭，属于连接级失败。
6. 命中时返回解析出的主题与命中来源，来源区分无别名、主题加别名、仅别名；审计计数按来源分别累加，失败也单独计数，计数只增不减。
7. 解析一旦失败并关闭连接，同一代际的后续发布即使别名已经绑定、即使带主题，也必须返回 ErrConnectionClosed；这是本次要重点守住的第二个边界。
8. MarkClosed 可重复调用，重复关闭幂等且不再改写计数；关闭后绑定入口同样拒绝，返回 ErrConnectionClosed，不能出现表已关闭但仍可绑定的窗口。
9. Resolve 对已关闭连接不区分发布形态，一律拒绝；未关闭连接上解析成功不改变任何绑定，解析是只读操作。
10. 快照保存入站表、出站表、关闭标记、当前代际与审计计数；恢复遇到坏数据返回 ErrInvalidSnapshot 且现有状态不变；恢复成功后同样的发布得到同样的结果与来源。
11. 绑定、解析、关闭与快照之间必须原子：一次解析看到的表与代际来自同一时刻，关闭与解析竞争时只能整体成功或整体拒绝，不得半更新。
12. 同一组输入重复解析结果完全一致，审计计数的键集合固定、顺序稳定；Stats 汇总表项数、各来源命中数与拒绝次数，且与快照内容一致。

硬约束集中在四类：绑定写入与失败清空要么全做要么全不做；关闭与解析按调用顺序生效，关闭之后没有例外；重复绑定、重复关闭幂等；表项与计数有上限并在快照恢复后保持确定。

验收以 MqttPublishAliasResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
