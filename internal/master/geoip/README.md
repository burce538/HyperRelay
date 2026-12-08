# 节点 IP 地区数据库

`country.mmdb.gz` 内置 DB-IP 的 **IP to Country Lite，2026 年 11 月版**。Master 在内存中查询 IPv4 和 IPv6 的国家或地区代码，运行时无需访问 DB-IP。数据按 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) 授权，来源为 [DB-IP](https://db-ip.com/db/lite.php)，未修改。

- [原始下载文件](https://download.db-ip.com/free/dbip-country-lite-2026-11.mmdb.gz)
- SHA-256 `75fe430010f6d38a8c4331c202bf0df6ce3221a6e6d823b9e5a6d951e4cf9758`

更新数据库时，从 DB-IP 下载对应月份的 IP to Country Lite MMDB 压缩包，替换 `country.mmdb.gz`，更新本文的月份与摘要，运行 `go test ./internal/master/geoip`，重新构建 Master。IP 归属表示公网网段的地理归属，实际机房位置可能不同。
