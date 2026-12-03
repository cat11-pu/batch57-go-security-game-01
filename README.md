# batch57-go-safety-net-04 / mqtt_alias_direction_guard

模块路径：gsb/batch57-go-safety-net-04
包名：task
实现文件：mqtt_alias_direction_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-04 导入实现）

## 题面

安全网关接入双向别名功能后，两个方向的编号开始互相踩踏：入站的 4 号别名刚指向订阅主题甲，出站的 4 号别名随后改绑，结果入站解析也回到了出站的主题，订阅端整段收不到消息，方向隔离被打破。值班还发现，查询别名时不带方向也能拿到主题，非法方向被当成默认方向处理，越权查询因此可通过；恢复快照时只校验了其中一侧，另一侧表已损坏仍然被接收，正反索引自此各说各话。请在本工程的 gsb/batch57-go-safety-net-04 模块中修复双向别名的隔离裁决，文件名 mqtt_alias_direction_guard.go，类型 MqttAliasDirectionGuard。

入站与出站各是一张完全独立的别名表，同一别名号在两个方向可以分别指向不同主题，互不覆盖；每张表各自维护主题到别名与别名到主题两张索引。跨方向查询必须显式给出方向，非法方向一律拒绝；同一方向内的改绑要一步完成，两个方向可以并行推进，但同一方向内保持串行语义。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewMqttAliasDirectionGuard(maxAlias int) *MqttAliasDirectionGuard
- func (g *MqttAliasDirectionGuard) Bind(dir Direction, topic string, alias int, epoch uint64) error
- func (g *MqttAliasDirectionGuard) Unbind(dir Direction, topic string, epoch uint64) error
- func (g *MqttAliasDirectionGuard) Resolve(dir Direction, alias int, epoch uint64) (string, error)
- func (g *MqttAliasDirectionGuard) AliasOf(dir Direction, topic string, epoch uint64) (int, error)
- func (g *MqttAliasDirectionGuard) TopicOf(dir Direction, alias int) (string, error)
- func (g *MqttAliasDirectionGuard) Swap(dir Direction, alias int, newTopic string, epoch uint64) error
- func (g *MqttAliasDirectionGuard) Directions() []Direction
- func (g *MqttAliasDirectionGuard) Stats() AliasDirectionStats
- func (g *MqttAliasDirectionGuard) Snapshot() ([]byte, error)
- func (g *MqttAliasDirectionGuard) Restore(data []byte) error

行为与边界：

1. 方向只有入站与出站两种，其它取值返回 ErrDirectionInvalid；方向校验先于任何读写，失败时两张表都不动。
2. 同一别名号在入站与出站分别指向不同主题时，两个解析结果都必须保留，一个方向改绑不能覆盖另一个方向的绑定。
3. 别名为零返回 ErrAliasZero，超过构造时给出的上限返回 ErrAliasOutOfRange，上限之外不建立任何索引。
4. 同一方向内别名已被其它主题占用时绑定返回 ErrAliasTaken，原主题与别名的对应关系保持原样。
5. Swap 在同一方向内一步完成改绑：旧主题的反向项立即释放，新主题立刻可解析，旧别名在同一时刻起不可用。
6. 出站侧改绑同一别名后，入站侧该别名的解析结果保持原样，两个方向的正反索引互不影响。
7. 每张表各自维护正向与反向两张索引，任一次绑定、改绑或解绑后两张索引必须一致；同方向内解析不存在的别名返回 ErrAliasUnbound，反查不存在的主题返回 ErrTopicUnbound。
8. 写入、改绑与解绑都携带 epoch，与当前值不一致返回 ErrEpochMismatch，两张索引都不改变；查询同样核对 epoch。
9. 同一方向内重复绑定同一对主题与别名视为幂等，返回成功，索引内容与统计计数都不变。
10. 两个方向使用相同别名号并行改绑时，各自的结果独立提交，不能出现一侧等待另一侧或被另一侧覆盖的情况。
11. 快照分别保存入站表、出站表、epoch 与各自代际；恢复时两张表同时校验，只有一侧损坏也必须整体拒绝，返回 ErrInvalidSnapshot 且现场保持原样。
12. 恢复成功后两个方向的解析、反查与改绑行为与快照时刻一致，旧 epoch 的写入被拒，隔离边界写入审计。

硬约束有四类：入站与出站物理隔离，同一别名号在两个方向互不影响；同一方向内正向与反向索引原子更新，读不到半截状态；跨方向查询必须显式带方向，非法方向在进入索引前就被拒绝；快照必须两张表同时校验，任一损坏整体拒绝。

验收以 MqttAliasDirectionGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
