# batch57-go-safety-sys-17 / mount_tree_clone

模块路径：gsb/batch57-go-safety-sys-17
包名：task
实现文件：mount_tree_clone.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-17 导入实现）

## 题面

主机加固组件把系统目录树克隆成独立挂载树后再附着到隔离位置，上线后出现怪事：源目录卸载，克隆树跟着一起消失；同一个克隆还能被附着两次，目标路径上的内容互相覆盖；审计里挂载点身份也对不上，克隆与附着的先后顺序一乱，目标路径上就留下两套同名目录。问题落在模块 `gsb/batch57-go-safety-sys-17` 的文件 `mount_tree_clone.go`，包名 `task`，核心类型 `DetachedTreeClone`，负责克隆树的独立引用、附着裁决与身份代次。

公开入口（签名与实现文件一致）：

NewDetachedTreeClone() *DetachedTreeClone
Clone(source string, flags uint64) (string, error)
AddMount(tree, path string) error
RemoveMount(tree, path string) error
Attach(tree, target string) error
Source(tree string) (string, bool)
Mounts(tree string) []string
Identity(tree, path string) (uint64, bool)
Detach(tree string) error
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`MountView{Path, Identity, Generation}`；`Snapshot` 保存克隆树、源引用、挂载点与附着标记；`Stats{Trees, Mounts, Attached, Detached, Released}`。树标识与路径用字符串表示，代次用整数表示，查询返回只读副本。

行为要求：

1. Clone 以源树当时的挂载情况创建独立树并返回树标识；源路径为空或源已不可用报 ErrSourceGone，失败时不留下半棵树。
2. 克隆持有独立引用：源树卸载后克隆树仍然可用，Mounts 与附着操作不受影响，不得跟着源树一起失效；源树的卸载与重建都不改写克隆里的挂载点。
3. 克隆完成后源树新增的挂载不出现在克隆里，克隆只保留创建时刻的挂载视图，后续源树变化不追写。
4. 克隆在附着前不可见，未附着的树只能做本地查询与挂载增删，不能作为对外路径被访问。
5. 一次克隆只允许附着一次，第二次附着报 ErrAlreadyAttached；未附着的树执行卸载报 ErrNotDetached。
6. 克隆树内每个挂载点按代次分配身份，源树同名的新挂载不复用旧身份，Identity 查询能区分新旧代次。
7. AddMount 对同一路径重复添加幂等，不重复计数，挂载计数按路径去重后给出；RemoveMount 对不存在路径报 ErrMountNotFound，未知树报 ErrTreeNotFound。
8. Detach 只解除附着并保留树与挂载点，但一次克隆只允许附着一次，解除后再次附着仍报 ErrAlreadyAttached。
9. 越权附着按权限拒绝并写审计事件，拒绝不改变已有附着状态，也不产生可见路径。
10. Source 查询未知树报 ErrTreeNotFound 并返回空；Mounts 按加入顺序返回只读副本，未知树返回空。
11. 快照保存克隆树、源引用、挂载点代次与附着标记；恢复带已附着标记的快照报 ErrInvalidSnapshot，重复恢复幂等。
12. 克隆、附着、解除与恢复原子生效；并发附着同一克隆只有一个成功，其余报 ErrAlreadyAttached，不允许两个目标同时挂载，失败一侧回滚已产生的中间状态。

硬约束三类：克隆持有独立引用，源树卸载与新增都不影响克隆；一次克隆只附着一次，附着与解除幂等；快照恢复保留挂载点与代次，克隆失败整棵树释放。

 所有状态迁移、错误码与计数都必须能在单元测试里复现。验收以 DetachedTreeClone 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
