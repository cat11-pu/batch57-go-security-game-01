# batch57-go-safety-net-01 / mqtt_alias_table

模块路径：gsb/batch57-go-safety-net-01
包名：task
实现文件：mqtt_alias_table.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-01 导入实现）

## 题面

一次安全网关现场联调中，连接断线重连并恢复会话之后，订阅端收到的消息被送到了上一连接用过的主题：发布端只带别名发出时服务端没有报错，却把消息塞回了旧主题，跨连接的订阅隔离被直接绕过；另一些主题名再也查不到对应别名，整张别名表像是被覆盖过。回放记录里还能看到，重连后的别名表仍保留上一连接的内容，带别名的发布把旧主题的反向项留在了表里。问题集中在模块 gsb/batch57-go-safety-net-01 的文件 mqtt_alias_table.go，类型 MqttAliasTable，核心对象是连接级主题别名的入站表、出站表与连接代际，负责绑定、改绑与清理。

公开入口：

func NewMqttAliasTable(maxAlias, maxTopics int) *MqttAliasTable
func (t *MqttAliasTable) BindInbound(topic string, alias int, epoch int64) error
func (t *MqttAliasTable) BindOutbound(topic string, alias int, epoch int64) error
func (t *MqttAliasTable) ResolveInbound(alias int, topic string, hasTopic bool, epoch int64) (string, error)
func (t *MqttAliasTable) ResolveOutbound(topic string, epoch int64) (int, error)
func (t *MqttAliasTable) LookupAlias(dir Direction, alias int) (string, bool)
func (t *MqttAliasTable) LookupTopic(dir Direction, topic string) (int, bool)
func (t *MqttAliasTable) ResetConnection(epoch int64) int
func (t *MqttAliasTable) ExpireIdle(tick int64) int
func (t *MqttAliasTable) Snapshot() ([]byte, error)
func (t *MqttAliasTable) Restore(data []byte) error
func (t *MqttAliasTable) Stats() AliasStats

行为与边界：

1. 别名为零返回 ErrAliasZero，超过表上限返回 ErrAliasOutOfRange；主题为空返回 ErrTopicEmpty；上限非正时任何绑定都被拒绝。
2. 入站与出站各维护一张表，别名到主题、主题到别名双向同步；同一方向内一个别名只对应一个主题。
3. 带主题与别名的发布在一个步骤内完成改绑：别名改指新主题，旧主题的反向项同时移除，不允许残留。
4. 主题改绑到新别名时旧别名同样释放，查询旧别名得到未绑定，而不是继续指向原主题。
5. 仅别名发布只认当前代际已绑定的别名；未绑定返回 ErrAliasUnbound，并按连接级错误处理，入站出站两张表同时清空，不回退到该别名上次绑定的主题。
6. 代际不一致的绑定或解析返回 ErrEpochMismatch；连接重置递增代际并清空两张表，即使上层恢复出同一会话，别名也不保留。
7. 表满时拒绝新绑定并返回 ErrAliasLimit，不淘汰已有条目；释放后的槽位可以被重新占用。
8. 空闲超过窗口的别名由 ExpireIdle 释放，释放只影响别名，不影响连接代际；同一 tick 重复调用不产生额外释放。
9. 出站解析按主题找别名，找不到返回未绑定；别名只对签发它的代际有效，跨代际解析一律失败。
10. 改绑与清空都计入统计，统计按方向、绑定数、改绑次数与清空次数汇总；查询类入口不改变任何计数。
11. 快照记录两张表、代际与统计，携带旧代际的快照不允许恢复并返回 ErrEpochMismatch；坏快照返回 ErrInvalidSnapshot 且现场不变，恢复后代际与绑定完全一致。

硬约束按四类处理：改绑必须在一步内原子完成，旧主题的反向项不能在新绑定生效后仍然存在；连接重置与别名清空是同一动作，会话恢复不得把旧别名带回来；别名上限是硬边界，表满只拒绝不淘汰；快照带代际校验，旧代际一律拒绝恢复。第 5、6 条按上述口径处理。

验收以 MqttAliasTable 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
