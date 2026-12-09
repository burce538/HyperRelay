# HyperRelay 功能与测试资料导航

本文说明业务功能文档、测试脚本和验收记录的用途、路径及基本使用方法。仓库文档目录是 `docs/`。涉及真实浏览器、Master、Node、SQLite 或系统命令的业务验收必须在 Linux 测试环境执行；不要把生产库或共享测试实例当作隔离测试库。

## 先看哪份文档

| 资料 | 路径 | 用途 |
| --- | --- | --- |
| 旧前端功能与业务关联说明 | [`docs/LEGACY_FRONTEND_FUNCTIONAL_SPEC.md`](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md) | 说明 19 个业务页面的字段、操作、显示条件，以及关联的上游配置、下游业务、API 和数据对象。用于确认“功能应该是什么”。 |
| 功能测试覆盖矩阵 | [`docs/LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md) | 将功能编号逐项关联到现有可执行测试脚本及测试函数。用于查找“由哪个脚本覆盖”。 |
| 功能测试验收手册 | [`docs/LEGACY_FRONTEND_ACCEPTANCE.md`](LEGACY_FRONTEND_ACCEPTANCE.md) | 按编号列出操作步骤、通过条件、所需数据和跨页面检查。用于实际逐项执行并记录“本次是否通过”。 |
| 新版前端功能对照审查 | [`docs/NEW_FRONTEND_FUNCTION_PARITY_AUDIT.md`](NEW_FRONTEND_FUNCTION_PARITY_AUDIT.md) | 记录新版前端与旧功能基线的差异检查及修复复核。它是审查报告，不替代逐项验收。 |
| 浏览器回归结果汇总 | [`frontend/tests/RESULTS.md`](../frontend/tests/RESULTS.md) | 保存历次新版浏览器回归、页面检查和修复结果摘要。历史结果不代表当前工作区或后续构建自动通过。 |

## 测试脚本分层

| 脚本/入口 | 位置 | 能验证什么 |
| --- | --- | --- |
| Go 单元与安全回归 | `go test -count=1 ./cmd/... ./internal/... ./pkg/...` | 验证主控服务/API/鉴权/计费、隧道 mTLS 与预算、转发引擎 PROXY/Failover、节点代理等核心逻辑（含 P0/P1/P2 专项回归单测）。部分 UDP 时钟/ICMP 与目录 `fsync` 用例依赖 Linux 环境，完整包验证建议在 Linux 下执行。 |
| 覆盖矩阵结构审计 | `frontend/tests/legacy_suite.py audit` | 检查功能说明中的 19 个页面、关联入口和覆盖表引用是否能对应到现存脚本函数或 19 个站点脚本。此命令不启动服务、不调用业务 API，也不表示业务已通过。 |
| Linux 测试编排器 | `frontend/tests/legacy_suite.py run` | 汇总运行站点回归、浏览器回归、验证码集成、手册一致性回归（`manual-parity`）及纳入编排的详细业务脚本；写出逐组结果、日志和 `summary.json`。它不是 150 组手册验收项的一键替代。只接受 Linux，测试夹具必须标为隔离实例。 |
| 兼容入口 | `scripts/tests/full_system_suite/run_all_stations.js --legacy` | 将后续参数转交给 `legacy_suite.py run`。不带 `--legacy` 时只运行 19 个站点回归。 |
| 19 站业务回归 | `scripts/tests/full_system_suite/run-linux.sh` | 运行 `station1` 至 `station19`。每站建立自己的临时 Master 和 SQLite 数据库；覆盖认证、商城、规则、设备、管理、推送、仪表盘、出站代理与在线文档等站点流程。第 9、12 站使用受控集成服务，第 18 站启动真实 Linux Node。 |
| 浏览器回归 | `frontend/tests/run-linux.sh`、`frontend/tests/regression.mjs` | 构建或复用控制台，在临时端口和临时 SQLite 数据库启动隔离 Master，再由浏览器执行新版控制台回归。脚本结束时会清理自己的临时服务与数据库。 |
| 手册一致性 E2E | `frontend/tests/manual_parity_e2e.mjs` | 在临时 SQLite 与隔离 Master 上用本机 Chrome/Chromium 验证 `/docs/`、注册/登录、资料、主题与公告 XSS 防护、设备组策略、转发规则批量/SSRF 以及实时节点等 7 组关键路径。 |
| 详细业务脚本 | `frontend/tests/*_live.py` | 按覆盖表中的函数名执行规则、账户、套餐、列表、探针、支付/通知受控流程、终端和 Node 更新等业务用例。大多数脚本要求预先准备相应的隔离 Linux 实例、测试账号、节点和回显服务。 |
| 验证码浏览器夹具 | `frontend/tests/captcha_fixture_browser.py` 与 `internal/master/api/captcha_registration_test.go` | 由 Go API 测试启动实际注册 API，并用浏览器完成验证码及邀请码注册流程。 |

`coverage_live.py`、`client_live.py` 等详细脚本不是相互独立的空库测试；运行前置条件和各脚本负责的功能编号见覆盖矩阵中的“Linux 复跑”一节。尤其是 `maintenance_live.py`，需要按 `terminal`、`bad`、`good`、`batch`、`all` 阶段准备不同实例和升级包。

## 在 Linux 上执行

从仓库根目录运行。先审查覆盖关系：

```bash
python3 frontend/tests/legacy_suite.py audit
```

只运行不依赖业务夹具的站点、浏览器、验证码和手册一致性集成：

```bash
node scripts/tests/full_system_suite/run_all_stations.js --legacy \
  --only stations browser captcha manual-parity \
  --output /tmp/hyperrelay-run-$(date +%Y%m%d-%H%M%S)
```

运行所有详细业务用例前，先按覆盖矩阵准备测试实例，并创建一个新的 JSON 文件，例如 `/opt/hyperrelay/test-fixtures.json`：

```json
{
  "client-admin": "/opt/hyperrelay/fixtures/client-admin",
  "coverage": "/opt/hyperrelay/fixtures/coverage",
  "pending": "/opt/hyperrelay/fixtures/pending",
  "list-parity": "/opt/hyperrelay/fixtures/list-parity",
  "parity": "/opt/hyperrelay/fixtures/parity",
  "probe": "/opt/hyperrelay/fixtures/probe",
  "audit-fixes": "/opt/hyperrelay/fixtures/audit-fixes",
  "spec-repairs": "/opt/hyperrelay/fixtures/spec-repairs",
  "maintenance": {
    "terminal": "/opt/hyperrelay/fixtures/maintenance-terminal",
    "bad": "/opt/hyperrelay/fixtures/maintenance-bad",
    "good": "/opt/hyperrelay/fixtures/maintenance-good",
    "batch": "/opt/hyperrelay/fixtures/maintenance-batch",
    "all": "/opt/hyperrelay/fixtures/maintenance-all"
  }
}
```

每个夹具目录都要有 `config.json`，至少将 `root` 指向专用测试 Master、设置 `isolated: true`，并配置该脚本需要的测试数据。编排器会拒绝未标记隔离、未指定端口、使用 `18888` 的 Master。夹具目录、Master、数据库、Node、浏览器和回显服务的准备条件详见 [`LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md)。

执行完整套件：

```bash
node scripts/tests/full_system_suite/run_all_stations.js --legacy \
  --fixtures /opt/hyperrelay/test-fixtures.json \
  --output /opt/hyperrelay/results/run-$(date +%Y%m%d-%H%M%S)
```

也可以直接调用编排器：

```bash
python3 frontend/tests/legacy_suite.py run \
  --fixtures /opt/hyperrelay/test-fixtures.json \
  --output /opt/hyperrelay/results/run-$(date +%Y%m%d-%H%M%S)
```

`--output` 必须是一个尚不存在的新目录。需要定向重跑时，用 `--only` 指定一项或多项，例如 `--only probe maintenance`；完整选项由 `legacy_suite.py run --help` 列出。任一失败、跳过、缺少结果或未完成站点都会使编排器返回非零状态。结果目录包含各组日志、JSON 结果和 `summary.json`；先查汇总，再根据失败组打开对应日志。

## 如何完成并记录验收

### 以后采用的全量验收流程

全量验收按“功能基线、覆盖审计、隔离环境、自动化回归、专项用例、逐项签收、证据归档”的顺序执行。**不把单个脚本退出码当成全部功能通过**：150 组验收项仍须逐项实际执行、取得本轮证据，再更新验收手册。

1. **确定范围和版本。** 从 [`LEGACY_FRONTEND_FUNCTIONAL_SPEC.md`](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md) 确认 19 个页面及关联业务；从 [`LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md) 找到主用例和编辑专项对应的脚本。记录本轮 Git 版本、Master/Node/前端构建摘要、测试时间和环境。
2. **建立 Linux 隔离环境。** 使用本轮专用 Master、SQLite、账号、Node、回显服务及受控集成端点。测试实例必须与共享服务和生产数据隔离；严禁把共享测试实例或生产实例用作清库、批量删除、重置或资金验收目标。开始前备份要保留的数据，记录数据库路径和测试范围。
3. **检查用例映射。** 执行 `python3 frontend/tests/legacy_suite.py audit`。它只验证功能章节与脚本引用结构，不会执行页面业务。
4. **跑通通用回归。** 先执行 Go 单元测试、19 站 Linux 回归、新版浏览器回归、验证码集成和手册一致性 E2E；如果本轮不使用全量编排器，也可分别运行 `scripts/tests/full_system_suite/run-linux.sh`、`frontend/tests/run-linux.sh` 与 `node frontend/tests/manual_parity_e2e.mjs`。确认各站无失败、跳过或未完成，并保存终端输出和结果文件。
5. **逐项执行专项功能。** 按覆盖矩阵运行 `client_live.py`、`admin_live.py`、`acceptance_edits_live.py`、`coverage_live.py`、`pending_live.py`、`list_parity_live.py`、`parity_fixes_live.py`、`probe_metrics_live.py`、`audit_fixes_live.py`、`spec_repairs_live.py`、`maintenance_live.py` 等脚本；每个脚本只在其夹具、账号、节点、权限及受控对端满足前置条件后运行。各页面编辑/修改专项和跨页上下游项也要逐项执行。脚本组覆盖多个验收编号时，仍分别核实每个编号的操作和通过条件。
6. **核对业务结果并签收。** 对浏览器操作核对请求、业务返回、刷新后的读回及持久化数据；涉及 Node 的项目再核对计划回执和真实 TCP/UDP 数据面；账务核对用户/管理员两侧流水、余额和订单。仅当该编号的所有通过条件都满足时，才在 [`LEGACY_FRONTEND_ACCEPTANCE.md`](LEGACY_FRONTEND_ACCEPTANCE.md) 勾选，并附本轮日志、结果文件或数据核对证据。页面能打开、矩阵审计通过、同组其他功能通过或旧轮结果均不能替代该编号实测。
7. **处理失败并复验。** 先保存失败请求、输入、数据库状态和节点状态；修复后重跑失败项及所有受影响的上下游项。验收手册保留失败、修复和复测过程，不覆盖原始证据。只有所有项目都完成且通过，才报告全量通过。
8. **收尾和归档。** 对验收库执行 SQLite `quick_check`，核对重复邀请码、孤立规则等本轮检查项；按计划清理临时账号、规则、服务及凭据。将运行日志、逐项 ID/结果/证据索引、汇总统计、数据库检查和最终构建摘要归入 `docs/acceptance/日期-主题.txt`，并在验收手册记录本轮状态。

### 常用执行入口

覆盖结构审计：

```bash
python3 frontend/tests/legacy_suite.py audit
```

运行 19 站、浏览器、验证码和手册一致性集成，并保存独立结果目录：

```bash
python3 frontend/tests/legacy_suite.py run \
  --only stations browser captcha manual-parity \
  --output /opt/hyperrelay/results/base-$(date +%Y%m%d-%H%M%S)
```

完整编排器运行方式和 Linux 夹具 JSON 见本指南“在 Linux 上执行”。它会运行已纳入编排的测试组；**覆盖矩阵中未纳入编排的专项脚本及验收手册中的每个编号仍需按第 5、6 步补跑、核对和签收**。任一自动化汇总通过也不自动把验收手册全部勾成通过。

历史全量验收记录参见最新 [`docs/acceptance/2026-12-09-p0-p1-p2-reaccept.txt`](acceptance/2026-12-09-p0-p1-p2-reaccept.txt)（P0/P1/P2 安全与转发修复 + 4 套视觉风格三层 150 组全量复验签收）、[`docs/acceptance/2026-12-06-release-reaccept.txt`](acceptance/2026-12-06-release-reaccept.txt) 及更早的 [`docs/acceptance/2026-11-27-clean-rerun.txt`](acceptance/2026-11-27-clean-rerun.txt)。这些文件仅代表对应构建的当次运行结果；代码变更后仍需按本指南与验收手册重新验证。

真实 ePay 商户收单和真实 Telegram 外部投递沿用既有第三方豁免。受控支付回调、Bot/API 交互、Master 写库和页面呈现仍按覆盖矩阵测试；具体边界见功能覆盖文档和验收手册。
