# batch57-go-safety-auth-02 / derived_credential_reaper

模块路径：gsb/batch57-go-safety-auth-02
包名：task
实现文件：derived_credential_reaper.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-auth-02 导入实现）

## 题面

换绑确认之后，旧设备派生的子凭据仍然能访问，旧终端一直在线；已经解除的绑定还能派生出新的子凭据；目标绑定凭空继承了源绑定的凭据；回放快照后派生关系丢失，失效状态也回到换绑前。代码集中在模块 gsb/batch57-go-safety-auth-02 的文件 derived_credential_reaper.go，包名 task，核心类型 DerivedCredentialReaper，职责是登记会话与设备绑定、管理派生凭据、在换绑确认时一次回收源绑定的全部子凭据，并保存派生关系。

对外入口（与实现文件保持一致）：

NewDerivedCredentialReaper(maxPerBinding int) *DerivedCredentialReaper
Open(sessionID, user, deviceKey string, tick int64) error
Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error)
Confirm(slipID, toProof string, tick int64) (Attachment, error)
Derive(sessionID, deviceKey, purpose string, tick int64) (Credential, error)
Authorize(sessionID, deviceKey, credentialID string, tick int64) error
CredentialsOf(sessionID, deviceKey string) ([]Credential, error)
Expire(tick int64)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 打开会话时登记用户与初始设备绑定，同一会话同一设备键只允许一条绑定；会话不存在返回 ErrSessionNotFound。
2. 子凭据只能从活跃绑定派生，派生时记录所属绑定、设备键、用途与派生 tick；设备键与绑定不符返回 ErrDeviceMismatch。
3. 每个绑定可派生的子凭据数量有上限，超过上限返回 ErrDeriveLimit，已有凭据不受影响。
4. 换绑先开迁移单，记录源设备键、目标设备键、开始 tick 与时限；同一会话同时只允许一张未完成迁移单。
5. 确认换绑时，源绑定的全部子凭据失效、源绑定解除、目标绑定激活必须在同一原子步骤完成，不能出现旧凭据已失效但绑定未解除的中间状态。
6. 确认之后旧设备派生的子凭据再访问返回 ErrCredentialRevoked；子凭据校验同时比对所属绑定代际与设备键。
7. 源绑定解除后，用源设备键再派生返回 ErrBindingReleased，已解除的绑定不能派生任何新子凭据。
8. 目标绑定的子凭据独立计数，不继承源绑定已经用掉的派生额度，也不继承源绑定的任何子凭据；目标绑定派生同用途凭据可以成功。
9. 确认与旧子凭据请求落在同一 tick 时，以请求开始时刻为准：确认之前开始的请求按确认前状态裁决，确认当时及之后开始的请求一律按失效处理。
10. 迁移单超过时限后确认返回 ErrSlipExpired，源绑定与旧子凭据保持原样，不产生半截换绑。
11. 按 tick 回收过期迁移单与过期凭据，重复回收幂等，不重复计数；统计中的失效、解除与派生数量与实际一致。
12. 快照保存绑定、派生关系与失效状态；恢复后旧子凭据仍然失效，目标绑定关系保持，非法快照返回 ErrInvalidSnapshot。

硬性约束：确认换绑对源绑定、源子凭据与目标绑定的改动必须原子，任何时刻读到的绑定状态都不能是半截；子凭据校验以绑定代际与设备键为准；同一迁移单的确认与同一凭据的回收必须幂等，重复执行不重复计数；快照必须带回派生关系与失效状态，恢复后与中断前一致。

验收以 DerivedCredentialReaper 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
