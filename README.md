# batch57-go-game-other-07 / ime_candidate_pager

模块路径：gsb/batch57-go-game-other-07
包名：task
实现文件：ime_candidate_pager.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-07 导入实现）

## 题面

游戏内聊天框的内嵌输入法在长候选上翻页出了问题：末页再往下翻会跳回第一页，组队频道里连着选错三次；删掉当前候选后光标停在一个空位置上，回车确认送出的是前一个词；把每页条数从五条改成十条后，原来第二页的第一项落到了新第一页的中间，光标位置怎么都对不上。现场还发现候选总数超过硬上限时整批被悄悄收下，删空之后翻页直接报错。现在重做落在 gsb/batch57-go-game-other-07 的 ime_candidate_pager.go，类型 ImeCandidatePager（包名 task），核心对象是游戏聊天候选序列与分页游标。

对外方法按下面的签名来：

- func NewImeCandidatePager(maxCandidates, pageSize int) *ImeCandidatePager
- func (p *ImeCandidatePager) Load(compID string, candidates []string) error
- func (p *ImeCandidatePager) PageSize(n int) error
- func (p *ImeCandidatePager) Next() (Page, error)
- func (p *ImeCandidatePager) Prev() (Page, error)
- func (p *ImeCandidatePager) Current() (Page, error)
- func (p *ImeCandidatePager) Select(index int) (string, error)
- func (p *ImeCandidatePager) Remove(index int) error
- func (p *ImeCandidatePager) Cursor() int
- func (p *ImeCandidatePager) Total() int
- func (p *ImeCandidatePager) Snapshot() ([]byte, error)
- func (p *ImeCandidatePager) Restore(data []byte) error
- func (p *ImeCandidatePager) Stats() PagerStats

行为与边界要求：

1. Load 以组字编号绑定一份候选序列，编号为空或候选为空返回 ErrCandidateEmpty；同一编号重复装载覆盖旧内容并把游标归零；未装载的编号调用其余入口返回 ErrCompositionUnknown。
2. 候选总数有硬上限，一次装载超过上限返回 ErrCandidateLimit，整批都不进入，已有内容保持不变。
3. 页大小必须为正整数，零或负数返回 ErrPageSizeInvalid，原页大小与当前页保持不变。
4. 游标是全局序号而不是页内序号，Current 返回包含游标的那一页，页内位置由全局序号与页大小算出。
5. 末页再 Next 停在末页，不回到首页，返回的页与 Current 一致并带钳制标记；首页 Prev 同样停住；空候选集翻页返回空页而不报错。
6. 游标越界或候选已被删空时 Select 返回 ErrCursorOutOfRange；Select 成功按全局序号取词，并把游标移到该项。
7. Remove 删除当前项后游标指向原位置的下一项；删掉末项后游标前移一位，页号跟随全局序号变化，不能沿用删除前算出的页。
8. 页大小变更后按全局序号重算游标，原来第二页的首项可能成为新第一页的中间项，Select 仍按全局序号取词；变更页大小不清空候选，也不改变游标所指的那一项。
9. 页内条目按候选原始顺序输出，不重排、不去重；相同候选与相同操作序列每次翻页得到同一结果。
10. 页号从一开始计数，页数按候选总数与页大小向上取整；候选删空后页数为零、游标为负一，Next 与 Prev 仍返回空页。
11. 快照保存组字编号、候选序列、游标与页大小；恢复后 Cursor、Total 与 Current 的结果与快照一致，坏快照返回 ErrInvalidSnapshot 且现场不变。
12. Stats 汇总候选总数、页大小、当前页号、页数、翻页次数与钳制次数，计数只在实际动作成功后增加。

硬约束有四类：翻页到边界只能钳制不能回绕，游标始终指向存在的项或空集；页大小变更与游标重算要么一起生效要么都不生效，不能出现页已换、游标还停在旧位置的半状态；快照恢复要完整保留候选、游标与页大小，坏数据不改动现场；候选总数上限是硬预算，装载、删除与页大小变更都不能突破。第 7、8 条按上述口径处理，不得把游标当成页内下标，也不得在边界处静默回绕。

验收以 ImeCandidatePager 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
