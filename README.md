# batch57-go-safety-other-03 / tenant_cache_replica_guard

模块路径：gsb/batch57-go-safety-other-03
包名：task
实现文件：tenant_cache_replica_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-03 导入实现）

## 题面

跨集群复制上线后，值班同事在灰度环境里看到一次不该出现的串读：租户 A 的缓存副本复制到目标集群后，目标集群用同一个缓存键把租户 A 的条目返回给了租户 B。把副本重新对一遍时又发现，复制信封里的租户字段在中间环节被改写，目标集群照样接纳；另有一批落后于本租户失效水位的副本仍在对外返回旧条目。这一串现象在灰度里复现了两次，每次都能把条目送到错误的租户手里。现在重做落在 gsb/batch57-go-safety-other-03 的 tenant_cache_replica_guard.go，类型 TenantCacheReplicaGuard（包名 task）。

对外方法按下面的签名来：

NewTenantCacheReplicaGuard(localCluster string) *TenantCacheReplicaGuard
Replicate(env ReplicaEnvelope) error
Admit(replicaID string) error
Get(tenant string, key string) (string, error)
SetWatermark(tenant string, seq uint64) error
Promote(replicaID string, epochProof EpochProof) error
Demote(replicaID string) error
AuditEvents() []AuditEvent
Stats() Stats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. 复制信封必须携带来源集群、租户、代际与归属摘要；任一字段缺失，或摘要与内容对不上，返回 ErrOwnershipMismatch，且不落任何条目。
2. Admit 按信封重算归属摘要再比对，不一致返回 ErrOwnershipMismatch；同一副本重复接纳幂等，不重复写入；同一副本标识对应不同信封返回 ErrAdmitConflict。
3. 键空间按租户分区：Get 只命中该租户分区内的条目；用租户 B 去读租户 A 的条目返回 ErrTenantMismatch，且不返回条目值；同一租户内不同键互不影响，分区在接纳时就已确定。
4. 来源集群与目标集群的租户标识相同但代际不同时，按集群、租户、代际三者的复合身份区分，不能合并成同一个租户；跨代际的读取按租户不匹配处理，不得命中。
5. SetWatermark 记录该租户的失效水位；副本水位落后于水位时只读，Get 返回 ErrReplicaLagging，不返回旧条目；水位追平后恢复可读；水位只针对本租户推进，不能借用其他租户的水位。
6. 只读副本上写入新条目返回 ErrReplicaReadOnly；只读状态只随水位追平解除，不因其他操作解除。
7. Promote 要求出示代际证明，证明里的代际落后于当前代际返回 ErrEpochStale；证明与副本不符返回 ErrOwnershipMismatch。
8. 主副本切换必须先完成代际握手：Promote 成功后旧副本被降级，旧副本此后的写入一律拒绝；Demote 可重复调用，结果一致。
9. 复制进行到一半发生主副本切换时，来自旧源集群的写入必须拒绝并返回 ErrEpochStale；已经复制到目标集群的条目保持只读，直到该租户水位追平，不得因为切换完成就被当成可读。
10. 未知缓存键返回 ErrKeyNotFound；未知租户的读取不创建分区，也不暴露其他租户是否存在。
11. 审计事件按发生顺序追加，保留每次接纳、拒绝、水位推进与切换的来源集群、租户、代际与结果。
12. Snapshot 保存副本归属、每租户水位、条目归属与只读标记；Restore 后 Get 与各种拒绝行为与之前一致；恢复后副本的只读标记与水位必须落在同一代际上；快照损坏返回 ErrInvalidSnapshot。

硬约束：接纳与拒绝必须原子，拒绝时不留半个条目、不改水位；同一副本重复接纳幂等，同一信封重放结果一致；快照保留归属与水位，恢复后逐条可比对。

验收以 TenantCacheReplicaGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
