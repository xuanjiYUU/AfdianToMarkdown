# NAS 视频增量下载

部署目录中的 `afdian-media` 已固定配置 Cookie、数据目录和视频目录。只需提供作品集 URL：

```shell
./afdian-media album -u 'https://ifdian.net/album/作品集ID'
```

按日期范围下载：

```shell
./afdian-media album -u 'https://ifdian.net/album/作品集ID' --from 2025-01-01 --to 2025-12-31
```

程序会在启动时递归扫描 `_all_videos` 中的常见视频格式。文件名与文章标题匹配时直接跳过；新视频保存到同一目录。
