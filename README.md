# batch57-go-safety-net-18 / sip_cseq_watermark

模块路径：gsb/batch57-go-safety-net-18
包名：task
实现文件：sip_cseq_watermark.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-18 导入实现）

## 题面

运维在通话记录里发现两段异常：一段对话的挂机请求带着比之前更小的序号，系统照样执行并挂了机；另一段里两个不同请求用了同一个序号，第二个被当成新事务推进了水位，随后到达的合法请求全被拒。还有终端在挂机之后继续发请求，系统仍在处理。请在本工程的 gsb/batch57-go-safety-net-18 模块中修复对话内序号水位，文件名 sip_cseq_watermark.go，类型 SipCseqWatermark，核心对象是每个方向独立的序号水位。

每个对话的每个方向各自维护一个水位：新请求的序号必须严格大于该方向上一次的值，才被接纳并推进；等于上一次值按重复拒绝，不推进；小于上一次值按回退拒绝。确认消息不推进水位，但它的序号必须等于被确认请求的序号。挂机请求与重新发起的请求共用同一个水位，不各自单独计数。对话终止时水位冻结，此后任何请求都拒绝，并写一条审计记录。

话务量上来之后，一条对话里两个方向同时在跑。任何时刻都要能回答：该方向的水位是多少、最后被确认的请求序号是多少、这条对话是否已经终止。三者对不上，就会出现旧请求被执行，或者合法请求被误拒。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewSipCseqWatermark() *SipCseqWatermark
- func (s *SipCseqWatermark) Admit(dialogID, dir, method string, cseq uint32) error
- func (s *SipCseqWatermark) Watermark(dialogID, dir string) (uint32, error)
- func (s *SipCseqWatermark) AcceptAck(dialogID string, cseq uint32) error
- func (s *SipCseqWatermark) LastAck(dialogID string) (uint32, error)
- func (s *SipCseqWatermark) IsTerminated(dialogID string) bool
- func (s *SipCseqWatermark) Reset(dialogID string) error
- func (s *SipCseqWatermark) Terminate(dialogID string) error
- func (s *SipCseqWatermark) Violations(dialogID string) []AuditEntry
- func (s *SipCseqWatermark) Stats() CseqStats
- func (s *SipCseqWatermark) Snapshot() ([]byte, error)
- func (s *SipCseqWatermark) Restore(data []byte) error

行为与边界要求：
1. 未登记对话的接纳与查询返回 ErrDialogNotFound，不建立任何水位。
2. 首个请求在任一方向都直接接纳，并把该方向水位设为请求序号。
3. 序号等于该方向水位返回 ErrCSeqDuplicate，水位不推进，也不能被当成一次新事务。
4. 序号小于该方向水位返回 ErrCSeqBackwards，水位不变，旧请求不得执行。
5. 序号严格大于水位时接纳并推进；两个方向互不影响，一侧推进不改变另一侧。
6. 挂机请求与重新发起的请求共用同一水位，不会各自单独计数。
7. 确认消息的序号必须与最近接纳的请求序号相等，否则返回 ErrAckMismatch；确认本身不推进水位。
8. 确认消息的序号小于当前水位、但恰好等于被确认请求的序号时仍应接受，且水位保持不动。
9. 对话终止后水位冻结，查询返回封存值，再接纳任何请求返回 ErrDialogTerminated 并记一条审计。
10. Reset 只允许作用于未终止的对话；对已终止对话重置返回 ErrDialogTerminated，封存值不变。
11. 同一对话同一方向的并发请求只有一个能推进水位，其余按重复或回退拒绝。
12. 快照保存每个方向的水位、最后被确认的请求序号与终止标记；恢复后继续接纳的结果和未中断时一致；非法快照恢复返回 ErrInvalidSnapshot，水位与终止标记不变。

硬约束：每个方向独立水位；严格大于才推进；重复不推进也不改事务；确认不推进且必须与请求序号匹配；终止后水位封存并拒绝一切请求。

验收以 SipCseqWatermark 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
