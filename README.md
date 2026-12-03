# batch57-go-safety-net-05 / mqtt_alias_budget

模块路径：gsb/batch57-go-safety-net-05
包名：task
实现文件：mqtt_alias_budget.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-05 导入实现）

## 题面

安全网关的别名表满员之后，新主题的绑定请求被悄悄丢掉，调用方拿到成功回执却查不到别名；与此同时，早已停用的旧别名仍在解析，反向查询指回旧主题，过期绑定因此可以继续用于越权订阅。更麻烦的是，一次上限下调之后，运维发现新绑定仍按旧上限放行，直到进程重启才恢复，到期项也没有按时腾出位置。待改的包是 gsb/batch57-go-safety-net-05，文件名 mqtt_alias_budget.go，主类型 MqttAliasBudget，职责是在主题条数与别名号两个上限下维护正反两张别名索引，并按逻辑 tick 处理空闲到期。

对外接口至少包含以下这些，签名需保持自洽：
- func NewMqttAliasBudget(maxAlias, maxTopics, idleTicks int) *MqttAliasBudget
- func (b *MqttAliasBudget) Bind(topic string, alias int, tick int64) error
- func (b *MqttAliasBudget) Release(topic string) error
- func (b *MqttAliasBudget) Expire(tick int64) int
- func (b *MqttAliasBudget) SetMaxTopics(n int) error
- func (b *MqttAliasBudget) AliasOf(topic string) (int, error)
- func (b *MqttAliasBudget) TopicOf(alias int) (string, error)
- func (b *MqttAliasBudget) Usage() BudgetUsage
- func (b *MqttAliasBudget) ReleaseAll() int
- func (b *MqttAliasBudget) Snapshot() ([]byte, error)
- func (b *MqttAliasBudget) Restore(data []byte) error
- func (b *MqttAliasBudget) Stats() BudgetStats

行为与边界要求：
1. 别名为零返回 ErrAliasZero，超出构造时的别名号上限返回 ErrAliasOutOfRange；空主题与未绑定主题的查询返回 ErrTopicUnbound。
2. 主题条数达到上限后新绑定返回 ErrTopicLimit，已有绑定全部保留并可解析，不允许为了腾位置淘汰任何一条。
3. 别名号已被其他主题占用时绑定返回 ErrAliasLimit，原主题与别名的对应保持原样，不得顶掉。
4. 同一主题重复绑定同一别名幂等，返回成功，占用计数与索引内容都不变；改绑到新别名时旧别名立即释放。
5. 上限只降不升：下调主题上限时已绑定项保留，新绑定按新上限校验，超出即拒绝；下调到零同样接受；上调请求返回 ErrBudgetShrink，上限保持原值。
6. 释放入口同步清理正向与反向索引：释放后按主题查别名、按别名查主题都返回 ErrTopicUnbound，占用计数只减一次。
7. 空闲到期按逻辑 tick 计算，绑定记下到期时刻；到期清理按先后逐条释放并返回释放条数，先释放再允许新绑定，未到期的绑定不受影响。
8. 到期与显式释放落在同一 tick 时只计一次释放，正反索引不得重复删除，占用计数不得减成负数。
9. 全量释放清空两张索引与全部到期时刻并返回释放条数，清空后可重新绑定；对空表重复全量释放返回零。
10. 拒绝路径写审计：每次因上限拒绝都留下记录，只写拒绝原因与当时的两个上限，使用量查询同时给出主题数、别名数与两个当前上限。
11. 快照保存两个上限、到期时刻与全部绑定；恢复后解析结果与使用量一致，恢复后的上限不得比快照更宽，坏数据返回 ErrInvalidSnapshot 且现场不变。

不可让步：满员拒绝新绑定且不淘汰已有项；释放与到期同步清理正反索引；上限只降不升，下调后新绑定按新上限校验；到期按逻辑 tick 计算，快照必须记录到期时刻；绑定、释放与恢复都要一次性完成，并发查询不能看见半套索引。

验收以 MqttAliasBudget 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
