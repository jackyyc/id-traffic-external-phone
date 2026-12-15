# 2.2.7 普通版安装与配对

**仅用于具备合法维护权限和独立恢复能力的 ICAS3 S2995 环境。** 在安全驻车状态操作。先阅读免责声明，核对外层 ZIP 的 SHA-256，并备份已有配置。已安装其他版本时不要直接覆盖，请按对应版本的维护说明处理。

本版基于 2.2.5，包含仪表租约退出修复和诊断日志，尚待实车复测。手机桥仍为 2.0。

## 安装前

本版需外挂 Android 手机，并在该手机上同时安装「高德车机版」和桥 APK。不支持用普通手机版「高德地图」代替，未在此包中提供车机 Android 内置方案。

凭据来源参见 [QNX 连接凭据说明](qnx-credentials.md)。不附带任何实际密码。

- 仅含手机桥 2.0 和车机安装载荷，未附带任何设备认证配置。由设备管理员确认 AGL 已具备相应工具、访问授权及本机专用配置。若没有可用的授权环境，请停止，不要向他人索取或转发凭据。
- 2.2.7 使用密码认证且不校验 QNX SSH 主机密钥。无法独立确认目标或维护网络不可信时，请勿继续。
- 使用新的空目录解压，勿与其他版本或旧配置混用。车机端安装会检测既有受管自启配置，满足条件时可能自动启用。请先核对下方的自启说明。

## 安装

将 ZIP 中的车机 tar.gz 和对应的 .sha256 放在 AGL 同一个独立工作目录，在已授权的管理员会话中进入该目录。先单独核对哈希，结果不是 OK 就停止。其余命令逐行执行，出现错误不要继续。

```sh
sha256sum -c ID-traffic-vehicle-2.2.7.tar.gz.sha256
mkdir id-traffic-2.2.7-stage
tar -xzf ID-traffic-vehicle-2.2.7.tar.gz -C id-traffic-2.2.7-stage
cd id-traffic-2.2.7-stage
sh install.sh --unpaired
sh /data/id6x-traffic-v1/control.sh check
sh /data/id6x-traffic-v1/control.sh start
sh /data/id6x-traffic-v1/control.sh status
journalctl -b -u id6x-traffic-ui.service --no-pager -n 20
```

## QNX 安装预检回执

全新安装在传输文件前检查 QNX。失败时退出码为 `11`，具体回执和可用的 SSH 或 QNX 诊断一同输出。

| 回执 | 含义 |
| --- | --- |
| `TRAFFIC_QNX_PASSWORD_CONFIG_INVALID` | 本地密码配置、文件权限或所需 SSH 工具未通过检查。 |
| `TRAFFIC_QNX_PREFLIGHT_TARGET_EXISTS` | QNX 安装目标已存在。先确认旧版本已退出，再按卸载指引处理。 |
| `TRAFFIC_QNX_PREFLIGHT_LIBZ_MISSING` | QNX 的 `/proc/boot/libz.so.2` 缺失或不可读。 |
| `TRAFFIC_QNX_PREFLIGHT_VAR_NOT_WRITABLE` | 当前 QNX 登录用户对 `/var` 无写权限。 |
| `TRAFFIC_QNX_PREFLIGHT_DF_FAILED` | `df -k /var` 执行失败，或输出未包含可解析的 `/var` 可用空间。 |
| `TRAFFIC_QNX_PREFLIGHT_SPACE_LOW` | QNX `/var` 可用空间小于 32 MiB。 |
| `TRAFFIC_QNX_PREFLIGHT_AUTH_FAILED` | SSH 密码认证失败。 |
| `TRAFFIC_QNX_PREFLIGHT_SSH_FAILED` | SSH 连接或会话失败。查看上一行的具体诊断。 |
| `TRAFFIC_QNX_PREFLIGHT_FAILED` | 其他无法归类的预检失败。 |

`install.sh` 退出码为 `0` 表示安装完成，`START_READY` 表示渲染器已握手，日志中的 `UI_READY` 表示中控入口已注册。

## 自启状态

安装完成后，安装器会核对保留的受管自启入口、运行身份、启动文件和本地恢复记录。通过后，缺少 `boot/enabled` 的设备默认开启自启。`BOOT_NOT_APPLIED` 的具体原因会随 `install.sh` 输出。

| 回执 | 含义 |
| --- | --- |
| `TRAFFIC_AUTOSTART_CONFIGURED` | 安装器已补齐 `/data/id6x-traffic-v1/boot/enabled`。 |
| `TRAFFIC_AUTOSTART_RETAINED_COLD_BOOT_PENDING` | 已保留原有标记。 |
| `TRAFFIC_AUTOSTART_PENDING` | 自启仍待配置，可以继续手动使用程序。 |

安装器仅管理项目的启用标记。冷启动验收时检查 `id6x-traffic-v1.service` 与中控 `UI_READY`。

## 新装后配对

1. 安装手机桥 2.0，并连接车机热点。在中控「红绿灯」页面点「生成共享码」。有效期最长三分钟，累计五次拒绝后关闭窗口。
2. 在手机桥输入六位共享码并点「配对车机」。确认手机显示收到配对，中控显示「配对已生效」。车机按来源 IP 登记，正常转发继续使用 UDP `47800`。
3. 在手机桥保存并检查连通性，再启动转发。中控可添加第二台，首台优先。手机地址更换时可移除旧登记后重新配对。

维护时可用 `sh /data/id6x-traffic-v1/control.sh pair status` 查看配对状态。卸载程序并保留自启资料时，按 `UNINSTALL.md` 使用 `control.sh clean --keep-autostart`。
