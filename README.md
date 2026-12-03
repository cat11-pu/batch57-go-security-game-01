# batch57-go-safety-net-02 / mqtt_alias_reverse_index

模块路径：gsb/batch57-go-safety-net-02
包名：task
实现文件：mqtt_alias_reverse_index.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-02 导入实现）

## 题面

设备侧的出站报文最近频繁被对端认错：同一别名改绑到新主题后，发布仍带着旧主题的反向项，另一端按别名回查时指回了早已停用的主题，新主题却查不到任何别名。运维还看到旧主题一直占着别名不放，同一主题名下冒出两个别名，恢复快照后正向与反向两张表各说各话。请在本工程的 gsb/batch57-go-safety-net-02 模块中修复别名双向索引，文件名 mqtt_alias_reverse_index.go，类型 MqttAliasReverseIndex，核心对象是主题到别名与别名到主题两张索引。

出站别名表靠主题到别名的反向索引挑选别名，正向表负责解析，改绑、释放、重置都要留下可查询的变更记录。别名在空闲、指向主题甲、改指主题乙与释放之间流转，主题则从无别名到有别名再换别名，两张索引每时每刻都应保持一致。维护组希望改绑一步到位，任何中间状态都不会被读到。变更记录按 epoch 分组，查询接口不改变任何状态；并发只发生在写入侧，读取总能看到某一完整版本的两张索引。释放不存在的主题返回 ErrTopicUnbound，且不新增任何变更记录。重置与释放成对生效，不允许只删一侧留下悬空项。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewMqttAliasReverseIndex(maxAlias int) *MqttAliasReverseIndex
- func (m *MqttAliasReverseIndex) Bind(topic string, alias int, epoch uint64) error
- func (m *MqttAliasReverseIndex) Rebind(topic string, newAlias int, epoch uint64) error
- func (m *MqttAliasReverseIndex) Release(topic string, epoch uint64) error
- func (m *MqttAliasReverseIndex) AliasOf(topic string, epoch uint64) (int, error)
- func (m *MqttAliasReverseIndex) TopicOf(alias int, epoch uint64) (string, error)
- func (m *MqttAliasReverseIndex) BindMany(pairs []AliasPair, epoch uint64) error
- func (m *MqttAliasReverseIndex) Reset(epoch uint64) error
- func (m *MqttAliasReverseIndex) Snapshot() ([]byte, error)
- func (m *MqttAliasReverseIndex) Restore(data []byte) error
- func (m *MqttAliasReverseIndex) Stats() AliasStats

行为与边界要求：
1. 别名为零返回 ErrAliasZero，超过构造时的上限返回 ErrAliasOutOfRange，空主题返回 ErrTopicEmpty。
2. 别名已被其它主题占用时绑定返回 ErrAliasTaken，原主题与别名的对应关系保持原样，不被顶掉。
3. 改绑必须一步之内先解掉旧主题的反向项再写入新主题：旧别名立即不可解析，新别名立刻指向该主题，正向与反向同时生效。
4. 同一主题连续换两次别名，只有最后一个别名可以解析，第一个别名立即释放，不允许两个别名同时指向同一主题。
5. 同一主题重复绑定同一别名视为幂等，返回成功，但索引内容与变更记录的条数都不变。
6. 并发改绑按到达顺序串行化，后到的请求能看到前一次的完整结果，最终该主题只保留一个别名。
7. 写入时 epoch 与当前不一致返回 ErrEpochMismatch，索引不变；查询未知主题返回 ErrTopicUnbound。
8. BindMany 整批成功或整批失败，失败时不得留下半更新的索引，已成功的条目也不能被部分回滚成悬空别名。
9. 快照保存两张索引与 epoch；恢复时交叉校验，正反条数相同但映射不同也必须按不一致拒绝，返回 ErrIndexMismatch 且现场不变。
10. 快照被截断或校验不符返回 ErrInvalidSnapshot；恢复后 epoch 与快照一致，旧 epoch 的写入被拒。
11. Reset 清空两张索引并把 epoch 前移，重置后查询任何主题都返回 ErrTopicUnbound。

验收以 MqttAliasReverseIndex 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
