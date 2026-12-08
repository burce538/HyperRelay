# HyperRelay 控制台

在浏览器打开 Master 的 `/console/`。新版覆盖注册、个人资料、用户转发、设备组、网络拨测、探针、商城、订单和返佣，以及管理端的统计、用户、用户组、设备组、套餐、订单、兑换码、返佣和系统设置。旧面板保留在 `/`，可以用同一个账号登录各自的会话。

## Linux 构建

使用 Node.js 22.12+，在仓库根目录执行。

```sh
npm --prefix frontend ci
npm --prefix frontend run build
install -d public/console
cp -a frontend/dist/. public/console/
```

Master 通过配置里的 `html-path` 提供静态文件。如果部署在其他目录，把 `frontend/dist/` 的内容放入实际静态目录的 `console/` 子目录。发布时先复制带哈希的静态资源，再替换入口 HTML。Docker 构建会从锁文件还原依赖并编译面板。

开发服务器使用 `npm --prefix frontend run dev`，`/api` 请求代理到本机 `127.0.0.1:18888`。登录、退出、设备组选项和规则操作使用同源 Master API。主题默认跟随系统，手动选择保存在浏览器中。

节点探针的详细和紧凑视图分别使用现有 WebSocket 推送和拉取接口。

## 节点终端与更新

管理员从节点探针进入终端，点击「连接终端」后建立目标 Linux Node 的 PTY 会话。终端票据绑定当前登录会话、有效期 30 秒且只能使用一次。断开浏览器、退出登录或节点下线时，会话关闭。终端以 Node 服务的系统账号运行。

在准备接受远程维护的 Node 的 systemd 服务配置中，按需加入以下环境变量，再重启节点。控制连接使用 Master 的 HTTPS 地址，Node 须信任该证书。

```ini
[Service]
Environment=HYPERRELAY_REMOTE_TERMINAL=1
Environment=HYPERRELAY_REMOTE_UPDATE=1
Environment=HYPERRELAY_RELEASE_PUBLIC_KEY=/etc/hyperrelay/release-signing.pub
Restart=always
```

Master 的静态下载目录使用现有发布脚本生成并发布的 `node_linux_amd64` 或 `node_linux_arm64` 及对应 `.sig`。在节点探针点击「更新」提交任务。Node 验证 HTTPS、发行签名和 SHA-256，保留原程序为同目录的 `<程序名>.previous`，然后替换程序并由 systemd 重启。只有新进程回连并报告相同 SHA-256 后，面板显示更新完成。Master 保留当前进程内的任务状态 30 分钟。

## Linux 浏览器回归

Linux 上准备 Go、Node.js、Python 3、curl 与 Chromium，在仓库根目录执行。

```sh
bash frontend/tests/run-linux.sh
```

脚本启动临时 Master 和 SQLite 数据库，在本机回环接口跑完浏览器操作后清理。通过 `CONSOLE_TEST_CHROMIUM` 可指定 Chromium 可执行文件。用例按旧的 18 站业务覆盖，改用新版表单和按钮，并通过 Master API 核对写入、权限与会话状态。

完整的原 18 站用例可以通过 `node scripts/tests/full_system_suite/run_all_stations.js` 运行。每站使用独立 Master 和 SQLite，探针站启动真实 Linux Node，支付和 Telegram 使用回环测试服务。各站日志保留在脚本打印的临时目录。

### 新版菜单补充验收

`tests/coverage_live.py` 使用 Selenium 和 Linux Chromium，补测规则导出再导入、流量与收入对账、套餐和支付、安装、TCP 转发、节点断线与拨测、通知和系统配置。请使用一套空的 SQLite 数据库，每次重跑前重新初始化数据库和受控服务。测试会创建账号和订单、改变系统设置，并在临时节点上模拟断线。

1. 在 Linux Master 上创建 `hyperrelay-coverage-*` 目录，启动本次构建的 Master 和控制台，用 TLS 证书监听 `18798`。数据库路径设为目录中的 `lab.db`，管理员通过 `ADMIN=coverage-admin` 和 `ADMIN_PASS` 初始化。静态目录包含 `console/coverage-desktop.png`、`console/coverage-mobile.png` 两张测试图片，以及 `download/` 下的在线安装脚本、签名 Node 和离线包。在线脚本使用 LF 换行。可以用 `release/scripts/package_offline.js` 和测试签名密钥制作离线包。
2. Master 目录使用 `lab.json`，浏览器目录使用 `config.json`，两份文件都设为 `0600`。浏览器主机需要 Python 3.10+、Selenium、Chromium、ChromeDriver、Linux x86_64 Node、`unshare` 及创建私有挂载命名空间的权限。测试 CA 放在 `/opt/hyperrelay/security-p0/tls.crt`。配置中的文件路径使用浏览器主机上的绝对路径。

   | 配置项 | 值 |
   | --- | --- |
   | `isolated`、`prefix` | `true`、每次生成的 `covered-` 开头的英文测试前缀 |
   | `root`、`runner_ip` | Master HTTPS 源（端口 `18798`）、浏览器主机可被 Master 访问的 IP |
   | `admin_name`、`admin_password`、`password` | `coverage-admin`、专用管理员密码、专用普通用户密码 |
   | `fixture_bind`、`fixture_port`、`fixture_key` | Master 上内网监听地址、端口和随机鉴权值 |
   | `bot_url`、`history_url`、`bot_token`、`bot_secret` | 受控服务的 HTTP 源、同源 `/history` 地址、测试 Bot Token 和 Webhook 随机密钥 |
   | `target`、`second_target` | 受控 TCP 回显目标的 `IP:端口`、多目标用例的第二个 `IP:端口` |
   | `node_path`、`installer_path`、`signing_pub` | Linux Node、`installer_namespace.sh` 和测试签名公钥的路径 |

3. 在 Master 主机上启动 `python3 tests/coverage_fixture.py "$LAB_DIR"`。该服务写入隔离数据库中的历史统计样本，并接收受控 Bot 请求。支付服务由浏览器脚本启动。真实 Telegram 和 ePay 账号无需配置。
4. 将 `client_live.py`、`admin_live.py`、`coverage_live.py` 和 `installer_namespace.sh` 放在浏览器主机的测试目录，执行下列命令。

   ```sh
   umask 077
   HYPERRELAY_CLIENT_TEST_DIR="$LAB_DIR" python3 -u "$LAB_DIR/coverage_live.py"
   ```

结果写入浏览器主机测试目录的 `results.json`。安装用例在私有挂载命名空间中验证签名、安装文件、生成的 systemd 单元和真实 Node 上线。测试替身拦截 systemd 和内核设置写入，保护宿主机配置。测试结束后应停止临时 Master 和受控服务，清理测试密钥、生成的安装指令及数据库。失败时进程返回非零退出码。

见[本轮回归与旧版基线对照](tests/RESULTS.md)。
