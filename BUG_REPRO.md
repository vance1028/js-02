# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

维护日历无法连续排班：已有窗口在 11:00 结束时，新窗口从 11:00 开始仍会被当作冲突并进入队列。请修复，使首尾相接但没有实际重叠的维护窗口都能正常锁定，同时继续拒绝真正重叠的窗口。

## 含 Bug 版本

- 仓库：vance1028/js-02
- 仓库地址：https://github.com/vance1028/js-02.git
- parent SHA：e45b88597ad32ccc4144b08526d4ec9d0cf84ba1

## 复现步骤

```bash
git clone -- https://github.com/vance1028/js-02.git bug-repro
cd bug-repro
git checkout --detach e45b88597ad32ccc4144b08526d4ec9d0cf84ba1
go test ./internal/app -run TestScheduleLockNonOverlappingSucceeds -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/app -run TestScheduleLockNonOverlappingSucceeds -count=1 -v
=== RUN   TestScheduleLockNonOverlappingSucceeds
    schedule_test.go:29: lock B: maintenance window overlaps an existing reservation: conflicts with win_10d0e87ebbd70b2f
--- FAIL: TestScheduleLockNonOverlappingSucceeds (0.00s)
FAIL
FAIL	dispatch.ejinabanner/internal/app	0.002s
FAIL

```

stderr：

```text
warning: internal/app/schedule_test.go has type 100755, expected 100644
warning: internal/app/schedule_test.go has type 100755, expected 100644

```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/app -run TestScheduleLockNonOverlappingSucceeds -count=1 -v
=== RUN   TestScheduleLockNonOverlappingSucceeds
    schedule_test.go:29: lock B: maintenance window overlaps an existing reservation: conflicts with win_994e81e1b1d60a13
--- FAIL: TestScheduleLockNonOverlappingSucceeds (0.01s)
FAIL
FAIL	dispatch.ejinabanner/internal/app	0.108s
FAIL

```

stderr：

```text
warning: internal/app/schedule_test.go has type 100755, expected 100644
warning: internal/app/schedule_test.go has type 100755, expected 100644

```

## 通过条件

定向测试证明首尾相接窗口可同时锁定，现有重叠排队行为保持正确；internal/app 相关测试和 go test ./... 全部通过。
