# batch57-go-game-av-13 / downmix_lfe_isolator

模块路径：gsb/batch57-go-game-av-13
包名：task
实现文件：downmix_lfe_isolator.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-13 导入实现）

## 题面

混音下混链路上了新版本后，主输出在低频段反复削顶，频谱上低频能量比输入高出一截；把 LFE 静音之后，主输出里仍然冒出本不属于它的低频。排查发现，LFE 被当成普通声道一起参与求和，既进了主声道权重，也被拿去判极性。问题落在模块 `gsb/batch57-go-game-av-13`，文件名 `downmix_lfe_isolator.go`，核心类型 `DownmixLfeIsolator`，负责把低频支路单独分离、再按并入增益并回主输出。

LFE 支路要依次经过分离、低通、待并入与已并入；支路本身可能活跃、旁路或静音；输出峰值只有达标与削顶两种结果。LFE 不参与主声道的权重分配，也不参与极性判决，只在自己的低通支路上处理。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewDownmixLfeIsolator(cfg Config) *DownmixLfeIsolator
- func (d *DownmixLfeIsolator) Configure(cutoffHz int, gainDB float64) error
- func (d *DownmixLfeIsolator) Split(block [][]float32) (LfeSplit, error)
- func (d *DownmixLfeIsolator) Blend(main, lfe []float32) ([]float32, error)
- func (d *DownmixLfeIsolator) SetGain(db float64) error
- func (d *DownmixLfeIsolator) Mute(lfe bool) error
- func (d *DownmixLfeIsolator) Peak(block []float32) float64
- func (d *DownmixLfeIsolator) State() LfeState
- func (d *DownmixLfeIsolator) Reset() error
- func (d *DownmixLfeIsolator) Snapshot() (Snapshot, error)
- func (d *DownmixLfeIsolator) Restore(Snapshot) error
- func (d *DownmixLfeIsolator) Stats() Stats

行为与边界要求：
1. 截止频率只接受 20 到 500 赫兹，并入增益只接受 -24 到 0 分贝；越界分别返回 ErrCutoffInvalid 与 ErrGainInvalid，原配置不变。
2. 分离要求输入块里存在配置指定的 LFE 声道，缺失返回 ErrLfeMissing；分离不修改输入，同一输入重复分离结果一致。
3. LFE 只走独立低通支路，不进入主声道求和，也不参与主声道权重；分离结果里主声道是去掉 LFE 后的镜像。
4. 极性标记只看主声道，对 LFE 施加反相不改变主声道极性标记，也不改变已并入的结果。
5. 并入要求主声道与支路长度一致，长度不符或支路未分离返回 ErrStateInvalid。
6. 并入后峰值不得超过配置上限；超出时把并入增益下调一档，本次返回 ErrPeakExceeded，输出置空，再次调用同一块可按新增益通过。
7. LFE 静音时支路输出零，不得复制主声道低频；解除静音后按当前增益恢复并入。
8. 增益变化按块平滑：块内使用块开始时的增益，变化从下一块生效，同一块重复并入结果一致。
9. 截止频率在块中间变化时，当前块仍用旧截止，下一块才用新截止，分离结果不得一半新一半旧。
10. LFE 与主声道高度相关时只降低并入增益，不把支路直接静音，支路状态保持活跃并记录一次相关保护。
11. 状态查询返回支路状态、当前截止、当前增益与累计削顶保护次数；重置回到构造配置并清空累计值。
12. 快照保存支路状态、截止、增益与待生效变化；恢复时校验这些值与快照一致，损坏或矛盾返回 ErrInvalidSnapshot，重复恢复幂等；配置、分离、并入与快照并发调用时按块串行，不得出现半更新。

硬约束：LFE 只走低通支路，不参与主声道权重与极性判决；并入后峰值不超上限，超出必须降低并入增益；LFE 静音输出零；增益与截止的变化按块确定性生效，快照恢复前后支路状态与增益连续。

验收以 DownmixLfeIsolator 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
