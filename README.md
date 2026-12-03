# batch57-go-game-av-06 / bus_generation_registry

模块路径：gsb/batch57-go-game-av-06
包名：task
实现文件：bus_generation_registry.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-06 导入实现）

## 题面

场景切换后回放又出问题了：关卡 B 加载时把旧场景的总线删掉，紧接着同名总线重新建起来，结果新场景里本该安静的旧声部把上一关环境音又送了出来，玩家听到两段音乐叠在一起。更怪的是，已删掉的那条总线一直停在退役中，声部列表里还有名字挂着却不回收；新建的同名总线在统计里又从第一代开始，历史代际全乱。请在本工程的 gsb/batch57-go-game-av-06 模块中修复总线的代际管理，文件名 bus_generation_registry.go，类型 BusGenerationRegistry，核心对象是总线条目 BusEntry 与代际句柄 GenerationHandle。

总线以名称加代际标识，声部绑定句柄时记录名称与代际；删除总线先进入退役中，已绑定声部继续写入退役总线，新绑定被拒绝；名称复用创建新代际，旧句柄写入按代际不匹配拒绝；退役总线在最后一个声部释放后回收；快照保存名称、代际与绑定关系。

对外接口至少包含：
- func NewBusGenerationRegistry(cfg Config) *BusGenerationRegistry
- func (r *BusGenerationRegistry) CreateBus(name string) (Handle, error)
- func (r *BusGenerationRegistry) RemoveBus(name string) error
- func (r *BusGenerationRegistry) Bind(h Handle, voiceID string) error
- func (r *BusGenerationRegistry) Unbind(h Handle, voiceID string) error
- func (r *BusGenerationRegistry) Write(h Handle, frames []float32) error
- func (r *BusGenerationRegistry) State(name string) (BusState, error)
- func (r *BusGenerationRegistry) Generation(name string) (int, bool)
- func (r *BusGenerationRegistry) Voices(name string) []string
- func (r *BusGenerationRegistry) Snapshot() ([]byte, error)
- func (r *BusGenerationRegistry) Restore(data []byte) error
- func (r *BusGenerationRegistry) Stats() RegistryStats

行为与边界：
1. 名称为空或全空白的创建请求直接拒绝；同名总线仍处于活跃或退役中时再次创建返回 ErrNameInUse，不能悄悄复用同一代际。
2. 创建返回的句柄同时带名称与当前代际；句柄名称为空或代际为零视为无效，一律返回 ErrStaleHandle。
3. 绑定要求句柄的名称与代际都与总线一致：名称对不上或代际落后一律返回 ErrStaleHandle；重复绑定同一声部返回 ErrVoiceBound；绑定声部数有硬上限，超过时拒绝且原绑定不变。
4. 删除总线置为退役中并记录退役时刻；对不存在或已回收的名称删除返回 ErrBusNotFound，重复删除同一条退役中总线幂等处理，不改写退役时刻。
5. 退役中的总线拒绝新的声部绑定，返回 ErrBusRetiring；已经绑定的声部仍可继续写入，直到各自释放。
6. 退役中的总线只要还有绑定就保持退役中，不得被回收；最后一个绑定释放的那一刻才转入已回收，状态查询据此返回。
7. 向退役中总线写入只对已绑定声部放行，未绑定或已释放的声部写入返回 ErrVoiceNotFound；已回收总线上的写入返回 ErrBusRetired。
8. 旧代际回收后名称可以重新创建，新总线代际在原代际上加一，代际单调递增且不回绕；旧句柄此时写入必须返回 ErrStaleHandle，而不是落进新总线。
9. 名称复用后旧代际仅留作追溯，旧句柄上的 Bind、Write 与 Unbind 一律返回 ErrStaleHandle。
10. 快照保存每条总线的名称、代际、状态、退役时刻与绑定关系；重启恢复后代际与绑定逐条一致，已回收总线不得复活。
11. 快照损坏、版本不符或字段缺失返回 ErrInvalidSnapshot，恢复失败不改动现有状态；统计按活跃、退役中、已回收计数，声部列表按标识升序。
12. 创建、删除、绑定、写入与回收在同一把锁下串行化；并发删除同一名称只产生一次退役，并发写入不得看到半更新的绑定表。

硬约束有三类：写入必须同时匹配名称与代际，代际校验与写入在同一原子步骤完成；退役与回收必须遵守绑定清零规则，最后一个绑定释放前总线不可回收；快照必须完整保留代际与绑定，恢复后不得把已回收总线复活。第 3、5、6、8、9 条不得清空绑定或跳过代际比对。

验收以 BusGenerationRegistry 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./...
```

`go test ./...` 会运行 tests 目录下的 15 条用例；build、vet 与 gofmt 应无输出。
