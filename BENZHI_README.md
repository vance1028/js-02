# BENZHI_README

## 项目说明

- 项目：vance1028/js-02
- 项目用途：A self-contained Go backend that orchestrates battery-cabin inspections, repair work orders, spare-parts inventory and maintenance scheduling for an energy storage operations dispatch center. It implements the full business workflow: nightly inspection rotation, threshold-driven alerting, three-level work-order escalation, FCFS concurrency control for parts and maintenance windows, and failure recovery for interrupted inspection uploads and lost dispatch messages.
- Go 工具链：`golang:1.26`
- 前端工具链：无

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/dispatch

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-task-107-amd64 linux/amd64
./build_benzhi_docker.sh benzhi-task-107-arm64 linux/arm64
docker run -it benzhi-task-107-amd64:latest
docker run -it --platform linux/arm64 benzhi-task-107-arm64:latest
```

## 题目验证命令

1. 预期退出码 0：`go test ./internal/app -run TestScheduleLockNonOverlappingSucceeds -count=1 -v`
2. 预期退出码 0：`go test -buildvcs=false -count=1 ./...`
3. 预期退出码 0：`GOTOOLCHAIN=local go build ./... && GOTOOLCHAIN=local go vet ./...`

## Bug 复现

Bug 现象、触发步骤和完整错误信息见 `BUG_REPRO.md`。
