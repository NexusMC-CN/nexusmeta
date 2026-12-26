# NexusMeta 独立静态分发（Linux / 宝塔 / EdgeOne）

适用 NexusMeta 0.3.0。无需 Redis、PostgreSQL 或常驻 Go HTTP 服务。后台按计划执行 `sync`，发布时调用现有 `export`；Nginx 只读文件。此方案独立于 Nuxt、Fastify、NexusIndex 和 NexusMedia，不修改它们的路由和缓存。

## 检查结论与目录契约

`repository.Store` 的 manifest SHA256 即 snapshotId；manifest 列出每个文件的大小和摘要。`Latest`/`Export` 通过 `manifestContext` 校验全部文件，包含资源报告和安装计划的语义校验；总计 64 MiB、1024 文件，来源 16 MiB、报告/安装计划 4 MiB。导出再次复核字节摘要，只复制清单内容、index 与 status，不复制锁、failure/recovery 等内部记录。导出要求新目录或空目录，不能反复覆盖线上目录。现有 HTTP 每次读取重新验证完整快照，包含 HEAD/304，且服务最多 8 个在途请求；静态分发绕过该读路径，不声称本次已证明高并发吞吐。

采用同一台 Linux 主机、同一持久本地文件系统上的以下布局（禁止 NFS、跨设备 rename；发布目录只有发布账号可写）：

```text
/var/lib/nexusmeta/                 私有生成器数据；700，Nginx 不可读
/srv/nexusmeta/state/               700，临时导出、发布锁
/srv/nexusmeta/releases/<id>/       已验证的 index.json / status.json
/srv/nexusmeta/current              相对软链接 -> releases/<id>
/srv/nexusmeta/public/v1/snapshots/  追加式不可变快照
```

Nginx root 只能是 `/srv/nexusmeta/public`；入口仅两个精确 alias 读取 current。配置仅允许 manifest、catalogs、sources、resources、installations 的规定路径；其他路径 404，禁止目录列表与快照路径软链接。不得将 `/var/lib/nexusmeta`、仓库、`state`、`releases` 或 `/srv/nexusmeta` 整体配置为网站根目录，也不能新增通用静态 alias、PHP、SPA fallback。公共目录只写经过完整校验的协议文件。来源证据与显式 `inspect/resolve --publish` 的报告是公开导出的一部分；不要向这个生成器的公开快照发布秘密或未获公开授权的报告。

## 安装与重复发布

由管理员创建独立无特权发布账号 `nexusmeta`。该账号拥有数据和部署目录，Nginx worker 只读。应用按[构建说明](../README.md#构建与运行)构建，将固定版本二进制、`deploy/publish.py` 放入 `/opt/nexusmeta`。Python 3 标准库和 Linux flock 即可运行；脚本使用显式 `python3`，无需 npm 运行环境。

```bash
install -d -m 700 -o nexusmeta -g nexusmeta /var/lib/nexusmeta
install -d -m 755 -o nexusmeta -g nexusmeta /srv/nexusmeta
# 以下命令以 nexusmeta 账号执行
/opt/nexusmeta/nexusmeta sync --data /var/lib/nexusmeta
python3 /opt/nexusmeta/publish.py --root /srv/nexusmeta publish \
  --binary /opt/nexusmeta/nexusmeta --data /var/lib/nexusmeta
```

每次成功输出 32 位 release ID，保存进运维记录。重复运行安全：每次导出到私有的新目录；完整 export 校验后再独立核对 manifest ID、每个文件的大小/摘要、白名单与额外文件；同 ID 已存在时比对全部字节，绝不覆盖。先 fsync 文件/目录，再将完整快照 rename 到公共快照目录，再保存入口版本，最后通过 `os.replace` 原子替换 current 软链接。快照和入口均保留旧版本，整个过程不需要 reload Nginx。锁用 flock，无需删除遗留锁文件；不得删除生成器的 writer.lock 来强行同步。

发布前旧入口始终可用。切换后，拿到旧 index 的客户端仍能通过原 snapshotId 读取全部旧文件。index 与 status 的单次文件读取原子，但客户端跨两个 HTTP 请求可能看到不同发布；不能用 status 作为 index 的事务凭证。manifest 内的相对路径必须绑定同一个 snapshotId，客户端不得中途换成最新 index 的 ID。

可选 `--check /opt/nexusmeta/check-origin`：脚本必须为可信可执行文件，无参数，60 秒内结束；验证源站的新 index、manifest 和抽样 GET/HEAD，非零返回自动恢复旧 current；首次发布检查失败则移除入口。检查应直连源站并带正确 Host/TLS，避免被 EdgeOne 旧缓存误导。检查脚本不修改 current，也不递归运行 publisher。

```bash
python3 /opt/nexusmeta/publish.py --root /srv/nexusmeta \
  --check /opt/nexusmeta/check-origin publish \
  --binary /opt/nexusmeta/nexusmeta --data /var/lib/nexusmeta
# 回滚前会重新验证该入口引用的完整快照
python3 /opt/nexusmeta/publish.py --root /srv/nexusmeta rollback <release-id>
```

普通 export、校验、写入或检查失败不会留下半套入口；切换后的异常会尝试恢复旧入口。完整快照 rename 到公共快照目录即意味着该快照已公开发布，index 只负责发现当前版本。校验前的临时导出从不可公开访问；若随后入口提交或检查失败，已公开的完整快照保留为孤立快照，重试时复用，也保护曾短暂读到新入口的客户端。SIGKILL/断电时不能执行异常回滚，但 current 原子替换保证旧入口或新入口指向完整快照；fsync/底层磁盘持续故障可能结果未知，应检查 current 与磁盘后重试。单个发布账号是信任边界，不防御拥有目录写权限的恶意账号；不要让 Nginx、其他服务或多人共享写权限。

**不自动回收任何已发布快照或 release。** 一年 immutable 并不意味着一年后所有客户端都会停止读取；离线启动器可能更久才恢复。默认无限期保留才能提供无期限旧快照可达保证，监控磁盘容量。若以后设定清理政策，须先明确客户端最长固定快照期限、CDN TTL/离线缓存和回滚窗口，再另行设计；不能直接按“最近 N 版”删除。

## Nginx 与宝塔

使用 [Nginx 模板](../deploy/nginx/nexusmeta.conf)，替换 `meta.example.com`、证书与 `/srv/nexusmeta`。整份模板从 `http {}` 中 include 一次；`map` 不可放入宝塔单站点的 server 块。宝塔中将 map 放入 http 层专用 include，再将模板的 server 块作为独立静态站点配置，避免与宝塔自动生成的重复 server 冲突。站点开启 HTTPS，源站 TLS 证书覆盖元数据域名；EdgeOne 回源 Host 与 SNI 使用同一域名。不要加主站反向代理、动态 gzip 或常驻 NexusMeta serve。

```bash
nginx -t
# 配置初次安装成功后由管理员 reload；每次数据发布无需 reload
systemctl reload nginx
```

GET/HEAD 共用实体与 ETag，匹配 If-None-Match 返回无正文 304。CORS 为公开匿名只读 `*`，暴露 ETag/缓存头；支持 OPTIONS，但不接受凭据或写操作。关闭 Range 和源站 gzip，使静态 ETag 的表示简单一致。Nginx ETag 是 mtime+size，**不是协议 SHA256**；校验内容仍使用 manifest。publisher 为每个入口版本设置唯一秒级 mtime，避免等长快速发布碰撞，可能略领先墙钟；因此配置关闭 If-Modified-Since 判断，使用 ETag 重验证。回滚恢复旧字节及原 ETag。关闭 open_file_cache，避免入口软链接切换后仍读旧 fd。

## EdgeOne 规则（独立域名）

按请求路径配置，精确规则优先于全站默认规则；节点 TTL 与浏览器 TTL 均遵循源站 Cache-Control，不能设置“强制缓存所有 JSON”。

| 路径 / 响应 | 源站 Cache-Control | EdgeOne 策略 |
| --- | --- | --- |
| `/v1/index.json` 的 200/304 | `public, max-age=30, must-revalidate` | 最多 30 秒；到期回源重验证，不启用离线缓存/过期内容继续服务 |
| `/v1/snapshots/{id}/...` 的 200/304 | `public, max-age=31536000, immutable` | 一年；ID URL 永不重用，不做 URL 重写 |
| `/v1/status.json` | `no-store` | 节点与浏览器不缓存 |
| 错误、拒绝、其他路径、OPTIONS | `no-store` | 不缓存；404 等状态码缓存 TTL 显式设为 0 |

EdgeOne 默认可能缓存 404；务必关闭负缓存，否则切换前被提前请求的新 ID 可能短暂保持 404。缓存键保留 Host 与完整路径；这套接口 query 无语义，可以忽略 query，不能忽略路径中的 snapshotId。保留 CORS、ETag、Cache-Control，不添加 Cookie，不使用凭据型 CORS。若开启边缘压缩，必须由 EdgeOne 正确处理 Content-Encoding/Vary/ETag；先用 identity 完成验收。与主站静态资源规则分开。

回滚仅改变源站入口；各节点及浏览器可能继续使用旧 index 至多剩余 30 秒，新旧快照都可读。紧急回滚可刷新 `/v1/index.json`，不能承诺刷新立即影响已有浏览器缓存，也不要刷新/删除所有历史快照。发布完成后从 EdgeOne 域名检查 GET、HEAD、条件请求、Age/EO-Cache-Status、TTL 到期后的新 index、status 与不存在路径不被缓存。节点平台行为必须在实际账号中验证，本仓库测试不能替代线上 CDN 验收。

官方参考：[Nginx 静态 ETag 与时间条件](https://nginx.org/en/docs/http/ngx_http_core_module.html#etag)、[EdgeOne 内容缓存规则](https://edgeone.ai/document/zh/54213)、[节点缓存 TTL](https://edgeone.ai/document/46175)。

## 状态与验证边界

`/v1/status.json` 是 export 当时的观测，`ageSeconds`、`stale`、`ready` 不会随时间自动变化。即使设置 no-store，它仍然只是静态文件，不能证明当前 sync 成功、上游可用、磁盘可写或服务健康。发布失败会继续展示旧状态。监控应读取计划任务退出码和私有日志、index.publishedAt 与当前时间差、磁盘容量，并独立做源站/CDN 探测；不为此新增常驻服务。

```bash
python3 -m unittest discover -s deploy -p 'test_*.py' -v
# 要求运行真实 Nginx 集成测试时，设置 REQUIRE_NGINX=1
REQUIRE_NGINX=1 python3 -m unittest discover -s deploy -p 'test_*.py' -v
```

测试使用离线合成 exporter fixture 验证发布层，不伪称真实上游同步；原有 Go repository/command 测试覆盖 export 本身。真实 Nginx 测试直接装载生产模板（仅替换监听、路径和 TLS），检查 GET/HEAD、ETag/304、CORS、缓存头、拒绝路径、旧快照可达、快速更新和回滚；另测损坏快照、额外文件、软链接、锁和检查失败恢复。缓存过期的本地验证使用虚拟客户端时钟，在第 29 秒复用旧 index、第 31 秒向真实源站重验证并取得新 index、第 62 秒重验证未变内容返回 304，不模拟 EdgeOne 网络；30 秒实际边缘到期需按上表线上验收。
