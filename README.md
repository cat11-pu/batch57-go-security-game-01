# batch57-go-game-other-16 / tutorial_hint_trigger

模块路径：gsb/batch57-go-game-other-16
包名：task
实现文件：tutorial_hint_trigger.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-16 导入实现）

## 题面

新手引导在测试阶段被反馈乱弹：教玩家打开地图的提示只满足一半条件就弹了出来；玩家反复走出又回到同一区域，一次性提示每次都再弹一遍；还有提示在求值之后把玩家的状态标记写脏了，后续的引导判断全乱；提示注册得太多时，新提示悄悄覆盖旧提示，旧提示再也没出现过。代码集中在模块 gsb/batch57-go-game-other-16 的文件 tutorial_hint_trigger.go，包名 task，类型 TutorialHintTrigger，职责是登记每条教学提示的必需状态标记、禁止状态标记与一次性标志，并按只读的状态快照求出当前可触发的提示。

对外入口（与实现文件保持一致）：

NewTutorialHintTrigger(maxHints int) *TutorialHintTrigger
Register(id string, required, forbidden []string, once bool) error
Evaluate(state StateFlags) []string
Explain(id string, state StateFlags) (Verdict, error)
MarkShown(id string, tick int64) error
Reset(id string) error
Shown(id string) (bool, error)
Hints() []HintView
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() HintStats

需要维持的行为与边界：

1. 构造时提示上限必须为正，否则返回 ErrHintLimit；注册数量达到上限后再注册返回 ErrHintLimit，已有提示与展示记录都不受影响。
2. Register 要求标识非空；重复注册同一标识返回 ErrHintExists；必需标记与禁止标记里出现空串或重复项，或者两类标记有交集，返回 ErrInvalidFlags，且不登记任何内容。
3. 注册成功的提示进入可触发候选，注册序号按登记顺序单调分配；枚举提示时按注册序号返回，顺序固定。
4. Evaluate 只读传入的状态快照：必需标记全部存在且禁止标记全部不存在时才判为可触发；求值不修改提示的展示记录，也不修改传入的快照。
5. 必需标记只满足一部分时不可触发；Explain 给出未满足的必需标记与被命中的禁止标记，便于定位，结论与 Evaluate 完全一致。
6. 没有必需标记的提示默认视为可触发，除非命中任一禁止标记；禁止标记优先于默认放行，求值与解释两个入口结果一致。
7. 一次性提示在 MarkShown 之后不再可触发，即使状态标记后来消失又重新出现也一样；非一次性提示 MarkShown 只记录展示，之后仍按条件求值。
8. 展示标记单调：只能从未展示变为已展示，重复 MarkShown 幂等，不改变标记；记录的最后展示 tick 不得小于上一次，回退的 tick 被忽略，只有显式 Reset 才回到未展示。
9. Reset 只对已登记的提示生效，清空展示标记与最后展示 tick，提示重新参与求值；对未登记标识调用 Reset 或 MarkShown 返回 ErrHintUnknown。
10. Evaluate 的返回名单按注册序号排列，与内部存储顺序无关；同一状态快照重复求值，名单与顺序逐项相同。
11. 快照保存每条提示的必需标记、禁止标记、一次性标志、展示标记、最后展示 tick 与注册序号；恢复非法快照返回 ErrInvalidSnapshot 且不改动现场，恢复后的求值结果与中断前一致。
12. 并发调用 Register、MarkShown、Reset 与 Evaluate 安全：登记与展示记录的改动原子生效，求值读到的是一份完整快照，不会看到半登记状态。

硬性约束：提示总数有上限，超限只能拒绝注册，不能顶掉已有提示；求值只读状态快照，绝不写回玩家状态；一次性展示标记单调，只有显式 Reset 才能回退；快照必须完整带回标记、一次性标志与展示记录，恢复后的求值与中断前一致。

验收以 TutorialHintTrigger 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
