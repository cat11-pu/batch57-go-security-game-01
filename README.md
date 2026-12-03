# batch57-go-game-dev-11 / haul_seal_handoff

模块路径：gsb/batch57-go-game-dev-11
包名：task
实现文件：haul_seal_handoff.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-11 导入实现）

## 题面
运输模拟游戏的终点装卸点反馈了一票怪货：三段运输、两次换车后，收货方验到的货封号与起运登记对不上。回看记录，问题有三处：中段封条已破损，系统仍然放行开启了下一段；交接时只有移交方一方记了确认，货就被推上了下一程；同一段被重复移交，记录里出现两条移交条目，任务结算也跟着翻倍。请在本工程的 gsb/batch57-go-game-dev-11 模块中修复分段运输的货封核验与移交，文件名 haul_seal_handoff.go，类型 HaulSealHandoff，核心对象是货封与分段移交。

一段运输只有几个阶段：待起运、运输中、待移交、已移交，异常落到待查。每段起运前登记货封号与施封人，段末移交时比对封号与封条状态；封号不符或封条破损时该段进入待查，不能开下一段。交接需要移交方与接收方各记一次确认，单方确认不生效；双方确认齐备与开启下一段必须在同一 tick 内原子完成，不允许出现已放行但未记确认的缝隙。同一段重复移交按段号幂等，返回首次记录。快照保存每段的封号、封条状态与确认方，恢复后未完结的段按原状态推进。

封号是这票货全程的唯一身份，允许不符或破损的封条进入下一段，后面每一段都建立在错误的起点上；单方确认就放行，等于交接没有发生。系统对外只承诺：同一票货全程只认一个封号，每一段只有在封号一致、封条完好、双方确认齐备时才允许开启下一段。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewHaulSealHandoff() *HaulSealHandoff
- func (h *HaulSealHandoff) OpenTask(taskID, cargoID string, legs int) error
- func (h *HaulSealHandoff) SealLeg(taskID string, leg int, sealNo, sealer string, tick int64) error
- func (h *HaulSealHandoff) StartLeg(taskID string, leg int, tick int64) error
- func (h *HaulSealHandoff) ArriveLeg(taskID string, leg int, observedSeal string, broken bool, tick int64) error
- func (h *HaulSealHandoff) ConfirmHandoff(taskID string, leg int, party, sealNo string, tick int64) (TransferRecord, error)
- func (h *HaulSealHandoff) InspectSeal(taskID string, leg int) (SealState, error)
- func (h *HaulSealHandoff) NextLeg(taskID string, leg int, tick int64) error
- func (h *HaulSealHandoff) QueryLeg(taskID string, leg int) (LegView, error)
- func (h *HaulSealHandoff) Snapshot() ([]byte, error)
- func (h *HaulSealHandoff) Restore(data []byte) error
- func (h *HaulSealHandoff) Stats() HandoffStats

行为与边界要求：
1. 未登记的运单、越界段号或跳段起运返回 HSH_LEG_ORDER，运单与段记录不改动。
2. 同一段重复施封返回 HSH_LEG_CLOSED，首次封号保持。
3. 同一票货内封号必须唯一，重复使用同一封号返回 HSH_SEAL_DUPLICATE，后一次施封不生效。
4. 段末观测封号与登记封号不一致返回 HSH_SEAL_MISMATCH，该段进入待查，不能开下一段。
5. 封条破损返回 HSH_SEAL_BROKEN，同样进入待查，不能靠再次确认绕过。
6. 只有单方确认时开启下一段返回 HSH_SINGLE_CONFIRM；确认必须是两方各一次，同一方重复确认只记一次。
7. 双方确认齐备与开启下一段在同一 tick 内原子完成，不允许出现确认已齐但段未开启、或段已开启但确认缺失的中间态。
8. 同一段重复确认按段号幂等：返回首次移交记录，移交计数不增加，也不覆盖首次确认方。
9. 封号比较忽略大小写但保留首尾空格：AB-12 与 ab-12 视为同一封号，AB-12 带尾空格与 AB-12 不匹配。
10. 已移交的段再次起运返回 HSH_LEG_CLOSED；段号必须按序推进，先开第 3 段再补第 2 段一律拒绝。
11. 快照保存每段的封号、封条状态、施封人与双方确认方；恢复后待查的段仍不能开下一段，已移交的段重复确认仍返回首次记录。

硬约束：双方确认与开启下一段在同一 tick 内原子完成，单方确认不得放行；同一段重复移交按段号幂等，只返回首次记录；封号在整票货内唯一，比较时忽略大小写、保留首尾空格；快照必须保存每段封号与确认方，恢复后待查状态不得丢失。

验收以 HaulSealHandoff 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
