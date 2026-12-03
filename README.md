# batch57-go-game-other-03 / locale_plural_selector

模块路径：gsb/batch57-go-game-other-03
包名：task
实现文件：locale_plural_selector.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-03 导入实现）

## 题面

俄语版本上线当天，玩家背包的数量文案就大面积错位：两件物品和五件物品显示成了同一句“предметов”，本该分开的两种复数形式被合并；数量为零时文案又跳到另一条，和邻近语言对不上。译审还发现，某个数量段缺词条时界面直接报错留白，而不是退回通用文案；退款场景传入负数后，数量词也选错了。请在本工程的 gsb/batch57-go-game-other-03 模块中修复复数类别选择，文件名 locale_plural_selector.go，类型 LocalePluralSelector，核心对象是语言目录与复数类别表。

语言目录为每种语言登记它必需的复数类别与判定规则，词条按 zero、one、two、few、many、other 六类分别存放。选择文案时先由语言与数量算出类别，再按类别取词条；类别只由语言规则和数量共同决定，与数量是否等于一没有关系。译审要求缺类别能兜底、兜底也缺才算缺键，负数与小数各有明确归属，任何一次查询都要能重复得到同一结果。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewLocalePluralSelector() *LocalePluralSelector
- func (s *LocalePluralSelector) DefineLanguage(lang string, categories []string, rules []PluralRule) error
- func (s *LocalePluralSelector) SetEntry(lang, key, category, text string) error
- func (s *LocalePluralSelector) CategoryOf(lang string, count float64) (string, error)
- func (s *LocalePluralSelector) Select(lang, key string, count float64) (string, error)
- func (s *LocalePluralSelector) RequiredForm(lang string) ([]string, error)
- func (s *LocalePluralSelector) MissingForm(lang, key string) ([]string, error)
- func (s *LocalePluralSelector) Validate(lang string) error
- func (s *LocalePluralSelector) Reset(lang string)
- func (s *LocalePluralSelector) Stats() PluralStats
- func (s *LocalePluralSelector) Snapshot() ([]byte, error)
- func (s *LocalePluralSelector) Restore(data []byte) error

行为与边界：

1. DefineLanguage 登记语言标识、必需类别集合与判定规则；语言标识为空或规则不完整返回 ErrRuleInvalid，重复登记同一语言以最后一次为准并整体替换旧规则。
2. 未登记的语言调用任何接口都返回 ErrLangUnknown；已登记语言查询未登记的键返回 ErrEntryMissing。
3. 类别由语言规则与数量共同决定，同一语言下 2 与 5 必须落到不同类别：按俄语规则分别为 few 与 many，不能把所有非 1 的数量都归到 other。
4. 数量为零时同样按语言规则判定，俄语下落到 many 而不是 other，不能把零硬编码成通用类别。
5. 负数量先取绝对值再判定，负二与正二得到同一类别，不能因为符号不同落到 other。
6. 小数数量只允许落在 other，整数数量按规则表判定；无法判定的数量返回 ErrCountInvalid，不默认兜底。
7. SetEntry 的类别必须在语言声明的类别集合内，否则返回 ErrCategoryUnknown；文本为空返回 ErrEntryMissing；同一键同一类别重复登记以最后一次为准。
8. 词条可以登记到语言未声明的类别上，登记本身不报错，但查询不会命中该类别，仍按回退处理。
9. Select 命中类别但该类别没有词条时，回退到 other 的文本；只有 other 也缺才返回 ErrOtherMissing，不能直接报缺类别。
10. RequiredForm 返回该语言声明的必需类别，MissingForm 返回某键缺少的必需类别，两者都按稳定顺序返回且不改变任何状态。
11. Validate 检查规则与词条覆盖，缺 other 或规则互相矛盾返回 ErrOtherMissing 或 ErrRuleInvalid，校验失败不改动现有词条；Stats 只读汇总语言数、词条数与各类别覆盖数。
12. 快照保存规则表、类别集合与全部词条；Restore 后 CategoryOf、Select 与 MissingForm 的结果逐条一致，快照损坏返回 ErrInvalidSnapshot 且现场不变；Reset 清空指定语言并退回未登记状态。

硬约束有三类：类别只由语言规则与数量决定，同一输入重复查询结果必须一致；登记语言与写入词条要么整体生效要么整体不生效，并发读不能看到半个类别集合；快照必须完整带回规则表、类别集合与词条覆盖，恢复后的判定与恢复前逐条一致。

验收以 LocalePluralSelector 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
