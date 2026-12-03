# batch57-go-game-other-05 / locale_modpack_merger

模块路径：gsb/batch57-go-game-other-05
包名：task
实现文件：locale_modpack_merger.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-05 导入实现）

## 题面

完成两个模组补丁后，同一句引导文案在主菜单和设置界面显示成了两个版本：谁生效取决于谁先装载，重新进入一次顺序又变；把覆盖版本卸载后，旧译文仍然留在界面上；依赖里写了不存在的包，装载居然也成功了；同一台机器上新旧两个补丁各留了一半词条，两个界面读同一条目却给出不同结果，说明生效来源没有统一裁决。问题落在 gsb/batch57-go-game-other-05 的 locale_modpack_merger.go，包名 task，核心类型 LocaleModpackMerger，负责把基础语言目录与多个模组包合并成一张稳定的词条视图。

公开接口按下面签名：
- func NewLocaleModpackMerger(maxPacks, maxEntriesPerPack int) *LocaleModpackMerger
- func (m *LocaleModpackMerger) LoadBase(entries map[string]string) error
- func (m *LocaleModpackMerger) AddPack(id string, priority int, entries map[string]string, requires []string) error
- func (m *LocaleModpackMerger) RemovePack(id string) error
- func (m *LocaleModpackMerger) Resolve(key string) (string, string, error)
- func (m *LocaleModpackMerger) Sources(key string) []string
- func (m *LocaleModpackMerger) Packs() []string
- func (m *LocaleModpackMerger) SetPriority(id string, priority int) error
- func (m *LocaleModpackMerger) Missing(id string) ([]string, error)
- func (m *LocaleModpackMerger) Snapshot() ([]byte, error)
- func (m *LocaleModpackMerger) Restore(data []byte) error
- func (m *LocaleModpackMerger) Stats() Stats

行为与边界：
1. 基础目录未装载时 AddPack 与 Resolve 返回 ErrBaseMissing；基础目录只装载一次，装载后词条视图立即可查，基础词条只作兜底来源，不参与优先级比较。
2. 包标识重复返回 ErrPackDuplicate，不覆盖已有包；优先级取整数，取值边界由构造参数约定，越界返回 ErrPriorityInvalid，包集合与视图都不变。
3. requires 里的每个包都必须已装载，缺失时返回 ErrPackMissing，整个包不生效，不能只装一半；依赖列表里的重复项按一项处理，不放大依赖关系。
4. 装载使依赖成环时返回 ErrPackCycle，整批拒绝：包集合、依赖与视图保持原样，不留下半份词条，环上涉及的包名按字典序返回。
5. 同一键被多个包覆盖时高优先级胜出；优先级相同则按包标识字典序靠前胜出，与装载先后无关，同一组包重复查询结果稳定。
6. 卸载高优先级包后立即重算，被它覆盖的键回退到次高来源，而不是直接回到基础目录。
7. 卸载后没有任何包覆盖的键回退基础目录；基础目录也没有该键时 Resolve 返回 ErrKeyMissing，第二返回值为空。
8. 仍被其他包依赖的包不允许卸载，返回 ErrPackMissing 且视图不变，不能留下悬空依赖；卸载不存在的包同样返回 ErrPackMissing。
9. SetPriority 成功后立即重算视图，来源顺序随之变化，优先级变化不改变包的依赖关系与词条内容；未知包返回 ErrPackMissing，越界返回 ErrPriorityInvalid。
10. Missing 返回该包依赖链上缺失的包标识，按字典序排列，重复依赖不重复列出同一个包；依赖全部满足时返回空列表，未知包返回 ErrPackMissing。
11. Sources 返回覆盖该键的模组包标识，按优先级从高到低、同优先级按标识字典序排列，不包含基础目录，同一键两次查询的来源列表保持一致；Resolve 的第二返回值为空串表示来自基础目录。
12. 快照保存基础目录、包集合、优先级、依赖、各包词条与生效来源；Restore 之后 Resolve、Sources 与 Missing 与快照前一致，各包依赖关系仍可直接查询，非法快照返回 ErrInvalidSnapshot；包数量或单包词条数超过构造上限时整包拒绝，已有视图不变。

验收以 LocaleModpackMerger 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
