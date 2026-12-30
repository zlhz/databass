# 数据酷 · databass 在绿联 UGOS Pro 上的运行说明

## 在应用中心安装原生测试包

原生版面向 **UGOS Pro 1.20.0.0000 及以上**的绿联 NAS，使用规格 2.1。应用 ID 为 `com.zlhz.databass`，在开发者中心创建应用时请填写相同的 ID。固件、机型和签名是否匹配以应用中心为准。

1. 按[绿联测试应用说明](https://developer.ugnas.com/cn/doc/backend/quick-start/testing)完成测试设备授权。应用中心选择手动安装，Intel、AMD 设备选 amd64 包，ARM 设备选 arm64 包。两种架构都包含 MySQL 8 客户端与应用图标，不需要配置宿主机 Docker。
2. 使用 NAS 管理员账号从绿联桌面打开 **数据酷**。网关登录在原生窗口内生效。若提示登录失效，请重新登录绿联。普通用户无法访问备份、连接或下载入口。
3. 在应用中心的数据酷设置中选取备份文件夹，授予读写权限。若应用中心提示重启，先确认没有正在运行的任务。打开 **存储位置 → 登记位置**，选择已授权目录并检查位置，再在 **备份与同步** 的计划中选择该位置。未登记时默认使用应用私有目录。无法查询授权、变成只读或挂载标识不符时，该位置将不可用。应用不会把任务改存到其他目录。
4. 在 **结果通知** 点击“向管理员发送测试通知”可主动检查通知中心。每条计划单独选择是否发送系统通知，默认仅站内记录。启用后，失败、问题解除及存储告警发给管理员组，勾选“每次完成都通知”后也会推送正常完成事件。通知中心返回已接收仅表示接口接收成功。投递失败最多尝试三次，可手动重发，重发不会重跑备份。
5. 升级、停用和卸载前检查任务状态。系统通知进程退出后，服务会停止调度并取消正在运行的客户端。若正在恢复，目标库可能只写入部分内容，请核对任务和回退文件。**卸载可能清除应用私有数据，包括密钥、连接、计划、归档索引、手动备份及回退文件。** 另存重要归档。即使共享目录中的文件仍在，重新安装也不会自动导入旧记录。

### 接入与边界

- [应用配置](https://developer.ugnas.com/cn/doc/tools/project-yaml)采用原生桌面窗口，声明网络访问和系统通知权限。备份目录由用户单独授权。应用不申请执行系统命令、设备序列号、全盘访问或外接设备权限。
- [网关登录](https://developer.ugnas.com/cn/doc/backend/system-capabilities/login-auth)通过官方 `@ugreen-nas/core` 获取短期令牌。原生页面请求 `/api/v1/workspace`，只在请求头携带令牌，不持久化。服务端以系统网关为信任边界，仅监听动态回环端口并检查系统注入的管理员身份。**不能将内部端口转发到局域网或公网**，也不要在不可信进程可直连该端口的环境中单独启用 `--ugos`。原生模式禁用独立版密码登录。
- [本机开放 API](https://developer.ugnas.com/cn/doc/backend/system-capabilities/open-api)通过系统 Unix Socket 查询授权目录及投递通知。仅读写系统返回的可写映射目录，不使用 NAS 宿主路径。站内记录和重试状态保存在应用数据目录。原生版使用系统通知，独立版保留 Webhook。
- [运行环境](https://developer.ugnas.com/cn/doc/backend/application/runtime-environment)提供应用私有目录、授权目录和安装路径。独立版目录与原生版不会自动迁移或共用。原生版暂未声明安装卷迁移支持。

### 构建与自测

在 Debian 12 上准备 Node.js 22.12+、Go 1.25+、curl、libarchive-tools 和[绿联 ugcli](https://developer.ugnas.com/cn/doc/tools/ugcli)。当前按 ugcli 1.1.0.31 验证。前端使用 Vite 的独立构建模式输出相对路径资源。以下命令从项目根目录开始执行。

```sh
cd frontend
npm ci --legacy-peer-deps
npm run test:ugos
cd ../backend
go test -count=1 ./...
go vet ./...
cd ..
node ugos/build.mjs 1
```

浏览器测试使用 Playwright 的 Chromium，可用 `DATABASS_CHROME` 指定已安装的浏览器。测试使用真实 SDK 与模拟宿主、网关，不连接业务数据库。打包脚本可通过 `UGCLI` 指定工具绝对路径，末尾参数为构建号，重复提交相同版本须递增。脚本仅复制打包清单中列出的资源。Windows 可生成临时工程和执行检查，Linux 额外执行 `ugcli pack`。输出在 `bin/ugos-*/build_dir/pkgs/upk/`。

构建时从 MySQL 官方仓库获取 MySQL Community Client 8.4.9，从 Debian 获取 ncurses、tinfo 和 C++ 运行库。脚本校验固定 SHA-256，复制两个命令、私有依赖及相关许可说明。可设置 `DATABASS_CLIENT_CACHE` 复用已下载的包。仍依赖设备的 glibc、libgcc 和 OpenSSL 3，启动时检查两个命令能否运行。开发包仅供本地验证。项目已配置 [GitHub 源码](https://github.com/zlhz/databass) 和 [MIT 许可证](../LICENSE) 链接。公开分发前须确认应用 ID、作者和第三方组件的许可与源码提供方式，并完成真机测试和审核。

### 真机验收

在隔离设备上验证两种架构的安装、普通用户拒绝访问、管理员免登录、令牌过期、只读与读写授权、撤销授权后的任务阻断、告警送达、低权限 MySQL 备份和下载。用专门的空库测试恢复。确认升级保留原有索引，另用可丢弃数据验证卸载行为。开发环境的模拟响应不能代替这些检查。

## 独立部署

以下说明适用于直接运行可执行文件或通过容器运行的版本。独立版使用管理员密码和显式挂载。

## Linux 可执行文件

已有安装请保留原来的 DATABASS_DATA 路径和容器卷。下方数据目录仅供新安装参考。

使用 uname -m 检查架构。x86_64 使用 bin/databass-linux-amd64，aarch64 使用 bin/databass-linux-arm64。准备 MySQL 8 的 mysql 与 mysqldump，并在目标机确认两者可以执行。使用专用低权限用户运行，数据目录必须可写。以 AMD64 为例，在项目目录下执行：

    chmod +x bin/databass-linux-amd64
    export DATABASS_DATA="$HOME/databass-data"
    export DATABASS_ADDR=127.0.0.1:18736
    ./bin/databass-linux-amd64

首次在本机打开 http://127.0.0.1:18736 设置密码。无桌面的 NAS 可以从可信电脑执行 ssh -L 18736:127.0.0.1:18736 用户名@NAS地址，保持连接并在该电脑上打开同一回环地址。完成设置后，再通过 NAS 的受控 HTTPS 反向代理访问本机 18736 端口。反向代理的读取超时应覆盖最长备份及恢复时间。

## 可选容器部署

镜像运行 MySQL 客户端和应用，不启动数据库，不需要特权模式或宿主机 Docker 套接字。数据存放于命名卷，默认只发布 NAS 回环端口。

Linux 上 Docker 网桥可能把本机浏览器识别为远程设备。新安装时，在项目根目录执行以下命令。首次临时容器与正式服务共用数据卷，仅在宿主机回环地址上启动。确保正式服务处于停止状态。

    docker compose create --build backup
    cid=$(docker compose ps -aq backup)
    docker run --rm --network host --volumes-from "$cid" -e DATABASS_ADDR=127.0.0.1:18736 "$(docker inspect -f '{{.Image}}' "$cid")"

按上节方法从本机或 SSH 隧道打开页面并设置密码。按 Ctrl+C 停止临时容器，等待退出后再执行 docker compose up -d。之后正常登录即可。

## 连接数据库

在 **数据库 → 添加连接** 填写应用能访问的 MySQL 地址。容器内 localhost 只指向应用容器自身。可为已有数据库任意命名，所有连接都能用于备份。只备份时保留默认写入保护，使用只读账号即可。

**备份与同步** 可为数据库创建多条计划，默认只生成备份文件。选择 **新建计划 → 同步到数据库** 可批量配对已有 Schema。默认仅写空库，目标已有表则只归档源库。可选择目标变化时暂停或始终覆盖。每个目标单独授权，实际写入前会保存回退备份。请使用独立目标库。需要恢复时，请在 **备份记录** 选择文件，手动指定允许覆盖且具备写入权限的另一数据库。应用会先创建回退备份，无法创建时会停止恢复。请勿让其他任务同时写入目标。详见[恢复与限制](../README.md#恢复与限制)。

## 额外备份目录和通知

1. 选择应用用户有读写权限、已经挂载的实际目录。Linux 用环境变量 DATABASS_STORAGE_ROOTS 授权绝对路径，多个目录用冒号分隔，Windows 用分号。不要使用软链接。容器部署需先显式挂载目录，填写容器内的路径。
2. 在 **存储位置** 登记目录。应用写入以 .databass- 开头的标识文件以检查挂载身份，不要删除或移动。创建计划时选择此位置，可指定单层子目录。变更存储仅影响未来的计划备份，旧文件仍从原位置读取。位置离线时暂停相关清理，不会自动改写到其他目录。
3. 在 **结果通知** 查看站内事件。需要外部投递时先设置 DATABASS_WEBHOOK_HOSTS 并重启，再配置地址和计划开关。独立部署使用管理员密码和 Webhook。请参阅[运行、保留与通知](../README.md#运行保留与通知)。
