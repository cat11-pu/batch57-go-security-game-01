# batch57-go-game-other-02 / locale_placeholder_router

模块路径：gsb/batch57-go-game-other-02
包名：task
实现文件：locale_placeholder_router.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-02 导入实现）

## 题面

新赛季上线的第一天，玩家反馈奖励文案串了位：本该显示“获得 1200 金币”的句子，变成了“1200 获得 金币”，角色名字的位置被塞进了奖励数量。排查发现译文为了贴合当地语序把占位符顺序调了，渲染代码却按出现顺序取值；另一处更糟，调用方少传了奖励数量，句子照样渲染出来，空串直接落在玩家名字的位置上。现在重做落在 gsb/batch57-go-game-other-02 的 locale_placeholder_router.go，类型 LocalePlaceholderRouter（包名 task）。

对外方法按下面的签名来：

Register(tag string, key string, template string) error
Compile(tag string, key string) error
Render(tag string, key string, args map[string]string) (string, error)
Placeholders(tag string, key string) ([]string, error)
MissingArgs(tag string, key string, args map[string]string) ([]string, error)
ExtraArgs(tag string, key string, args map[string]string) ([]string, error)
SetNumberFormat(tag string, decimal string, group string) error
Unregister(tag string, key string)
Keys(tag string) []string
Stats() Stats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. Register 登记语言标识、词条键与模板；花括号不成对返回 ErrUnbalancedBrace，模板为空或语法非法返回 ErrTemplateInvalid，重复登记覆盖旧模板并把该键退回未编译状态。
2. Compile 解析模板，得到命名占位符声明集合与转义对；键未登记返回 ErrKeyMissing；解析失败返回 ErrTemplateInvalid，并保留上一次成功的编译结果，不产生半个声明集合。
3. Render 按名字绑定参数，占位符在句中位置怎么调换都不影响取值，同一份参数在任意语序下得到同一条输出；输出里只出现绑定后的取值，不保留花括号本身。
4. 参数集合与声明集合必须完全一致：少传返回 ErrArgMissing，多传返回 ErrArgExtra，两者都在渲染前拒绝，失败时返回空串，不产出半成品文本。
5. 同一占位符在模板里出现两次只算一个参数、只绑一次值，两处都用同一个值；不得要求调用方传两次，也不得把它算成两个不同名字。
6. Placeholders 返回去重后的声明集合，按首次出现顺序排列；转义对不计入声明集合。
7. 成对转义花括号按字面量原样输出，不进入声明集合，也不因为没传对应参数而失败；只有落单的花括号才报 ErrUnbalancedBrace。
8. MissingArgs 与 ExtraArgs 只做核对、不改变任何状态，结果按字典序稳定返回；两者都为空表示可以渲染；词条尚未编译时两个查询同样返回 ErrKeyMissing，不去猜声明集合。
9. SetNumberFormat 为该语言设定小数分隔符与分组符；数字参数按该语言格式化后再绑定，非数字参数原样输出；分隔符长度为 1 且两者不同，否则返回 ErrNumberFormat。
10. Render 之前必须 Compile，未编译的词条返回 ErrKeyMissing；Compile 对同一模板可重复调用，结果一致；模板里出现位置式写法（如 {0}）时返回 ErrPlaceholderUnknown，不当作命名占位符处理。
11. 渲染成功一次，该键的渲染计数加一；渲染失败不改变计数与任何状态。
12. Snapshot 保存模板原文、声明集合、转义对与各键渲染计数；Restore 后 Placeholders 与 Render 结果一致；快照损坏返回 ErrInvalidSnapshot。

硬约束：渲染要么完整成形要么整体拒绝，失败不留半成品也不改计数；同一占位符只绑一次值，重复编译与重复渲染幂等；快照必须保留模板声明与转义对，恢复后逐条一致；数字格式化只影响数字参数的呈现，不改变参数集合的一致性判定。

验收以 LocalePlaceholderRouter 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
