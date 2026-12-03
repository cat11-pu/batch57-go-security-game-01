# batch57-go-game-av-14 / downmix_layout_generation

模块路径：gsb/batch57-go-game-av-14
包名：task
实现文件：downmix_layout_generation.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-14 导入实现）

## 题面

直播调音台在一次节目里把声道布局从 5.1 热切到 7.1，切换之后下混出来的声音忽大忽小，极性标记也整体错位；回看数据，旧的相干测量在新布局里继续生效，切换块的前半段用旧布局、后半段用新布局，两个新声道还没采样就被套上了相邻声道的数据。请在本工程的 gsb/batch57-go-game-av-14 模块中修复布局代际与测量归属，文件名 downmix_layout_generation.go，类型 DownmixLayoutGeneration，核心对象是布局代际与测量归属。

布局每次增加、删除声道或者改变声道顺序，都递增一个代际号；相干测量与极性标记都绑定在当时的代际上。代际不匹配的测量一律视为没有测量，必须重新采样。切换以块为边界：一个块要么完整使用旧布局，要么完整使用新布局，不能一半一半。新声道先采样再参与下混，没采样的声道按静音处理，绝不套用相邻声道。

收听端最直接的感受是：同一段素材，切换前后音量应该平滑，极性标记应该对得上。判断依据是当前代际、每个声道是否已经采样、测量是否属于当前代际，这三样必须自洽，任何一样对不上，下混结果都不可信。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewDownmixLayoutGeneration(cfg Config) (*DownmixLayoutGeneration, error)
- func (d *DownmixLayoutGeneration) Define(layout string, channels []string) error
- func (d *DownmixLayoutGeneration) Activate(layout string) (int, error)
- func (d *DownmixLayoutGeneration) Generation() int
- func (d *DownmixLayoutGeneration) Analyze(channel string, block []float32) (Measure, error)
- func (d *DownmixLayoutGeneration) Mark(channel string) (PolarityMark, error)
- func (d *DownmixLayoutGeneration) Measured(channel string) bool
- func (d *DownmixLayoutGeneration) BeginBlock() error
- func (d *DownmixLayoutGeneration) EndBlock() error
- func (d *DownmixLayoutGeneration) Snapshot() ([]byte, error)
- func (d *DownmixLayoutGeneration) Restore(data []byte) error
- func (d *DownmixLayoutGeneration) Stats() DownmixStats

行为与边界要求：
1. 未定义的布局名返回 ErrLayoutUnknown，当前布局与代际都不变。
2. 定义布局时声道列表必须非空且不含重复声道，否则返回 ErrLayoutUnknown；同一布局名重复定义按覆盖处理。
3. 激活成功递增代际并返回新代际号；激活当前已经生效的布局不递增代际，返回原来的代际号。
4. 在块中间请求切换布局返回 ErrActivateMidBlock，切换推迟到下一块开始前，当前块继续用旧布局。
5. 块的开始与结束必须成对；重复开始返回 ErrBlockOpen，没有打开的块时结束同样返回 ErrBlockOpen。
6. 测量只接受当前布局里存在的声道，声道不在当前布局返回 ErrLayoutUnknown，已有测量保持不变。
7. 测量结果带代际；代际过期之后取极性标记返回 ErrGenerationStale，该声道按没有测量处理。
8. 没采样的声道 Measured 返回 false，下混时按静音参与，不套用相邻声道，也不参与求和。
9. 新布局删掉某个声道后，它的旧测量保留但不再参与下混；重新启用旧布局时若代际不同，必须重新测量才能使用。
10. 一个块内的全部处理使用同一个布局：块开始之后布局不会改变，块结束之前读到的代际始终是同一个。
11. 布局切换、代际递增与测量清空在同一步内原子完成，读不到代际已经变化而测量还属于旧代际的中间状态。
12. 快照保存布局定义、当前布局、代际与每个声道的测量；恢复后代际与测量必须与快照时一致，快照损坏返回 ErrInvalidSnapshot。

硬约束：测量与极性标记必须匹配当前代际；切换只发生在块边界，块内布局唯一；未采样声道按静音处理；快照恢复后代际与测量原样还原。

验收以 DownmixLayoutGeneration 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./...
```
