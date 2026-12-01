# V2.0 · I-V23.P4 前视访问静态守卫（E-V23-2）· agent 仓登记

- 会话/任务：`W1-00-EVIDENCE-GATE`（门禁实现归口）；设计点 `I-V23.P4`，验收 `E-V23-2`
- 登记日：2026-12-01（同日接入 W1-00 证据门禁）
- 本会话文件域：`internal/repoguard/no_future_access_test.go`、`internal/repoguard/v2_evidence_test.go`、
  `reports/v2/COVERAGE.md`、`reports/v2/COVERAGE.d/w1-00-evidence-gate.md` 与本编号的证据目录

## [T] 单测证据

- `E-V23-2` — 前视访问静态守卫 `TestNoFutureAccess`（agent 腿）：以 go/ast 判「计算路径取用了晚于决策时点的数据」三类形态 —— FA-1 未来元素下标（`xs[i+1]`）、FA-2 未来窗口切片（`xs[i+1:]`）、FA-3 墙钟参与判定（`time.Now()` 进比较 / Before/After/Sub 等）；扫描 `pkg/ai/evolution` + `pkg/ai/factor` + `pkg/ai/gene_pool` 的 10 个生产文件、89 个函数/方法/闭包（进化评分、因子池、基因池选择）；判据 `go test ./internal/repoguard -run TestNoFutureAccess -v`（自检腿被同一命令覆盖）。1 处命中经裁决为白名单（`population.go:Remove` 的摘元素写法，理由与复核条件见守卫的 `noFutureAllow`）；破坏验证（独立 worktree 注入 `genes[i+1:]` → 红 → 还原 → 绿，前后 SHA256 逐字节一致）见本编号证据目录的 `mutation.log`

## 备注（不计入登记）

本仓 `internal/repoguard` 此前只有结构性护栏（`storage_import_test.go`），没有证据门禁；
本次接入后，`reports/v2/` 下所有 `E-*` 目录都必须有且只有一条登记。
