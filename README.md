# batch57-go-safety-net-06 / redis_hash_tag_slotter

模块路径：gsb/batch57-go-safety-net-06
包名：task
实现文件：redis_hash_tag_slotter.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-06 导入实现）

## 题面

接入新的键空间隔离方案之后，两个前缀完全不同的租户键被审计脚本判成落在同一个槽，按槽做的隔离与限流一起失效；另一处是键里先写了一对空花括号、后面才是有效标记，计算时却把空的那对当成了标记；嵌套花括号的键还只取了内层内容。更麻烦的是，同一批键在审计里时而同槽、时而分裂，重放同样的输入仍然复现，排查只能靠人眼去数花括号，每次都要人工逐个复算。待修的是本工程的 gsb/batch57-go-safety-net-06 模块，实现文件 redis_hash_tag_slotter.go，类型 RedisHashTagSlotter，包名 task，职责是按 CRC16 与哈希标记把键映射到 16384 个槽，并给出可以逐项核对的解释。

对外接口如下，签名需要自洽：

- func NewRedisHashTagSlotter() *RedisHashTagSlotter
- func (s *RedisHashTagSlotter) KeySlot(key string) (uint16, error)
- func (s *RedisHashTagSlotter) MarkerOf(key string) (string, bool)
- func (s *RedisHashTagSlotter) SlotOfMarker(marker string) (uint16, error)
- func (s *RedisHashTagSlotter) SameSlot(keys ...string) (bool, error)
- func (s *RedisHashTagSlotter) CRC16(data []byte) uint16
- func (s *RedisHashTagSlotter) ValidateKey(key string) error
- func (s *RedisHashTagSlotter) NormalizeKey(key string) (string, error)
- func (s *RedisHashTagSlotter) Explain(key string) (SlotExplain, error)
- func (s *RedisHashTagSlotter) SlotCount() int
- func (s *RedisHashTagSlotter) Snapshot() ([]byte, error)
- func (s *RedisHashTagSlotter) Restore(data []byte) error
- func (s *RedisHashTagSlotter) Stats() SlotterStats

行为与边界：

1. 空键返回 ErrEmptyKey；标记长度超过上限返回 ErrMarkerTooLong；两者都在计算之前拦住，不产生槽位。
2. 标记只取第一对非空花括号里的内容，花括号本身不参与计算；第一对是空标记时视同没有标记，继续向后找第一对非空标记。
3. 标记内遇到左花括号就停止，不解析嵌套；只取这一对，其后的花括号一律忽略。
4. 键里先出现一对空花括号、后面再出现有效花括号时，生效的是后面那对有效标记，空的那对不算标记，也不能让整条键回退成无标记。
5. 没有标记、空标记与标记内容为空按同一规则计算：对整条键做 CRC16 再对 16384 取模。
6. 标记长度恰好等于上限时仍按标记计算，多出一个字符就拒绝，不做截断也不悄悄退回整键计算。
7. 同一标记下的所有键必然得到同一槽；标记不同则各自按自己的标记计算，不得为了凑成同槽而改用整键。
8. 槽位结果恒在 0 到 16383 之间，任何输入都不能返回越界值，越界按 ErrSlotOutOfRange 处理。
9. 归一化只规整大小写与首尾空白，重复归一化结果不变，并且不得改写标记内容；标记非法的键返回 ErrMarkerInvalid。
10. 解释入口给出原始键、生效标记、参与计算的数据与最终槽位；键非法时返回对应错误，并把原因写进解释。
11. 并发查询只读共享表，结果与逐条串行一致；快照保存配置与统计计数，恢复坏数据返回 ErrInvalidSnapshot 且现有状态不变。

不可让步：槽位计算与标记提取必须是纯函数式的，同一输入任何时候都得到同一槽；同一标记同槽、不同标记不得被强行同槽；槽位范围固定，任何入口都不能返回 16384 及以上的值；快照与恢复要保留配置和计数，恢复后的查询结果与导出前一致。

验收以 RedisHashTagSlotter 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
