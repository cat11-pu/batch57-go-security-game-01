# batch57-go-safety-net-16 / sip_early_dialog_set

模块路径：gsb/batch57-go-safety-net-16
包名：task
实现文件：sip_early_dialog_set.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-16 导入实现）

## 题面

呼叫信令的安全隔离出了漏洞：一通呼叫同时在多个分支振铃，最后只留下一个早期对话，另一分支回来的 ACK 找不到对话被直接丢弃；主分支被 2xx 确认之后，其余分支居然还能继续发对话内请求，确认边界被绕过；重复到达的临时答复又凭空多出一个对话，分支数与对话数对不上。范围在模块 `gsb/batch57-go-safety-net-16` 的文件 `sip_early_dialog_set.go`，包名 `task`，核心类型 `SipEarlyDialogSet`，负责接收临时答复、确认与终止分支、处理 ACK、匹配对话、快照恢复与统计。

需要落地的公开入口：

NewSipEarlyDialogSet(maxDialogs int) *SipEarlyDialogSet
OnProvisional(callID, localTag, remoteTag string, cseq int, recordRoute []string) error
OnFinal2xx(callID, localTag, remoteTag string, cseq int) error
OnFinalNon2xx(callID, localTag string, cseq int) error
OnAck(callID, localTag, remoteTag string, cseq int) error
Match(callID, localTag, remoteTag string) (DialogView, error)
Branches(callID, localTag string) ([]DialogView, error)
State(callID, localTag, remoteTag string) (DialogState, error)
Terminate(callID, localTag, remoteTag string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() DialogStats

行为与边界：

1. 同一呼叫下每个远端标记生成一个独立早期对话，各自维护本地 CSeq 与路由集；三元组由呼叫编号、本地标记与远端标记组成，本地标记在呼叫内唯一，三元组原样比较，大小写不同视为不同对话。
2. 同一三元组的重复临时答复只更新本地 CSeq 与路由集，不新建对话；重复内容幂等，对话数不变。
3. 2xx 只确认一个分支：确认后其余早期对话立即转终止，之后这些分支的 ACK 与对话内请求一律报已终止。
4. 确认分支之外的分支收到 2xx 报已终止，不改变已确认分支；不属于本呼叫的 2xx 报对话不存在；同一分支重复 2xx 幂等，只确认一次。
5. 非 2xx 的 ACK 走事务路径，既不建立也不确认对话，事后查不到任何对话痕迹；对不存在的三元组回 ACK 报对话不存在。
6. 2xx 的 ACK 必须命中已确认对话，未确认或已终止时报对话不存在或已终止，不隐式补建。
7. 路由集按分支各自保存，临时答复携带的路由集只落到该分支，不与其他分支合并；确认后沿用被确认分支的路由集，未确认分支的路由集不参与后续匹配。
8. 本地 CSeq 单调递增：低于已记录值的临时答复按乱序拒绝，对话状态与原 CSeq 不变。
9. 早期对话总数受构造上限约束，达到上限后新的远端标记临时答复被拒并报上限错，已确认分支不受影响；已终止对话不再占用上限名额。
10. 终止幂等，重复终止返回同一结论；终止与确认都写会话审计，审计只增不改。
11. 已终止对话保留可查，匹配返回终止状态并带终止原因；已确认对话不能再被终止覆盖，重复终止只回到先前的终止结论。
12. 统计给出对话总数、确认数、终止数与拒绝数，计数只增不减；快照保住全部对话、路由集、本地 CSeq 与统计，恢复后分支判定与未中断时一致。

硬约束：对话创建与上限判定在同一临界区内原子完成；2xx 确认与其余分支终止一次落定；同一三元组幂等；上限取构造参数且固定。

验收以 SipEarlyDialogSet 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
