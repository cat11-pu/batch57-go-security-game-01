# batch57-go-safety-other-08 / key_backup_usage_profile

模块路径：gsb/batch57-go-safety-other-08
包名：task
实现文件：key_backup_usage_profile.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-08 导入实现）

## 题面

机房搬迁演练结束后，恢复出来的密钥只能解密，不能再做包装，包装能力在备份清单里整段丢了；另一处清单把签名与验签并成了一种用途，加密与解密也被当成同义词；还有同一版本出现两份不同用途画像的情况，恢复时按哪一份都说不清。值班同事翻记录发现，范围筛选把多用途密钥裁成了交集，未知别名还被当成新用途静默收下。现在重做落在 gsb/batch57-go-safety-other-08 的 key_backup_usage_profile.go，类型 KeyBackupUsageProfile（包名 task），核心对象是密钥备份清单、密钥版本与用途画像。

对外方法按下面的签名来：

- func NewKeyBackupUsageProfile() *KeyBackupUsageProfile
- func (k *KeyBackupUsageProfile) RegisterVersion(keyID string, version int, usages []string) error
- func (k *KeyBackupUsageProfile) CreateManifest(scope []string) (Manifest, error)
- func (k *KeyBackupUsageProfile) MatchKeys(scope []string) ([]KeyRef, error)
- func (k *KeyBackupUsageProfile) Seal(manifestID string) error
- func (k *KeyBackupUsageProfile) Restore(manifestID, purpose string) (Grant, error)
- func (k *KeyBackupUsageProfile) UsageProfile(keyID string, version int) ([]string, error)
- func (k *KeyBackupUsageProfile) AuditEvents() []AuditEvent
- func (k *KeyBackupUsageProfile) Snapshot() ([]byte, error)
- func (k *KeyBackupUsageProfile) RestoreState(data []byte) error
- func (k *KeyBackupUsageProfile) Stats() ProfileStats

行为与边界要求：

1. 用途词表固定：encrypt、decrypt、sign、verify、wrap、unwrap、derive 七种；大小写与前后空白按归一处理，词表之外的写法返回 ErrUsageUnknown，整次登记失败。
2. 别名按固定表归一：enc 与 encrypt 视为同一用途，dec 与 decrypt、sig 与 sign、ver 与 verify 同理；sign 与 verify 不是别名，加密与解密也不是，任何归一都不得把不同语义合并。
3. 用途集合在登记后不可变，登记入口不提供追加或删减；要换用途只能登记新版本，新版本号必须大于该密钥已有的最大版本号，否则返回 ErrDuplicateVersion。
4. 同一密钥版本登记两次不同用途集合返回 ErrProfileConflict，原来那份保持不变；相同集合重复登记幂等成功，不产生第二条画像。
5. 每次登记写一条审计记录，记录密钥标识、版本与完整用途集合；登记与审计记录在同一次调用内原子提交。
6. 按范围建清单时，密钥版本只要与范围有交集就进入清单，但清单保存该版本的完整用途集合而不是交集；范围为空返回 ErrInvalidManifest。
7. 多用途密钥被单个用途选中时，清单仍保留该版本的全部用途，例如用途为 encrypt 与 unwrap 的密钥，范围只选 encrypt，清单画像仍含两者。
8. 范围与用途入参里的未知别名返回 ErrUsageUnknown，同一用途重复出现去重后处理；MatchKeys 只做核对，结果按密钥标识与版本升序稳定返回。
9. 封存后清单不可再改，重复封存返回 ErrManifestSealed，封存未知清单返回 ErrInvalidManifest；封存时把清单摘要写入审计记录。
10. 恢复必须声明目的，目的为空或不属于词表返回 ErrUsageUnknown；授予的用途是清单用途集合与目的的交集，交集为空返回 ErrUsageNotGranted。
11. 以 unwrap 为恢复目的时应允许并返回 unwrap 能力；尝试用清单外的用途恢复同样返回 ErrUsageNotGranted，且不写授予记录；恢复未封存清单返回 ErrInvalidManifest；每次成功恢复写审计记录。
12. 未知密钥或版本返回 ErrKeyNotFound；快照保存密钥登记、清单内容、封存标记与审计记录，坏快照返回 ErrInvalidSnapshot 且现场不变，恢复状态后 MatchKeys 与 Restore 的结果与中断前一致；Stats 汇总密钥数、版本数、清单数与审计记录数。

硬约束有四类：清单必须保存完整用途集合，任何范围筛选都不能把画像裁成交集；别名归一只能按固定表进行，语义不同的用途不得合并；用途登记、封存与恢复授予要么整体成功要么整体不生效，并发的登记与封存不能出现半份画像或半封清单；快照恢复要完整保留用途画像、封存标记与审计记录，坏数据不改动现场。第 3、7 条按上述口径处理，不得为了通过筛选而裁剪用途集合。

验收以 KeyBackupUsageProfile 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
